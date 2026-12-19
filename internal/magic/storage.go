package magic

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

func atomicFile(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".pending-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(mode); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	if err := syncDir(dir); err != nil {
		return fmt.Errorf("%w: %v", errUncertain, err)
	}
	return nil
}

func syncDir(dir string) error {
	d, e := os.Open(dir)
	if e != nil {
		return e
	}
	defer d.Close()
	return d.Sync()
}

const marker = "magickuma-state-v1"

// Initialize is the only operation allowed to create authoritative storage.
// An explicit upgrade also preserves manifests from the pre-marker format.
func Initialize(c Config) error {
	if err := ensureOwnedDirectory(c.StateDir); err != nil {
		return err
	}
	manifestDir := filepath.Join(c.StateDir, "manifests")
	entries, err := os.ReadDir(manifestDir)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if _, err := os.Stat(filepath.Join(c.StateDir, marker)); err == nil {
		return errors.New("already initialized; restore missing files from backup")
	} else if !os.IsNotExist(err) {
		return err
	}
	if len(entries) == 0 {
		if _, err := os.Lstat(c.GeneratedFile); !os.IsNotExist(err) {
			return errors.New("existing export without manifests; check mounts and restore state")
		}
	}
	for _, name := range []string{"manifests", "metadata"} {
		if err := ensureOwnedDirectory(filepath.Join(c.StateDir, name)); err != nil {
			return err
		}
	}
	lock, err := os.OpenFile(filepath.Join(c.StateDir, "writer.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return err
	}
	records, err := loadRecords(c)
	if err != nil {
		return err
	}
	return writeInventory(c, records)
}

// Records are retained even after decommissioning. Only a client's first
// publication grows this list. A crash between the record and inventory
// renames can leave an extra record, which restore adopts before serving.
func writeInventory(c Config, records map[string]record) error {
	path := filepath.Join(c.StateDir, marker)
	lines := append([]string{marker}, slices.Sorted(maps.Keys(records))...)
	data := []byte(strings.Join(lines, "\n") + "\n")
	if current, err := os.ReadFile(path); err == nil && bytes.Equal(current, data) {
		return nil
	}
	return atomicFile(path, data, 0600)
}

func checkStorage(c Config) error {
	data, err := os.ReadFile(filepath.Join(c.StateDir, marker))
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if err != nil || !bytes.HasSuffix(data, []byte("\n")) || lines[0] != marker {
		return errors.New("state unavailable: check mounts and backups; run init only on first installation or upgrade")
	}
	for _, id := range lines[1:] {
		if !idPattern.MatchString(id) {
			return errors.New("invalid state inventory; check backups")
		}
		info, err := os.Lstat(filepath.Join(c.StateDir, "manifests", id+".json"))
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("missing or invalid manifest for %s; restore state from backup", id)
		}
	}
	for _, d := range []string{c.StateDir, filepath.Join(c.StateDir, "manifests"), filepath.Join(c.StateDir, "metadata")} {
		if err := checkOwnedDirectory(d); err != nil {
			return err
		}
	}
	return nil
}

// The lock belongs to the open inode. Replacing the path does not move
// that lock, even when the replacement contains a valid backup.
func (s *Store) checkWriter() error {
	if s.fenced {
		return errUncertain
	}
	held, err := s.lock.Stat()
	path, pathErr := os.Lstat(filepath.Join(s.c.StateDir, "writer.lock"))
	if err != nil || pathErr != nil || !os.SameFile(held, path) {
		s.fenced = true
		return errors.New("writer lock changed; verify storage and restart receiver")
	}
	return checkStorage(s.c)
}

func Open(c Config) (*Store, error) {
	if err := checkStorage(c); err != nil {
		return nil, err
	}
	if err := ensureOwnedDirectory(filepath.Dir(c.GeneratedFile)); err != nil {
		return nil, err
	}
	stateDir, err := filepath.EvalSymlinks(c.StateDir)
	if err != nil {
		return nil, err
	}
	exportDir, err := filepath.EvalSymlinks(filepath.Dir(c.GeneratedFile))
	if err != nil {
		return nil, err
	}
	if err := validateExport(stateDir, filepath.Join(exportDir, filepath.Base(c.GeneratedFile))); err != nil {
		return nil, err
	}
	if e := syncDir(c.StateDir); e != nil {
		return nil, e
	}
	lock, e := os.OpenFile(filepath.Join(c.StateDir, "writer.lock"), os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	if e = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		return nil, errors.Join(errors.New("state directory already has a writer"), lock.Close())
	}
	s := &Store{c: c, lock: lock, records: map[string]record{}, last: map[string]time.Time{}, dirty: true}
	if e = s.restore(); e != nil {
		return nil, errors.Join(e, s.Close())
	}
	return s, nil
}

func (s *Store) Close() error               { return s.lock.Close() }
func (s *Store) path(dir, id string) string { return filepath.Join(s.c.StateDir, dir, id+".json") }
func readRecord(stateDir, id string) (record, error) {
	b, e := os.ReadFile(filepath.Join(stateDir, "manifests", id+".json"))
	if e != nil {
		return record{}, e
	}
	var r record
	if e = Decode(b, &r); e != nil {
		return record{}, fmt.Errorf("invalid record %s: %w", id, e)
	}
	if r.Manifest.SchemaVersion != 1 || r.Manifest.Monitors == nil || r.Types == nil || r.Pending == nil || r.ChangedAt.IsZero() {
		return record{}, fmt.Errorf("incomplete record %s", id)
	}
	return r, nil
}

func readPublication(stateDir, id string, changed time.Time) (time.Time, error) {
	data, err := os.ReadFile(filepath.Join(stateDir, "metadata", id+".json"))
	if os.IsNotExist(err) {
		return changed, nil
	}
	if err != nil {
		return time.Time{}, err
	}
	var t time.Time
	if err := json.Unmarshal(data, &t); err != nil {
		return time.Time{}, err
	}
	if t.After(changed) {
		return t, nil
	}
	return changed, nil
}

// Inspect reads one coherent persisted status without applying current policy.
func Inspect(c Config, id string, now time.Time) (Status, error) {
	if !idPattern.MatchString(id) {
		return Status{}, errors.New("invalid client ID")
	}
	lock, err := os.Open(filepath.Join(c.StateDir, "writer.lock"))
	if err != nil {
		return Status{}, err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		return Status{}, errors.New("stop the receiver before offline inspection")
	}
	r, err := readRecord(c.StateDir, id)
	if err != nil {
		return Status{}, err
	}
	last, err := readPublication(c.StateDir, id, r.ChangedAt)
	if err != nil {
		return Status{}, err
	}
	return recordStatus(r, last, now, c.stale), nil
}

// Read every source before mutating policy or publishing derived data.
func loadRecords(c Config) (map[string]record, error) {
	entries, err := os.ReadDir(filepath.Join(c.StateDir, "manifests"))
	if err != nil {
		return nil, err
	}
	records := make(map[string]record)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".pending-") {
			continue
		}
		id := strings.TrimSuffix(entry.Name(), ".json")
		if !idPattern.MatchString(id) || entry.Name() != id+".json" || !entry.Type().IsRegular() {
			return nil, errors.New("unexpected file in manifests")
		}
		r, err := readRecord(c.StateDir, id)
		if err != nil {
			return nil, err
		}
		records[id] = r
	}
	return records, nil
}

func (s *Store) save(id string, r record) error {
	b, e := json.Marshal(r)
	if e != nil {
		return e
	}
	return atomicFile(s.path("manifests", id), b, 0600)
}

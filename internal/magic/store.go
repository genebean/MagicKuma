package magic

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Types reserves every ID ever accepted, including omissions. Pending entries
// name checks that an operator must retire in Kuma. One disk commit covers both.
type record struct {
	Manifest  Manifest          `json:"manifest"`
	Types     map[string]string `json:"types"`
	Pending   map[string]string `json:"pending"`
	ChangedAt time.Time         `json:"changedAt"`
}

type Status struct {
	LastPublication time.Time         `json:"lastPublication"`
	Stale           bool              `json:"stale"`
	Declared        int               `json:"declared"`
	Pending         map[string]string `json:"pendingRetirement,omitempty"`
}

var errUncertain = errors.New("rename committed but directory sync failed; restart receiver")

type Store struct {
	fenced             bool
	generationFailures uint64
	storageFailed      bool
	mu                 sync.Mutex
	c                  Config
	lock               *os.File
	records            map[string]record
	last               map[string]time.Time
	snapshot           []byte
	dirty              bool
}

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
	if _, err := loadRecords(c); err != nil {
		return err
	}
	return atomicFile(filepath.Join(c.StateDir, marker), []byte(marker+"\n"), 0600)
}

func checkStorage(c Config) error {
	data, err := os.ReadFile(filepath.Join(c.StateDir, marker))
	if err != nil || string(data) != marker+"\n" {
		return errors.New("state unavailable: check mounts and backups; run init only on first installation or upgrade")
	}
	for _, d := range []string{c.StateDir, filepath.Join(c.StateDir, "manifests"), filepath.Join(c.StateDir, "metadata")} {
		if err := checkOwnedDirectory(d); err != nil {
			return err
		}
	}
	return nil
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

func applyPolicy(id string, r record, clients map[string]Policy) (bool, error) {
	p, configured := clients[id]
	changed := false
	count := len(r.Pending)
	for key := range r.Manifest.Monitors {
		if _, pending := r.Pending[key]; !pending {
			count++
		}
	}
	for key, m := range r.Manifest.Monitors {
		if !idPattern.MatchString(key) || m == nil || m["type"] != r.Types[key] {
			return false, fmt.Errorf("inconsistent identity in %s", id)
		}
		reason := ""
		switch {
		case !configured:
			reason = "client missing from policy"
		case count > p.MaxMonitors:
			reason = "quota reduced"
		default:
			if e := p.monitor(key, m); e != nil {
				reason = e.Error()
			}
		}
		if reason != "" && r.Pending[key] == "" {
			r.Pending[key] = reason
			changed = true
		}
	}
	return changed, nil
}

func (s *Store) restore() error {
	records, err := loadRecords(s.c)
	if err != nil {
		return err
	}
	var changed []string
	for id, r := range records {
		s.last[id], err = readPublication(s.c.StateDir, id, r.ChangedAt)
		if err != nil {
			return err
		}
		update, err := applyPolicy(id, r, s.c.Clients)
		if err != nil {
			return err
		}
		if update {
			changed = append(changed, id)
		}
	}
	for _, id := range changed {
		if err := s.save(id, records[id]); err != nil {
			return err
		}
	}
	s.records = records
	return s.render()
}

func (s *Store) save(id string, r record) error {
	b, e := json.Marshal(r)
	if e != nil {
		return e
	}
	return atomicFile(s.path("manifests", id), b, 0600)
}

type Receipt struct {
	Changed    bool      `json:"changed"`
	AcceptedAt time.Time `json:"acceptedAt"`
}

func (s *Store) Publish(id string, m Manifest, now time.Time) (Receipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fenced {
		return Receipt{}, errUncertain
	}
	if err := checkStorage(s.c); err != nil {
		s.fenced = true
		return Receipt{}, err
	}
	if now.Before(s.last[id]) {
		now = s.last[id]
	}
	p, ok := s.c.Clients[id]
	if !ok {
		return Receipt{}, errors.New("unconfigured client")
	}
	if err := p.Validate(m); err != nil {
		return Receipt{}, err
	}
	old := s.records[id]
	for key, item := range m.Monitors {
		if old.Pending[key] != "" {
			return Receipt{}, invalid("monitors."+key, "awaiting administrative retirement")
		}
		if t := old.Types[key]; t != "" && item["type"] != t {
			return Receipt{}, invalid("monitors."+key+".type", "type is reserved; use a new ID")
		}
	}
	next, _ := json.Marshal(m)
	prev, _ := json.Marshal(old.Manifest)
	if bytes.Equal(next, prev) {
		stamp, _ := json.Marshal(now)
		if e := atomicFile(s.path("metadata", id), stamp, 0600); e != nil {
			s.storageFailed = true
			return Receipt{}, e
		}
		s.last[id] = now
		s.storageFailed = false
		return Receipt{Changed: false, AcceptedAt: now}, nil
	}
	r := record{m, maps.Clone(old.Types), maps.Clone(old.Pending), now}
	if r.Types == nil {
		r.Types = map[string]string{}
	}
	if r.Pending == nil {
		r.Pending = map[string]string{}
	}
	for key, item := range m.Monitors {
		r.Types[key] = item["type"].(string)
	}
	// Missing checks keep executing until an operator pauses them. Include them
	// in the quota so cycling snapshots cannot create unlimited live checks.
	for key := range old.Manifest.Monitors {
		if _, ok := m.Monitors[key]; !ok && r.Pending[key] == "" {
			r.Pending[key] = "removed from snapshot"
		}
	}
	if len(m.Monitors) > 0 && len(m.Monitors)+len(r.Pending) > p.MaxMonitors {
		return Receipt{}, invalid("monitors", "quota includes checks pending retirement")
	}
	if len(r.Types) > 10000 {
		return Receipt{}, invalid("monitors", "namespace lifetime identity limit exceeded")
	}
	if e := s.save(id, r); e != nil {
		s.storageFailed = true
		if errors.Is(e, errUncertain) {
			s.fenced = true
		}
		return Receipt{}, e
	}
	s.records[id] = r
	s.last[id] = now
	s.storageFailed = false
	s.dirty = true
	if e := s.render(); e != nil {
		slog.Error("generation pending", "error", e)
	}
	return Receipt{Changed: true, AcceptedAt: now}, nil
}

func (s *Store) render() (err error) {
	defer func() {
		if err != nil {
			s.generationFailures++
			s.dirty = true
		}
	}()
	if s.dirty || s.snapshot == nil {
		out := map[string]Monitor{}
		for client, r := range s.records {
			for id, m := range r.Manifest.Monitors {
				if r.Pending[id] == "" {
					item := maps.Clone(m)
					item["retry_interval"] = m["interval"]
					item["description"] = "Managed by MagicKuma: " + client + "/" + id
					out[client+"."+id] = item
				}
			}
		}
		b, e := json.Marshal(out)
		if e != nil {
			return e
		}
		s.snapshot = b
	}
	b := s.snapshot
	old, e := os.ReadFile(s.c.GeneratedFile)
	if e == nil && bytes.Equal(old, b) {
		s.dirty = false
		return nil
	}
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	if e = atomicFile(s.c.GeneratedFile, b, 0640); e != nil {
		return e
	}
	s.dirty = false
	return nil
}

func (s *Store) Retry() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fenced {
		return errUncertain
	}
	if err := checkStorage(s.c); err != nil {
		s.fenced = true
		return err
	}
	return s.render()
}

func (s *Store) status(id string, now time.Time) Status {
	return recordStatus(s.records[id], s.last[id], now, s.c.stale)
}

func recordStatus(r record, t, now time.Time, stale time.Duration) Status {
	return Status{t, t.IsZero() || now.Sub(t) > stale, len(r.Manifest.Monitors), maps.Clone(r.Pending)}
}

func (s *Store) Status(id string, now time.Time) Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status(id, now)
}

func (s *Store) Ready() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dirty || s.fenced || s.storageFailed || checkStorage(s.c) != nil {
		return false
	}
	data, err := os.ReadFile(s.c.GeneratedFile)
	if err != nil || !bytes.Equal(data, s.snapshot) {
		return false
	}
	for _, r := range s.records {
		if len(r.Pending) > 0 {
			return false
		}
	}
	return true
}

// OfflineAdmin changes only the selected record. The next receiver startup
// revalidates policy and generates the complete export with its real config.
func OfflineAdmin(c Config, action, id, key string) error {
	if !idPattern.MatchString(id) {
		return errors.New("invalid client ID")
	}
	if err := checkStorage(c); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(c.StateDir, "writer.lock"), os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("receiver running; use the local socket")
	}
	r, err := readRecord(c.StateDir, id)
	if err != nil {
		return err
	}
	s := Store{c: c, records: map[string]record{id: r}}
	return s.changeRecord(action, id, key)
}

func (s *Store) Admin(action, id, key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fenced {
		return errUncertain
	}
	if err := checkStorage(s.c); err != nil {
		return err
	}
	if err := s.changeRecord(action, id, key); err != nil {
		return err
	}
	s.dirty = true
	if err := s.render(); err != nil {
		slog.Error("generation pending", "error", err)
	}
	return nil
}

func (s *Store) changeRecord(action, id, key string) error {
	r, ok := s.records[id]
	if !ok {
		return errors.New("unknown persisted client")
	}
	r.Pending = maps.Clone(r.Pending)
	r.Manifest.Monitors = maps.Clone(r.Manifest.Monitors)
	switch action {
	case "decommission":
		if len(s.c.Clients[id].TokenHashFiles) > 0 {
			return errors.New("revoke client tokens before decommissioning")
		}
		for k := range r.Manifest.Monitors {
			r.Pending[k] = "client decommissioned"
		}
		r.Manifest.Monitors = map[string]Monitor{}
	case "ack-retired":
		if r.Pending[key] == "" {
			return errors.New("no retirement pending for this monitor")
		}
		delete(r.Pending, key)
		delete(r.Manifest.Monitors, key)
	default:
		return errors.New("unknown admin operation")
	}
	if e := s.save(id, r); e != nil {
		if errors.Is(e, errUncertain) {
			s.fenced = true
		}
		return e
	}
	s.records[id] = r
	return nil
}

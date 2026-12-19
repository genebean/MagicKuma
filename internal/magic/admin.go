package magic

import (
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"
)

// Preview reads atomic records independently, so operators can check proposed
// policy while the receiver runs. Startup always repeats the check.
func Preview(c Config) ([]string, error) {
	if _, err := os.Stat(c.StateDir); os.IsNotExist(err) {
		return nil, errors.New("state directory missing; verify the mount or initialize first")
	}
	if err := checkStorage(c); err != nil {
		return nil, err
	}
	records, err := loadRecords(c)
	if err != nil {
		return nil, err
	}
	var changes []string
	for id, r := range records {
		before := maps.Clone(r.Pending)
		if _, err := applyPolicy(id, r, c.Clients); err != nil {
			return nil, err
		}
		for key, reason := range r.Pending {
			if before[key] == "" {
				changes = append(changes, fmt.Sprintf("%s/%s  %s", id, key, reason))
			}
		}
	}
	slices.Sort(changes)
	return changes, nil
}

type ClientStatus struct {
	Status
	Enabled bool `json:"publishingEnabled"`
}

type Overview struct {
	Reader    *ReaderStatus           `json:"reader,omitempty"`
	Clients   map[string]ClientStatus `json:"clients"`
	Generated bool                    `json:"generated"`
	StorageOK bool                    `json:"storageOK"`
	Version   string                  `json:"version"`
}

func (s *Store) overview(id string) Overview {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	result := Overview{
		Clients:   make(map[string]ClientStatus),
		Generated: s.exportCurrent(),
		StorageOK: !s.storageFailed && s.checkWriter() == nil,
		Version:   Version,
	}
	result.Reader = s.readerStatus(now, result.Generated)
	add := func(name string) {
		if id == "" || id == name {
			result.Clients[name] = ClientStatus{Status: s.status(name, now), Enabled: len(s.c.Clients[name].TokenHashFiles) > 0}
		}
	}
	for name := range s.c.Clients {
		add(name)
	}
	for name := range s.records {
		if _, exists := s.c.Clients[name]; !exists {
			add(name)
		}
	}
	return result
}

func SocketPath(stateDir string) string { return filepath.Join(stateDir, "admin", "control.sock") }

// The private parent prevents access during the interval between bind and chmod.
// Only the receiver's exclusive writer may replace a stale socket.
func (s *Store) ListenAdmin() (net.Listener, error) {
	path := SocketPath(s.c.StateDir)
	dir := filepath.Dir(path)
	if err := ensureOwnedDirectory(dir); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0700); err != nil {
		return nil, err
	}
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, errors.New("admin socket path occupied by a non-socket")
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0600); err != nil {
		return nil, errors.Join(err, listener.Close())
	}
	return listener, nil
}

// AdminHandler must only be served on the private Unix listener.
func (s *Store) AdminHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		result := s.overview(r.URL.Query().Get("client"))
		if len(result.Clients) == 0 && r.URL.Query().Get("client") != "" {
			http.Error(w, "unknown client", http.StatusNotFound)
			return
		}
		reply(w, http.StatusOK, result)
	})
	mux.HandleFunc("POST /{action}", func(w http.ResponseWriter, r *http.Request) {
		action := r.PathValue("action")
		if action != "ack-retired" && action != "decommission" {
			http.NotFound(w, r)
			return
		}
		if err := s.Admin(action, r.URL.Query().Get("client"), r.URL.Query().Get("monitor")); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return mux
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
	if err := s.checkWriter(); err != nil {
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

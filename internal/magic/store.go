package magic

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"os"
	"sync"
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

var errUncertain = errors.New("writer stopped after storage uncertainty; verify state and restart receiver")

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
	if err := writeInventory(s.c, records); err != nil {
		return err
	}
	s.records = records
	return s.render()
}

type Receipt struct {
	Changed    bool      `json:"changed"`
	AcceptedAt time.Time `json:"acceptedAt"`
}

func (s *Store) Publish(id string, m Manifest, now time.Time) (Receipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.checkWriter(); err != nil {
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
	old, known := s.records[id]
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
	if !known {
		records := maps.Clone(s.records)
		records[id] = r
		if err := writeInventory(s.c, records); err != nil {
			s.fenced = true
			return Receipt{}, errors.Join(errUncertain, err)
		}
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
	if s.storageFailed || s.checkWriter() != nil {
		return false
	}
	if !s.exportCurrent() {
		return false
	}
	for _, r := range s.records {
		if len(r.Pending) > 0 {
			return false
		}
	}
	return true
}

package magic

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
)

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

// Caller holds the store lock.
func (s *Store) exportCurrent() bool {
	if s.dirty {
		return false
	}
	data, err := os.ReadFile(s.c.GeneratedFile)
	return err == nil && bytes.Equal(data, s.snapshot)
}

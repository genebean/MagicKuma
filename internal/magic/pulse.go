package magic

import (
	"crypto/sha256"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// Only a digest and process observations cross the reader account boundary.
type readerPulse struct {
	Digest        [32]byte
	Started, Seen int64
	Starts        uint64
}

type ReaderStatus struct {
	Up      bool   `json:"up"`
	Current bool   `json:"current"`
	Started int64  `json:"started"`
	Starts  uint64 `json:"starts"`
}

func flagValue(v bool) int {
	if v {
		return 1
	}
	return 0
}

// Caller holds the store lock. Never block a publication on a pipe supplied
// by another account or expose arbitrary reader data through metrics.
func (s *Store) readerStatus(now time.Time, generated bool) *ReaderStatus {
	if s.c.ReaderDir == "" {
		return nil
	}
	result := &ReaderStatus{}
	f, err := os.OpenFile(filepath.Join(s.c.ReaderDir, "status.json"), os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return result
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return result
	}
	data, err := io.ReadAll(io.LimitReader(f, 1025))
	var p readerPulse
	if err != nil || len(data) > 1024 || json.Unmarshal(data, &p) != nil || p.Started <= 0 || p.Seen < p.Started || p.Seen > now.Unix() || p.Starts == 0 {
		return result
	}
	result.Started, result.Starts = p.Started, p.Starts
	result.Up = now.Unix()-p.Seen <= 20
	result.Current = result.Up && generated && sha256.Sum256(s.snapshot) == p.Digest
	return result
}

package magic

import (
	"crypto/sha256"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestReaderObservations(t *testing.T) {
	_, s := populated(t)
	s.c.ReaderDir = t.TempDir()
	path := s.c.ReaderDir + "/status.json"
	now := time.Now()
	if s.overview("").Reader.Up {
		t.Fatal("missing pulse")
	}
	pulse := readerPulse{sha256.Sum256(s.snapshot), now.Unix(), now.Unix(), 1}
	data, _ := json.Marshal(pulse)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if !s.overview("").Reader.Current || s.readerStatus(now.Add(25*time.Second), true).Up || s.readerStatus(now, false).Current {
		t.Fatal("wrong heartbeat or export state")
	}
	api := API{Store: s}
	w := httptest.NewRecorder()
	api.metrics(w, nil)
	if !strings.Contains(w.Body.String(), "magickuma_reader_current 1") {
		t.Fatal(w.Body.String())
	}
	if _, err := s.Publish("web", manifest(t, ""), now); err != nil {
		t.Fatal(err)
	}
	if r := s.overview("").Reader; !r.Up || r.Current {
		t.Fatal("did not identify drift")
	}
	if err := os.WriteFile(path, []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	if s.overview("").Reader.Up {
		t.Fatal("bad pulse")
	}
}

package magic

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func populated(t *testing.T) (Config, *Store) {
	t.Helper()
	c, _, _ := fixture(t)
	c.GeneratedFile = filepath.Join(filepath.Dir(c.StateDir), "export", "snapshot.json")
	s, err := Open(c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	for id := range c.Clients {
		if _, err := s.Publish(id, manifest(t, `"site":`+httpMonitor), time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	return c, s
}

func readBytes(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestMountLoss(t *testing.T) {
	c, s := populated(t)
	before := readBytes(t, c.GeneratedFile)
	if err := Initialize(c); err == nil {
		t.Fatal("reinitialized live state")
	}
	if err := os.Rename(c.StateDir, c.StateDir+"-offline"); err != nil {
		t.Fatal(err)
	}
	if s.Ready() || s.Retry() == nil {
		t.Fatal("storage loss went undetected")
	}
	if _, err := s.Publish("web", manifest(t, ""), time.Now()); err == nil {
		t.Fatal("accepted while fenced")
	}
	if err := s.Admin("decommission", "web", ""); err == nil {
		t.Fatal("modified fenced store")
	}
	s.Close()
	if other, err := Open(c); err == nil {
		other.Close()
		t.Fatal("started on missing mount")
	}
	if _, err := os.Stat(c.StateDir); !os.IsNotExist(err) {
		t.Fatal("recreated empty state")
	}
	if err := Initialize(c); err == nil {
		t.Fatal("discarded existing export")
	}
	if !bytes.Equal(before, readBytes(t, c.GeneratedFile)) {
		t.Fatal("export replaced")
	}
}

func TestRepairDriftWithoutRewritingHealthyExport(t *testing.T) {
	c, s := populated(t)
	before := readBytes(t, c.GeneratedFile)
	for _, data := range [][]byte{nil, []byte("{}"), []byte("broken")} {
		if err := os.Remove(c.GeneratedFile); err != nil {
			t.Fatal(err)
		}
		if data != nil {
			if err := os.WriteFile(c.GeneratedFile, data, 0640); err != nil {
				t.Fatal(err)
			}
		}
		if s.Ready() {
			t.Fatal("ready with missing or incorrect input")
		}
		if r, err := s.Publish("web", manifest(t, `"site":`+httpMonitor), time.Now()); err != nil || r.Changed {
			t.Fatal(r, err)
		}
		if err := s.Retry(); err != nil || !s.Ready() || !bytes.Equal(before, readBytes(t, c.GeneratedFile)) {
			t.Fatal("repair failed", err)
		}
		old, _ := os.Stat(c.GeneratedFile)
		if err := s.Retry(); err != nil {
			t.Fatal(err)
		}
		newFile, _ := os.Stat(c.GeneratedFile)
		if !os.SameFile(old, newFile) {
			t.Fatal("rewrote identical bytes")
		}
	}
}

func TestOfflineAdminIsolation(t *testing.T) {
	c, s := populated(t)
	if err := OfflineAdmin(c, "ack-retired", "web", "site"); err == nil {
		t.Fatal("bypassed writer")
	}
	s.Close()
	delete(c.Clients, "other")
	other := s.path("manifests", "other")
	before, export := readBytes(t, other), readBytes(t, c.GeneratedFile)
	for _, args := range [][3]string{{"ack-retired", "web", "missing"}, {"decommission", "web", ""}, {"decommission", "../bad", ""}, {"unknown", "web", ""}, {"decommission", "missing", ""}} {
		if err := OfflineAdmin(c, args[0], args[1], args[2]); err == nil {
			t.Fatal(args)
		}
	}
	delete(c.Clients, "web")
	if err := OfflineAdmin(c, "decommission", "web", ""); err != nil {
		t.Fatal(err)
	}
	if err := OfflineAdmin(c, "ack-retired", "web", "site"); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, readBytes(t, other)) || !bytes.Equal(export, readBytes(t, c.GeneratedFile)) {
		t.Fatal("offline command touched unrelated state")
	}
}

func TestAdoptLegacyState(t *testing.T) {
	c, s := populated(t)
	s.Close()
	if err := os.Remove(filepath.Join(c.StateDir, marker)); err != nil {
		t.Fatal(err)
	}
	if err := Initialize(c); err != nil {
		t.Fatal(err)
	}
	status, err := Inspect(c, "web", time.Now())
	if err != nil || status.Declared != 1 {
		t.Fatal(status, err)
	}
}

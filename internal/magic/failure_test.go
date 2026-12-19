package magic

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAdminHandlerAndPrivateDirectory(t *testing.T) {
	c, s := populated(t)
	delete(c.Clients, "other")
	handler := s.AdminHandler()
	call := func(method, path string, want int) string {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		if w.Code != want {
			t.Fatalf("%s: %d, %s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	var report Overview
	if err := json.Unmarshal([]byte(call("GET", "/status", 200)), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Clients) != 2 || report.Clients["other"].Enabled || !report.StorageOK || !report.Generated {
		t.Fatal(report)
	}
	call("GET", "/status?client=missing", 404)
	call("POST", "/reset", 404)
	call("POST", "/decommission?client=web", 409)
	call("POST", "/decommission?client=other", 204)
	if !strings.Contains(call("GET", "/status?client=other", 200), "decommissioned") {
		t.Fatal("missing reason")
	}
	call("POST", "/ack-retired?client=other&monitor=site", 204)
	path := SocketPath(c.StateDir)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListenAdmin(); err == nil || string(readBytes(t, path)) != "preserve" {
		t.Fatal("clobbered unexpected file")
	}
}

func TestFailedCommitsAndRetry(t *testing.T) {
	c, s := populated(t)
	api := API{Config: c, Store: s}
	old := readBytes(t, c.GeneratedFile)
	// A directory at the rename target causes an actual filesystem error
	// even under root or in a Nix builder with unusual permissions.
	block := func(path string) {
		t.Helper()
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	stamp := s.path("metadata", "web")
	block(stamp)
	if _, err := s.Publish("web", manifest(t, `"site":`+httpMonitor), time.Now()); err == nil || s.Ready() {
		t.Fatal("hidden timestamp error")
	}
	if err := os.Remove(stamp); err != nil {
		t.Fatal(err)
	}
	path := s.path("manifests", "web")
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	block(path)
	if _, err := s.Publish("web", manifest(t, ""), time.Now()); err == nil {
		t.Fatal("accepted failed write")
	}
	delete(c.Clients, "web")
	if err := s.Admin("decommission", "web", ""); err == nil {
		t.Fatal("accepted failed decommission")
	}
	if status := s.Status("web", time.Now()); len(status.Pending) != 0 || status.Declared != 1 {
		t.Fatal("mutated failed write", status)
	}
	if !bytes.Equal(old, readBytes(t, c.GeneratedFile)) {
		t.Fatal("export changed after failure")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".old", path); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(c.GeneratedFile); err != nil {
		t.Fatal(err)
	}
	block(c.GeneratedFile)
	api.Retry()
	if s.Statistics().GenerationFailures == 0 {
		t.Fatal("missing failure metric")
	}
	if err := s.Admin("decommission", "web", ""); err != nil {
		t.Fatal(err)
	}
	if !s.Statistics().GenerationPending {
		t.Fatal("missing pending generation")
	}
	if err := os.Remove(c.GeneratedFile); err != nil {
		t.Fatal(err)
	}
	api.Retry()
	if s.Statistics().GenerationPending {
		t.Fatal("generation still pending")
	}
}

func TestRejectDamagedState(t *testing.T) {
	for _, file := range []string{"manifests/web.json", "manifests/invalid", "metadata", "writer.lock", marker} {
		t.Run(file, func(t *testing.T) {
			c, s := populated(t)
			s.Close()
			path := filepath.Join(c.StateDir, file)
			if err := os.RemoveAll(path); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
				t.Fatal(err)
			}
			if file == "writer.lock" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			if reopened, err := Open(c); err == nil {
				reopened.Close()
				t.Fatal("started on damaged state")
			}
		})
	}
}

func TestRefuseUninitializedOrUnavailableState(t *testing.T) {
	c, _, _ := fixture(t)
	c.StateDir = filepath.Join(t.TempDir(), "absent")
	if _, err := Preview(c); err == nil {
		t.Fatal("previewed missing state")
	}
	if err := OfflineAdmin(c, "decommission", "web", ""); err == nil {
		t.Fatal("edited missing state")
	}
	if _, err := Inspect(c, "web", time.Now()); err == nil {
		t.Fatal("inspected missing state")
	}
	if err := os.Mkdir(c.StateDir, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := Preview(c); err == nil {
		t.Fatal("previewed empty state")
	}
	if err := os.WriteFile(filepath.Join(c.StateDir, "manifests"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := Initialize(c); err == nil {
		t.Fatal("initialized over a file")
	}
	if err := syncDir(filepath.Join(c.StateDir, "absent")); err == nil {
		t.Fatal("synced missing directory")
	}
}

func TestAuthenticatedStatusAndStorageFailure(t *testing.T) {
	c, token, _ := fixture(t)
	s, err := Open(c)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	api := &API{Config: c, Store: s}
	handler := api.Handler()
	request := func(method, path, body string, want int) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s: got %d", path, w.Code)
		}
	}
	request("GET", "/api/v1/status", "", 200)
	request("PUT", "/api/v1/monitors", "{}", 422)
	request("PUT", "/api/v1/monitors", `{"schemaVersion":1,"monitors":{}}`, 200)
	if err := os.Remove(filepath.Join(c.StateDir, marker)); err != nil {
		t.Fatal(err)
	}
	request("PUT", "/api/v1/monitors", `{"schemaVersion":1,"monitors":{}}`, 503)
	request("GET", "/readyz", "", 503)
	request("GET", "/healthz", "", 200)
	api.Retry()
}

package magic

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConfigValidationAndCredentialRotation(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "config")
	t.Setenv("CREDENTIALS_DIRECTORY", dir)
	token, hash, err := NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "digest"), []byte(hash+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	load := func(fields string) (Config, error) {
		t.Helper()
		if err := os.WriteFile(file, []byte(`{"stateDir":"`+dir+`",`+fields+`}`), 0600); err != nil {
			t.Fatal(err)
		}
		return Load(file)
	}
	for _, fields := range []string{
		`"listen":"0.0.0.0:8085"`, `"listen":"127.0.0.1:0"`, `"listen":"[::1]:99999"`,
		`"listen":"localhost:8085"`, `"generatedFile":"relative"`, `"staleAfter":"0s"`,
		`"unknown":true`, `"clients":{"UPPER":{}}`, `"clients":{"web":{"allowedDomains":["bad"]}}`,
		`"clients":{"web":{"allowedNetworks":["192.0.2.1/24"]}}`,
		`"clients":{"web":{"allowedMonitorTypes":["browser"]}}`,
		`"clients":{"web":{"allowedPorts":[65536]}}`, `"clients":{"web":{"maxMonitors":-1}}`,
		`"clients":{"web":{"tokenHashFiles":["credential:../digest"]}}`,
		`"clients":{"web":{"tokenHashFiles":["credential:absent"]}}`,
		`"clients":{"web":{"tokenHashFiles":["credential:digest","credential:digest"]}}`,
		`"clients":{"web":{"tokenHashFiles":["credential:config"]}}`,
	} {
		if _, err := load(fields); err == nil {
			t.Errorf("accepted %s", fields)
		}
	}
	c, err := load(`"listen":"[::1]:8085","clients":{"web":{"tokenHashFiles":["credential:digest"]}}`)
	if err != nil || c.Authenticate(token) != "web" || c.Clients["web"].MaxMonitors != 100 {
		t.Fatal("credential or defaults", err)
	}
	revoked, err := load(`"clients":{"web":{}}`)
	if err != nil || revoked.Authenticate(token) != "" {
		t.Fatal("credential still active", err)
	}
	for _, reserved := range []string{"admin/control.sock", "writer.lock", "metadata/x", "manifests/a", marker} {
		if err := validateExport(dir, filepath.Join(dir, reserved)); err == nil {
			t.Error(reserved)
		}
	}
}

func TestSupportedMonitorRoundTrips(t *testing.T) {
	c, s := populated(t)
	items := `"site":` + httpMonitor + `,
 "tcp":{"type":"port","name":"SSH","hostname":"192.0.2.1","port":22},
 "ping":{"type":"ping","name":"ICMP","hostname":"2001:db8::2"},
 "keyword":{"type":"keyword","name":"Body","url":"https://web.example.org","keyword":"Ready"},
 "query":{"type":"json-query","name":"Count","url":"https://web.example.org","json_path":"$.data.count","json_path_operator":">=","expected_value":42}`
	if _, err := s.Publish("web", manifest(t, items), time.Now()); err != nil {
		t.Fatal(err)
	}
	before := string(readBytes(t, c.GeneratedFile))
	s.Close()
	restored, err := Open(c)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if string(readBytes(t, c.GeneratedFile)) != before || restored.Status("web", time.Now()).Declared != 5 {
		t.Fatal("lost monitor on reload")
	}
	if err := ValidateOffline([]byte(`{"schemaVersion":1,"monitors":{` + items + `}}`)); err != nil {
		t.Fatal(err)
	}
}

func TestMalformedMonitorValues(t *testing.T) {
	c, _, _ := fixture(t)
	policy := c.Clients["web"]
	for _, item := range []string{
		`{"type":"port","name":"x","hostname":"web.example.org","port":1234}`,
		`{"type":"ping","name":"x","hostname":"web.example.org","url":"https://web.example.org"}`,
		`{"type":"ping","name":"x","hostname":"web.example.org","port":443}`,
		`{"type":"ping","name":"x","hostname":"fe80::1%eth0"}`,
		`{"type":"http","name":"x","hostname":"web.example.org"}`,
		`{"type":"http","url":"https://web.example.org"}`,
		`{"type":"http","name":"x","url":"https://web.example.org","keyword":"abc"}`,
		`{"type":"http","name":"x","url":"https://web.example.org","json_path":"foo"}`,
		`{"type":"http","name":"x","url":"https://web.example.org","interval":"60"}`,
		`{"type":"keyword","name":"x","url":"https://web.example.org","keyword":false}`,
		`{"type":"json-query","name":"x","url":"https://web.example.org","json_path":"$..foo"}`,
		`{"type":"json-query","name":"x","url":"https://web.example.org","json_path":"foo","json_path_operator":"bad"}`,
		`{"type":"json-query","name":"x","url":"https://web.example.org","json_path":"foo","expected_value":true}`,
		`{"type":"json-query","name":"x","url":"https://web.example.org","json_path":"foo","expected_value":999999999999999999999}`,
	} {
		if err := policy.Validate(manifest(t, `"site":`+item)); err == nil {
			t.Errorf("accepted %s", item)
		}
	}
	for _, body := range []string{string([]byte{255}), strings.Repeat("[", 18) + strings.Repeat("]", 18), strings.Repeat(" ", MaxBody+1), `{"schemaVersion":"1","monitors":{}}`, `{"schemaVersion":1,"monitors":[]}`, `{"schemaVersion":1,"monitors":{"site":{"type":"http","type":"ping"}}}`} {
		if err := ValidateOffline([]byte(body)); err == nil {
			t.Error("accepted malformed input")
		}
	}
	for _, u := range []string{"https://[2001:db8::1]", "https://web.example.org:22/path", "https://[2001:db8::1]:22/"} {
		if _, err := policy.normalizeURL(u); err != nil {
			t.Error(u, err)
		}
	}
}

func TestQuotaAndAdministrativeFailures(t *testing.T) {
	c, s := populated(t)
	p := c.Clients["web"]
	p.MaxMonitors = 1
	c.Clients["web"] = p
	put := func(items string) error {
		_, err := s.Publish("web", manifest(t, items), time.Now())
		return err
	}
	if put(`"a":`+httpMonitor+`,"b":`+httpMonitor) == nil || put(`"a":`+httpMonitor) == nil {
		t.Fatal("quota missed")
	}
	if err := put(""); err != nil {
		t.Fatal(err)
	}
	if put(`"site":`+httpMonitor) == nil {
		t.Fatal("pending identity reused")
	}
	if err := s.Admin("ack-retired", "web", "site"); err != nil {
		t.Fatal(err)
	}
	r := s.records["web"]
	for i := 0; i < 10000; i++ {
		r.Types[fmt.Sprint(i)] = "http"
	}
	if put(`"new":`+httpMonitor) == nil {
		t.Fatal("exceeded lifetime quota")
	}
	if _, err := s.Publish("missing", Manifest{}, time.Now()); err == nil {
		t.Fatal("unknown publisher")
	}
	if s.Admin("ack-retired", "missing", "site") == nil {
		t.Fatal("unknown namespace")
	}
}

func TestCorruptionDoesNotPartiallyApplyPolicy(t *testing.T) {
	c, s := populated(t)
	s.Close()
	other := s.path("manifests", "other")
	before := string(readBytes(t, other))
	delete(c.Clients, "other")
	changes, err := Preview(c)
	if err != nil || len(changes) != 1 {
		t.Fatal(changes, err)
	}
	if err := os.WriteFile(s.path("metadata", "web"), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(c); err == nil {
		t.Fatal("started on invalid metadata")
	}
	if string(readBytes(t, other)) != before {
		t.Fatal("partial quarantine")
	}
	if err := os.Remove(s.path("metadata", "web")); err != nil {
		t.Fatal(err)
	}
	var r record
	if err := json.Unmarshal(readBytes(t, other), &r); err != nil {
		t.Fatal(err)
	}
	r.Types["site"] = "ping"
	if err := s.save("other", r); err != nil {
		t.Fatal(err)
	}
	if _, err := Preview(c); err == nil {
		t.Fatal("inconsistent record")
	}
	if _, err := Open(c); err == nil {
		t.Fatal("inconsistent record")
	}
}

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/genebean/magickuma/internal/magic"
)

type deployment struct {
	config, manifest, token, hash, socket, state, addr string
}

func setup(t *testing.T) deployment {
	t.Helper()
	dir, err := os.MkdirTemp("", "mk-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()
	d := deployment{dir + "/config", dir + "/manifest", dir + "/token", dir + "/hash", magic.SocketPath(dir + "/state"), dir + "/state", addr}
	invoke(t, "token", "generate", "-token-file", d.token, "-hash-file", d.hash)
	d.configure(t, true, "example.org")
	write(t, d.manifest, `{"schemaVersion":1,"monitors":{"site":{"type":"http","name":"Web","url":"https://example.org"}}}`)
	invoke(t, "init", "-config", d.config)
	return d
}

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func (d deployment) configure(t *testing.T, enabled bool, domain string) {
	t.Helper()
	hashes := []string{}
	if enabled {
		hashes = append(hashes, d.hash)
	}
	c := magic.Config{Listen: d.addr, StateDir: d.state, Clients: map[string]magic.Policy{
		"web": {TokenHashFiles: hashes, AllowedDomains: []string{domain}, AllowedPorts: []int{443}, AllowedMonitorTypes: []string{"http"}},
	}}
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	write(t, d.config, string(b))
}

func invoke(t *testing.T, args ...string) {
	t.Helper()
	if err := run(t.Context(), args); err != nil {
		t.Fatalf("%v: %v", args, err)
	}
}

func (d deployment) start(t *testing.T) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- run(ctx, []string{"serve", "-config", d.config}) }()
	stop := func() {
		// Allow the receiver its full 15-second graceful shutdown window.
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("server failed to stop")
		}
	}
	t.Cleanup(func() {
		if ctx.Err() == nil {
			stop()
		}
	})
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		if err := localRequest(ctx, "status", d.socket, "", "", true, io.Discard); err == nil {
			return stop
		}
		select {
		case err := <-done:
			cancel()
			t.Fatal(err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	t.Fatal("receiver startup timed out")
	return nil
}

func (d deployment) overview(t *testing.T) magic.Overview {
	t.Helper()
	var buf bytes.Buffer
	if err := localRequest(t.Context(), "status", d.socket, "", "", true, &buf); err != nil {
		t.Fatal(err)
	}
	var result magic.Overview
	if err := json.Unmarshal(buf.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func TestOperatorLifecycle(t *testing.T) {
	d := setup(t)
	invoke(t, "validate", "-manifest", d.manifest)
	invoke(t, "validate", "-config", d.config)
	stop := d.start(t)
	info, err := os.Stat(d.socket)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("socket permissions", err)
	}
	invoke(t, "status", "-all", "-socket", d.socket)
	if err := run(t.Context(), []string{"doctor", "-socket", d.socket, "-json"}); !errors.Is(err, errUnhealthy) {
		t.Fatal(err)
	}
	if !d.overview(t).Clients["web"].Stale {
		t.Fatal("unpublished client appears fresh")
	}
	for route, method := range map[string]string{"status": "GET", "ack-retired": "POST", "decommission": "POST"} {
		req, err := http.NewRequest(method, "http://"+d.addr+"/"+route, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 404 {
			t.Fatal("administrative route exposed", route)
		}
	}
	// A real TLS proxy for the CLI. Only this test trusts its certificate.
	proxy := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req, err := http.NewRequest(r.Method, "http://"+d.addr+r.URL.Path, r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		req.Header = r.Header
		back, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Error(err)
			return
		}
		defer back.Body.Close()
		w.Header().Set("Content-Type", back.Header.Get("Content-Type"))
		w.WriteHeader(back.StatusCode)
		io.Copy(w, back.Body)
	}))
	defer proxy.Close()
	old := http.DefaultTransport
	http.DefaultTransport = proxy.Client().Transport
	defer func() { http.DefaultTransport = old }()
	publish := []string{"publish", "-url", proxy.URL, "-token-file", d.token, "-manifest", d.manifest}
	invoke(t, publish...)
	invoke(t, publish...)
	invoke(t, "status", "-url", proxy.URL, "-token-file", d.token)
	if got := d.overview(t); !got.Generated || !got.StorageOK || got.Clients["web"].Declared != 1 || got.Clients["web"].Stale {
		t.Fatal(got)
	}
	invoke(t, "doctor", "-socket", d.socket, "-verbose")
	d.configure(t, true, "other.example.org")
	invoke(t, "validate", "-config", d.config)
	c, err := magic.Load(d.config)
	if err != nil {
		t.Fatal(err)
	}
	changes, err := magic.Preview(c)
	if err != nil || len(changes) != 1 || !strings.Contains(changes[0], "web/site") {
		t.Fatal(changes, err)
	}
	if len(d.overview(t).Clients["web"].Pending) != 0 {
		t.Fatal("preview wrote state")
	}
	d.configure(t, true, "example.org")
	write(t, d.manifest, `{"schemaVersion":1,"monitors":{}}`)
	invoke(t, publish...)
	invoke(t, "status", "-client", "web", "-socket", d.socket)
	if len(d.overview(t).Clients["web"].Pending) != 1 {
		t.Fatal("retirement missing")
	}
	for _, args := range [][]string{{"decommission", "-client", "web"}, {"ack-retired", "-client", "web", "-monitor", "wrong"}, {"status", "-client", "unknown"}} {
		if err := run(t.Context(), append(args, "-socket", d.socket)); err == nil {
			t.Fatal(args)
		}
	}
	invoke(t, "ack-retired", "-client", "web", "-monitor", "site", "-socket", d.socket)
	stop()
	invoke(t, "inspect", "-config", d.config, "-client", "web")
	d.configure(t, false, "example.org")
	stop = d.start(t)
	invoke(t, "decommission", "-client", "web", "-socket", d.socket)
	invoke(t, "status", "-all", "-socket", d.socket)
	if d.overview(t).Clients["web"].Enabled {
		t.Fatal("revocation missing")
	}
	if err := run(t.Context(), publish); !errors.Is(err, errRejected) {
		t.Fatal("revoked token accepted", err)
	}
	stop()
	invoke(t, "decommission", "-client", "web", "-config", d.config)
}

func TestUsageAndRejectedInput(t *testing.T) {
	for _, input := range []string{"", "unknown", "token", "token generate", "publish", "publish -url https://example.org -token-file missing", "validate", "validate -config a -manifest b", "status -all -client a", "inspect", "serve", "ack-retired -client a", "decommission -socket x -config y -client a", "run-autokuma", "init extra", "status -unknown"} {
		if got := exitCode(run(t.Context(), strings.Fields(input))); got != 2 {
			t.Errorf("%s returned %d", input, got)
		}
	}
	invoke(t, "help")
	invoke(t, "version")
	if exitCode(nil) != 0 || exitCode(flag.ErrHelp) != 0 || exitCode(fmt.Errorf("failed")) != 1 {
		t.Fatal("exit classification")
	}
	d := setup(t)
	write(t, d.manifest, "{}")
	if exitCode(run(t.Context(), []string{"validate", "-manifest", d.manifest})) != 3 {
		t.Fatal("invalid manifest")
	}
	for _, input := range []string{"validate -config missing", "serve -config missing", "validate -manifest missing", "status -all -socket missing", "status -url http://example.org -token-file missing", "status -url https://example.org -token-file missing", "run-autokuma -work-dir a -program b -snapshot c"} {
		if err := run(t.Context(), strings.Fields(input)); err == nil {
			t.Fatal(input)
		}
	}
}

func TestDoctorOutput(t *testing.T) {
	r := magic.Overview{Reader: &magic.ReaderStatus{}, Clients: map[string]magic.ClientStatus{
		"web": {Enabled: true, Status: magic.Status{Stale: true, Pending: map[string]string{"old": "removed"}}},
	}}
	var buf bytes.Buffer
	if err := printOverview(&buf, r); err != nil || !strings.Contains(buf.String(), "current input=false") {
		t.Fatal(err, buf.String())
	}
	buf.Reset()
	if !errors.Is(diagnose(r, true, false, &buf), errUnhealthy) || !strings.Contains(buf.String(), "pause withdrawn") {
		t.Fatal(buf.String())
	}
	buf.Reset()
	if !errors.Is(diagnose(r, false, true, &buf), errUnhealthy) || !json.Valid(buf.Bytes()) {
		t.Fatal(buf.String())
	}
	r.StorageOK, r.Generated, r.Reader.Up, r.Reader.Current = true, true, true, true
	delete(r.Clients, "web")
	if err := diagnose(r, false, false, io.Discard); err != nil {
		t.Fatal(err)
	}
}

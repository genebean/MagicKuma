package main

import (
	"bytes"
	"errors"
	"flag"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/genebean/magickuma/internal/magic"
)

func TestStatusGuidesOperator(t *testing.T) {
	report := magic.Overview{Generated: true, StorageOK: true, Clients: map[string]magic.ClientStatus{
		"new":     {Enabled: true, Status: magic.Status{Stale: true}},
		"retired": {Status: magic.Status{Pending: map[string]string{"old": "removed from snapshot"}}},
		"healthy": {Enabled: true, Status: magic.Status{LastPublication: time.Now()}},
	}}
	var out bytes.Buffer
	if err := printOverview(&out, report); err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"never", "STALE", "PUBLISHING DISABLED", "RETIREMENT REQUIRED", "retired/old", "ack-retired", "OK"} {
		if !strings.Contains(out.String(), expected) {
			t.Errorf("missing %q in %s", expected, out.String())
		}
	}
}

func TestProxyLoginIsNotAReceipt(t *testing.T) {
	d := setup(t)
	proxy := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<html>Login required</html>"))
	}))
	defer proxy.Close()
	original := http.DefaultTransport
	http.DefaultTransport = proxy.Client().Transport
	defer func() { http.DefaultTransport = original }()
	for _, cmd := range []string{"publish", "status"} {
		args := []string{cmd, "-url", proxy.URL, "-token-file", d.token}
		if cmd == "publish" {
			args = append(args, "-manifest", d.manifest)
		}
		if err := run(t.Context(), args); err == nil || !strings.Contains(err.Error(), "proxy route") {
			t.Fatal("unexpected result", err)
		}
	}
}

func TestOperatorCommandFailures(t *testing.T) {
	d := setup(t)
	invoke(t, "validate", "-config", d.config)
	invoke(t, "validate", "-manifest", d.manifest)
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	c, err := magic.Load(d.config)
	if err != nil {
		t.Fatal(err)
	}
	c.Listen = occupied.Addr().String()
	if err := serve(t.Context(), c); err == nil {
		t.Fatal("ignored busy port")
	}
	if err := os.RemoveAll(d.state); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"validate", "-config", d.config}, {"serve", "-config", d.config}, {"inspect", "-client", "web", "-config", d.config},
		{"publish", "-url", "https://example.org", "-token-file", d.token, "-manifest", d.state},
		{"validate", "-manifest", t.TempDir()}, {"token", "generate", "-token-file", d.token, "-hash-file", d.hash},
	} {
		if err := run(t.Context(), args); err == nil {
			t.Fatal(args)
		}
	}
	for _, cmd := range []string{"token generate", "run-autokuma", "status", "validate", "init"} {
		if err := run(t.Context(), strings.Fields(cmd+" -help")); !errors.Is(err, flag.ErrHelp) {
			t.Error(cmd, err)
		}
	}
}

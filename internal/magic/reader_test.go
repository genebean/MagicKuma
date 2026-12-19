package magic

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestImmutableReaderLifecycle(t *testing.T) {
	dir := t.TempDir()
	snapshot, program, work := dir+"/snapshot", dir+"/reader", dir+"/work"
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("AUTOKUMA__DATA_PATH", dir)
	t.Setenv("AUTOKUMA__ON_DELETE", "delete")
	script := "#!" + shell + "\n" + `
set -eu
test "$AUTOKUMA__ON_DELETE" = keep
test "$AUTOKUMA__DOCKER__ENABLED" = false
test "$AUTOKUMA__KUBERNETES__ENABLED" = false
test "$AUTOKUMA__MIGRATE" = false
test -f "$AUTOKUMA__STATIC_MONITORS/web.site.json"
echo "$AUTOKUMA__STATIC_MONITORS" >> "$AUTOKUMA__DATA_PATH/starts"
exec sleep 60
`
	if err := os.WriteFile(program, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- supervise(ctx, snapshot, program, work, 30*time.Millisecond) }()
	publish := func(input string) {
		t.Helper()
		if err := atomicFile(snapshot, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
	}
	wait := func(n int) string {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			select {
			case err := <-done:
				t.Fatalf("unexpected exit: %v", err)
			default:
			}
			data, _ := os.ReadFile(dir + "/starts")
			names := strings.Fields(string(data))
			if len(names) == n {
				return names[n-1]
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("reader failed to start")
		return ""
	}
	input := `{"web.site":{"name":"First"}}`
	publish(input)
	first := wait(1)
	if err := RunAutoKuma(ctx, snapshot, program, work); err == nil {
		t.Fatal("allowed competing reader")
	}
	publish(input)
	time.Sleep(90 * time.Millisecond)
	publish("{")
	time.Sleep(90 * time.Millisecond)
	if string(readBytes(t, first+"/web.site.json")) != `{"name":"First"}` {
		t.Fatal("changed active input")
	}
	publish(`{"web.site":{"name":"Second"}}`)
	second := wait(2)
	if _, err := os.Stat(first); !os.IsNotExist(err) || first == second {
		t.Fatal("old directory still in use")
	}
	if string(readBytes(t, second+"/web.site.json")) != `{"name":"Second"}` {
		t.Fatal("wrong new generation")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(second); !os.IsNotExist(err) {
		t.Fatal("shutdown leaked private input")
	}
}

func TestReaderErrorsAndChildExit(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "snapshot")
	if err := os.WriteFile(file, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AUTOKUMA__DATA_PATH", "")
	if err := RunAutoKuma(t.Context(), file, "/missing", dir); err == nil {
		t.Fatal("missing data path")
	}
	t.Setenv("AUTOKUMA__DATA_PATH", dir)
	for _, data := range []string{"null", "[", `{"web../escape":{}}`, `{"missing":{}}`, `{"bad.id.other":{}}`} {
		if _, err := materialize(dir, []byte(data)); err == nil {
			t.Fatal(data)
		}
	}
	if _, err := materialize(file, []byte("{}")); err == nil {
		t.Fatal("work directory is a file")
	}
	if err := RunAutoKuma(t.Context(), file, "/missing", file); err == nil {
		t.Fatal("invalid work directory")
	}
	if err := RunAutoKuma(t.Context(), file, "/missing", dir); err == nil {
		t.Fatal("missing executable")
	}
	program, err := exec.LookPath("false")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := supervise(ctx, file, program, dir, 20*time.Millisecond); err == nil || !strings.Contains(err.Error(), "exited") {
		t.Fatal("failed child did not surface", err)
	}
	names, err := filepath.Glob(dir + "/input-*")
	if err != nil || len(names) != 0 {
		t.Fatal("leaked retired input", names, err)
	}
}

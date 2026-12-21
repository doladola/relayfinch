//go:build windows

package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// Exercise the actual sandbox shell, with a local provider and no module downloads.
func TestWorkerOfflineGo(t *testing.T) {
	var calls atomic.Int32
	var passed atomic.Bool
	cmd := `$ErrorActionPreference='Stop'
if ($env:OPENCODE_API_KEY -or !$env:GOCACHE -or !$env:GOTMPDIR) { throw 'worker environment' }
if ($env:TEMP -ne $env:GOTMPDIR -or $env:TMP -ne $env:TEMP -or $env:TMPDIR -ne $env:TEMP) { throw 'scratch mismatch' }
$env:GOPROXY='off'
go test -count=1 .
if ($LASTEXITCODE -eq 0) { Write-Output 'OFFLINE-GO-PASS' }`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := must(io.ReadAll(r.Body))
		if calls.Add(1) == 1 {
			toolWithWait(w, cmd, 60000)
			return
		}
		for _, item := range unpack(string(b))["input"].([]any) {
			m := item.(obj)
			if m["type"] == "function_call_output" {
				out := str(m, "output")
				if !strings.Contains(out, "OFFLINE-GO-PASS") {
					t.Log(out[:min(900, len(out))])
				}
				passed.Store(strings.Contains(out, "OFFLINE-GO-PASS"))
			}
		}
		respond(w, answer)
	}))
	defer srv.Close()
	f := setup(t, srv.URL)
	check(os.WriteFile(filepath.Join(f.work, "go.mod"), []byte("module example.test/probe\n\ngo 1.26.0\n"), 0600))
	check(os.WriteFile(filepath.Join(f.work, "probe_test.go"), []byte("package probe\nimport \"testing\"\nfunc TestProbe(t *testing.T){ t.TempDir() }\n"), 0600))
	x := f.wait(str(unpack(f.run("run", "develop", "--request-id", "offline", "probe")), "task"))
	if x.State != "completed" || !passed.Load() {
		t.Fatal(x.State, x.Reason)
	}
	if entries := must(os.ReadDir(f.work)); len(entries) != 2 {
		t.Fatal("unexpected leftover files", entries)
	}
}

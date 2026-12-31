package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/sys/windows"
)

func TestHiddenChildWindow(t *testing.T) {
	cmd := exec.Command("synthetic")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
	hideWindow(cmd)
	if cmd.SysProcAttr.CreationFlags&(windows.CREATE_NO_WINDOW|windows.CREATE_NEW_PROCESS_GROUP) != windows.CREATE_NO_WINDOW|windows.CREATE_NEW_PROCESS_GROUP {
		t.Fatal(cmd.SysProcAttr)
	}
	missing := exec.Command("synthetic")
	hideWindow(missing)
	if missing.SysProcAttr == nil || missing.SysProcAttr.CreationFlags&windows.CREATE_NO_WINDOW == 0 || missing.SysProcAttr.CreationFlags&windows.CREATE_NEW_PROCESS_GROUP != 0 {
		t.Fatal(missing.SysProcAttr)
	}
}

func TestStartupGate(t *testing.T) {
	var g startupGate
	calls := 0
	failed := func() error { calls++; return unavailable }
	if g.attempt(time.Now(), failed) != unavailable || g.attempt(time.Now(), failed) != unavailable || calls != 1 {
		t.Fatal("cooldown")
	}
	g.last = time.Now().Add(-31 * time.Second)
	since := time.Now()
	if g.attempt(since, func() error { calls++; return nil }) != nil || g.attempt(since.Add(-time.Second), failed) != nil || calls != 2 {
		t.Fatal("concurrent launch")
	}
}

func TestCredentialNotForwarded(t *testing.T) {
	t.Setenv("OPENCODE_API_KEY", "synthetic-adapter-secret")
	for _, entry := range programEnv() {
		if strings.HasPrefix(strings.ToUpper(entry), "OPENCODE_API_KEY=") {
			t.Fatal("adapter forwarded provider credential")
		}
	}
}

func TestLegacyTaskLaunchError(t *testing.T) {
	for _, tc := range []struct{ stderr, want string }{
		{`{"error":"server_install_required"}`, "server_install_required_not_dispatched"},
		{`{"error":"server_registration_mismatch"}`, "server_registration_mismatch_not_dispatched"},
		{"not-json", "server_launch_failed_not_dispatched"},
	} {
		if got := launchError([]byte(tc.stderr)).Error(); got != tc.want {
			t.Fatalf("launchError(%q) = %q, want %q", tc.stderr, got, tc.want)
		}
	}
}

func TestNoReplay(t *testing.T) {
	for _, valid := range []bool{true, false} {
		var posts atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "GET" {
				if valid {
					w.Header().Set("RelayFinch", "1")
					w.Write([]byte(`{"service":"relayfinch","protocol":1}`))
				}
				return
			}
			posts.Add(1)
			c, _, _ := w.(http.Hijacker).Hijack()
			c.Close()
		}))
		dir, err := canonical(".")
		if err != nil {
			t.Fatal(err)
		}
		a := adapter{dir, strings.TrimPrefix(srv.URL, "http://")}
		params := &mcp.CallToolParamsRaw{Name: "relayfinch_review", Meta: mcp.Meta{"threadId": "synthetic"}, Arguments: []byte(`{"request_id":"one","prompt":"fixture"}`)}
		_, err = a.call(context.Background(), &mcp.CallToolRequest{Params: params})
		srv.Close()
		if valid && (!errors.Is(err, unknown) || posts.Load() != 1) {
			t.Fatalf("lost receipt %v posts=%d", err, posts.Load())
		}
		if !valid && (!errors.Is(err, conflict) || posts.Load() != 0) {
			t.Fatalf("wrong service %v posts=%d", err, posts.Load())
		}
	}
}

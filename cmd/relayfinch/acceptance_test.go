package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestStatusClassification(t *testing.T) {
	for message, want := range map[string]string{
		`{"codexErrorInfo":{"httpConnectionFailed":{"httpStatusCode":403}},"message":"unexpected status 403 Forbidden, url: http://127.0.0.1:54027/responses"}`: "eligibility",
		"unexpected status 429 retry id 402":              "rate_limit",
		"error sending request to http://127.0.0.1:54017": "network",
		"invalid tool 429":                                "tool_or_model",
	} {
		if got := failureReason(message); got != want {
			t.Errorf("%q: %s, want %s", message, got, want)
		}
	}
}

func TestPause(t *testing.T) {
	for _, code := range []int{401, 403, 429, 402, 503} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				if code == 503 {
					conn, _, _ := w.(http.Hijacker).Hijack()
					conn.Close()
					return
				}
				w.WriteHeader(code)
				fmt.Fprint(w, `{"error":{"message":"denied"}}`)
			}))
			defer srv.Close()
			f := setup(t, srv.URL)
			x := f.wait(str(unpack(f.run("run", "--request-id", "p", "probe")), "task"))
			t.Log(x.State, x.Reason)
			if x.Reason != map[int]string{401: "auth", 403: "eligibility", 429: "rate_limit", 402: "quota", 503: "network"}[code] {
				t.FailNow()
			}
			f.reject("dispatch_paused", "run", "--request-id", "q", "probe")
		})
	}
}
func TestWrapUpHardTimeout(t *testing.T) {
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-r.Context().Done():
		case <-time.After(20 * time.Second):
		}
	}))
	defer s.Close()
	f := setup(t, s.URL)
	dir := filepath.Join(f.dir, "resources")
	check(os.CopyFS(dir, os.DirFS(os.Getenv("FIXTURE_RESOURCES"))))
	t.Setenv("FIXTURE_RESOURCES", dir)
	path := filepath.Join(dir, "settings.yaml")
	settings := string(must(os.ReadFile(path)))
	check(os.WriteFile(path, []byte(strings.Replace(settings, "task_timeout_seconds: 1800", "task_timeout_seconds: 8", 1)), 0600))
	id := str(unpack(f.run("run", "develop", "--request-id", "hard-stop", "fixture")), "task")
	x := f.wait(id)
	if x.State != "interrupted" || !strings.HasPrefix(x.Reason, "timeout_") || x.Delivery != "" ||
		x.Finished < x.Deadline || x.WrapUpStage != 0 || calls.Load() != 1 {
		t.Fatal(x.State, x.Reason, x.Delivery, x.WrapUpStage, calls.Load())
	}
}

func TestHookTimeoutRecovery(t *testing.T) {
	release := make(chan struct{}, 1)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
			respond(w, answer)
		case <-r.Context().Done():
		}
	}))
	defer s.Close()
	defer close(release)
	f := setup(t, s.URL)
	dir := filepath.Join(f.dir, "resources")
	check(os.CopyFS(dir, os.DirFS(os.Getenv("FIXTURE_RESOURCES"))))
	t.Setenv("FIXTURE_RESOURCES", dir)
	path := filepath.Join(dir, "settings.yaml")
	settings := string(must(os.ReadFile(path)))
	check(os.WriteFile(path, []byte(strings.Replace(settings, "hook_timeout_seconds: 1920", "hook_timeout_seconds: 1", 1)), 0600))
	receipt := f.run("run", "explore", "--request-id", "slow", "slow")
	id := str(unpack(receipt), "task")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, must(os.Executable()), "hook")
	c.Dir = f.work
	c.Stdin = strings.NewReader(encode(obj{"hook_event_name": "PostToolUse", "session_id": os.Getenv("CODEX_THREAD_ID"), "cwd": f.work, "tool_response": receipt}))
	start := time.Now()
	if out := must(c.Output()); len(out) != 0 || time.Since(start) < time.Second {
		t.Fatalf("expected silent timeout, got %s", out)
	}
	release <- struct{}{}
	if x := f.wait(id); x.State != "completed" {
		t.Fatal(x.State)
	}
	var events []obj
	check(json.Unmarshal([]byte(f.run("collect")), &events))
	if len(events) != 1 || events[0]["ID"] != id {
		t.Fatal(events)
	}
	f.run("ack", str(events[0], "Event"))
	if strings.TrimSpace(f.run("collect")) != "[]" {
		t.Fatal("event still unread")
	}
}

func TestHook(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { respond(w, "pretend tests passed") }))
	defer s.Close()
	f := setup(t, s.URL)
	f.run("revoke")
	f.reject("authorization_required", "run", "--request-id", "one", "foo")
	f.run("authorize", "read-only")
	f.reject("write_not_authorized", "run", "develop", "--request-id", "two", "foo")
	t.Setenv(key, "")
	f.reject("missing_key", "run", "--request-id", "three", "foo")
	t.Setenv(key, "synthetic-key")
	receipt := f.run("run", "--request-id", "four", "foo")
	session := os.Getenv("CODEX_THREAD_ID")
	hook := func(env, sid, cwd string, response any) string {
		t.Helper()
		c := exec.Command(must(os.Executable()), "hook")
		c.Dir = f.work
		c.Env = append(os.Environ(), "CODEX_THREAD_ID="+env)
		c.Stdin = strings.NewReader(encode(obj{"hook_event_name": "PostToolUse", "session_id": sid, "cwd": cwd, "tool_name": "Bash", "tool_response": response}))
		return string(must(c.Output()))
	}
	out := hook(session, session, f.work, obj{"output": receipt, "exit_code": 0})
	if !strings.Contains(out, "additionalContext") || strings.Contains(out, "pretend") {
		t.Fatal(out)
	}
	var events []obj
	check(json.Unmarshal([]byte(f.run("collect")), &events))
	if len(events) != 1 || events[0]["Delivery"] != "invalid" || events[0]["Usage"] == nil {
		t.Fatal(events)
	}
	event := str(events[0], "Event")
	inbox := func(kind, sid string) string {
		c := exec.Command(must(os.Executable()), "hook")
		c.Dir = f.work
		c.Stdin = strings.NewReader(encode(obj{"hook_event_name": kind, "session_id": sid, "cwd": f.work}))
		return string(must(c.Output()))
	}
	for _, kind := range []string{"SessionStart", "UserPromptSubmit"} {
		msg := inbox(kind, session)
		if !strings.Contains(msg, event) || strings.Contains(msg, "pretend") || inbox(kind, uid()) != "" {
			t.Fatal("invalid inbox", msg)
		}
	}
	// Native Bash sends stdout as a string. The hook process inherits the
	// launcher's environment, not necessarily the shell tool's thread ID.
	for _, env := range []string{"", uid()} {
		got := hook(env, session, f.work, receipt)
		if got != out || !strings.Contains(got, event) {
			t.Errorf("missing native notification with inherited ID %q: %q", env, got)
		}
	}
	if hook(session, "", f.work, receipt) != "" ||
		hook(session, uid(), f.work, receipt) != "" ||
		hook(session, session, f.dir, receipt) != "" ||
		hook(session, session, f.work, "ordinary output") != "" ||
		hook(session, session, f.work, obj{"output": receipt, "exit_code": 1}) != "" {
		t.Error("unexpected notification outside the dispatch scope or without a successful receipt")
	}
	f.run("ack", event)
	if inbox("UserPromptSubmit", session) != "" || hook("", session, f.work, receipt) != "" || strings.TrimSpace(f.run("collect")) != "[]" {
		t.Fatal("duplicate")
	}
}

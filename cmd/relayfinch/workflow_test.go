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
	"time"
)

func TestWorkflow(t *testing.T) {
	var count atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		respond(w, answer)
	}))
	defer s.Close()
	f := setup(t, s.URL)
	dir := filepath.Join(f.dir, "resources")
	check(os.CopyFS(dir, os.DirFS(os.Getenv("FIXTURE_RESOURCES"))))
	t.Setenv("FIXTURE_RESOURCES", dir)
	p := filepath.Join(dir, "tasks", "audit.yaml")
	original := "model: ds-flash\npermission: read-only\neffort: low\nupgrade: high\ninput: question\noutput: findings\n"
	for _, item := range [][3]string{{"ds-flash", "other", "invalid_task"}, {"read-only", "danger-full-access", "invalid_task"}, {"effort:", "override:", "invalid_yaml"}} {
		check(os.WriteFile(p, []byte(strings.Replace(original, item[0], item[1], 1)), 0600))
		f.reject(item[2], "run", "audit", "--request-id", "test", "bad")
	}
	check(os.WriteFile(p, []byte(original), 0600))
	a := f.wait(str(unpack(f.run("run", "audit", "--request-id", "1", "foo")), "task"))
	f.reject("request_conflict", "run", "audit", "--request-id", "1", "bar")
	f.reject("template_permission", "send", a.Thread, "--write", "--request-id", "2", "bad")
	for _, req := range []string{"2", "3"} {
		f.run("review", a.ID, "fail", "no evidence")
		a = f.wait(str(unpack(f.run("send", a.Thread, "--request-id", req, "--parent-task", a.ID, "fix")), "task"))
	}
	f.run("review", a.ID, "takeover", "repair budget exhausted")
	f.reject("repair_limit", "send", a.Thread, "--request-id", "4", "--parent-task", a.ID, "fix")
	f.run("retire", a.Thread)
	f.reject("thread_not_found", "send", a.Thread, "--request-id", "4", "fix")
	f.run("disable")
	f.reject("dispatch_paused", "run", "--request-id", "4", "fix")
	if count.Load() != 3 {
		t.Fatal(count.Load())
	}
}
func TestKillOne(t *testing.T) {
	gate := make(chan struct{})
	var n atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		n.Add(1)
		select {
		case <-r.Context().Done():
			return
		case <-gate:
			respond(w, answer)
		case <-time.After(15 * time.Second):
		}
	}))
	defer s.Close()
	f := setup(t, s.URL)
	var ids []string
	for range 5 {
		ids = append(ids, str(unpack(f.run("run", "--request-id", uid(), "hold")), "task"))
	}
	for i := 0; n.Load() != 5; i++ {
		if i > 100 {
			t.Fatal("startup")
		}
		time.Sleep(100 * time.Millisecond)
	}
	f.run("kill", ids[2])
	x := f.wait(ids[2])
	close(gate)
	if x.State != "interrupted" || !dead(x.Server, x.ServerBirth) {
		t.Fatal("kill")
	}
	for i, id := range ids {
		if i != 2 && f.wait(id).State != "completed" {
			t.Fatal("collateral", i)
		}
	}
}

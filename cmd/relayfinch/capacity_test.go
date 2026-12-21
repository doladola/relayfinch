package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func (f *fixture) reject(code string, args ...string) {
	c := exec.Command(must(os.Executable()), args...)
	c.Dir = f.work
	b, e := c.CombinedOutput()
	if e == nil || !strings.Contains(string(b), code) {
		f.t.Fatalf("want %s got %s", code, b)
	}
}
func TestCapacity(t *testing.T) {
	rounds := 6
	if os.Getenv("RELAYFINCH_STRESS") == "1" {
		rounds = 60
	}
	var count atomic.Int32
	gate := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := string(must(io.ReadAll(r.Body)))
		count.Add(1)
		if strings.Contains(b, "synthetic-key") {
			t.Error("secret in body")
		}
		lanes := 0
		for i := 0; i < 5; i++ {
			if strings.Contains(b, fmt.Sprintf("lane-%d-tag", i)) {
				lanes++
			}
		}
		if lanes != 1 {
			t.Error("cross-thread history")
		}
		select {
		case <-gate:
		case <-time.After(15 * time.Second):
		}
		respond(w, answer)
	}))
	defer srv.Close()
	f := setup(t, srv.URL)
	var threads [5]string
	for round := 0; round < rounds; round++ {
		var ids [5]string
		for i, thread := range threads {
			args := []string{"run"}
			if thread != "" {
				args = []string{"send", thread}
			}
			args = append(args, "--request-id", fmt.Sprint(round, "-", i), fmt.Sprintf("lane-%d-tag round %d", i, round))
			if i == 0 && round == 0 {
				ch := make(chan string, 2)
				for range 2 {
					go func() {
						c := exec.Command(must(os.Executable()), args...)
						c.Dir = f.work
						b, _ := c.CombinedOutput()
						ch <- string(b)
					}()
				}
				a, b := <-ch, <-ch
				ids[i] = str(unpack(a), "task")
				if ids[i] == "" || ids[i] != str(unpack(b), "task") {
					t.Fatal(a, b)
				}
			} else {
				ids[i] = str(unpack(f.run(args...)), "task")
			}
		}
		if round == 0 {
			f.reject("busy", "run", "--request-id", "six", "extra")
			for k := 0; count.Load() < 5; k++ {
				time.Sleep(100 * time.Millisecond)
				if k > 100 {
					t.Fatal("worker not running", count.Load())
				}
			}
			thread := str(unpack(f.run("inspect", ids[0])), "Thread")
			f.reject("thread_busy", "send", thread, "--request-id", "same", "extra")
			old := os.Getenv("CODEX_THREAD_ID")
			t.Setenv("CODEX_THREAD_ID", uid())
			f.reject("task_not_found", "inspect", ids[0])
			f.reject("authorization_required", "run", "--request-id", "foreign", "test")
			if strings.TrimSpace(f.run("threads")) != "{}" {
				t.Fatal("scope leak")
			}
			t.Setenv("CODEX_THREAD_ID", old)
			close(gate)
		}
		for i, id := range ids {
			x := f.wait(id)
			if x.State != "completed" || x.Usage["totalTokens"] != float64(13) {
				t.Fatal(i, round, x.State, x.Reason, x.Usage)
			}
			threads[i] = x.Thread
		}
	}
	if int(count.Load()) != rounds*5 {
		t.Fatal(count.Load())
	}
	t.Logf("%d/%d", count.Load(), rounds*5)
}
func getState(f *fixture, id string) string { return str(unpack(f.run("inspect", id)), "State") }

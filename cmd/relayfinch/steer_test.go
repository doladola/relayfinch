package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPartial(t *testing.T) {
	for _, action := range []string{"interrupt", "steer"} {
		t.Run(action, func(t *testing.T) {
			var calls atomic.Int32
			var seen atomic.Bool
			cmd := "echo first > FIRST; sleep 3; echo last > LAST"
			if runtime.GOOS == "windows" {
				cmd = "Set-Content FIRST first; Start-Sleep -Seconds 3; Set-Content LAST last"
			}
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b := string(must(io.ReadAll(r.Body)))
				if calls.Add(1) == 1 {
					tool(w, cmd)
					return
				}
				if strings.Contains(b, "STEER-MARKER") {
					seen.Store(true)
				}
				respond(w, answer)
			}))
			defer s.Close()
			f := setup(t, s.URL)
			id := str(unpack(f.run("run", "develop", "--request-id", "step", "partial")), "task")
			for i := 0; !exists(filepath.Join(f.work, "FIRST")); i++ {
				if i > 120 {
					t.Fatal("missing FIRST", getState(f, id))
				}
				time.Sleep(100 * time.Millisecond)
			}
			if action == "interrupt" {
				f.run("interrupt", id)
				x := f.wait(id)
				time.Sleep(3200 * time.Millisecond)
				if x.State != "interrupted" || exists(filepath.Join(f.work, "LAST")) {
					t.Fatal(x.State, "LAST", exists(filepath.Join(f.work, "LAST")))
				}
			} else {
				f.run("steer", id, "STEER-MARKER")
				x := f.wait(id)
				if x.State != "completed" || !seen.Load() {
					t.Fatal("steer missing", x.State)
				}
			}
		})
	}
}

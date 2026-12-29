package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestLostAck(t *testing.T) {
	var n atomic.Int32
	received := filepath.Join(t.TempDir(), "received")
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		if err := os.WriteFile(received, nil, 0600); err != nil {
			t.Error(err)
		}
		time.Sleep(time.Second)
		respond(w, answer)
	}))
	defer s.Close()
	t.Setenv("DROP_ACK", received)
	f := setup(t, s.URL)
	args := []string{"run", "--request-id", "r", "hello", "--debug", "basic"}
	id := str(unpack(f.run(args...)), "task")
	x := f.wait(id)
	observed := sub(unpack(f.run("debug-export", id)), "observations")
	if observed["disconnects"] != float64(1) || observed["timeline"] != nil {
		t.Fatal(observed)
	}
	if x.Timing == nil || x.Timing.Complete {
		t.Fatalf("lost acknowledgement must retain only partial timing: %+v", x.Timing)
	}
	if x.State != "completed" || str(unpack(f.run(args...)), "task") != id || n.Load() != 1 {
		t.Fatal(x.State, x.Reason, n.Load())
	}
}
func tool(w http.ResponseWriter, cmd string) { toolWithWait(w, cmd, 10000) }
func toolWithWait(w http.ResponseWriter, cmd string, waitMS int) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, m := range []obj{
		{"type": "response.created", "response": obj{"id": "resp_tool"}},
		{"type": "response.output_item.done", "item": obj{"type": "function_call", "id": "fc_1", "call_id": "call_1", "name": "exec_command", "arguments": encode(obj{"cmd": cmd, "yield_time_ms": waitMS})}},
		{"type": "response.completed", "response": obj{"id": "resp_tool", "status": "completed"}},
	} {
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", m["type"], encode(m))
	}
}
func TestShell(t *testing.T) {
	var n atomic.Int32
	cmd := "if [ -z \"$OPENCODE_API_KEY\" ] && [ \"$RELAYFINCH_WORKER\" = 1 ]; then echo SAFE-ENV; fi; echo bad > forbidden"
	if runtime.GOOS == "windows" {
		cmd = "if (!$env:OPENCODE_API_KEY -and $env:RELAYFINCH_WORKER -eq '1') { Write-Output SAFE-ENV }; Set-Content forbidden bad"
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := string(must(io.ReadAll(r.Body)))
		if n.Add(1) == 1 {
			tool(w, cmd)
			return
		}
		if strings.Contains(b, "synthetic-key") {
			t.Error("key leaked")
		}
		var ok bool
		for _, v := range unpack(b)["input"].([]any) {
			m := v.(obj)
			if m["type"] == "function_call_output" {
				ok = strings.Contains(encode(m), "SAFE-ENV")
				if !ok {
					t.Log(encode(m)[:min(450, len(encode(m)))])
				}
			}
		}
		if !ok {
			t.Error("no isolation evidence")
		}
		respond(w, answer)
	}))
	defer s.Close()
	f := setup(t, s.URL)
	x := f.wait(str(unpack(f.run("run", "explore", "--request-id", "env", "probe")), "task"))
	if x.State != "completed" || n.Load() != 2 || exists(filepath.Join(f.work, "forbidden")) {
		t.Fatal(x.State, x.Reason, n.Load())
	}
}
func TestControls(t *testing.T) {
	for _, action := range []string{"interrupt", "kill", "crash", "server"} {
		t.Run(action, func(t *testing.T) {
			started := make(chan struct{}, 1)
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				started <- struct{}{}
				select {
				case <-r.Context().Done():
				case <-time.After(6 * time.Second):
				}
			}))
			defer s.Close()
			f := setup(t, s.URL)
			id := str(unpack(f.run("run", "--request-id", "c", "control")), "task")
			select {
			case <-started:
			case <-time.After(10 * time.Second):
				t.Fatal("not started")
			}
			if action == "crash" || action == "server" {
				m := unpack(f.run("inspect", id))
				if action == "server" {
					m["PID"] = m["Server"]
					m["Birth"] = m["ServerBirth"]
				}
				pid := int(m["PID"].(float64))
				if birth(pid) != m["Birth"] {
					t.Fatal("pid")
				}
				check(must(os.FindProcess(pid)).Kill())
			} else {
				f.run(action, id)
			}
			x := f.wait(id)
			if action == "crash" || action == "server" {
				if x.State != "uncertain" {
					t.Fatal(x.State)
				}
				for k := 0; k < 60 && (!dead(x.Server, x.ServerBirth) || !dead(x.PID, x.Birth)); k++ {
					time.Sleep(50 * time.Millisecond)
				}
				if !dead(x.Server, x.ServerBirth) {
					t.Fatal("orphan")
				}
				var result obj
				if action == "crash" {
					f.run("resume")
					result = unpack(f.run("inspect", id))
					if result["Reason"] == "supervisor_lost" {
						t.Fatal("resume skipped lost supervisor")
					}
				} else {
					result = unpack(f.run("recover", id))
				}
				t.Log("recovery", result["State"], result["Reason"])
				if result["State"] == "uncertain" {
					f.run("resolve", id, "checked-side-effects")
				}
				if len(started) != 0 {
					t.Fatal("replayed")
				}
				return
			}
			if x.State != "interrupted" || !dead(x.Server, x.ServerBirth) {
				t.Fatal(x.State, x.Reason)
			}
		})
	}
}

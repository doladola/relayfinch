package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == "mcp" && os.Args[2] == "--dispatch" && filepath.Base(filepath.Dir(filepath.Dir(must(os.Executable())))) == "fixture-adapter" {
		main()
		return
	}
	if len(os.Args) == 2 && (os.Args[1] == "core-serve" || os.Args[1] == "core-identify" || os.Args[1] == "plugin-review" || os.Args[1] == "plugin-run") || len(os.Args) == 3 && os.Args[1] == "supervise" {
		// A copied test executable stands in for a stamped native package.
		slot := filepath.Base(filepath.Dir(filepath.Dir(must(os.Executable()))))
		if validHash(slot) {
			sourceRevision, sourceModified = slot[:40], "false"
			if os.Args[1] == "supervise" {
				syntheticCoreWorker()
				return
			}
			main()
			return
		}
	}
	if os.Getenv("RELAYFINCH_TEST_SELF_CHECK") != "" {
		runSelfCheckTestHelper()
		return
	}
	if dir := os.Getenv("FIXTURE_ROOT"); dir != "" {
		root = dir
		resources = os.Getenv("FIXTURE_RESOURCES")
		if url := os.Getenv("FIXTURE_URL"); url != "" {
			require(strings.HasPrefix(url, "http://127.0.0.1:"), "loopback_only")
			baseURL = url
			if received := os.Getenv("DROP_ACK"); received != "" {
				afterSend = func(r *rpc) {
					// Discard the unread ACK only once the mock has observed the
					// request. Closing earlier can drop the outgoing frame itself.
					until := time.Now().Add(10 * time.Second)
					for !exists(received) && time.Now().Before(until) {
						time.Sleep(10 * time.Millisecond)
					}
					require(exists(received), "fixture_request_not_received")
					r.ws.Close()
					for range r.messages {
					}
				}
			}
			f := must(os.OpenFile(filepath.Join(dir, "debug"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600))
			debug = func(s string) { fmt.Fprintln(f, s) }
			attachDebug = func(c *exec.Cmd) { c.Stderr = f }
			fixtureDispatch(url)
		}
		main()
		return
	}
	os.Exit(m.Run())
}

type fixture struct {
	dir, work string
	t         *testing.T
}

func setup(t *testing.T, url string) *fixture {
	d := must(os.MkdirTemp(must(os.UserHomeDir()), ".dt-"))
	t.Log("fixture", d)
	f := &fixture{d, filepath.Join(d, "project"), t}
	mkdir(f.work)
	t.Setenv("FIXTURE_ROOT", d)
	t.Setenv("FIXTURE_RESOURCES", must(filepath.Abs("../../resources")))
	t.Setenv("FIXTURE_URL", url)
	if url != "" {
		t.Setenv(key, "synthetic-key")
		t.Setenv("CODEX_THREAD_ID", uid())
	}
	t.Cleanup(func() {
		if t.Failed() {
			b, _ := os.ReadFile(filepath.Join(d, "debug"))
			t.Log(string(b[:min(2000, len(b))]))
		} else if url != "" {
			for i := 0; i < 30; i++ {
				time.Sleep(100 * time.Millisecond)
				if os.RemoveAll(d) == nil {
					return
				}
			}
			t.Error("fixture busy")
		}
	})
	f.run("authorize", "workspace-write")
	return f
}
func (f *fixture) run(args ...string) string {
	c := exec.Command(must(os.Executable()), args...)
	c.Dir = f.work
	b, e := c.CombinedOutput()
	if e != nil {
		f.t.Fatalf("%s %v %s", args[0], e, b)
	}
	return string(b)
}
func (f *fixture) wait(id string) task {
	var x task
	for i := 0; i < 240; i++ {
		check(json.Unmarshal([]byte(f.run("inspect", id)), &x))
		if x.Finished != 0 || x.State == "uncertain" {
			return x
		}
		time.Sleep(250 * time.Millisecond)
	}
	f.t.Fatal("timeout")
	return x
}
func respond(w http.ResponseWriter, answer string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, m := range []obj{
		{"type": "response.created", "response": obj{"id": "resp_1"}},
		{"type": "response.output_item.done", "item": obj{"type": "message", "id": "msg_1", "role": "assistant", "content": []obj{{"type": "output_text", "text": answer}}}},
		{"type": "response.completed", "response": obj{"id": "resp_1", "status": "completed", "usage": obj{"input_tokens": 10, "output_tokens": 3, "total_tokens": 13}}},
	} {
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", m["type"], encode(m))
	}
}

const answer = `{"status":"completed","summary":"ok","changed_files":[],"tests":[],"issues":[]}`

func TestResume(t *testing.T) {
	requests := make(chan string, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b := must(io.ReadAll(r.Body))
		requests <- string(b)
		t.Log(r.URL.Path, len(b))
		respond(w, answer)
	}))
	defer srv.Close()
	f := setup(t, srv.URL)
	args := []string{"run", "explore", "--request-id", "one", "EARLY123"}
	for i, eff := range []string{"low", "high"} {
		id := str(unpack(f.run(args...)), "task")
		x := f.wait(id)
		t.Log(x.State, x.Reason, x.Delivery, x.Usage)
		if x.Usage["totalTokens"] != float64(13) {
			t.Error("bad delta")
		}
		if x.State != "completed" || x.Delivery != "valid" {
			t.FailNow()
		}
		body := <-requests
		m := unpack(body)
		for _, v := range m["tools"].([]any) {
			tool := v.(obj)
			if strings.Contains(encode(tool["name"]), "agent") {
				t.Error("agent enabled")
			}
		}
		if m["model"] != model || sub(m, "reasoning")["effort"] != eff || !strings.Contains(body, "EARLY123") {
			t.Fatal("wire mismatch", m["model"], m["reasoning"])
		}
		if i == 1 && !strings.Contains(body, "LATE456") {
			t.Fatal("missing second input")
		}
		args = []string{"send", x.Thread, "--request-id", "two", "--effort", "high", "LATE456"}
	}
}

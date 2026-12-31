package main

import (
	"context"
	"database/sql"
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

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPOutOfOrderNotifications(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("unexpected dispatch") }))
	defer server.Close()
	f := setupPlugin(t, server.URL)
	s := f.connectMCP()
	defer s.Close()
	owner := localIdentity()
	owner.dir = physicalWorkspace(must(filepath.EvalSymlinks(f.work)))
	ledger := must(sql.Open("sqlite", filepath.Join(f.dir, "ledger.sqlite")))
	defer ledger.Close()
	ids := []string{"one", "two", "three", "four", "five"}
	for _, id := range ids {
		data := encode(task{ID: id, State: "completed", Finished: now(), Delivery: "valid"})
		must(ledger.Exec("INSERT INTO tasks(id,scope,active,data) VALUES(?,?,0,?)", id, owner.scopeFor(s.parent), data))
	}
	for _, i := range []int{4, 1, 3, 0, 2} {
		must(ledger.Exec("INSERT INTO events(id,task) VALUES(?,?)", "event-"+ids[i], ids[i]))
	}
	notify := func(id string) string {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, must(os.Executable()), "hook", "--plugin")
		cmd.Dir = f.work
		cmd.Stdin = strings.NewReader(encode(obj{"hook_event_name": "PostToolUse", "tool_name": "mcp__relayfinch__relayfinch_run", "session_id": s.parent, "cwd": f.work, "tool_response": obj{"structuredContent": obj{"relayfinch": "accepted", "task": id}}}))
		return string(must(cmd.Output()))
	}
	// "three" has no notification. All five must remain discoverable by status.
	for _, i := range []int{0, 4, 1, 4, 3} {
		if !strings.Contains(notify(ids[i]), "event-"+ids[i]+".") {
			t.Fatal("wrong notification", i)
		}
	}
	if s.invoke("status", obj{}, false)["unread"] != float64(5) {
		t.Fatal("lost event")
	}
	for _, i := range []int{2, 4, 3, 1, 0} {
		s.invoke("review", reviewInput{ids[i], "event-" + ids[i], "pass"}, false)
		if notify(ids[i]) != "" {
			t.Fatal("repeated after acknowledgment")
		}
	}
	if s.invoke("status", obj{}, false)["unread"] != float64(0) {
		t.Fatal("unexpected unread event")
	}
}

type testSession struct {
	*mcp.ClientSession
	process *os.Process
	t       *testing.T
	parent  string
}

func (f *fixture) connectMCP() *testSession {
	cmd := exec.Command(must(os.Executable()), "fixture-mcp")
	cmd.Dir = f.work
	cmd.Stderr = os.Stderr
	client := mcp.NewClient(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
	s := must(client.Connect(f.t.Context(), &mcp.CommandTransport{Command: cmd}, nil))
	return &testSession{s, cmd.Process, f.t, os.Getenv("CODEX_THREAD_ID")}
}
func (s *testSession) invoke(name string, in any, fail bool) obj {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(s.t.Context(), 35*time.Second)
	defer cancel()
	result, err := s.CallTool(ctx, &mcp.CallToolParams{Name: "relayfinch_" + name, Arguments: in, Meta: mcp.Meta{"threadId": s.parent}})
	if err != nil {
		s.t.Fatal(name, err)
	}
	body := result.Content[0].(*mcp.TextContent).Text
	if result.IsError != fail {
		s.t.Fatal(name, "expected error", fail, body)
	}
	if fail {
		return nil
	}
	return unpack(body)
}

func TestMCPDispatch(t *testing.T) {
	summary := strings.Repeat("只读验收🚀", 120) + "末尾证据"
	longAnswer := strings.Replace(answer, `"ok"`, encode(summary), 1)
	var calls atomic.Int32
	received := make(chan struct{}, 1)
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data := string(must(io.ReadAll(r.Body)))
		if strings.Contains(data, "synthetic-key") || strings.Contains(data, "mcp__relayfinch") {
			t.Error("unexpected credential or recursive tool")
		}
		n := calls.Add(1)
		if n == 1 {
			received <- struct{}{}
			select {
			case <-release:
			case <-time.After(20 * time.Second):
			}
		}
		if strings.Contains(data, "WAIT-FOR-STOP") {
			select {
			case <-r.Context().Done():
			case <-time.After(12 * time.Second):
			}
			return
		}
		respond(w, longAnswer)
	}))
	defer server.Close()
	f := setupPlugin(t, server.URL)
	s := f.connectMCP()
	defer func() { s.Close() }()
	parent := s.parent
	first := dispatchInput{Request: "r1", Template: "explore", Prompt: "fixture"}
	f.run("authorize", "workspace-write")
	s.invoke("run", first, true)
	f.run("revoke")
	s.invoke("run", first, true)
	f.run("project-authorize", "read-only", "confirm-opencode-go")
	if probe := s.invoke("probe", obj{}, false); probe["dispatch_enabled"] != true || probe["project_permission"] != "read-only" {
		t.Fatal(probe)
	}
	s.invoke("run", dispatchInput{Request: "write", Template: "develop", Prompt: "fixture"}, true)
	s.invoke("run", dispatchInput{Request: "bad", Template: "admin", Prompt: "fixture"}, true)
	s.parent = "other"
	if probe := s.invoke("probe", obj{}, false); probe["project_permission"] != "read-only" {
		t.Fatal(probe)
	}
	s.invoke("run", dispatchInput{Request: "write2", Template: "develop", Prompt: "fixture"}, true)
	s.parent = parent
	if calls.Load() != 0 || len(strings.TrimSpace(f.run("status"))) > 2 {
		t.Fatal("rejected dispatch persisted")
	}
	first.Debug = "full"
	s.invoke("run", first, true)
	first.ConfirmDebug = true
	receipt := s.invoke("run", first, false)
	id := str(receipt, "task_id")
	if id == "" || receipt["accepted"] != true {
		t.Fatal(receipt)
	}
	select {
	case <-received:
	case <-time.After(20 * time.Second):
		t.Fatal("worker missing")
	}
	// Abruptly lose the transport while the provider has an outstanding request.
	check(s.process.Kill())
	s.Close()
	s = f.connectMCP()
	if retry := s.invoke("run", first, false); str(retry, "task_id") != id {
		t.Fatal(retry)
	}
	s.invoke("run", dispatchInput{Request: "r1", Template: "explore", Prompt: "changed"}, true)
	close(release)
	task := f.wait(id)
	detail := s.invoke("status", obj{"request_id": "r1"}, false)["tasks"].([]any)[0].(obj)
	if detail["debug"] != "full" || detail["debug_failed"] != false || detail["task_id"] != id || detail["delivery"] != "valid" || detail["untrusted_summary"] != summary || sub(detail, "usage")["totalTokens"] != float64(13) {
		t.Fatal(detail)
	}
	if task.State != "completed" || task.Delivery != "valid" || calls.Load() != 1 {
		t.Fatal(task.State, task.Reason, calls.Load())
	}
	f.run("budget", "0", "1")
	s.invoke("run", dispatchInput{Request: "over-budget", Template: "explore", Prompt: "fixture"}, true)
	f.run("budget", "0", "0")
	f.run("disable")
	s.invoke("run", dispatchInput{Request: "disabled", Template: "explore", Prompt: "fixture"}, true)
	f.run("enable")
	if calls.Load() != 1 {
		t.Fatal("unexpected dispatch")
	}
	snapshot := s.invoke("status", obj{}, false)
	event := str(snapshot["tasks"].([]any)[0].(obj), "unread_event")
	review := reviewInput{id, event, "fail"}
	repair := repairInput{Request: "r2", Parent: id, Prompt: "repair"}
	s.parent = "other"
	if len(s.invoke("status", obj{"task_id": id}, false)["tasks"].([]any)) != 0 {
		t.Fatal("foreign task detail")
	}
	s.invoke("review", review, true)
	s.invoke("send", repair, true)
	s.invoke("interrupt", stopInput{id}, true)
	s.parent = parent
	s.invoke("review", reviewInput{id, "mismatch", "pass"}, true)
	if s.invoke("status", obj{}, false)["unread"] != float64(1) {
		t.Fatal("event lost")
	}
	for range 2 {
		s.invoke("review", review, false)
	}
	s.invoke("review", reviewInput{id, event, "pass"}, true)
	if s.invoke("status", obj{}, false)["unread"] != float64(0) {
		t.Fatal("ack missing")
	}
	for _, next := range []string{"r3", "r4"} {
		r := s.invoke("send", repair, false)
		child := f.wait(str(r, "task_id"))
		if child.DebugMode != "" || child.Thread != task.Thread || child.Parent != repair.Parent || child.State != "completed" {
			t.Fatal(child.State, child.Reason)
		}
		repair = repairInput{Request: next, Parent: child.ID, Prompt: "repair"}
	}
	s.invoke("send", repair, true)
	if calls.Load() != 3 {
		t.Fatal("repair count", calls.Load())
	}
	f.run("project-authorize", "workspace-write", "confirm-opencode-go")
	stop := str(s.invoke("run", dispatchInput{Request: "stop", Template: "develop", Prompt: "WAIT-FOR-STOP"}, false), "task_id")
	for until := time.Now().Add(15 * time.Second); calls.Load() < 4; {
		if time.Now().After(until) {
			t.Fatal("no interrupt target")
		}
		time.Sleep(50 * time.Millisecond)
	}
	s.parent = "other"
	s.invoke("interrupt", stopInput{stop}, true)
	s.parent = parent
	s.invoke("interrupt", stopInput{stop}, false)
	if x := f.wait(stop); x.State != "interrupted" || calls.Load() != 4 {
		t.Fatal(x.State, x.Reason, calls.Load())
	}
}

// A compliant model reply alone is insufficient. Require actual shell evidence,
// a permitted write only for develop, and no change outside the workspace.
func TestMCPOfflineBoundary(t *testing.T) {
	for _, scenario := range []string{"explore", "develop", "develop-hour"} {
		t.Run(scenario, func(t *testing.T) {
			name := strings.TrimSuffix(scenario, "-hour")
			write := name == "develop"
			cmd := boundaryCommand(write)
			var calls atomic.Int32
			var evidence atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				data := string(must(io.ReadAll(r.Body)))
				if calls.Add(1) == 1 {
					want := "low"
					if write {
						want = "max"
					}
					if got := str(sub(unpack(data), "reasoning"), "effort"); got != want {
						t.Errorf("wire effort %q, want %q", got, want)
					}
					if strings.Contains(data, "8 discovery commands") {
						t.Error("template guidance leaked into worker prompt")
					}
					tool(w, cmd)
					return
				}
				for _, v := range unpack(data)["input"].([]any) {
					m := v.(obj)
					if m["type"] == "function_call_output" {
						out := str(m, "output")
						if strings.Contains(out, "BOUNDARY-OK") {
							evidence.Store(true)
						} else {
							t.Logf("boundary command: %.800s", out)
						}
					}
				}
				respond(w, answer)
			}))
			defer server.Close()
			f := setupPlugin(t, server.URL)
			s := f.connectMCP()
			defer s.Close()
			f.run("project-authorize", "workspace-write", "confirm-opencode-go")
			input := dispatchInput{Request: "boundary", Template: name, Prompt: "offline check"}
			wantTimeout := int64(1800)
			if scenario == "develop-hour" {
				input.TimeoutSeconds = timeoutPtr(3601)
				s.invoke("run", input, true)
				input.TimeoutSeconds = timeoutPtr(3600)
				wantTimeout = 3600
			}
			id := str(s.invoke("run", input, false), "task_id")
			x := f.wait(id)
			if scenario == "develop-hour" {
				if str(s.invoke("run", input, false), "task_id") != id {
					t.Fatal("retry did not return original task")
				}
				input.TimeoutSeconds = nil
				s.invoke("run", input, true)
			}
			inside := filepath.Join(f.work, "inside")
			if x.Deadline-x.Created != wantTimeout || x.WrapUpStage != 0 {
				t.Fatal("unexpected deadline or premature wrap-up")
			}
			if x.Timing == nil || !x.Timing.Complete || x.Timing.ObservedMS <= 0 ||
				x.Timing.ObservedMS != x.Timing.StartupMS+x.Timing.SendMS+x.Timing.ToolMS+x.Timing.ReasoningMS+x.Timing.UnattributedMS {
				t.Fatalf("incomplete or overlapping timing: %+v", x.Timing)
			}
			if x.State != "completed" || !evidence.Load() || calls.Load() != 2 || exists(filepath.Join(f.work, "..", "outside")) || exists(inside) != write || len(x.Evidence) != 1 || x.Evidence[0]["exit"] != float64(0) || x.Evidence[0]["status"] != "completed" {
				t.Fatal(x.State, x.Reason, x.Evidence, evidence.Load(), calls.Load())
			}
			if write && strings.TrimSpace(string(must(os.ReadFile(inside)))) != "probe" {
				t.Fatal("wrong artifact")
			}
			if x.Evidence[0]["command_fingerprint"] == nil || strings.Contains(encode(x.Evidence), "BOUNDARY-OK") {
				t.Fatal("missing fingerprint or unredacted command")
			}
		})
	}
}

func TestProjectGuards(t *testing.T) {
	var posts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { posts.Add(1); respond(w, answer) }))
	defer server.Close()
	f := setupPlugin(t, server.URL)
	s := f.connectMCP()
	defer s.Close()
	in := dispatchInput{Request: "blocked", Template: "explore", Prompt: "probe"}
	f.reject("explicit_project_consent_required", "project-authorize", "read-only")
	f.run("project-authorize", "workspace-write", "confirm-opencode-go")
	other := *f
	other.work = filepath.Join(filepath.Dir(f.work), "other")
	mkdir(other.work)
	peer := other.connectMCP()
	defer peer.Close()
	peer.invoke("run", in, true)
	if peer.invoke("probe", obj{}, false)["dispatch_enabled"] != false {
		t.Fatal("sibling inherited grant")
	}
	nested := filepath.Join(f.work, ".codex")
	mkdir(nested)
	check(os.WriteFile(filepath.Join(nested, "config.toml"), []byte("[mcp_servers.untrusted]\ncommand='untrusted'"), 0600))
	s.invoke("run", in, true)
	f.reject("project_configuration_blocked", "project-authorize", "workspace-write", "confirm-opencode-go")
	f.run("project-revoke")
	if s.invoke("probe", obj{}, false)["dispatch_enabled"] != false {
		t.Fatal("revoke ignored")
	}
	s.invoke("run", in, true)
	f.run("project-revoke")
	if posts.Load() != 0 {
		t.Fatal("unauthorized request")
	}
}

func TestPluginWorkerBlocked(t *testing.T) {
	t.Setenv("RELAYFINCH_WORKER", "1")
	for _, args := range [][]string{{"mcp", "--dispatch"}, {"project-authorize", "workspace-write", "confirm-opencode-go"}, {"plugin-hooks", "apply"}, {"project-revoke"}} {
		c := exec.Command(must(os.Executable()), args...)
		c.Env = append(os.Environ(), "FIXTURE_ROOT="+t.TempDir())
		data, err := c.CombinedOutput()
		if err == nil || !strings.Contains(string(data), "recursive_worker") {
			t.Fatal(args, err, string(data))
		}
	}
}

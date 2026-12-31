package main

import (
	"encoding/json"
	"fmt"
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

// Exercise the actual App Server without changing the shipped worker policy,
// contacting a provider or running commands. Only the loopback fixture can
// request a grant, and even here it receives an empty profile.
func TestNativePermissionDenialContinues(t *testing.T) {
	var calls atomic.Int32
	var denied atomic.Bool
	home, work, target := t.TempDir(), t.TempDir(), t.TempDir()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Input []obj }
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			w.WriteHeader(400)
			return
		}
		switch calls.Add(1) {
		case 1:
			item := obj{"type": "function_call", "id": "fc_1", "call_id": "call_1", "name": "request_permissions", "arguments": encode(obj{"reason": "fixture", "permissions": obj{"file_system": obj{"write": []string{target}}}})}
			w.Header().Set("Content-Type", "text/event-stream")
			for _, e := range []obj{
				{"type": "response.created", "response": obj{"id": "resp_0"}},
				{"type": "response.output_item.done", "item": item},
				{"type": "response.completed", "response": obj{"id": "resp_0", "status": "completed"}},
			} {
				fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e["type"], encode(e))
			}
		case 2:
			for _, v := range req.Input {
				if v["type"] != "function_call_output" || v["call_id"] != "call_1" {
					continue
				}
				var result obj
				if json.Unmarshal([]byte(str(v, "output")), &result) == nil && result["scope"] == "turn" && result["permissions"] != nil {
					p := sub(result, "permissions")
					denied.Store(p["file_system"] == nil && p["network"] == nil)
				}
			}
			respond(w, answer)
		default:
			w.WriteHeader(409)
		}
	}))
	defer srv.Close()
	oldURL, oldCLI := baseURL, cli
	defer func() { baseURL, cli = oldURL, oldCLI }()
	baseURL = srv.URL
	cli = must(exec.LookPath("codex"))
	t.Setenv(key, "synthetic-key")
	workerConfig(home, "workspace-write", "")
	path := filepath.Join(home, "config.toml")
	config := string(must(os.ReadFile(path)))
	if !strings.Contains(config, `approval_policy = "never"`) {
		t.Fatal("production policy changed")
	}
	config = strings.Replace(config, "[features]", "[features]\nrequest_permissions_tool = true", 1)
	check(os.WriteFile(path, []byte(config), 0600))
	cmd := command(home, true, "app-server")
	stdout := must(cmd.StdoutPipe())
	stdin := must(cmd.StdinPipe())
	check(cmd.Start())
	timer := time.AfterFunc(35*time.Second, func() { cmd.Process.Kill() })
	defer func() { timer.Stop(); cmd.Process.Kill(); cmd.Wait() }()
	send := json.NewEncoder(stdin).Encode
	dec := json.NewDecoder(stdout)
	read := func() obj {
		var m obj
		if err := dec.Decode(&m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	ask := func(id int, method string, params obj) obj {
		check(send(obj{"method": method, "id": id, "params": params}))
		for {
			m := read()
			if m["method"] != nil && m["id"] != nil {
				t.Fatalf("unexpected request %v", m["method"])
			}
			if m["id"] == float64(id) {
				if m["error"] != nil {
					t.Fatalf("%s: %v", method, m["error"])
				}
				return sub(m, "result")
			}
		}
	}
	ask(1, "initialize", obj{"clientInfo": obj{"name": "fixture", "version": "1"}, "capabilities": obj{"experimentalApi": true}})
	check(send(obj{"method": "initialized", "params": obj{}}))
	thread := str(sub(ask(2, "thread/start", obj{"cwd": work, "sandbox": "workspace-write", "approvalPolicy": "on-request"}), "thread"), "id")
	turn := str(sub(ask(3, "turn/start", obj{"threadId": thread, "input": []obj{{"type": "text", "text": "fixture"}}}), "turn"), "id")
	useWorkspace(t, work)
	now := time.Now()
	q, clock := pendingApprovalTestClock(now, 2*time.Second)
	task := &task{ID: "task", Thread: thread, Turn: turn, Deadline: now.Add(time.Minute).Unix(), Permission: "workspace-write"}
	session := approvalSession{pendingApprovals: q, scope: "owner", task: task, write: func(m obj) { check(send(m)) },
		host: approvalHost{writes: map[string]bool{target: true}, replies: make(chan pendingApprovalReply)}}
	requests := 0
	for {
		m := read()
		p := sub(m, "params")
		if m["method"] == "turn/completed" {
			if str(sub(p, "turn"), "status") != "completed" || requests != 1 || calls.Load() != 2 || !denied.Load() {
				t.Fatalf("requests=%d calls=%d denied=%v", requests, calls.Load(), denied.Load())
			}
			return
		}
		if m["id"] == nil {
			continue
		}
		if m["method"] != permissionRequest || p["threadId"] != thread || p["turnId"] != turn || p["itemId"] != "call_1" {
			t.Fatalf("unexpected request %v", m["method"])
		}
		requests++
		session.receive(m)
		if len(q.List("owner")) != 1 {
			t.Fatal("native request did not reach the queue")
		}
		*clock = now.Add(2 * time.Second)
		session.send(q.Expire()...)
		if len(q.Expire()) != 0 {
			t.Fatal("duplicate timeout")
		}
	}
}

func TestNativePermissionRelay(t *testing.T) {
	work := t.TempDir()
	useWorkspace(t, work)
	a, b := filepath.Join(work, "a"), filepath.Join(work, "b")
	now := pendingApprovalTestStart()
	q, _ := pendingApprovalTestClock(now, time.Minute)
	task := &task{ID: "task", Thread: "thread", Turn: "turn", Deadline: now.Add(time.Hour).Unix(), Permission: "workspace-write"}
	var messages []obj
	s := approvalSession{pendingApprovals: q, scope: "owner", task: task, write: func(m obj) { messages = append(messages, m) }}
	request := func(id any, paths ...string) {
		s.receive(unpack(encode(obj{"method": permissionRequest, "id": id, "params": obj{
			"threadId": "thread", "turnId": "turn", "cwd": work, "itemId": "item", "approved": true, "Trusted": true,
			"permissions": obj{"fileSystem": obj{"write": paths}},
		}})))
	}
	request(0, a)
	if len(q.List("owner")) != 0 || len(messages) != 1 || encode(messages[0]) != encode(permissionResult(0, nil)) {
		t.Fatal("model self approval")
	}
	s.host = approvalHost{writes: map[string]bool{a: true, b: true}, replies: make(chan pendingApprovalReply)}
	request(1, a, filepath.Join(work, ".ssh", "key"))
	if len(q.List("owner")) != 0 || len(messages) != 2 || encode(messages[1]) != encode(permissionResult(1, nil)) {
		t.Fatal("forbidden request")
	}
	request("2", a, b)
	pending := q.List("owner")
	if len(pending) != 1 || len(q.List("other")) != 0 {
		t.Fatal("scope")
	}
	reply := pendingApprovalReply{Binding: pending[0].Binding, Trusted: true, Action: approvalApprove, Operations: []string{b}}
	s.respond(reply, true)
	s.respond(reply, true)
	if len(messages) != 3 || encode(messages[2]) != encode(permissionResult("2", []string{b})) {
		t.Fatal("subset or duplicate")
	}
	request(3, a)
	reply.Binding = q.List("owner")[0].Binding
	reply.Operations = []string{a}
	s.respond(pendingApprovalReply{}, false)
	s.respond(reply, true)
	if len(messages) != 4 || encode(messages[3]) != encode(permissionResult(3, nil)) {
		t.Fatal("stale reply after disconnect")
	}
}

func TestApprovalTimeoutConfig(t *testing.T) {
	preserveControllerTaskGlobals(t)
	dir := copyControllerResources(t)
	path := filepath.Join(dir, "settings.yaml")
	defaults := string(must(os.ReadFile(path)))
	legacy := strings.Replace(defaults, "approval_timeout_seconds: 120", "", 1)
	for _, test := range []struct {
		value string
		want  int
	}{{"17", 17}, {"", 120}, {"0", 0}, {"-1", 0}, {"86401", 0}} {
		content := legacy
		if test.value != "" {
			content += "\napproval_timeout_seconds: " + test.value + "\n"
		}
		check(os.WriteFile(path, []byte(content), 0600))
		if test.want == 0 {
			expectPanic(t, "invalid_settings", func() { configure(dir) })
			continue
		}
		configure(dir)
		if cfg.ApprovalTimeout != test.want || cfg.Timeout != 1800 {
			t.Fatal(cfg)
		}
	}
}

func TestApprovalScopedSnapshot(t *testing.T) {
	oldRoot, oldDB, oldScope := root, db, scope
	defer func() { root, db, scope = oldRoot, oldDB, oldScope }()
	root = t.TempDir()
	openDB()
	defer db.Close()
	b := pendingApprovalTestBinding()
	scope = b.Scope
	q := newPendingApprovals(time.Minute, time.Now)
	current := task{ID: b.Task, State: "running", PID: os.Getpid(), approvals: q}
	must(db.Exec("INSERT INTO tasks(id,scope,data,active) VALUES(?,?,?,1)", current.ID, scope, encode(current)))
	req := pendingApprovalTestRequest(b, time.Now().Add(time.Hour))
	req.Allowed = []string{"private-path-marker"}
	if _, queued := q.Request(req); !queued {
		t.Fatal("pending")
	}
	current.save(false)
	read := func(owner string) string {
		return encode(must(scopedSnapshot(t.Context(), root, owner, statusInput{Task: current.ID})))
	}
	first := read(scope)
	if !strings.Contains(first, digest(b)) || strings.Contains(first, "private-path-marker") || strings.Contains(read("other"), digest(b)) || first != read(scope) || len(q.List(scope)) != 1 {
		t.Fatal("snapshot leaked or consumed a request")
	}
	restored := task{}
	check(json.Unmarshal([]byte(encode(current)), &restored))
	restored.save(false)
	if strings.Contains(read(scope), "pending_approvals") {
		t.Fatal("stale notice restored")
	}
}

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Only the copied test executable takes this path. Use the real reservation,
// claim, handoff, completion and readback without starting a model or Shell.
func syntheticCoreWorker() {
	require(os.Getenv(key) == "synthetic-core", "unexpected_credential")
	managerRoot()
	workspace = localIdentity().dir
	scope = taskScope(os.Getenv("CODEX_THREAD_ID"))
	openDB()
	defer db.Close()
	task := get(os.Args[2])
	task.claim()
	f := must(os.OpenFile(corePath("executed"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600))
	check(f.Close())
	until := time.Now().Add(30 * time.Second)
	for !exists(corePath("finish")) && time.Now().Before(until) {
		time.Sleep(25 * time.Millisecond)
	}
	task.State = "completed"
	task.save(true)
}

func TestCoreProcess(t *testing.T) {
	coreFixture(t)
	home := filepath.Dir(root)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	root = filepath.Join(home, ".relayfinch")
	initCoreDir()
	check(os.MkdirAll(corePath("versions"), 0700))
	files := map[string][]byte{"relayfinch/bin/" + coreBinary(): must(os.ReadFile(must(os.Executable())))}
	for _, name := range bundleResources {
		files["relayfinch/resources/"+name] = must(os.ReadFile(filepath.Join("../../resources", name)))
	}
	stage := func(name string, s coreState) coreBuild {
		id := digest(name)
		return stageCore(coreBuild{Archive: id, Commit: id[:40], Version: pluginVersion}, files, s.Active.Archive, s.Previous.Archive)
	}
	s := coreState{}
	first := stage("one", s)
	if runtime.GOOS == "windows" && boundCoreJob() {
		// A Windows host that kills its children cannot safely detach.
		expectPanic(t, "core_switch_failed_restored", func() { switchCore(&s, first) })
		if loadCore().installed() || loadCore().Trying {
			t.Fatal("bound process activated")
		}
		return
	}
	adapter := filepath.Join(home, "fixture-adapter")
	for name, data := range files {
		file := filepath.Join(adapter, name[len("relayfinch/"):])
		check(os.MkdirAll(filepath.Dir(file), 0700))
		check(os.WriteFile(file, data, 0700))
	}
	clients := map[string]*testSession{}
	connect := func(thread string) {
		cmd := exec.Command(filepath.Join(adapter, "bin", coreBinary()), "mcp", "--dispatch")
		cmd.Dir = workspace
		cmd.Env = append(serviceEnv(workspace), key+"=synthetic-core")
		client := mcp.NewClient(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
		conn := must(client.Connect(t.Context(), &mcp.CommandTransport{Command: cmd}, nil))
		t.Cleanup(func() { conn.Close() })
		clients[thread] = &testSession{conn, cmd.Process, t, thread}
		clients[thread].invoke("probe", obj{}, false)
	}
	connect("first")
	connect("second")
	defer stopCore()
	switchCore(&s, first)
	if coreStatus()["running"] != false {
		t.Fatal("cold upgrade left service resident")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	id := localIdentity()
	id.dir = workspace
	call := func(thread string) int {
		clients[thread].invoke("review", reviewInput{Task: "missing", Result: "pass"}, true)
		info := clients[thread].invoke("probe", obj{}, false)
		core := info["core"].(map[string]any)
		if core["running"] != true || core["build"].(map[string]any)["commit"] != s.Active.Commit {
			t.Fatal("adapter failed to follow active build")
		}
		_, err := managedCall(ctx, coreRequest{Action: "review", Workspace: workspace, Thread: thread, Scope: id.scopeFor(thread), Body: encode(reviewInput{Task: "missing", Result: "pass"})})
		if err == nil || err.Error() != "unfinished" {
			t.Fatalf("unexpected review: %v", err)
		}
		ep, live := readEndpoint()
		if !live || ep.Build.Commit == nil || *ep.Build.Commit != s.Active.Commit {
			t.Fatal("wrong running commit")
		}
		return ep.PID
	}
	// Both clients race the initial start. The same process must handle both
	// requests before either client observes a successful connection.
	ready := make(chan struct{})
	pids := make(chan int, 2)
	for _, client := range clients {
		go func() {
			pid := 0
			defer func() { pids <- pid }()
			<-ready
			call := &mcp.CallToolParams{Name: "relayfinch_review", Arguments: reviewInput{Task: "missing", Result: "pass"}, Meta: mcp.Meta{"threadId": client.parent}}
			result, err := client.CallTool(ctx, call)
			if err == nil && result.IsError && len(result.Content) > 0 && result.Content[0].(*mcp.TextContent).Text == "unfinished" {
				if ep, live := readEndpoint(); live {
					pid = ep.PID
				}
			}
		}()
	}
	close(ready)
	pid, other := <-pids, <-pids
	if pid == 0 || other != pid || call("second") != pid {
		t.Fatal("duplicate core")
	}
	for _, name := range []string{"two", "three", "four"} {
		target := stage(name, s)
		switchCore(&s, target)
		pid = call("first")
		if call("second") != pid || len(must(os.ReadDir(corePath("versions")))) > 3 {
			t.Fatal("retention or shared service failure")
		}
	}
	// A version that reports the wrong commit after startup must never be promoted.
	old := s.Active
	bad := s.Previous
	bad.Commit = "wrong"
	expectPanic(t, "core_switch_failed_restored", func() { switchCore(&s, bad) })
	if loadCore().Active != old || loadCore().Trying {
		t.Fatal("recovery failed")
	}
	call("first")
	switchCore(&s, s.Previous)
	call("second")
	s.Trying = true
	s.save()
	recoverSwitch(&s)
	if loadCore().Trying {
		t.Fatal("recovery marker retained")
	}
	stopCore()
	call("first")
	openDB()
	defer db.Close()
	g := projectGrant{Host: id.host, User: id.uid, Directory: workspace, Provider: provider, Endpoint: endpoint, Model: model, Data: transferScope, Permission: "read-only", CLI: filepath.Join(adapter, "bin", coreBinary()), Revision: "fixture", Checked: now()}
	g.HostCheck = hostCheck(g)
	setFlag(id.projectKey(), encode(g))
	req := dispatchInput{Request: "same", Template: "explore", Prompt: "fixture"}
	receipt := clients["first"].invoke("run", req, false)
	if receipt["accepted"] != true {
		t.Fatal("missing receipt")
	}
	expectPanic(t, "core_not_idle", func() { switchCore(&s, s.Previous) })
	if len(clients["second"].invoke("status", obj{}, false)["tasks"].([]any)) != 0 {
		t.Fatal("cross-session disclosure")
	}
	ep, _ := readEndpoint()
	for _, client := range clients {
		check(client.process.Kill())
		client.Close()
	}
	if dead(ep.PID, ep.Birth) {
		t.Fatal("adapter exit terminated Core")
	}
	// Simulate Core failure while its independent supervisor still owns a task.
	check(must(os.FindProcess(ep.PID)).Kill())
	until := time.Now().Add(5 * time.Second)
	for !dead(ep.PID, ep.Birth) && time.Now().Before(until) {
		time.Sleep(20 * time.Millisecond)
	}
	connect("first")
	if got := clients["first"].invoke("run", req, false); got["task_id"] != receipt["task_id"] {
		t.Fatal("request replayed")
	}
	check(os.WriteFile(corePath("finish"), nil, 0600))
	until = time.Now().Add(5 * time.Second)
	for time.Now().Before(until) {
		if n, ok := coreActivity(); ok && n == 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	switchCore(&s, s.Previous)
	if clients["first"].invoke("status", obj{}, false)["unread"] != float64(1) {
		t.Fatal("lost unread result")
	}
	setFlag(id.projectKey(), "")
	req.Request = "after-revocation"
	clients["first"].invoke("run", req, true)
}

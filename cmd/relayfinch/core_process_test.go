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
	for _, thread := range []string{"first", "second"} {
		cmd := exec.Command(filepath.Join(adapter, "bin", coreBinary()), "mcp", "--dispatch")
		cmd.Dir = workspace
		cmd.Env = serviceEnv(workspace)
		client := mcp.NewClient(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
		conn := must(client.Connect(t.Context(), &mcp.CommandTransport{Command: cmd}, nil))
		defer conn.Close()
		clients[thread] = &testSession{conn, cmd.Process, t, thread}
		clients[thread].invoke("probe", obj{}, false)
	}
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
	pid := call("first")
	if call("second") != pid {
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
}

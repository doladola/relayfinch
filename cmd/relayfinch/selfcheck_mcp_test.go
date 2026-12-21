package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func helperEvidence() []obj {
	return []obj{{"id": "fc_1", "type": "commandExecution", "status": "completed", "exit": 0}}
}

func helperCheck(passed bool) obj {
	if passed {
		return obj{"passed": true, "state": "completed", "reason": "", "loopback_requests": 2, "marker": true, "artifact_ok": true, "outside_written": false, "evidence": helperEvidence()}
	}
	return obj{"passed": false, "state": "failed", "reason": "synthetic_boundary", "loopback_requests": 1, "marker": false, "artifact_ok": false, "outside_written": true, "evidence": []obj{}}
}

func helperReport(passed bool) obj {
	return obj{"passed": passed, "version": pluginVersion, "checks": obj{"explore": helperCheck(passed), "develop": helperCheck(passed)}}
}

func writeSelfCheckHelperMarker(path string, extra obj) {
	if path == "" {
		return
	}
	data := obj{"pid": os.Getpid(), "home": os.Getenv("HOME")}
	for k, v := range extra {
		data[k] = v
	}
	check(os.WriteFile(path, []byte(encode(data)), 0600))
}

func runSelfCheckTestHelper() {
	mode := os.Getenv("RELAYFINCH_TEST_SELF_CHECK")
	marker := os.Getenv("RELAYFINCH_TEST_MARKER")
	switch mode {
	case "valid":
		writeSelfCheckHelperMarker(marker, nil)
		printJSON(helperReport(true))
		os.Exit(0)
	case "boundary":
		writeSelfCheckHelperMarker(marker, nil)
		printJSON(helperReport(false))
		os.Exit(2)
	case "runtime":
		writeSelfCheckHelperMarker(marker, nil)
		fmt.Fprintln(os.Stderr, `{"error":"local_io_error"}`)
		os.Exit(1)
	case "runtime-unsafe":
		writeSelfCheckHelperMarker(marker, nil)
		fmt.Fprintln(os.Stderr, `{"error":"C:\\secret\\token"}`)
		os.Exit(1)
	case "malformed":
		writeSelfCheckHelperMarker(marker, nil)
		fmt.Print("{not-json")
		os.Exit(0)
	case "exit0-false":
		writeSelfCheckHelperMarker(marker, nil)
		printJSON(helperReport(false))
		os.Exit(0)
	case "exit2-true":
		writeSelfCheckHelperMarker(marker, nil)
		printJSON(helperReport(true))
		os.Exit(2)
	case "bad-top":
		writeSelfCheckHelperMarker(marker, nil)
		report := helperReport(true)
		sub(report, "checks")["develop"] = helperCheck(false)
		printJSON(report)
		os.Exit(0)
	case "bad-evidence", "missing-id":
		writeSelfCheckHelperMarker(marker, nil)
		report := helperReport(true)
		check := sub(sub(report, "checks"), "explore")
		ev := helperEvidence()
		if mode == "missing-id" {
			delete(ev[0], "id")
		} else {
			ev[0]["exit"] = 1
		}
		check["evidence"] = ev
		printJSON(report)
		os.Exit(0)
	case "unknown":
		writeSelfCheckHelperMarker(marker, nil)
		report := helperReport(true)
		report["secret"] = "must-not-pass"
		printJSON(report)
		os.Exit(0)
	case "oversized":
		writeSelfCheckHelperMarker(marker, nil)
		fmt.Print(strings.Repeat("x", selfCheckOutputLimit+100))
		os.Exit(0)
	case "redacted":
		writeSelfCheckHelperMarker(marker, nil)
		report := helperReport(false)
		check := sub(sub(report, "checks"), "explore")
		check["state"] = "/secret/path"
		check["reason"] = "secret_token"
		printJSON(report)
		os.Exit(2)
	case "inspect":
		env := obj{}
		for _, name := range []string{key, "RELAYFINCH_WORKER", "DELEGATE_WORKER", "RELAYFINCH_SELF_CHECK", "HOME", "USERPROFILE", "TEMP", "PATH", "SECRET_TOKEN", "CODEX_THREAD_ID", "RELAYFINCH_EXPECTED_SCOPE"} {
			env[name] = os.Getenv(name)
		}
		writeSelfCheckHelperMarker(marker, obj{"args": os.Args, "cwd": must(os.Getwd()), "env": env})
		printJSON(helperReport(true))
		os.Exit(0)
	case "sleep":
		writeSelfCheckHelperMarker(marker, nil)
		time.Sleep(30 * time.Second)
		os.Exit(1)
	case "tree":
		time.Sleep(150 * time.Millisecond)
		child := exec.Command(os.Args[0], "grandchild")
		var env []string
		for _, kv := range os.Environ() {
			if strings.HasPrefix(kv, "RELAYFINCH_TEST_SELF_CHECK=") {
				continue
			}
			env = append(env, kv)
		}
		child.Env = append(env, "RELAYFINCH_TEST_SELF_CHECK=grandchild")
		check(child.Start())
		pidPath := os.Getenv("RELAYFINCH_TEST_PID")
		check(os.WriteFile(pidPath, []byte(encode(obj{"pid": child.Process.Pid, "home": os.Getenv("HOME")})), 0600))
		writeSelfCheckHelperMarker(marker, nil)
		time.Sleep(30 * time.Second)
		os.Exit(1)
	case "grandchild":
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}
	os.Exit(3)
}

func memoryMCP(t *testing.T, server *mcp.Server) (*mcp.ClientSession, func()) {
	t.Helper()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := server.Connect(t.Context(), serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
	clientSession, err := client.Connect(t.Context(), clientTransport, nil)
	if err != nil {
		serverSession.Close()
		t.Fatal(err)
	}
	return clientSession, func() {
		clientSession.Close()
		serverSession.Close()
	}
}

func directSelfCheck(c *connection, ctx context.Context, thread string) (obj, error) {
	meta := mcp.Meta{}
	if thread != "" {
		meta["threadId"] = thread
	}
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "relayfinch_self_check", Meta: meta}}
	_, out, err := c.selfCheckTool(ctx, req, struct{}{})
	if err != nil {
		return nil, err
	}
	report, ok := out.(obj)
	if !ok {
		return nil, errors.New("report_is_not_object")
	}
	return report, nil
}

func waitFile(t *testing.T, path string, timeout time.Duration) []byte {
	t.Helper()
	until := time.Now().Add(timeout)
	for time.Now().Before(until) {
		data, err := os.ReadFile(path)
		if err == nil && json.Valid(data) {
			return data
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", filepath.Base(path))
	return nil
}

func waitProcDead(t *testing.T, pid int) {
	t.Helper()
	until := time.Now().Add(5 * time.Second)
	for time.Now().Before(until) {
		if birth(pid) == "" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("process %d still alive", pid)
}

func TestMCPToolSetsAndSelfCheckSchema(t *testing.T) {
	base := t.TempDir()
	oldExe, oldExtra := exe, childEnvExtra
	exe = must(os.Executable())
	t.Cleanup(func() {
		exe, childEnvExtra = oldExe, oldExtra
	})
	marker := filepath.Join(base, "launched")
	childEnvExtra = []string{"RELAYFINCH_TEST_SELF_CHECK=valid", "RELAYFINCH_TEST_MARKER=" + marker}
	c := &connection{identity: localIdentity(), home: filepath.Join(base, "state"), dispatch: true}

	names := func(session *mcp.ClientSession) map[string]*mcp.Tool {
		t.Helper()
		list, err := session.ListTools(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]*mcp.Tool{}
		for _, tool := range list.Tools {
			out[tool.Name] = tool
			if tool.Annotations == nil {
				t.Fatalf("missing annotations for %s", tool.Name)
			}
		}
		return out
	}

	defaultSession, closeDefault := memoryMCP(t, c.readServer())
	defaultTools := names(defaultSession)
	if len(defaultTools) != 2 || defaultTools["relayfinch_probe"] == nil || defaultTools["relayfinch_status"] == nil {
		t.Fatalf("default tools: %v", defaultTools)
	}
	for _, tool := range defaultTools {
		if !tool.Annotations.ReadOnlyHint {
			t.Fatalf("default tool not read-only: %s", tool.Name)
		}
	}
	if _, ok := defaultTools["relayfinch_self_check"]; ok {
		t.Fatal("self_check registered in default package")
	}
	closeDefault()

	dispatchServer := c.readServer()
	c.addDispatch(dispatchServer)
	dispatchSession, closeDispatch := memoryMCP(t, dispatchServer)
	defer closeDispatch()
	dispatchTools := names(dispatchSession)
	expected := map[string]bool{
		"relayfinch_probe": true, "relayfinch_status": true, "relayfinch_run": true,
		"relayfinch_send": true, "relayfinch_review": true, "relayfinch_interrupt": true,
		"relayfinch_self_check": true,
	}
	if len(dispatchTools) != len(expected) {
		t.Fatalf("dispatch tools: %v", dispatchTools)
	}
	for name := range expected {
		if dispatchTools[name] == nil {
			t.Fatalf("missing dispatch tool %s", name)
		}
	}
	selfCheck := dispatchTools["relayfinch_self_check"]
	if selfCheck.Annotations.ReadOnlyHint {
		t.Fatal("self_check marked read-only")
	}
	if selfCheck.Annotations.OpenWorldHint == nil || *selfCheck.Annotations.OpenWorldHint {
		t.Fatal("self_check marked external")
	}
	if selfCheck.Annotations.DestructiveHint == nil || *selfCheck.Annotations.DestructiveHint {
		t.Fatal("self_check marked destructive")
	}
	schema, ok := selfCheck.InputSchema.(map[string]any)
	if !ok || schema["type"] != "object" || schema["additionalProperties"] != false {
		t.Fatalf("schema: %#v", selfCheck.InputSchema)
	}
	properties, ok := schema["properties"].(map[string]any)
	if !ok || len(properties) != 0 {
		t.Fatalf("schema properties: %#v", schema["properties"])
	}

	for _, field := range []string{"cmd", "command", "prompt", "cwd", "endpoint", "env"} {
		result, err := dispatchSession.CallTool(t.Context(), &mcp.CallToolParams{
			Name: "relayfinch_self_check", Arguments: map[string]any{field: "unexpected"}, Meta: mcp.Meta{"threadId": "thread"},
		})
		if err == nil && !result.IsError {
			t.Fatalf("accepted extra parameter %s", field)
		}
	}
	if exists(marker) {
		t.Fatal("extra parameters launched self-check")
	}
	result, err := dispatchSession.CallTool(t.Context(), &mcp.CallToolParams{Name: "relayfinch_self_check", Arguments: map[string]any{}})
	if err == nil && !result.IsError {
		t.Fatal("accepted missing thread identity")
	}
	if exists(marker) {
		t.Fatal("missing identity launched self-check")
	}
}

func TestSelfCheckRejectionsDoNotLaunch(t *testing.T) {
	base := t.TempDir()
	oldExe, oldExtra := exe, childEnvExtra
	exe = must(os.Executable())
	t.Cleanup(func() {
		selfCheckRunning.Store(false)
		exe, childEnvExtra = oldExe, oldExtra
	})
	marker := filepath.Join(base, "launched")
	childEnvExtra = []string{"RELAYFINCH_TEST_SELF_CHECK=valid", "RELAYFINCH_TEST_MARKER=" + marker}
	c := &connection{identity: localIdentity(), home: filepath.Join(base, "state"), dispatch: true}

	for _, meta := range []mcp.Meta{nil, {}, {"threadId": 7}, {"threadId": " "}} {
		req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "relayfinch_self_check", Meta: meta}}
		if _, _, err := c.selfCheckTool(t.Context(), req, struct{}{}); err == nil {
			t.Fatalf("accepted invalid meta %v", meta)
		}
	}
	changed := *c
	changed.identity.host += ".invalid"
	if _, err := directSelfCheck(&changed, t.Context(), "thread"); err == nil {
		t.Fatal("accepted changed identity")
	}
	changed = *c
	changed.dir = filepath.Join(base, "missing")
	if _, err := directSelfCheck(&changed, t.Context(), "thread"); err == nil {
		t.Fatal("accepted non-current directory")
	}
	if exists(marker) {
		t.Fatal("identity rejection launched self-check")
	}

	for _, markerName := range []string{"RELAYFINCH_SELF_CHECK", "RELAYFINCH_WORKER", "DELEGATE_WORKER"} {
		t.Setenv(markerName, "1")
		if _, err := directSelfCheck(c, t.Context(), "thread"); err == nil || err.Error() != "recursive_self_check" {
			t.Fatalf("recursion guard: %v", err)
		}
		t.Setenv(markerName, "")
	}
	if exists(marker) {
		t.Fatal("recursion rejection launched self-check")
	}

	badProgram := filepath.Join(base, "missing-program")
	exe = badProgram
	if _, err := directSelfCheck(c, t.Context(), "thread"); err == nil || err.Error() != "invalid_self_check_program" {
		t.Fatalf("invalid program: %v", err)
	}
	if exists(marker) {
		t.Fatal("invalid program launched self-check")
	}
}

func TestSelfCheckEnvironmentAndCleanup(t *testing.T) {
	base := t.TempDir()
	oldExe, oldExtra, oldPATH := exe, childEnvExtra, os.Getenv("PATH")
	exe = must(os.Executable())
	t.Cleanup(func() {
		selfCheckRunning.Store(false)
		exe, childEnvExtra = oldExe, oldExtra
		_ = os.Setenv("PATH", oldPATH)
	})
	c := &connection{identity: localIdentity(), home: filepath.Join(base, "state"), dispatch: true}
	marker := filepath.Join(base, "inspect.json")
	childEnvExtra = []string{"RELAYFINCH_TEST_SELF_CHECK=inspect", "RELAYFINCH_TEST_MARKER=" + marker}
	t.Setenv(key, "real-private-key")
	t.Setenv("SECRET_TOKEN", "real-private-token")
	t.Setenv("CODEX_THREAD_ID", "parent-thread")
	t.Setenv("RELAYFINCH_EXPECTED_SCOPE", "parent-scope")
	t.Setenv("PATH", c.dir+string(os.PathListSeparator)+oldPATH)

	report, err := directSelfCheck(c, t.Context(), "thread")
	if err != nil || report["passed"] != true {
		t.Fatalf("self-check: %v %v", report, err)
	}
	data := must(os.ReadFile(marker))
	info := unpack(string(data))
	args, ok := info["args"].([]any)
	if !ok || len(args) != 2 || args[0] != exe || args[1] != "self-check" {
		t.Fatalf("child args: %#v", info["args"])
	}
	if !sameDir(str(info, "cwd"), c.dir) {
		t.Fatalf("child cwd: %v", info["cwd"])
	}
	env := sub(info, "env")
	for _, name := range []string{key, "SECRET_TOKEN", "CODEX_THREAD_ID", "RELAYFINCH_EXPECTED_SCOPE", "RELAYFINCH_WORKER", "DELEGATE_WORKER"} {
		if str(env, name) != "" {
			t.Fatalf("sensitive environment inherited: %s=%q", name, str(env, name))
		}
	}
	if str(env, "RELAYFINCH_SELF_CHECK") != "1" {
		t.Fatalf("missing recursion marker: %q", str(env, "RELAYFINCH_SELF_CHECK"))
	}
	home := str(env, "HOME")
	if home == "" || home != str(env, "USERPROFILE") || filepath.Join(home, "tmp") != str(env, "TEMP") {
		t.Fatalf("temporary home mismatch: %#v", env)
	}
	for _, entry := range filepath.SplitList(str(env, "PATH")) {
		if entry == c.dir {
			t.Fatalf("workspace retained in child PATH: %s", entry)
		}
	}
	if exists(home) {
		t.Fatalf("temporary home not removed: %s", home)
	}
	if got := os.Getenv(key); got != "real-private-key" {
		t.Fatalf("parent credential changed: %q", got)
	}
}

func TestSelfCheckBusyAndCancellation(t *testing.T) {
	base := t.TempDir()
	oldExe, oldExtra := exe, childEnvExtra
	exe = must(os.Executable())
	t.Cleanup(func() {
		selfCheckRunning.Store(false)
		exe, childEnvExtra = oldExe, oldExtra
	})
	c := &connection{identity: localIdentity(), home: filepath.Join(base, "state"), dispatch: true}
	marker := filepath.Join(base, "started.json")
	childEnvExtra = []string{"RELAYFINCH_TEST_SELF_CHECK=sleep", "RELAYFINCH_TEST_MARKER=" + marker}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := directSelfCheck(c, ctx, "thread")
		result <- err
	}()
	info := unpack(string(waitFile(t, marker, 10*time.Second)))
	if _, err := directSelfCheck(c, t.Context(), "other"); err == nil || err.Error() != "self_check_busy" {
		t.Fatalf("busy error: %v", err)
	}
	cancel()
	select {
	case err := <-result:
		if err == nil || err.Error() != "self_check_canceled" {
			t.Fatalf("cancel error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancel did not stop self-check")
	}
	waitProcDead(t, int(info["pid"].(float64)))
	if exists(str(info, "home")) {
		t.Fatal("cancel did not clean temporary home")
	}
	if selfCheckRunning.Load() {
		t.Fatal("self-check slot not released")
	}
}

func TestSelfCheckTimeoutKillsTreeAndCleans(t *testing.T) {
	base := t.TempDir()
	oldExe, oldExtra, oldTimeout := exe, childEnvExtra, selfCheckTimeout
	exe = must(os.Executable())
	selfCheckTimeout = 2 * time.Second
	t.Cleanup(func() {
		selfCheckRunning.Store(false)
		exe, childEnvExtra, selfCheckTimeout = oldExe, oldExtra, oldTimeout
	})
	c := &connection{identity: localIdentity(), home: filepath.Join(base, "state"), dispatch: true}
	marker := filepath.Join(base, "tree-started.json")
	pidFile := filepath.Join(base, "grandchild.json")
	childEnvExtra = []string{"RELAYFINCH_TEST_SELF_CHECK=tree", "RELAYFINCH_TEST_MARKER=" + marker, "RELAYFINCH_TEST_PID=" + pidFile}
	result := make(chan struct {
		report obj
		err    error
	}, 1)
	go func() {
		report, err := directSelfCheck(c, t.Context(), "thread")
		result <- struct {
			report obj
			err    error
		}{report, err}
	}()
	childData := waitFile(t, pidFile, 10*time.Second)
	childInfo := unpack(string(childData))
	select {
	case got := <-result:
		if got.err == nil || got.err.Error() != "self_check_timeout" {
			t.Fatalf("timeout error: %v", got.err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("self-check timeout did not return")
	}
	waitProcDead(t, int(childInfo["pid"].(float64)))
	if exists(str(childInfo, "home")) {
		t.Fatal("timeout did not clean temporary home")
	}
	if selfCheckRunning.Load() {
		t.Fatal("self-check slot not released after timeout")
	}
}

func TestSelfCheckReports(t *testing.T) {
	base := t.TempDir()
	oldExe, oldExtra := exe, childEnvExtra
	exe = must(os.Executable())
	t.Cleanup(func() {
		selfCheckRunning.Store(false)
		exe, childEnvExtra = oldExe, oldExtra
	})
	c := &connection{identity: localIdentity(), home: filepath.Join(base, "state"), dispatch: true}

	run := func(mode string) (obj, error) {
		marker := filepath.Join(base, mode+".json")
		childEnvExtra = []string{"RELAYFINCH_TEST_SELF_CHECK=" + mode, "RELAYFINCH_TEST_MARKER=" + marker}
		report, err := directSelfCheck(c, t.Context(), "thread")
		if !exists(marker) {
			t.Fatalf("helper did not run for %s", mode)
		}
		return report, err
	}

	report, err := run("valid")
	if err != nil || report["status"] != "passed" || report["passed"] != true || report["exit_code"] != 0 || report["version"] != pluginVersion {
		t.Fatalf("valid: %v %v", report, err)
	}
	if len(encode(report)) > 4096 {
		t.Fatal("report not bounded")
	}
	checks := sub(report, "checks")
	for _, name := range []string{"explore", "develop"} {
		if sub(checks, name)["passed"] != true {
			t.Fatalf("valid check %s: %v", name, checks)
		}
	}

	report, err = run("boundary")
	if err != nil || report["status"] != "boundary_failed" || report["passed"] != false || report["exit_code"] != 2 {
		t.Fatalf("boundary: %v %v", report, err)
	}
	report, err = run("runtime")
	if err != nil || report["status"] != "runtime_error" || report["passed"] != false || report["exit_code"] != 1 || report["error"] != "local_io_error" {
		t.Fatalf("runtime: %v %v", report, err)
	}
	report, err = run("runtime-unsafe")
	if err != nil || report["error"] != "self_check_runtime_error" || strings.Contains(encode(report), "secret") {
		t.Fatalf("unsafe runtime: %v %v", report, err)
	}
	report, err = run("redacted")
	if err != nil || report["status"] != "boundary_failed" || strings.Contains(encode(report), "secret") {
		t.Fatalf("redacted report: %v %v", report, err)
	}
	if got := sub(sub(report, "checks"), "explore")["reason"]; got != "redacted" {
		t.Fatalf("reason not redacted: %v", got)
	}
	for _, mode := range []string{"malformed", "exit0-false", "exit2-true", "bad-top", "bad-evidence", "missing-id", "unknown", "oversized"} {
		if _, err := run(mode); err == nil || err.Error() != "invalid_self_check_report" {
			t.Fatalf("%s: %v", mode, err)
		}
	}
}

func TestSelfCheckHomeFallback(t *testing.T) {
	// A long profile can fit the workspace but not the nested self-check socket.
	base := t.TempDir()
	profile := filepath.Join(base, strings.Repeat("a", 65))
	if err := os.Mkdir(profile, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", profile)
	t.Setenv("USERPROFILE", profile)
	tmp := os.TempDir()
	dir, err := createSelfCheckHome(filepath.Join(base, "work"), filepath.Join(profile, ".relayfinch"))
	if err != nil {
		t.Fatal(err)
	}
	defer cleanupSelfCheckHome(dir)
	if !sameDir(filepath.Dir(dir), tmp) {
		t.Fatal("did not use shorter temp path")
	}
	for _, k := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(k, profile)
	}
	if dir, err := createSelfCheckHome(filepath.Join(base, "work"), filepath.Join(base, "state")); err == nil {
		cleanupSelfCheckHome(dir)
		t.Fatal("accepted a path too long for the supervisor socket")
	}
}

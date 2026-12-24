package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProgressEvidence(t *testing.T) {
	usageTestDB(t)
	x := &task{ID: "sample", Created: 100, Usage: obj{"totalTokens": float64(57)}}
	command := obj{"type": "commandExecution", "id": "cmd", "command": "go test private-target", "durationMs": float64(123), "exitCode": float64(1), "status": "failed", "aggregatedOutput": "permission denied: private-output"}
	for _, key := range []string{"a", "a", "b"} {
		x.recordEvidence(command, 104, []byte(key))
	}
	e := x.Evidence[0]
	if e["elapsed_seconds"] != int64(4) || e["elapsed_ms"] != float64(123) || e["usage_at_event"] != float64(57) || e["command_kind"] != "test" || e["error_class"] != "permission_denied" || e["output_bytes"] != len(str(command, "aggregatedOutput")) {
		t.Fatal(e)
	}
	if e["command_fingerprint"] == nil || e["command_fingerprint"] != x.Evidence[1]["command_fingerprint"] || e["command_fingerprint"] == x.Evidence[2]["command_fingerprint"] {
		t.Fatal("fingerprint scope")
	}
	x.Usage = nil
	x.recordEvidence(obj{"type": "fileChange", "status": "failed"}, 105, nil)
	if x.FirstWriteSeconds != nil || x.Evidence[3]["usage_at_event"] != nil {
		t.Fatal("reported unknown data")
	}
	x.recordEvidence(obj{"type": "fileChange", "status": "completed", "changes": "private-path"}, 107, nil)
	x.recordEvidence(obj{"type": "fileChange", "status": "completed"}, 109, nil)
	if strings.Contains(encode(x), "private-") {
		t.Fatal("retained command, file contents or output")
	}
	must(db.Exec("INSERT INTO tasks(id,scope,active,data) VALUES(?,?,0,?)", x.ID, scope, encode(x)))
	rows := must(scopedSnapshot(t.Context(), root, scope, statusInput{Task: x.ID}))["tasks"].([]obj)
	if len(rows) != 1 || rows[0]["first_write_seconds"] != int64(7) || len(rows[0]["evidence"].([]obj)) != 6 {
		t.Fatal(rows)
	}
	if commandFailure("private-text") != "unknown" || commandKind(obj{"commandActions": []any{obj{"type": "private-text"}}}) != "other" {
		t.Fatal("unexpected classification")
	}
}

func TestCommandFailureCases(t *testing.T) {
	for _, tc := range []struct {
		output string
		want   string
	}{
		{"Python was not found; run without arguments to install from the Microsoft Store, or disable this shortcut", "tool_missing"},
		{"PYTHON WAS NOT FOUND; RUN WITHOUT ARGUMENTS TO INSTALL FROM THE MICROSOFT STORE", "tool_missing"},
		{"fatal: login shell is disabled by config", "shell_disabled"},
		{"Login Shell Is Disabled By Config", "shell_disabled"},
		{"apply_patch requires a UTF-8 PATCH argument", "invalid_patch_argument"},
		{"apply_patch REQUIRES A UTF-8 PATCH ARGUMENT", "invalid_patch_argument"},
		{"--- FAIL: TestProgressEvidence (0.00s)", "test_failed"},
		{"permission denied: Python was not found; run without arguments to install from the Microsoft Store", "permission_denied"},
		{"permission denied while login shell is disabled by config", "permission_denied"},
		{"command not found: requires a UTF-8 PATCH argument", "tool_missing"},
		{"ordinary diagnostic text", "unknown"},
	} {
		if got := commandFailure(tc.output); got != tc.want {
			t.Fatalf("%q: got %q, want %q", tc.output, got, tc.want)
		}
	}
}

func TestProgressFailureEvidence(t *testing.T) {
	usageTestDB(t)
	x := &task{ID: "sample", Created: 100}
	for _, tc := range []struct {
		output string
		want   string
	}{
		{"private-tool: Python was not found; run without arguments to install from the Microsoft Store", "tool_missing"},
		{"private-shell: login shell is disabled by config", "shell_disabled"},
		{"private-patch: apply_patch requires a UTF-8 PATCH argument", "invalid_patch_argument"},
	} {
		x.recordEvidence(obj{"type": "commandExecution", "id": "cmd", "command": "run-private-command", "status": "failed", "exitCode": float64(1), "aggregatedOutput": tc.output}, 101, []byte("salt"))
		if e := x.Evidence[len(x.Evidence)-1]; e["error_class"] != tc.want {
			t.Fatalf("%q: got %v, want %q", tc.output, e["error_class"], tc.want)
		}
	}
	x.recordEvidence(obj{"type": "commandExecution", "id": "ok", "command": "echo private-command", "status": "completed", "exitCode": float64(0), "aggregatedOutput": "private-output permission denied"}, 102, []byte("salt"))
	if _, ok := x.Evidence[len(x.Evidence)-1]["error_class"]; ok {
		t.Fatal("successful command marked with error_class")
	}
	encoded := encode(x)
	for _, raw := range []string{"private-tool", "private-shell", "private-patch", "private-command", "private-output", "Microsoft Store", "disabled by config", "UTF-8 PATCH"} {
		if strings.Contains(encoded, raw) {
			t.Fatalf("evidence retained raw data %q", raw)
		}
	}
}

func wrapUpFixture(t *testing.T) *task {
	usageTestDB(t)
	deadline := now() + 240
	x := &task{ID: "sample", Thread: "thread", Turn: "turn", State: "running", Phase: "acknowledged", Template: "develop", Permission: "workspace-write", Created: deadline - 1800, Deadline: deadline}
	must(db.Exec("INSERT INTO tasks(id,scope,active,data) VALUES(?,?,1,?)", x.ID, scope, encode(x)))
	setFlag("grant:"+scope, "workspace-write")
	return x
}

func TestWrapUpStages(t *testing.T) {
	x := wrapUpFixture(t)
	for left, want := range map[int64]int{301: 0, 300: 1, 121: 1, 120: 2, 1: 2, 0: 0, -1: 0} {
		if stage, _ := x.wrapUpDue(x.Deadline - left); stage != want {
			t.Fatalf("remaining %d: stage %d", left, stage)
		}
	}
	var sent []string
	send := func(method string, p obj) int {
		if method != "turn/steer" || p["threadId"] != "thread" || p["expectedTurnId"] != "turn" || get(x.ID).WrapUpStage != len(sent)+1 {
			t.Fatal(method, p)
		}
		sent = append(sent, str(p["input"].([]obj)[0], "text"))
		return len(sent)
	}
	x.autoWrapUp(send)
	get(x.ID).autoWrapUp(send)
	x = get(x.ID)
	x.Deadline = now() + 60
	x.autoWrapUp(send)
	get(x.ID).autoWrapUp(send)
	if len(sent) != 2 || sent[0] != wrapUpSoon || sent[1] != wrapUpNow {
		t.Fatal(sent)
	}
	if got := get(x.ID); got.Deadline != x.Deadline || got.Delivery != "" || got.State != "running" {
		t.Fatal("changed task outcome")
	}
}

func TestWrapUpRejected(t *testing.T) {
	for name, mutate := range map[string]func(*task){
		"explore":       func(x *task) { x.Template = "explore" },
		"read-only":     func(x *task) { x.Permission = "read-only" },
		"unconfirmed":   func(x *task) { x.Turn = "" },
		"recovery":      func(x *task) { x.State = "uncertain" },
		"short":         func(x *task) { x.Created = x.Deadline - 60 },
		"expired":       func(x *task) { x.Deadline = now() },
		"interrupted":   func(x *task) { x.Reason = "interrupt_requested" },
		"disabled":      func(x *task) { setFlag("disabled", "1") },
		"pause":         func(x *task) { setFlag("pause", "quota") },
		"revoked":       func(x *task) { setFlag("grant:"+scope, "") },
		"stale project": func(x *task) { x.Project = "stale" },
		"over budget": func(x *task) {
			setFlag("token_limits", encode(obj{"task": "8", "daily": "0"}))
			x.Usage = obj{"totalTokens": float64(8)}
		},
		"daily without turn usage": func(x *task) {
			setFlag("token_limits", encode(obj{"task": "0", "daily": "8"}))
			addUsageTask(t, "another", false, now(), now(), obj{"totalTokens": 8})
		},
	} {
		t.Run(name, func(t *testing.T) {
			x := wrapUpFixture(t)
			mutate(x)
			x.autoWrapUp(func(string, obj) int { t.Fatal("unexpected RPC"); return 0 })
		})
	}
}

func TestWrapUpProjectGrant(t *testing.T) {
	x := wrapUpFixture(t)
	oldExe, oldWorkspace := exe, workspace
	t.Cleanup(func() { exe, workspace = oldExe, oldWorkspace })
	t.Chdir(t.TempDir())
	// Stop the project configuration check at the synthetic repository.
	mkdir(".git")
	id := localIdentity()
	workspace = id.dir
	exe = filepath.Join(root, "fixture")
	check(os.WriteFile(exe, []byte("synthetic"), 0600))
	x.Project = "revision"
	g := projectGrant{Host: id.host, User: id.uid, Directory: id.dir, Provider: provider,
		Endpoint: endpoint, Model: model, Data: transferScope, Permission: "workspace-write",
		CLI: exe, Binary: exe, Build: projectBuild(exe), Revision: x.Project, Checked: now()}
	setFlag(id.projectKey(), encode(g))
	verifyProject(db, x.Project)
	calls := 0
	send := func(string, obj) int { calls++; return calls }
	x.autoWrapUp(send)
	if calls != 1 {
		t.Fatal("missing reminder for valid project")
	}
	// A valid CLI grant cannot substitute for the revoked project grant.
	setFlag(id.projectKey(), "")
	x.Deadline = now() + 60
	x.autoWrapUp(send)
	if calls != 1 {
		t.Fatal("reminder sent after revocation")
	}
}

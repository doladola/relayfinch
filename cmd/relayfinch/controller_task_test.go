package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func controllerTaskYAML(name, description, model, effort, upgrade, input, output string, steps ...string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "name: %s\ndescription: %s\nmodel: %s\neffort: %s\nupgrade: %s\ninput: %s\nsteps:\n", name, description, model, effort, upgrade, input)
	for _, step := range steps {
		fmt.Fprintf(&b, "  - %s\n", step)
	}
	fmt.Fprintf(&b, "output: %s\n", output)
	return b.String()
}

func writeControllerTask(t *testing.T, dir, file, content string) {
	t.Helper()
	check(os.MkdirAll(dir, 0700))
	check(os.WriteFile(filepath.Join(dir, file), []byte(content), 0600))
}

func copyControllerResources(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	check(os.CopyFS(dir, os.DirFS("../../resources")))
	return dir
}

func preserveControllerTaskGlobals(t *testing.T) {
	t.Helper()
	oldCfg, oldTasks, oldWorkspace, oldRoot := cfg, tasks, workspace, root
	t.Cleanup(func() {
		cfg, tasks, workspace, root = oldCfg, oldTasks, oldWorkspace, oldRoot
	})
}

func TestControllerTaskLayeringAndProbe(t *testing.T) {
	preserveControllerTaskGlobals(t)
	user := copyControllerResources(t)
	writeControllerTask(t, filepath.Join(user, "tasks"), "user-only.yaml", controllerTaskYAML("user-only", "User-only task", "ds-flash", "low", "high", "User input", "User output", "User step"))
	writeControllerTask(t, filepath.Join(user, "tasks"), "shared.yaml", controllerTaskYAML("shared", "User shared", "ds-flash", "low", "high", "User shared input", "User shared output", "User shared step"))
	configure(user)

	ws := t.TempDir()
	projectTasks := filepath.Join(ws, ".relayfinch", "tasks")
	writeControllerTask(t, projectTasks, "shared.yaml", controllerTaskYAML("shared", "Project shared", "ds-flash", "high", "max", "Project input", "Project output", "Project step"))
	writeControllerTask(t, projectTasks, "project-only.yaml", controllerTaskYAML("project-only", "Project-only task", "ds-flash", "low", "high", "Project-only input", "Project-only output", "Project-only step"))
	workspace = ws

	shared, ok := resolveTask(ws, "shared")
	if !ok || shared.Source != "project" || shared.Description != "Project shared" || shared.Effort != "high" || shared.Upgrade != "max" || len(shared.Steps) != 1 || shared.Steps[0] != "Project step" || shared.Permission != "" {
		t.Fatalf("project override = %+v, ok=%v", shared, ok)
	}
	fallback, ok := resolveTask(ws, "user-only")
	if !ok || fallback.Source != "user" || fallback.Description != "User-only task" || fallback.Permission != "" {
		t.Fatalf("user fallback = %+v, ok=%v", fallback, ok)
	}
	projectOnly, ok := resolveTask(ws, "project-only")
	if !ok || projectOnly.Source != "project" || projectOnly.Description != "Project-only task" {
		t.Fatalf("project-only task = %+v, ok=%v", projectOnly, ok)
	}
	if _, ok := resolveTask(ws, "missing-task"); ok {
		t.Fatal("missing task resolved")
	}
	explore, ok := resolveTask(ws, "explore")
	if !ok || explore.Source != "user" || explore.Permission != "read-only" {
		t.Fatalf("legacy explore = %+v, ok=%v", explore, ok)
	}
	develop, ok := resolveTask(ws, "develop")
	if !ok || develop.Source != "user" || develop.Permission != "workspace-write" {
		t.Fatalf("legacy develop = %+v, ok=%v", develop, ok)
	}

	guides, err := taskGuides(ws)
	if err != nil {
		t.Fatal(err)
	}
	foundShared := false
	for _, guide := range guides {
		if guide["name"] == "shared" {
			foundShared = true
			if guide["description"] != "Project shared" || guide["model"] != "ds-flash" || guide["effort"] != "high" || guide["upgrade"] != "max" || guide["input"] != "Project input" || guide["output"] != "Project output" {
				t.Fatalf("shared guide = %#v", guide)
			}
			steps, ok := guide["steps"].([]string)
			if !ok || len(steps) != 1 || steps[0] != "Project step" {
				t.Fatalf("shared guide steps = %#v", guide["steps"])
			}
			for _, forbidden := range []string{"permission", "script", "recipient"} {
				if _, ok := guide[forbidden]; ok {
					t.Fatalf("guide leaked %s: %#v", forbidden, guide)
				}
			}
		}
	}
	if !foundShared {
		t.Fatal("shared task missing from guides")
	}

	t.Chdir(ws)
	root = ""
	c := &connection{identity: localIdentity(), home: t.TempDir()}
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "relayfinch_probe", Meta: mcp.Meta{"threadId": "thread"}}}
	_, output, err := c.call(t.Context(), req, statusInput{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := output.(obj)["tasks"]; ok {
		t.Fatal("default probe read workspace tasks")
	}
	_, output, err = c.readCall(t.Context(), req, statusInput{}, true)
	if err != nil {
		t.Fatal(err)
	}
	if tasks, ok := output.(obj)["tasks"].([]obj); !ok || len(tasks) == 0 {
		t.Fatalf("probe tasks = %#v", output.(obj)["tasks"])
	}

	writeControllerTask(t, projectTasks, "broken.yaml", controllerTaskYAML("broken", "", "ds-flash", "low", "high", "input", "output", "step"))
	if _, _, err := c.call(t.Context(), req, statusInput{}); err != nil {
		t.Fatalf("normal probe failed on invalid workspace task: %v", err)
	}
	if _, _, err := c.readCall(t.Context(), req, statusInput{}, true); err == nil || err.Error() != "invalid_task" {
		t.Fatalf("include_tasks error = %v", err)
	}
}

func TestControllerTaskValidation(t *testing.T) {
	preserveControllerTaskGlobals(t)
	user := copyControllerResources(t)
	configure(user)
	valid := controllerTaskYAML("valid", "description", "ds-flash", "low", "high", "input", "output", "step")
	withoutName := strings.Replace(valid, "name: valid\n", "", 1)
	withoutSteps := strings.Replace(valid, "steps:\n  - step\n", "", 1)
	withPermission := valid + "permission: read-only\n"
	withScript := valid + "script: echo no\n"
	withRecipient := valid + "recipient: someone\n"
	withEmptySteps := strings.Replace(valid, "steps:\n  - step\n", "steps: []\n", 1)
	cases := []struct {
		name    string
		file    string
		body    string
		wantErr string
	}{
		{"permission", "permission.yaml", strings.Replace(withPermission, "name: valid", "name: permission", 1), "invalid_yaml"},
		{"script", "script.yaml", strings.Replace(withScript, "name: valid", "name: script", 1), "invalid_yaml"},
		{"recipient", "recipient.yaml", strings.Replace(withRecipient, "name: valid", "name: recipient", 1), "invalid_yaml"},
		{"name-mismatch", "name.yaml", valid, "invalid_task"},
		{"missing-name", "missing-name.yaml", withoutName, "invalid_task"},
		{"missing-steps", "missing-steps.yaml", strings.Replace(withoutSteps, "name: valid", "name: missing-steps", 1), "invalid_task"},
		{"empty-steps", "empty-steps.yaml", strings.Replace(withEmptySteps, "name: valid", "name: empty-steps", 1), "invalid_task"},
		{"model", "model.yaml", strings.Replace(strings.Replace(valid, "name: valid", "name: model", 1), "model: ds-flash", "model: other", 1), "invalid_task"},
		{"effort", "effort.yaml", strings.Replace(strings.Replace(valid, "name: valid", "name: effort", 1), "effort: low", "effort: ultra", 1), "invalid_task"},
		{"upgrade-order", "upgrade-order.yaml", strings.Replace(strings.Replace(valid, "name: valid", "name: upgrade-order", 1), "upgrade: high", "upgrade: none", 1), "invalid_task"},
		{"description", "description.yaml", strings.Replace(strings.Replace(valid, "name: valid", "name: description", 1), "description: description", `description: ""`, 1), "invalid_task"},
		{"input", "input.yaml", strings.Replace(strings.Replace(valid, "name: valid", "name: input", 1), "input: input", `input: ""`, 1), "invalid_task"},
		{"output", "output.yaml", strings.Replace(strings.Replace(valid, "name: valid", "name: output", 1), "output: output", `output: ""`, 1), "invalid_task"},
		{"yaml", "yaml.yaml", "name: yaml\neffort: [\n", "invalid_yaml"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ws := t.TempDir()
			writeControllerTask(t, filepath.Join(ws, ".relayfinch", "tasks"), tc.file, tc.body)
			want := tc.wantErr
			defer func() {
				if got := recover(); got != want {
					t.Fatalf("resolve panic = %v, want %q", got, want)
				}
			}()
			_, _ = resolveTask(ws, strings.TrimSuffix(tc.file, ".yaml"))
		})
	}
	if _, ok := resolveTask(t.TempDir(), "missing"); ok {
		t.Fatal("missing task resolved")
	}

	badUser := copyControllerResources(t)
	writeControllerTask(t, filepath.Join(badUser, "tasks"), "bad.yaml", strings.Replace(valid, "name: valid", "name: bad", 1)+"script: echo no\n")
	expectPanic(t, "invalid_yaml", func() { configure(badUser) })
}

func TestControllerTaskSymlinkEscape(t *testing.T) {
	preserveControllerTaskGlobals(t)
	user := copyControllerResources(t)
	configure(user)
	outside := filepath.Join(t.TempDir(), "outside.yaml")
	check(os.WriteFile(outside, []byte(controllerTaskYAML("escape", "Outside", "ds-flash", "low", "high", "input", "output", "step")), 0600))

	ws := t.TempDir()
	tasks := filepath.Join(ws, ".relayfinch", "tasks")
	check(os.MkdirAll(tasks, 0700))
	if err := os.Symlink(outside, filepath.Join(tasks, "escape.yaml")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	expectPanic(t, "unsafe_task_path", func() { _, _ = resolveTask(ws, "escape") })

	linkWs := t.TempDir()
	linked := filepath.Join(t.TempDir(), "linked")
	writeControllerTask(t, linked, "escape.yaml", controllerTaskYAML("escape", "Outside", "ds-flash", "low", "high", "input", "output", "step"))
	if err := os.Symlink(linked, filepath.Join(linkWs, ".relayfinch")); err != nil {
		t.Skipf("directory symlink unavailable: %v", err)
	}
	expectPanic(t, "unsafe_task_path", func() { _, _ = resolveTask(linkWs, "escape") })
}

func TestControllerTaskLegacyReadOnly(t *testing.T) {
	timeoutDB(t)
	user := copyControllerResources(t)
	writeControllerTask(t, filepath.Join(user, "tasks"), "explore.yaml", "model: ds-flash\npermission: read-only\neffort: low\nupgrade: high\ninput: question\noutput: findings\n")
	configure(user)
	ws := t.TempDir()
	useWorkspace(t, ws)
	writeControllerTask(t, filepath.Join(ws, ".relayfinch", "tasks"), "explore.yaml", controllerTaskYAML("explore", "Project explore", "ds-flash", "low", "high", "input", "output", "step"))

	first, fresh := reserveChoice("ro-first", "", "", "explore", "first", "", false, "", nil, "", false, false, false, upstreamLimit{})
	if !fresh || first.Permission != "read-only" || first.TemplateSource != "project" || first.Effort != "low" || first.Upgrade {
		t.Fatalf("override read-only task = %+v, fresh=%v", first, fresh)
	}
	upstreamFinish(t, first, "thread-ro")
	next, fresh := reserveChoice("ro-next", "thread-ro", first.ID, "", "repair", "", false, "", nil, "", false, false, true, upstreamLimit{})
	if !fresh || next.Permission != "read-only" || next.TemplateSource != "project" || next.Effort != "high" || !next.Upgrade {
		t.Fatalf("read-only continuation = %+v, fresh=%v", next, fresh)
	}
	upstreamFinish(t, next, "thread-ro")

	writeControllerTask(t, filepath.Join(ws, ".relayfinch", "tasks"), "explore.yaml", "model: ds-flash\npermission: workspace-write\neffort: low\nupgrade: high\ninput: input\noutput: output\n")
	expectPanic(t, "invalid_task", func() { _, _ = resolveTask(ws, "explore") })
}

func TestControllerTaskNewFormatPresets(t *testing.T) {
	timeoutDB(t)
	user := copyControllerResources(t)
	tasksDir := filepath.Join(user, "tasks")
	writeControllerTask(t, tasksDir, "explore.yaml", controllerTaskYAML("explore", "Read-only exploration", "ds-flash", "low", "high", "Question", "Findings", "Inspect"))
	writeControllerTask(t, tasksDir, "develop.yaml", controllerTaskYAML("develop", "Implementation", "ds-flash", "high", "max", "Goal", "Changes", "Implement"))
	configure(user)
	useWorkspace(t, t.TempDir())

	read, fresh := reserveChoice("new-read", "", "", "explore", "read", "", false, "", nil, "", false, false, false, upstreamLimit{})
	if !fresh || read.Permission != "read-only" || read.Effort != "low" || read.TemplateSource != "user" {
		t.Fatalf("new read task = %+v, fresh=%v", read, fresh)
	}
	upstreamFinish(t, read, "thread-new-read")
	write, fresh := reserveChoice("new-write", "", "", "develop", "write", "", false, "", nil, "", false, false, false, upstreamLimit{})
	if !fresh || write.Permission != "workspace-write" || write.Effort != "high" || write.TemplateSource != "user" {
		t.Fatalf("new write task = %+v, fresh=%v", write, fresh)
	}
	upstreamFinish(t, write, "thread-new-write")
	upgraded, fresh := reserveChoice("new-upgrade", "", "", "develop", "upgrade", "", false, "", nil, "", false, false, true, upstreamLimit{})
	if !fresh || upgraded.Permission != "workspace-write" || upgraded.Effort != "max" || !upgraded.Upgrade {
		t.Fatalf("new upgraded task = %+v, fresh=%v", upgraded, fresh)
	}
}

func TestControllerTaskEffortDedupAndParents(t *testing.T) {
	timeoutDB(t)
	user := copyControllerResources(t)
	configure(user)
	ws := t.TempDir()
	useWorkspace(t, ws)
	writeControllerTask(t, filepath.Join(ws, ".relayfinch", "tasks"), "work.yaml", controllerTaskYAML("work", "Work task", "ds-flash", "low", "high", "input", "output", "step"))

	first, fresh := reserveChoice("first", "", "", "work", "do it", "", false, "", nil, "", false, false, true, upstreamLimit{})
	if !fresh || first.Effort != "high" || !first.Upgrade || first.TemplateSource != "project" || first.Permission != "workspace-write" {
		t.Fatalf("upgraded first task = %+v, fresh=%v", first, fresh)
	}
	replay, fresh := reserveChoice("first", "", "", "work", "do it", "", false, "", nil, "", false, false, true, upstreamLimit{})
	if fresh || replay.ID != first.ID {
		t.Fatalf("exact replay = %+v, fresh=%v", replay, fresh)
	}
	expectPanic(t, "request_conflict", func() {
		reserveChoice("first", "", "", "work", "do it", "", false, "", nil, "", false, false, false, upstreamLimit{})
	})
	if n := timeoutCount(t); n != 1 {
		t.Fatalf("conflicting replay inserted task: %d", n)
	}
	upstreamFinish(t, first, "thread-work")
	child, fresh := reserveChoice("child-default", "thread-work", first.ID, "", "repair", "", false, "", nil, "", false, false, false, upstreamLimit{})
	if !fresh || child.Effort != "low" || child.Upgrade || child.TemplateSource != "project" || child.Permission != "workspace-write" {
		t.Fatalf("default continuation = %+v, fresh=%v", child, fresh)
	}
	expectPanic(t, "request_conflict", func() {
		reserveChoice("child-default", "thread-work", first.ID, "", "repair", "", false, "", nil, "", false, false, true, upstreamLimit{})
	})
	replay, fresh = reserveChoice("child-default", "thread-work", first.ID, "", "repair", "", false, "", nil, "", false, false, false, upstreamLimit{})
	if fresh || replay.ID != child.ID {
		t.Fatalf("child replay = %+v, fresh=%v", replay, fresh)
	}
	expectPanic(t, "invalid_parent", func() {
		reserveChoice("unfinished-parent", "thread-work", child.ID, "", "repair", "", false, "", nil, "", false, false, false, upstreamLimit{})
	})
	expectPanic(t, "not_latest_parent", func() {
		reserveChoice("not-latest", "thread-work", first.ID, "", "repair", "", false, "", nil, "", false, false, false, upstreamLimit{})
	})
	if n := timeoutCount(t); n != 2 {
		t.Fatalf("replay changed task count: %d", n)
	}
	upstreamFinish(t, child, "thread-work")
	upgraded, fresh := reserveChoice("child-upgrade", "thread-work", child.ID, "", "repair", "", false, "", nil, "", false, false, true, upstreamLimit{})
	if !fresh || upgraded.Effort != "high" || !upgraded.Upgrade {
		t.Fatalf("upgraded continuation = %+v, fresh=%v", upgraded, fresh)
	}
	upstreamFinish(t, upgraded, "thread-work")
	expectPanic(t, "invalid_effort", func() {
		reserveChoice("bad-effort", "", "", "work", "do it", "ultra", false, "", nil, "", false, false, false, upstreamLimit{})
	})
	if n := timeoutCount(t); n != 3 {
		t.Fatalf("invalid effort inserted task: %d", n)
	}
}

func TestControllerTaskWorkerPrompt(t *testing.T) {
	oldTasks := tasks
	t.Cleanup(func() { tasks = oldTasks })
	tasks = map[string]preset{
		"sample": {
			Model: "ds-flash", Permission: "workspace-write", Effort: "low", Upgrade: "high",
			Input: "TASK-INPUT-MARKER", Output: "TASK-OUTPUT-MARKER", Description: "TASK-DESCRIPTION-MARKER", Steps: []string{"TASK-STEP-MARKER"},
		},
	}
	x := &task{ID: "sample-task", Template: "sample", Permission: "read-only"}
	prompt := workerPrompt(x, "USER-PROMPT", "linux")
	for _, marker := range []string{"TASK-INPUT-MARKER", "TASK-OUTPUT-MARKER", "TASK-DESCRIPTION-MARKER", "TASK-STEP-MARKER", "Input:"} {
		if strings.Contains(prompt, marker) {
			t.Fatalf("prompt leaked %q: %s", marker, prompt)
		}
	}
	if !strings.HasSuffix(prompt, "\nUSER-PROMPT") || !strings.Contains(prompt, "This delegation is read-only") {
		t.Fatalf("linux prompt = %q", prompt)
	}
	win := workerPrompt(x, "USER-PROMPT", "windows")
	if !strings.Contains(win, "Windows tip") || strings.Contains(win, "TASK-OUTPUT-MARKER") {
		t.Fatalf("windows prompt = %q", win)
	}
	x.Permission = "workspace-write"
	if strings.Contains(workerPrompt(x, "USER-PROMPT", "linux"), "This delegation is read-only") {
		t.Fatal("writable prompt marked read-only")
	}
}

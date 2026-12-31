package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDesktopConsent(t *testing.T) {
	timeoutDB(t)
	oldPortable, oldCheck := portable, offlineHostCheck
	t.Cleanup(func() { portable, offlineHostCheck = oldPortable, oldCheck })
	portable = "yes"
	dir := must(filepath.Abs(t.TempDir()))
	root = filepath.Join(dir, "data")
	exe = filepath.Join(dir, "relayfinch.exe")
	cli = filepath.Join(dir, "codex.exe")
	for _, path := range []string{exe, cli} {
		check(os.WriteFile(path, []byte("fixture"), 0600))
	}
	project := filepath.Join(dir, "项目")
	mkdir(project)
	mkdir(filepath.Join(project, ".git"))
	t.Chdir(project)
	id := localIdentity()
	workspace = id.dir
	checks, prompts := 0, 0
	offlineHostCheck = func() { checks++ }
	accepted := false
	prompt := func(got identity, permission string) bool {
		if got != id || permission != "workspace-write" {
			t.Fatal(got, permission)
		}
		prompts++
		return accepted
	}
	call := func(args ...string) { manageProjectWithPrompt(append([]string{"project-consent"}, args...), prompt) }
	expectPanic(t, "workspace_changed", func() { call("workspace-write", dir) })
	expectPanic(t, "explicit_project_consent_required", func() { call("workspace-write", id.dir, "confirm-opencode-go") })
	expectPanic(t, "explicit_project_consent_required", func() { call("admin", id.dir) })
	if prompts != 0 {
		t.Fatal("invalid request prompted")
	}
	call("workspace-write", id.dir)
	if prompts != 1 || checks != 0 || exists(root) {
		t.Fatal("cancel must not run checks or open ledger")
	}
	accepted = true
	offlineHostCheck = func() { panic("offline_check_failed") }
	expectPanic(t, "offline_check_failed", func() { call("workspace-write", id.dir) })
	if exists(root) {
		t.Fatal("failed check created state")
	}
	offlineHostCheck = func() { checks++ }
	call("workspace-write", id.dir)
	verify := func() projectGrant {
		openDB()
		defer db.Close()
		var n int
		check(db.QueryRow("SELECT count(*) FROM tasks").Scan(&n))
		if n != 0 {
			t.Fatal("consent dispatched a task")
		}
		return projectPermission(db, id)
	}
	grant := verify()
	if grant.Permission != "workspace-write" || grant.Directory != id.dir || checks != 1 || projectChanged(grant) {
		t.Fatal("missing grant")
	}
	manageProjectWithPrompt([]string{"project-consent", "read-only", id.dir}, func(identity, string) bool { return false })
	if verify().Revision != grant.Revision {
		t.Fatal("cancel replaced prior permission")
	}
	offlineHostCheck = func() { mkdir(".codex"); check(os.WriteFile(filepath.Join(".codex", "config.toml"), nil, 0600)) }
	expectPanic(t, "project_configuration_blocked", func() { call("workspace-write", id.dir) })
	if verify().Revision != grant.Revision {
		t.Fatal("unsafe configuration replaced prior permission")
	}
}

func TestDesktopNotice(t *testing.T) {
	id := identity{host: "synthetic-host", uid: "synthetic-user", dir: "C:\\测试目录"}
	text := projectNotice(id, "workspace-write")
	for _, s := range []string{id.host, id.uid, id.dir, model, "OpenCode Go", "读写", "额度", "撤销"} {
		if !strings.Contains(text, s) {
			t.Fatal(s)
		}
	}
	if !strings.Contains(projectNotice(id, "read-only"), "仅查看") {
		t.Fatal("missing read-only notice")
	}
	expectPanic(t, "unsafe_display_path", func() { displayPath("C:\\path\u202e") })
}

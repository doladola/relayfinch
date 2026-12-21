package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPackageLifecycle(t *testing.T) {
	home, src := t.TempDir(), t.TempDir()
	old := exe
	defer func() { exe = old }()
	exe = filepath.Join(src, "bin", "relayfinch")
	for _, sub := range []string{"bin", "resources", "references"} {
		mkdir(filepath.Join(src, sub))
	}
	check(os.WriteFile(exe, []byte("sample"), 0700))
	doc := filepath.Join(src, "SKILL.md")
	check(os.WriteFile(doc, []byte("one"), 0600))
	v1 := changePackage(home, src, "install")["version"]
	hooks := filepath.Join(home, "hooks.json")
	original := `{"hooks":{"PostToolUse":[{"hooks":[]}]},"description":"keep"}`
	check(os.WriteFile(hooks, []byte(original), 0600))
	hookConfig(home, "apply")
	merged := unpack(string(must(os.ReadFile(hooks))))
	entry := sub(merged, "hooks")["PostToolUse"].([]any)[1].(obj)["hooks"].([]any)[0].(obj)
	if strings.HasPrefix(str(entry, "command"), "& \"") != (runtime.GOOS == "windows") {
		t.Fatal("wrong shell invocation")
	}
	if len(sub(merged, "hooks")["PostToolUse"].([]any)) != 2 || merged["description"] != "keep" {
		t.Fatal("existing hooks lost")
	}
	hookConfig(home, "restore")
	if string(must(os.ReadFile(hooks))) != original {
		t.Fatal("restore mismatch")
	}
	check(os.WriteFile(doc, []byte("two"), 0600))
	if changePackage(home, src, "upgrade")["version"] == v1 {
		t.Fatal("no upgrade")
	}
	if changePackage(home, src, "rollback")["version"] != v1 {
		t.Fatal("rollback")
	}
	changePackage(home, src, "uninstall")
	target := filepath.Join(home, "skills", "relayfinch")
	if exists(target) {
		t.Fatal("uninstall")
	}
	if changePackage(home, src, "rollback")["version"] != v1 {
		t.Fatal("restore")
	}
	check(os.WriteFile(filepath.Join(target, "SKILL.md"), []byte("user changes"), 0600))
	defer func() {
		if recover() != "modified_installation" {
			t.Fatal("lost edits")
		}
	}()
	changePackage(home, src, "upgrade")
}

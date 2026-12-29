package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func overrideEnv(overrides map[string]string) []string {
	blocked := map[string]bool{}
	for key := range overrides {
		blocked[strings.ToUpper(key)] = true
	}
	env := []string{}
	for _, item := range os.Environ() {
		key, _, _ := strings.Cut(item, "=")
		if !blocked[strings.ToUpper(key)] {
			env = append(env, item)
		}
	}
	for key, value := range overrides {
		env = append(env, key+"="+value)
	}
	return env
}

func snapshotTree(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	check(filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := filepath.ToSlash(must(filepath.Rel(root, path)))
		if entry.IsDir() {
			files[rel] = "dir"
			return nil
		}
		info := must(entry.Info())
		files[rel] = fmt.Sprintf("%o:%s", info.Mode().Perm(), string(must(os.ReadFile(path))))
		return nil
	}))
	return files
}

func TestLegacyCLICommandsReportMigrationAndPreserveFiles(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	codexHome := filepath.Join(home, ".codex")
	fixture := filepath.Join(root, "fixture")
	tmp := filepath.Join(root, "tmp")
	for _, dir := range []string{home, codexHome, fixture, tmp} {
		mkdir(dir)
	}
	legacy := filepath.Join(codexHome, "skills", "relayfinch")
	files := map[string]string{
		filepath.Join(legacy, "SKILL.md"):                                          "legacy skill\n",
		filepath.Join(legacy, "references", "workflows.md"):                        "legacy reference\n",
		filepath.Join(legacy, "resources", "tasks", "explore.yaml"):                "legacy template\n",
		filepath.Join(legacy, "bin", filepath.Base(must(os.Executable()))):         "legacy binary\n",
		filepath.Join(legacy, "local-change.txt"):                                  "keep local modification\n",
		filepath.Join(codexHome, "relayfinch-backups", "previous"):                 "saved-legacy\n",
		filepath.Join(codexHome, "relayfinch-backups", "saved-legacy", "SKILL.md"): "backup skill\n",
		filepath.Join(home, ".relayfinch", "ledger.sqlite"):                        "synthetic ledger\n",
		filepath.Join(codexHome, "skills", "other", "SKILL.md"):                    "unrelated skill\n",
		filepath.Join(codexHome, "unrelated.txt"):                                  "unrelated file\n",
	}
	for path, body := range files {
		check(os.MkdirAll(filepath.Dir(path), 0700))
		check(os.WriteFile(path, []byte(body), 0600))
	}
	before := snapshotTree(t, root)
	env := overrideEnv(map[string]string{
		"FIXTURE_ROOT":      fixture,
		"FIXTURE_RESOURCES": filepath.Join(root, "missing-resources"),
		"HOME":              home,
		"USERPROFILE":       home,
		"CODEX_HOME":        codexHome,
		"TEMP":              tmp,
		"TMP":               tmp,
		"TMPDIR":            tmp,
		"RELAYFINCH_WORKER": "",
		"DELEGATE_WORKER":   "",
	})
	for _, cmd := range []string{"install", "upgrade", "rollback", "uninstall", "install --yes"} {
		args := strings.Fields(cmd)
		c := exec.Command(must(os.Executable()), args...)
		c.Dir = fixture
		c.Env = env
		var stdout, stderr bytes.Buffer
		c.Stdout, c.Stderr = &stdout, &stderr
		err := c.Run()
		if err == nil {
			t.Fatalf("%s unexpectedly succeeded", cmd)
		}
		if stdout.Len() != 0 {
			t.Fatalf("%s wrote stdout: %q", cmd, stdout.String())
		}
		var report map[string]string
		if json.Unmarshal(stderr.Bytes(), &report) != nil {
			t.Fatalf("%s stderr is not JSON: %q", cmd, stderr.String())
		}
		if report["error"] != "standalone_cli_skill_removed" ||
			!strings.Contains(report["migration"], "plugin") || !strings.Contains(report["migration"], "changed") {
			t.Fatalf("%s migration report = %#v", cmd, report)
		}
	}
	after := snapshotTree(t, root)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("legacy commands modified preserved data\nbefore=%v\nafter=%v", before, after)
	}
}

func TestLegacyHookConfigStillWorks(t *testing.T) {
	home, src := t.TempDir(), t.TempDir()
	oldExe, oldCfg := exe, cfg
	t.Cleanup(func() {
		exe, cfg = oldExe, oldCfg
	})
	cfg.Hook = 1920
	exe = filepath.Join(src, "bin", "relayfinch")
	target := filepath.Join(home, "skills", "relayfinch", "bin", filepath.Base(exe))
	check(os.MkdirAll(filepath.Dir(target), 0700))
	check(os.WriteFile(target, []byte("legacy"), 0700))
	hooks := filepath.Join(home, "hooks.json")
	original := `{"hooks":{"PostToolUse":[{"hooks":[]}]},"description":"keep"}`
	check(os.WriteFile(hooks, []byte(original), 0600))
	hookConfig(home, "plan")
	if string(must(os.ReadFile(hooks))) != original {
		t.Fatal("plan changed hooks")
	}
	hookConfig(home, "apply")
	merged := unpack(string(must(os.ReadFile(hooks))))
	groups := sub(merged, "hooks")["PostToolUse"].([]any)
	entry := groups[1].(obj)["hooks"].([]any)[0].(obj)
	if strings.HasPrefix(str(entry, "command"), "& \"") != (runtime.GOOS == "windows") {
		t.Fatal("wrong shell invocation")
	}
	if len(groups) != 2 || merged["description"] != "keep" || entry["timeout"] != float64(1950) {
		t.Fatal("legacy hook merge mismatch")
	}
	hookConfig(home, "restore")
	if string(must(os.ReadFile(hooks))) != original {
		t.Fatal("restore mismatch")
	}
}

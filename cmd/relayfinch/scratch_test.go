package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func useWorkspace(t *testing.T, dir string) {
	t.Helper()
	old := workspace
	workspace = dir
	t.Cleanup(func() { workspace = old })
}

func configLine(cfg, name string) string {
	for _, line := range strings.Split(cfg, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.HasPrefix(line, name+" = ") {
			return line
		}
	}
	return ""
}

func workerConfigText(t *testing.T, permission, scratch string) string {
	t.Helper()
	home := t.TempDir()
	workerConfig(home, permission, scratch)
	b, err := os.ReadFile(filepath.Join(home, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestScratchIsolation(t *testing.T) {
	ws := t.TempDir()
	useWorkspace(t, ws)
	one := turnScratch("workspace-write", false)
	two := turnScratch("workspace-write", false)
	defer cleanupScratch(one)
	defer cleanupScratch(two)
	if one == "" || two == "" {
		t.Fatal("workspace-write scratch not created")
	}
	if one == two {
		t.Fatal("scratch reused across turns")
	}
	for _, dir := range []string{one, two} {
		if !strings.HasPrefix(filepath.Base(dir), ".relayfinch-tmp-") {
			t.Errorf("bad scratch prefix: %q", dir)
		}
		if !sameDir(filepath.Dir(dir), ws) {
			t.Errorf("scratch outside workspace: %q", dir)
		}
		info, err := os.Stat(filepath.Join(dir, "gocache"))
		if err != nil || !info.IsDir() {
			t.Errorf("missing private build subdir in %q: %v", dir, err)
		}
	}
}

func TestScratchConfig(t *testing.T) {
	ws := t.TempDir()
	useWorkspace(t, ws)
	mod := t.TempDir()
	t.Setenv("GOMODCACHE", mod)
	scratch := turnScratch("workspace-write", false)
	defer cleanupScratch(scratch)
	cfg := workerConfigText(t, "workspace-write", scratch)
	for _, kv := range [][2]string{
		{"TEMP", scratch},
		{"TMP", scratch},
		{"TMPDIR", scratch},
		{"GOTMPDIR", scratch},
		{"GOCACHE", filepath.Join(scratch, "gocache")},
		{"GOMODCACHE", mod},
		{"RELAYFINCH_WORKER", "1"},
	} {
		want := kv[0] + " = " + encode(kv[1])
		if got := configLine(cfg, kv[0]); got != want {
			t.Errorf("%s line = %q, want %q", kv[0], got, want)
		}
	}
	for _, want := range []string{
		"sandbox_mode = \"workspace-write\"",
		"inherit = \"core\"",
		"exclude = [\"*KEY*\", \"*TOKEN*\", \"*SECRET*\", \"*AUTH*\", \"CODEX_HOME\", \"CODEX_SQLITE_HOME\"]",
		"network_access = false",
		"exclude_tmpdir_env_var = true",
		"exclude_slash_tmp = true",
	} {
		if !strings.Contains(cfg, want) {
			t.Errorf("config missing %q", want)
		}
	}
	if strings.Contains(cfg, "writable_roots") {
		t.Error("unexpected extra write roots")
	}
}

func TestScratchConfigTOMLSafe(t *testing.T) {
	home := t.TempDir()
	path := "C:\\tmp\\quote\"and\\slash"
	workerConfig(home, "workspace-write", path)
	b, err := os.ReadFile(filepath.Join(home, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := string(b)
	for _, name := range []string{"TEMP", "TMP", "TMPDIR", "GOTMPDIR"} {
		want := name + " = " + encode(path)
		if got := configLine(cfg, name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	wantCache := "GOCACHE = " + encode(filepath.Join(path, "gocache"))
	if got := configLine(cfg, "GOCACHE"); got != wantCache {
		t.Errorf("GOCACHE = %q, want %q", got, wantCache)
	}
	if got := configLine(cfg, "TEMP"); got != "TEMP = \"C:\\\\tmp\\\\quote\\\"and\\\\slash\"" {
		t.Errorf("TEMP not TOML-escaped: %q", got)
	}
}

func TestGoModCacheForwarding(t *testing.T) {
	base := t.TempDir()
	good := filepath.Join(base, "modcache")
	if err := os.Mkdir(good, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(base, "file")
	if err := os.WriteFile(file, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, value string
		want        bool
	}{
		{"absolute-existing", good, true},
		{"relative", "relative/modcache", false},
		{"missing", filepath.Join(base, "missing"), false},
		{"file", file, false},
		{"unset", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GOMODCACHE", tc.value)
			cfg := workerConfigText(t, "workspace-write", "")
			line := configLine(cfg, "GOMODCACHE")
			if tc.want {
				if line != "GOMODCACHE = "+encode(tc.value) {
					t.Fatalf("GOMODCACHE = %q", line)
				}
			} else if line != "" {
				t.Fatalf("unexpected GOMODCACHE = %q", line)
			}
		})
	}
}

func TestScratchReadOnlyAndRecovery(t *testing.T) {
	ws := t.TempDir()
	useWorkspace(t, ws)
	t.Setenv("GOMODCACHE", "")
	for _, tc := range []struct {
		name, permission string
		recovering       bool
	}{
		{"read-only", "read-only", false},
		{"recovery", "workspace-write", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if dir := turnScratch(tc.permission, tc.recovering); dir != "" {
				cleanupScratch(dir)
				t.Fatalf("created scratch %q", dir)
			}
			cfg := workerConfigText(t, tc.permission, "")
			for _, name := range []string{"TEMP", "TMP", "TMPDIR", "GOTMPDIR", "GOCACHE"} {
				if line := configLine(cfg, name); line != "" {
					t.Errorf("unexpected %s", line)
				}
			}
		})
	}
	entries, err := os.ReadDir(ws)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("workspace modified: %v", entries)
	}
}

func TestScratchCleanup(t *testing.T) {
	ws := t.TempDir()
	useWorkspace(t, ws)
	dir := turnScratch("workspace-write", false)
	if dir == "" {
		t.Fatal("no scratch")
	}
	if err := os.WriteFile(filepath.Join(dir, "file.txt"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "gocache", "cache.txt"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	cleanupScratch(dir)
	if exists(dir) {
		t.Fatalf("scratch not removed: %q", dir)
	}
	cleanupScratch("")
}

func TestWorkerPrompt(t *testing.T) {
	old, had := tasks["develop"]
	defer func() {
		if had {
			tasks["develop"] = old
		} else {
			delete(tasks, "develop")
		}
	}()
	tasks["develop"] = preset{Model: "ds-flash", Permission: "workspace-write", Effort: "high", Upgrade: "max", Input: "Goal and scope", Output: "Describe edits", Description: "Template description", Steps: []string{"Template step"}}
	x := &task{ID: "abc", Template: "develop"}
	linux := workerPrompt(x, "DO-THIS", "linux")
	if strings.Contains(linux, "Goal and scope") || strings.Contains(linux, "Describe edits") || strings.Contains(linux, "Template description") || strings.Contains(linux, "Template step") || !strings.HasSuffix(linux, "\nDO-THIS") || strings.Contains(linux, "Windows tip") {
		t.Errorf("bad linux prompt: %q", linux)
	}
	win := workerPrompt(x, "DO-THIS", "windows")
	for _, want := range []string{"Windows tip", "PowerShell", "Python", "patch", "UTF8", "offline", "\nDO-THIS"} {
		if !strings.Contains(win, want) {
			t.Errorf("windows prompt missing %q: %q", want, win)
		}
	}
}

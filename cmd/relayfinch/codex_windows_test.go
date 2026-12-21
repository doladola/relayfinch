package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFindCodexWindows(t *testing.T) {
	base := physicalWorkspace(t.TempDir())
	work := filepath.Join(base, "project")
	local := filepath.Join(base, "AppData", "Local")
	bin := filepath.Join(local, "OpenAI", "Codex", "bin")
	t.Setenv("USERPROFILE", base)
	t.Setenv("LOCALAPPDATA", local)
	t.Setenv("PATH", "."+string(os.PathListSeparator)+work)
	write := func(dir, name string) string {
		t.Helper()
		check(os.MkdirAll(dir, 0700))
		path := filepath.Join(dir, name)
		check(os.WriteFile(path, []byte("fixture, never execute"), 0600))
		return path
	}
	expect := func(want string) {
		t.Helper()
		if got := findCodex(work); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	write(work, "codex.exe")
	write(filepath.Join(bin, "incomplete"), "codex.cmd")
	write(filepath.Join(bin, "nested", "child"), "codex.exe")
	expect("")
	old := write(filepath.Join(bin, "ffff"), "codex.exe")
	past := time.Now().Add(-time.Hour)
	check(os.Chtimes(old, past, past))
	current := write(filepath.Join(bin, "aaaa"), "codex.exe")
	expect(current)
	t.Setenv("LOCALAPPDATA", "")
	expect(current)
	t.Setenv("LOCALAPPDATA", "relative")
	expect("")
	t.Setenv("LOCALAPPDATA", local)
	expect(write(filepath.Join(base, ".local", "bin"), "codex.exe"))
	explicit := filepath.Join(base, "explicit")
	t.Setenv("PATH", explicit)
	expect(write(explicit, "codex.exe"))
}

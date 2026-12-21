package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectBlockedAtRepositoryBoundary(t *testing.T) {
	for _, name := range []string{"config.toml", "hooks.json"} {
		t.Run(name, func(t *testing.T) {
			base := t.TempDir()
			repo := filepath.Join(base, "repo")
			work := filepath.Join(repo, "src", "app")
			check(os.MkdirAll(work, 0700))
			mkdir(filepath.Join(repo, ".git"))
			writeConfig := func(dir string) {
				mkdir(filepath.Join(dir, ".codex"))
				check(os.WriteFile(filepath.Join(dir, ".codex", name), nil, 0600))
			}
			writeConfig(base)
			if projectBlocked(work) {
				t.Fatal("configuration outside repository blocked nested workspace")
			}
			writeConfig(repo)
			if !projectBlocked(work) {
				t.Fatal("missed configuration at repository root")
			}
			// A linked worktree uses a .git file as its own boundary.
			check(os.WriteFile(filepath.Join(work, ".git"), []byte("gitdir: ../meta"), 0600))
			if projectBlocked(work) {
				t.Fatal("walk continued beyond worktree")
			}
			writeConfig(work)
			if !projectBlocked(work) {
				t.Fatal("missed configuration inside worktree")
			}
		})
	}
}

func TestAllowedPathFiltersWorkspace(t *testing.T) {
	base := must(filepath.EvalSymlinks(t.TempDir()))
	work := filepath.Join(base, "repo")
	bin := filepath.Join(work, "bin")
	sibling := filepath.Join(base, "repo-tools")
	check(os.MkdirAll(bin, 0700))
	mkdir(sibling)
	sep := string(os.PathListSeparator)
	raw := strings.Join([]string{"", ".", "relative", work, sibling, bin, filepath.Join(base, "missing"), base}, sep)
	if got, want := allowedPath(raw, work), sibling+sep+base; got != want {
		t.Fatalf("filtered PATH = %q, want %q", got, want)
	}
}

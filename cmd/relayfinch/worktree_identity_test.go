package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

type worktreeFixture struct {
	root, main, linked, common, gitdir string
}

func worktreeTestRoot(t *testing.T) string {
	t.Helper()
	return physicalWorkspace(must(filepath.EvalSymlinks(t.TempDir())))
}

func writeWorktreeTestFile(t *testing.T, path, body string) {
	t.Helper()
	check(os.WriteFile(path, []byte(body), 0600))
}

func newWorktreeFixture(t *testing.T) worktreeFixture {
	t.Helper()
	f := worktreeFixture{root: worktreeTestRoot(t)}
	f.main = filepath.Join(f.root, "main")
	f.linked = filepath.Join(f.root, "linked")
	f.common = filepath.Join(f.main, ".git")
	f.gitdir = filepath.Join(f.common, "worktrees", "linked")
	mkdir(f.main)
	mkdir(f.common)
	writeWorktreeTestFile(t, filepath.Join(f.common, "HEAD"), "ref: refs/heads/main\n")
	mkdir(filepath.Join(f.common, "objects"))
	mkdir(filepath.Join(f.common, "refs"))
	mkdir(f.linked)
	mkdir(filepath.Join(f.common, "worktrees"))
	mkdir(f.gitdir)
	writeWorktreeTestFile(t, filepath.Join(f.gitdir, "HEAD"), "ref: refs/heads/feature\n")
	writeWorktreeTestFile(t, filepath.Join(f.gitdir, "commondir"), "../..\n")
	writeWorktreeTestFile(t, filepath.Join(f.gitdir, "gitdir"), filepath.Join(f.linked, ".git")+"\n")
	writeWorktreeTestFile(t, filepath.Join(f.linked, ".git"), "gitdir: "+f.gitdir+"\n")
	return f
}

func checkWorktreeID(t *testing.T, name, id string) {
	t.Helper()
	if len(id) != 64 {
		t.Fatalf("%s ID length = %d, want 64", name, len(id))
	}
	for _, c := range id {
		if c < '0' || c > '9' && c < 'a' || c > 'f' {
			t.Fatalf("%s ID is not lowercase hex: %q", name, id)
		}
	}
}

func TestTrustedWorktreeMainAndLinked(t *testing.T) {
	f := newWorktreeFixture(t)
	mainRepo, mainTree, ok := trustedWorktree(f.main)
	if !ok {
		t.Fatal("main worktree rejected")
	}
	checkWorktreeID(t, "repository", mainRepo)
	checkWorktreeID(t, "main tree", mainTree)
	linkedRepo, linkedTree, ok := trustedWorktree(f.linked)
	if !ok {
		t.Fatal("linked worktree rejected")
	}
	checkWorktreeID(t, "linked tree", linkedTree)
	if linkedRepo != mainRepo {
		t.Fatalf("linked repository ID = %q, want %q", linkedRepo, mainRepo)
	}
	if linkedTree == mainTree {
		t.Fatal("linked worktree reused main tree ID")
	}
	againRepo, againTree, ok := trustedWorktree(f.linked)
	if !ok || againRepo != linkedRepo || againTree != linkedTree {
		t.Fatal("trustedWorktree output is not stable")
	}

	other := filepath.Join(f.root, "other")
	mkdir(other)
	otherGit := filepath.Join(other, ".git")
	mkdir(otherGit)
	mkdir(filepath.Join(otherGit, "objects"))
	mkdir(filepath.Join(otherGit, "refs"))
	writeWorktreeTestFile(t, filepath.Join(otherGit, "HEAD"), "ref: refs/heads/main\n")
	otherRepo, otherTree, ok := trustedWorktree(other)
	if !ok {
		t.Fatal("independent main worktree rejected")
	}
	if otherRepo == mainRepo || otherTree == mainTree {
		t.Fatal("independent repository or tree ID collided")
	}
}

func TestTrustedWorktreeRelativeRegistration(t *testing.T) {
	f := newWorktreeFixture(t)
	toGitdir, err := filepath.Rel(f.linked, f.gitdir)
	check(err)
	writeWorktreeTestFile(t, filepath.Join(f.linked, ".git"), "gitdir: "+filepath.ToSlash(toGitdir)+"\n")
	toPointer, err := filepath.Rel(f.gitdir, filepath.Join(f.linked, ".git"))
	check(err)
	writeWorktreeTestFile(t, filepath.Join(f.gitdir, "gitdir"), filepath.ToSlash(toPointer)+"\n")
	mainRepo, _, ok := trustedWorktree(f.main)
	if !ok {
		t.Fatal("main worktree rejected")
	}
	linkedRepo, linkedTree, ok := trustedWorktree(f.linked)
	if !ok || linkedRepo != mainRepo || linkedTree == "" {
		t.Fatalf("relative registration rejected: ok=%v repo=%q tree=%q", ok, linkedRepo, linkedTree)
	}
}

func TestTrustedWorktreeRejectsInvalidLayouts(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*testing.T, worktreeFixture) string
	}{
		{"plain_directory", func(t *testing.T, f worktreeFixture) string {
			dir := filepath.Join(f.root, "plain")
			mkdir(dir)
			return dir
		}},
		{"nested_directory", func(t *testing.T, f worktreeFixture) string {
			dir := filepath.Join(f.main, "src")
			mkdir(dir)
			return dir
		}},
		{"bare_repository", func(t *testing.T, f worktreeFixture) string {
			dir := filepath.Join(f.root, "bare")
			mkdir(dir)
			mkdir(filepath.Join(dir, "objects"))
			mkdir(filepath.Join(dir, "refs"))
			writeWorktreeTestFile(t, filepath.Join(dir, "HEAD"), "ref: refs/heads/main\n")
			return dir
		}},
		{"missing_main_head", func(t *testing.T, f worktreeFixture) string {
			check(os.Remove(filepath.Join(f.common, "HEAD")))
			return f.main
		}},
		{"malformed_linked_head", func(t *testing.T, f worktreeFixture) string {
			writeWorktreeTestFile(t, filepath.Join(f.gitdir, "HEAD"), "not a Git reference\n")
			return f.linked
		}},
		{"empty_main_head", func(t *testing.T, f worktreeFixture) string {
			writeWorktreeTestFile(t, filepath.Join(f.common, "HEAD"), "")
			return f.main
		}},
		{"main_commondir", func(t *testing.T, f worktreeFixture) string {
			writeWorktreeTestFile(t, filepath.Join(f.common, "commondir"), "../..\n")
			return f.main
		}},
		{"missing_objects", func(t *testing.T, f worktreeFixture) string {
			check(os.Remove(filepath.Join(f.common, "objects")))
			return f.main
		}},
		{"missing_refs", func(t *testing.T, f worktreeFixture) string {
			check(os.Remove(filepath.Join(f.common, "refs")))
			return f.main
		}},
		{"missing_linked_pointer", func(t *testing.T, f worktreeFixture) string {
			check(os.Remove(filepath.Join(f.linked, ".git")))
			return f.linked
		}},
		{"missing_linked_registration", func(t *testing.T, f worktreeFixture) string {
			check(os.RemoveAll(f.gitdir))
			return f.linked
		}},
		{"missing_linked_head", func(t *testing.T, f worktreeFixture) string {
			check(os.Remove(filepath.Join(f.gitdir, "HEAD")))
			return f.linked
		}},
		{"empty_linked_head", func(t *testing.T, f worktreeFixture) string {
			writeWorktreeTestFile(t, filepath.Join(f.gitdir, "HEAD"), "\n")
			return f.linked
		}},
		{"missing_gitdir", func(t *testing.T, f worktreeFixture) string {
			check(os.Remove(filepath.Join(f.gitdir, "gitdir")))
			return f.linked
		}},
		{"missing_commondir", func(t *testing.T, f worktreeFixture) string {
			check(os.Remove(filepath.Join(f.gitdir, "commondir")))
			return f.linked
		}},
		{"wrong_gitdir", func(t *testing.T, f worktreeFixture) string {
			writeWorktreeTestFile(t, filepath.Join(f.gitdir, "gitdir"), filepath.Join(f.common, "HEAD")+"\n")
			return f.linked
		}},
		{"wrong_commondir", func(t *testing.T, f worktreeFixture) string {
			writeWorktreeTestFile(t, filepath.Join(f.gitdir, "commondir"), "..\n")
			return f.linked
		}},
		{"fake_admin_directory", func(t *testing.T, f worktreeFixture) string {
			writeWorktreeTestFile(t, filepath.Join(f.linked, ".git"), "gitdir: "+f.common+"\n")
			return f.linked
		}},
		{"submodule_gitfile", func(t *testing.T, f worktreeFixture) string {
			sub := filepath.Join(f.main, "sub")
			mod := filepath.Join(f.common, "modules", "sub")
			check(os.MkdirAll(sub, 0700))
			check(os.MkdirAll(mod, 0700))
			writeWorktreeTestFile(t, filepath.Join(mod, "HEAD"), "ref: refs/heads/main\n")
			writeWorktreeTestFile(t, filepath.Join(mod, "commondir"), "../..\n")
			writeWorktreeTestFile(t, filepath.Join(mod, "gitdir"), filepath.Join(sub, ".git")+"\n")
			writeWorktreeTestFile(t, filepath.Join(sub, ".git"), "gitdir: "+mod+"\n")
			return sub
		}},
		{"deleted_worktree", func(t *testing.T, f worktreeFixture) string {
			check(os.RemoveAll(f.linked))
			return f.linked
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newWorktreeFixture(t)
			dir := tc.mutate(t, f)
			if repo, tree, ok := trustedWorktree(dir); ok {
				t.Fatalf("invalid worktree accepted: repo=%q tree=%q", repo, tree)
			}
		})
	}
}

func TestTrustedWorktreeRejectsLinks(t *testing.T) {
	t.Run("worktree_root_symlink", func(t *testing.T) {
		f := newWorktreeFixture(t)
		alias := filepath.Join(f.root, "alias")
		if err := os.Symlink(f.linked, alias); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		if _, _, ok := trustedWorktree(alias); ok {
			t.Fatal("symlinked worktree accepted")
		}
	})
	t.Run("linked_gitfile_symlink", func(t *testing.T) {
		f := newWorktreeFixture(t)
		real := filepath.Join(f.linked, "real-gitfile")
		data := must(os.ReadFile(filepath.Join(f.linked, ".git")))
		check(os.WriteFile(real, data, 0600))
		check(os.Remove(filepath.Join(f.linked, ".git")))
		if err := os.Symlink(real, filepath.Join(f.linked, ".git")); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		if _, _, ok := trustedWorktree(f.linked); ok {
			t.Fatal("symlinked .git file accepted")
		}
	})
	t.Run("main_git_directory_symlink", func(t *testing.T) {
		f := newWorktreeFixture(t)
		real := filepath.Join(f.main, ".git-real")
		check(os.Rename(f.common, real))
		if err := os.Symlink(real, f.common); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		if _, _, ok := trustedWorktree(f.main); ok {
			t.Fatal("symlinked .git directory accepted")
		}
	})
}

func TestTrustedWorktreeDirectoryReplacement(t *testing.T) {
	t.Run("changes_main_identity", func(t *testing.T) {
		f := newWorktreeFixture(t)
		oldRepo, oldTree, ok := trustedWorktree(f.main)
		if !ok {
			t.Fatal("main worktree rejected")
		}
		backup := filepath.Join(f.root, "main-old")
		check(os.Rename(f.main, backup))
		mkdir(f.main)
		common := filepath.Join(f.main, ".git")
		mkdir(common)
		mkdir(filepath.Join(common, "objects"))
		mkdir(filepath.Join(common, "refs"))
		writeWorktreeTestFile(t, filepath.Join(common, "HEAD"), "ref: refs/heads/main\n")
		repo, tree, ok := trustedWorktree(f.main)
		if !ok {
			t.Fatal("recreated main worktree rejected")
		}
		if repo == oldRepo || tree == oldTree {
			t.Fatalf("recreated main worktree reused IDs: %q/%q", repo, tree)
		}
	})
	t.Run("rejects_old_registration_time", func(t *testing.T) {
		f := newWorktreeFixture(t)
		oldRepo, oldTree, ok := trustedWorktree(f.linked)
		if !ok {
			t.Fatal("linked worktree rejected")
		}
		pointer := must(os.ReadFile(filepath.Join(f.linked, ".git")))
		backup := filepath.Join(f.root, "linked-old")
		check(os.Rename(f.linked, backup))
		check(os.Mkdir(f.linked, 0700))
		check(os.WriteFile(filepath.Join(f.linked, ".git"), pointer, 0600))
		old := time.Now().Add(-24 * time.Hour)
		for _, path := range []string{
			filepath.Join(f.linked, ".git"),
			filepath.Join(f.gitdir, "gitdir"),
			filepath.Join(f.gitdir, "commondir"),
		} {
			check(os.Chtimes(path, old, old))
		}
		node, err := inspectWorktreeNode(f.linked)
		if err != nil {
			t.Fatal(err)
		}
		repo, tree, ok := trustedWorktree(f.linked)
		if node.createdOK {
			if ok {
				t.Fatal("replacement with old registration timestamps accepted")
			}
			return
		}
		if !ok || repo != oldRepo || tree == oldTree {
			t.Fatalf("identity fallback failed: ok=%v repo=%q tree=%q", ok, repo, tree)
		}
	})
	t.Run("changes_tree_identity", func(t *testing.T) {
		f := newWorktreeFixture(t)
		oldRepo, oldTree, ok := trustedWorktree(f.linked)
		if !ok {
			t.Fatal("linked worktree rejected")
		}
		pointer := must(os.ReadFile(filepath.Join(f.linked, ".git")))
		backup := filepath.Join(f.root, "linked-old")
		check(os.Rename(f.linked, backup))
		check(os.Mkdir(f.linked, 0700))
		check(os.WriteFile(filepath.Join(f.linked, ".git"), pointer, 0600))
		future := time.Now().Add(time.Hour)
		for _, path := range []string{
			filepath.Join(f.linked, ".git"),
			filepath.Join(f.gitdir, "gitdir"),
			filepath.Join(f.gitdir, "commondir"),
		} {
			check(os.Chtimes(path, future, future))
		}
		repo, tree, ok := trustedWorktree(f.linked)
		if !ok {
			t.Fatal("replacement with fresh registration rejected")
		}
		if repo != oldRepo || tree == oldTree {
			t.Fatalf("replacement IDs = %q/%q, want repo %q and a new tree ID", repo, tree, oldRepo)
		}
	})
}

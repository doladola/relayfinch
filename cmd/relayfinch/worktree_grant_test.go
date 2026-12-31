package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// Only the fixture creates Git metadata. Production queries do not spawn git.
func consentGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
	hideWindow(cmd)
	cmd.Dir = dir
	for _, k := range []string{"PATH", "SYSTEMROOT", "WINDIR", "TEMP", "TMP", "COMSPEC", "PATHEXT"} {
		if v, ok := os.LookupEnv(k); ok {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_ALLOW_PROTOCOL=file", "GIT_TERMINAL_PROMPT=0", "HOME="+dir, "USERPROFILE="+dir)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture git %s: %v %s", args[0], err, output)
	}
}

func TestWorktreeConsent(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); respond(w, answer) }))
	defer server.Close()
	f := setupPlugin(t, server.URL)
	git := func(args ...string) { consentGit(t, f.work, args...) }
	git("init", "--quiet", "--template=")
	git("commit", "--allow-empty", "-qm", "initial")
	linked := func(name string) *fixture {
		other := *f
		other.work = filepath.Join(filepath.Dir(f.work), name)
		git("worktree", "add", "--detach", other.work, "HEAD")
		return &other
	}
	before := linked("existing tree")
	primary := f.connectMCP()
	defer primary.Close()
	peer := before.connectMCP()
	defer peer.Close()
	probe := func(s *testSession, source, permission string) {
		t.Helper()
		info := s.invoke("probe", obj{}, false)
		if info["project_permission_source"] != source || str(info, "project_permission") != permission || (permission == "") != (info["dispatch_enabled"] == false) || str(info, "effective_permission") != permission {
			t.Fatalf("grant mismatch: %+v", info)
		}
	}
	auth := []string{"project-authorize", "read-only", "confirm-opencode-go"}
	repo := append(auth, "--repository")
	f.run(auth...)
	probe(primary, "directory", "read-only")
	probe(peer, "none", "")
	f.reject("explicit_project_consent_required", "project-authorize", "workspace-write", "--repository")
	before.reject("repository_main_worktree_required", repo...)
	f.run(repo...)
	probe(primary, "directory", "read-only")
	probe(peer, "repository", "read-only")
	later := linked("new-tree")
	other := later.connectMCP()
	defer other.Close()
	probe(other, "repository", "read-only")
	clone := *f
	clone.work = filepath.Join(filepath.Dir(f.work), "clone")
	git("clone", "--no-local", f.work, clone.work)
	independent := clone.connectMCP()
	defer independent.Close()
	probe(independent, "none", "")
	in := dispatchInput{Request: "same", Template: "develop", Prompt: "fixture"}
	peer.invoke("run", in, true)
	independent.invoke("run", in, true)
	if calls.Load() != 0 {
		t.Fatal("rejected operation contacted provider")
	}
	in.Template = "explore"
	result := peer.invoke("run", in, false)
	id := str(result, "task_id")
	if id == "" {
		t.Fatal("missing receipt")
	}
	// Thread ID, request ID and provider are identical; workspace still scopes receipts.
	for _, s := range []*testSession{primary, other} {
		if got := s.invoke("status", statusInput{Request: in.Request}, false); len(got["tasks"].([]any)) != 0 {
			t.Fatal("cross-tree receipt")
		}
	}
	if got := before.wait(id); got.State != "completed" || got.Permission != "read-only" {
		t.Fatalf("inherited task: %s %s", got.State, got.Reason)
	}
	// A replaced directory cannot inherit, even if registration times are refreshed.
	replaced := linked("replacement")
	session := replaced.connectMCP()
	probe(session, "repository", "read-only")
	session.Close()
	// Re-authorize to snapshot this registration too.
	f.run(repo...)
	old := replaced.work + "-old"
	check(os.Rename(replaced.work, old))
	mkdir(replaced.work)
	check(os.WriteFile(filepath.Join(replaced.work, ".git"), must(os.ReadFile(filepath.Join(old, ".git"))), 0600))
	future := time.Now().Add(time.Hour)
	for _, path := range []string{filepath.Join(replaced.work, ".git"), filepath.Join(f.work, ".git", "worktrees", "replacement", "gitdir"), filepath.Join(f.work, ".git", "worktrees", "replacement", "commondir")} {
		check(os.Chtimes(path, future, future))
	}
	swapped := replaced.connectMCP()
	defer swapped.Close()
	probe(swapped, "none", "")
	swapped.invoke("run", in, true)
	before.run("project-revoke")
	probe(peer, "denied", "")
	peer.invoke("run", in, true)
	probe(other, "repository", "read-only")
	// Repository revocation leaves independent grants intact.
	f.run("project-revoke", "--repository")
	probe(other, "none", "")
	probe(primary, "directory", "read-only")
	other.invoke("run", in, true)
	post := linked("after-revoke").connectMCP()
	defer post.Close()
	probe(post, "none", "")
	f.run("project-authorize", "workspace-write", "confirm-opencode-go", "--repository")
	probe(primary, "directory", "read-only")
	probe(peer, "denied", "")
	probe(other, "repository", "workspace-write")
	mkdir(filepath.Join(later.work, ".codex"))
	check(os.WriteFile(filepath.Join(later.work, ".codex", "hooks.json"), []byte("{}"), 0600))
	probe(other, "none", "")
	other.invoke("run", in, true)
	if calls.Load() != 1 {
		t.Fatalf("unexpected provider calls: %d", calls.Load())
	}
}

func TestRepositoryConsentPinAndRevoke(t *testing.T) {
	f := newWorktreeFixture(t)
	t.Chdir(f.linked)
	id := upstreamDB(t)
	repo, tree := repositoryRoot(f.main)
	main := id
	main.dir = f.main
	g := upstreamProject(t, main, "workspace-write", "initial")
	g.HostCheck = "synthetic"
	record := repositoryConsent{Repository: repo, MainTree: tree, Grant: g, Trees: map[string]string{digest(worktreePathKey(f.main)): tree}}
	key := id.repositoryKey(repo)
	setFlag(key, encode(record))
	for _, other := range []identity{{"other", id.uid, id.dir}, {id.host, "other", id.dir}} {
		if projectPermission(db, other).Permission != "" {
			t.Fatal("cross-identity grant")
		}
	}
	inherited := projectPermission(db, id)
	node, err := inspectWorktreeNode(f.linked)
	if err != nil {
		t.Fatal(err)
	}
	if !node.createdOK {
		if inherited.Permission != "" {
			t.Fatal("unverifiable new tree")
		}
		return
	}
	if inherited.source != "repository" || inherited.pinValue == "" || flag(db, inherited.pinKey) != "" {
		t.Fatal("lookup must be read-only")
	}
	revision := inherited.effectiveRevision()
	issue := func(request string, narrow bool) {
		reserveLimited(request, "", "", "develop", "fixture", "", false, revision, nil, "", false, narrow, upstreamLimit{CLI: cli, Permission: "read-only", Issued: now()})
	}
	upstreamReject(t, "write_not_authorized", func() { issue("blocked", false) })
	if flag(db, inherited.pinKey) != "" || upstreamCount(t) != 0 {
		t.Fatal("failed dispatch pinned identity")
	}
	issue("first", true)
	if flag(db, inherited.pinKey) != inherited.pinValue || upstreamCount(t) != 1 {
		t.Fatal("missing pin")
	}
	setFlag(inherited.pinKey, "replaced")
	if projectPermission(db, id).Permission != "" {
		t.Fatal("replacement inherited")
	}
	setFlag(inherited.pinKey, inherited.pinValue)
	setFlag(key, "")
	upstreamReject(t, "project_grant_changed", func() { issue("first", true) })
	upstreamReject(t, "project_grant_changed", func() { issue("next", true) })
	if upstreamCount(t) != 1 {
		t.Fatal("revoked grant dispatched")
	}
}

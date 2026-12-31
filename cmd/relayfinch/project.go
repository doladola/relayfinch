package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Project consent is separate from CLI grants and from per-thread task ownership.
type projectGrant struct {
	source, treeRevision, pinKey, pinValue string

	HostCheck                                                          string `json:",omitempty"`
	Host, User, Directory, Provider, Endpoint, Model, Data, Permission string
	CLI, Binary, Build, Revision                                       string
	Checked                                                            int64
}

const transferScope = "task instructions, workspace content read by Worker, command output and tool results"

func (id identity) projectKey() string {
	return "plugin-project:" + digest([]string{id.host, id.uid, id.dir, provider, endpoint, model, transferScope})
}

func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}

func programHash(path string) string {
	require(filepath.IsAbs(path), "absolute_program_required")
	f := must(os.Open(path))
	defer f.Close()
	require(must(f.Stat()).Mode().IsRegular(), "invalid_program")
	h := sha256.New()
	must(io.Copy(h, f))
	return hex.EncodeToString(h.Sum(nil))
}

func projectBuild(program string) string {
	return digest([]any{pluginVersion, programHash(exe), programHash(program), cfg, tasks})
}

func safeProject(dir string) {
	require(!within(dir, root) && !within(dir, exe) && !within(root, dir), "workspace_overlaps_private_state")
	require(!projectBlocked(dir), "project_configuration_blocked")
}

func projectBlocked(dir string) bool {
	for p := dir; ; p = filepath.Dir(p) {
		// Do not let repository config choose providers, hooks or MCP launchers.
		for _, part := range []string{"config.toml", "hooks.json"} {
			_, err := os.Lstat(filepath.Join(p, ".codex", part))
			if !os.IsNotExist(err) {
				return true
			}
		}
		if exists(filepath.Join(p, ".git")) || filepath.Dir(p) == p {
			break
		}
	}
	return false
}

var offlineHostCheck = func() {
	cmd := exec.Command(exe, "self-check")
	hideWindow(cmd)
	cmd.Env = append(os.Environ(), key+"=")
	var result struct{ Passed bool }
	data, err := cmd.Output()
	require(err == nil && json.Unmarshal(data, &result) == nil && result.Passed, "offline_check_failed")
}

func manageProject(args []string) {
	id := localIdentity()
	require(!within(id.dir, root) && !within(root, id.dir), "workspace_overlaps_private_state")
	switch args[0] {
	case "project-authorize":
		repository := len(args) == 4 && args[3] == "--repository"
		require((len(args) == 3 || repository) && (args[1] == "read-only" || args[1] == "workspace-write") && args[2] == "confirm-opencode-go", "explicit_project_consent_required")
		safeProject(id.dir)
		var repo, tree string
		if repository {
			repo, tree = repositoryRoot(id.dir)
		}
		require(cli != "", "missing_codex")
		program := physicalWorkspace(cli)
		if runtime.GOOS != "windows" {
			program = must(filepath.EvalSymlinks(cli))
		}
		require(!within(id.dir, program), "project_program_blocked")
		build := projectBuild(program)
		offlineHostCheck()
		require(build == projectBuild(program) && localIdentity() == id, "host_changed")
		g := projectGrant{Host: id.host, User: id.uid, Directory: id.dir, Provider: provider, Endpoint: endpoint, Model: model, Data: transferScope, Permission: args[1], CLI: program, Binary: exe, Build: build, Revision: uid(), Checked: now()}
		g.HostCheck = hostCheck(g)
		openDB()
		defer db.Close()
		if repository {
			repoNow, treeNow := repositoryRoot(id.dir)
			require(repo == repoNow && tree == treeNow, "workspace_changed")
			safeProject(id.dir)
			setFlag(id.repositoryKey(repo), encode(repositoryConsent{Repository: repo, MainTree: tree, Trees: registeredTrees(id.dir, repo, tree), Grant: g}))
			printJSON(obj{"scope": "repository", "permission": g.Permission, "workspace": id.dir})
			return
		}
		setFlag(id.projectKey(), encode(g))
		printJSON(g)
	case "project-revoke":
		repository := len(args) == 2 && args[1] == "--repository"
		require(len(args) == 1 || repository, "invalid_arguments")
		key := id.projectKey()
		kind := "directory"
		if repository {
			repo, _, ok := trustedWorktree(id.dir)
			require(ok, "untrusted_worktree")
			key = id.repositoryKey(repo)
			kind = "repository"
		}
		openDB()
		defer db.Close()
		setFlag(key, "")
		printJSON(obj{"scope": kind, "revoked": true, "workspace": id.dir, "in_flight": "not_interrupted"})
	}
}

func verifyProject(q reader, expected string) projectGrant {
	id := localIdentity()
	require(id.dir == workspace, "workspace_changed")
	g := projectPermission(q, id)
	require(g.Permission != "", "project_authorization_required")
	require(expected == "" || expected == g.effectiveRevision(), "project_grant_changed")
	safeProject(id.dir)
	if portable == "yes" {
		require(!projectChanged(g), "project_recheck_required")
	} else if s := loadCore(); s.installed() {
		require(s.Active.program() == exe && managedGrant(g, s), "project_recheck_required")
	} else {
		require(g.Binary == exe && !within(id.dir, g.CLI) && g.Build == projectBuild(g.CLI), "project_recheck_required")
	}
	return g
}

func allowedPath(raw, dir string) string {
	var parts []string
	for _, p := range filepath.SplitList(raw) {
		if !filepath.IsAbs(p) {
			continue
		}
		real, err := filepath.EvalSymlinks(p)
		if err == nil && !within(dir, real) {
			parts = append(parts, real)
		}
	}
	return strings.Join(parts, string(os.PathListSeparator))
}

package main

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
)

// Directory grants stay independent. No record means fallback is possible.
// An empty record is an explicit local revocation, including on older installs.
func projectPermission(q reader, id identity) projectGrant {
	var raw string
	err := q.QueryRow("select value from flags where name=?", id.projectKey()).Scan(&raw)
	if err == sql.ErrNoRows {
		return repositoryPermission(q, id)
	}
	check(err)
	if raw == "" {
		return projectGrant{source: "denied"}
	}
	var g projectGrant
	check(json.Unmarshal([]byte(raw), &g))
	validateGrant(g, id)
	g.source = "directory"
	return g
}

func validateGrant(g projectGrant, id identity) {
	require(g.Host == id.host && g.User == id.uid && g.Directory == id.dir && g.Provider == provider && g.Endpoint == endpoint && g.Model == model && g.Data == transferScope && g.Revision != "" && g.Checked > 0 && (g.Permission == "read-only" || g.Permission == "workspace-write"), "invalid_project_grant")
}

type repositoryConsent struct {
	Repository string
	MainTree   string
	Trees      map[string]string
	Grant      projectGrant
}

func (id identity) repositoryKey(repo string) string {
	return "plugin-repository:" + digest([]string{id.host, id.uid, repo, provider, endpoint, model, transferScope})
}

func repositoryPermission(q reader, id identity) projectGrant {
	// Avoid inspecting untrusted Git metadata on installations with no opt-in.
	var enabled int
	check(q.QueryRow("SELECT EXISTS(SELECT 1 FROM flags WHERE name GLOB 'plugin-repository:*' AND value<>'')").Scan(&enabled))
	if enabled == 0 {
		return projectGrant{}
	}
	repo, tree, ok := trustedWorktree(id.dir)
	if !ok {
		return projectGrant{}
	}
	raw := flag(q, id.repositoryKey(repo))
	if raw == "" {
		return projectGrant{}
	}
	var consent repositoryConsent
	check(json.Unmarshal([]byte(raw), &consent))
	g := consent.Grant
	validateGrant(g, identity{id.host, id.uid, g.Directory})
	mainRepo, mainTree, valid := trustedWorktree(g.Directory)
	if !valid || mainRepo != repo || consent.Repository != repo || mainTree != consent.MainTree || g.HostCheck == "" ||
		within(id.dir, g.CLI) || within(id.dir, exe) || within(root, id.dir) || within(id.dir, root) || projectBlocked(id.dir) {
		return projectGrant{}
	}
	pathKey := digest(worktreePathKey(id.dir))
	pinned := consent.Trees[pathKey]
	if pinned == "" {
		// Trees added later get a pin in the same transaction as their first
		// accepted task. A probe must not create or update any permissions.
		g.pinKey = "plugin-worktree:" + digest([]string{repo, g.Revision, pathKey})
		pinned = flag(q, g.pinKey)
		if pinned == "" {
			node, err := inspectWorktreeNode(id.dir)
			if err != nil || !node.createdOK {
				return projectGrant{}
			}
			g.pinValue = tree
		}
	}
	if pinned != "" && pinned != tree {
		return projectGrant{}
	}
	// Keep the original host proof intact. Task revisions additionally bind the
	// physical worktree, so replacing it invalidates a previously issued limit.
	g.source = "repository"
	g.treeRevision = digest([]string{g.Revision, repo, tree, id.dir})
	return g
}

func (g projectGrant) effectiveRevision() string {
	if g.treeRevision != "" {
		return g.treeRevision
	}
	return g.Revision
}

func repositoryRoot(dir string) (string, string) {
	info, err := os.Lstat(filepath.Join(dir, ".git"))
	require(err == nil && info.IsDir(), "repository_main_worktree_required")
	repo, tree, ok := trustedWorktree(dir)
	require(ok, "untrusted_worktree")
	return repo, tree
}

// Snapshot existing registrations at explicit opt-in. Never run Git, load
// repository config, or trust a path that lacks a matching reverse link.
func registeredTrees(main, repo, tree string) map[string]string {
	pins := map[string]string{digest(worktreePathKey(main)): tree}
	base := filepath.Join(main, ".git", "worktrees")
	entries, err := os.ReadDir(base)
	if os.IsNotExist(err) {
		return pins
	}
	check(err)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(base, entry.Name())
		if _, err := inspectWorktreeNode(dir); err != nil || !worktreeOwned(dir) {
			continue
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			continue
		}
		_, data, ok := worktreeFile(root, dir, "gitdir", worktreeMetaLimit)
		root.Close()
		if !ok {
			continue
		}
		line, ok := worktreeMetaLine(data)
		if !ok {
			continue
		}
		file, ok := resolveWorktreePath(dir, line)
		if !ok || filepath.Base(file) != ".git" {
			continue
		}
		path := filepath.Dir(file)
		key := digest(worktreePathKey(path))
		if r, id, valid := trustedWorktree(path); valid && r == repo {
			pins[key] = id
		} else {
			pins[key] = "unverified"
		}
	}
	return pins
}

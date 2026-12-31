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
	HostCheck                                                          string `json:",omitempty"`
	Host, User, Directory, Provider, Endpoint, Model, Data, Permission string
	CLI, Binary, Build, Revision                                       string
	Checked                                                            int64
}

const transferScope = "task instructions, workspace content read by Worker, command output and tool results"

func (id identity) projectKey() string {
	return "plugin-project:" + digest([]string{id.host, id.uid, id.dir, provider, endpoint, model, transferScope})
}

func projectPermission(q reader, id identity) projectGrant {
	var g projectGrant
	if raw := flag(q, id.projectKey()); raw != "" {
		check(json.Unmarshal([]byte(raw), &g))
		require(g.Host == id.host && g.User == id.uid && g.Directory == id.dir && g.Provider == provider && g.Endpoint == endpoint && g.Model == model && g.Data == transferScope && g.Revision != "" && g.Checked > 0 && (g.Permission == "read-only" || g.Permission == "workspace-write"), "invalid_project_grant")
	}
	return g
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
	manageProjectWithPrompt(args, confirmProject)
}

func manageProjectWithPrompt(args []string, prompt func(identity, string) bool) {
	id := localIdentity()
	require(!within(id.dir, root) && !within(root, id.dir), "workspace_overlaps_private_state")
	switch args[0] {
	case "project-authorize", "project-consent":
		desktop := args[0] == "project-consent"
		require(len(args) == 3 && (args[1] == "read-only" || args[1] == "workspace-write"), "explicit_project_consent_required")
		if desktop {
			require(portable == "yes" && runtime.GOOS == "windows" && args[2] == id.dir && workspace == id.dir, "workspace_changed")
		} else {
			require(args[2] == "confirm-opencode-go", "explicit_project_consent_required")
		}
		safeProject(id.dir)
		require(cli != "", "missing_codex")
		program := physicalWorkspace(cli)
		if runtime.GOOS != "windows" {
			program = must(filepath.EvalSymlinks(cli))
		}
		require(!within(id.dir, program), "project_program_blocked")
		build := projectBuild(program)
		if desktop && !prompt(id, args[1]) {
			printJSON(obj{"granted": false, "permission": args[1]})
			return
		}
		offlineHostCheck()
		require(build == projectBuild(program) && localIdentity() == id, "host_changed")
		safeProject(id.dir)
		g := projectGrant{Host: id.host, User: id.uid, Directory: id.dir, Provider: provider, Endpoint: endpoint, Model: model, Data: transferScope, Permission: args[1], CLI: program, Binary: exe, Build: build, Revision: uid(), Checked: now()}
		g.HostCheck = hostCheck(g)
		openDB()
		defer db.Close()
		setFlag(id.projectKey(), encode(g))
		if desktop {
			printJSON(obj{"granted": true, "permission": g.Permission})
			return
		}
		printJSON(g)
	case "project-revoke":
		require(len(args) == 1, "invalid_arguments")
		openDB()
		defer db.Close()
		setFlag(id.projectKey(), "")
		printJSON(obj{"revoked": true, "workspace": id.dir, "in_flight": "not_interrupted"})
	}
}

func verifyProject(q reader, expected string) projectGrant {
	id := localIdentity()
	require(id.dir == workspace, "workspace_changed")
	g := projectPermission(q, id)
	require(g.Permission != "", "project_authorization_required")
	require(expected == "" || expected == g.Revision, "project_grant_changed")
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

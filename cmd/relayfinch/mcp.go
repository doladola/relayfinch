package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	rdebug "runtime/debug"
	"strings"
	"time"

	"relayfinch"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var pluginVersion = relayfinch.Version()

type identity struct{ host, uid, dir string }

func localIdentity() identity {
	wd, e := os.Getwd()
	require(e == nil, "missing_cwd")
	dir, e := filepath.EvalSymlinks(wd)
	require(e == nil, "invalid_cwd")
	u, e := user.Current()
	require(e == nil, "missing_uid")
	id := identity{must(os.Hostname()), u.Uid, physicalWorkspace(dir)}
	require(id.host != "" && id.uid != "" && filepath.IsAbs(dir), "missing_identity")
	return id
}

func (id identity) scopeFor(thread string) string {
	return digest([]string{id.host, id.uid, thread, id.dir})
}

type connection struct {
	identity
	build         buildIdentity
	home          string
	dispatch      bool
	keySource     string
	serviceOnline bool
	upstream      *upstreamLimit
}

func (c *connection) requestScope(meta mcp.Meta) (string, error) {
	thread, _ := meta["threadId"].(string)
	if thread == "" || strings.TrimSpace(thread) != thread || len(thread) > 128 || strings.ContainsAny(thread, "\r\n\x00") {
		return "", errors.New("missing_or_invalid_thread_id")
	}
	if localIdentity() != c.identity {
		return "", errors.New("host_user_or_workspace_changed")
	}
	// Codex multiplexes threads in one workspace. Never cache the caller.
	return c.scopeFor(thread), nil
}

type statusInput struct {
	Task    string `json:"task_id,omitempty"`
	Request string `json:"request_id,omitempty"`
	Unread  bool   `json:"unread_only,omitempty"`
	Compact bool   `json:"compact,omitempty"`
}
type probeInput struct {
	IncludeTasks bool `json:"include_tasks,omitempty"`
}

func (c *connection) call(ctx context.Context, r *mcp.CallToolRequest, in statusInput) (*mcp.CallToolResult, any, error) {
	return c.readCall(ctx, r, in, false)
}

func (c *connection) readCall(ctx context.Context, r *mcp.CallToolRequest, in statusInput, includeTasks bool) (result *mcp.CallToolResult, output any, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = errors.New("local_identity_or_ledger_error")
			if p == "owner_mismatch" {
				err = errors.New("owner_mismatch")
			}
		}
	}()
	scope, err := c.requestScope(r.Params.Meta)
	if err != nil {
		return nil, nil, err
	}
	switch r.Params.Name {
	case "relayfinch_probe":
		info, err := c.probeInfo(ctx, scope, includeTasks)
		return nil, info, err
	case "relayfinch_status":
		snapshot, err := scopedSnapshot(ctx, c.home, scope, in)
		return nil, snapshot, err
	default:
		return nil, nil, errors.New("unknown_tool")
	}
}

func (c *connection) probeInfo(ctx context.Context, scope string, includeTasks bool) (obj, error) {
	info := obj{
		"host": c.host, "platform": runtime.GOOS + "/" + runtime.GOARCH,
		"uid": c.uid, "workspace": c.dir, "scope": scope, "version": pluginVersion,
		"key_present": os.Getenv(key) != "", "self_check": "unknown", "dispatch_enabled": false,
		"cli_on_path": findCodex(c.dir) != "", "socket_length_ok": len(filepath.Join(c.home, "run", "12345678901234")) < 104,
		"project_configuration_blocked": projectBlocked(c.dir),
	}
	info["dispatch_tools"] = c.dispatch
	if c.keySource != "" {
		info["key_source"] = c.keySource
		info["service_online"] = c.serviceOnline
	}
	info["build"] = c.build
	if root != "" && exists(corePath("state.json")) {
		info["core"] = coreStatus()
	}
	if c.dispatch {
		if portable == "yes" {
			info["upstream_permission"] = "unverified"
			if c.upstream != nil && c.upstream.valid(now()) {
				info["upstream_permission"] = c.upstream.Permission
			}
		}
		c.describeGrant(ctx, info, scope)
		if info["upstream_permission"] == "unverified" {
			info["dispatch_enabled"] = false
		}
	}
	if includeTasks {
		guides, err := taskGuides(c.dir)
		if err != nil {
			return nil, err
		}
		info["tasks"] = guides
	}
	return info, nil
}

func serveMCP(dispatch bool) error {
	home, e := os.UserHomeDir()
	require(e == nil, "missing_home")
	require(filepath.IsAbs(home), "invalid_home")
	if root == "" {
		root = filepath.Join(home, ".relayfinch")
	}
	c := &connection{identity: localIdentity(), home: root, dispatch: dispatch}
	// A portable launcher can use the installation directory as cwd.
	// Never present its shared cache as the caller's project.
	install := filepath.Dir(filepath.Dir(must(os.Executable())))
	require(!sameDir(install, c.dir), "plugin_root_is_not_workspace")
	s := c.readServer()
	if dispatch {
		exe = must(os.Executable())
		prepareResources(exe)
		c.addDispatch(s)
	}
	return s.Run(context.Background(), &mcp.StdioTransport{})
}

func runningBuild() buildIdentity {
	// Capture once, before a later installation can replace the executable path.
	bi, _ := rdebug.ReadBuildInfo()
	return identifyBuild(bi, must(os.Executable()))
}

func (c *connection) readServer() *mcp.Server {
	c.build = runningBuild()
	s := mcp.NewServer(&mcp.Implementation{Name: "relayfinch", Version: pluginVersion}, nil)
	tool := func(name, description string) *mcp.Tool {
		return &mcp.Tool{Name: name, Description: description, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: new(bool), DestructiveHint: new(bool)}}
	}
	mcp.AddTool(s, tool("relayfinch_probe", "Inspect execution host, workspace, dispatch readiness and scope. Set include_tasks=true to read available Task guidance."), func(ctx context.Context, r *mcp.CallToolRequest, in probeInput) (*mcp.CallToolResult, any, error) {
		return c.readCall(ctx, r, statusInput{}, in.IncludeTasks)
	})
	mcp.AddTool(s, tool("relayfinch_status", "Read up to 50 tasks, filter unread, or look up one task_id or request_id with untrusted summary and execution evidence; compact=true omits evidence from individual detail."), c.call)
	return s
}

// The legacy ledger uses rollback journals. Never recover a hot journal or
// open WAL shared memory here. Keep SQLite locking enabled for live readers.
func snapshotDB(dir string) (*sql.DB, error) {
	path := filepath.Join(dir, "ledger.sqlite")
	for _, p := range []string{dir, path} {
		f, err := os.Lstat(p)
		if os.IsNotExist(err) {
			return nil, nil
		}
		if err != nil || (p == dir && !f.IsDir()) || (p == path && !f.Mode().IsRegular()) {
			return nil, errors.New("unsafe_or_inaccessible_ledger")
		}
		checkOwner(p)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(path + suffix); !os.IsNotExist(err) {
			return nil, errors.New("ledger_busy_or_requires_recovery")
		}
	}
	// SQLite file-format bytes 18 and 19 are both 1 for rollback mode.
	f := must(os.Open(path))
	defer f.Close()
	var format [2]byte
	if _, err := f.ReadAt(format[:], 18); err != nil || format != [2]byte{1, 1} {
		return nil, errors.New("unsupported_ledger_format")
	}
	u := url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(path), "/"), RawQuery: "mode=ro&_pragma=query_only(1)"}
	return sql.Open("sqlite", u.String())
}

func describeActivity(tx *sql.Tx, dir, scope string, info obj) {
	defer func() { _ = recover() }()
	var active, workspaceActive, workspaceWrite, scopeActive int
	workspaceKey := digest(dir)
	check(tx.QueryRow(`SELECT count(*),
		coalesce(sum(CASE WHEN json_extract(data,'$.WorkspaceKey')=? THEN 1 ELSE 0 END),0),
		coalesce(sum(CASE WHEN json_extract(data,'$.WorkspaceKey')=? AND json_extract(data,'$.Permission')='workspace-write' THEN 1 ELSE 0 END),0),
		coalesce(sum(CASE WHEN scope=? THEN 1 ELSE 0 END),0)
		FROM tasks WHERE active=1`, workspaceKey, workspaceKey, scope).Scan(&active, &workspaceActive, &workspaceWrite, &scopeActive))
	info["active_tasks"] = active
	info["capacity_full"] = active >= cfg.Max
	info["workspace_active"] = workspaceActive
	info["workspace_write_active"] = workspaceWrite
	info["scope_active"] = scopeActive
}

func (c *connection) describeGrant(ctx context.Context, info obj, scope string) {
	info["project_permission_source"] = "none"
	conn, err := snapshotDB(c.home)
	check(err)
	if conn == nil {
		return
	}
	defer conn.Close()
	tx := must(conn.BeginTx(ctx, nil))
	defer tx.Rollback()
	describeActivity(tx, c.dir, scope, info)
	paused := flag(tx, "disabled") != "" || flag(tx, "pause") != ""
	g := projectPermission(tx, c.identity)
	if g.source != "" {
		info["project_permission_source"] = g.source
	}
	if portable == "yes" && g.Permission != "" && (c.upstream == nil || g.CLI != c.upstream.CLI) {
		info["upstream_permission"] = "unverified"
	}
	if g.Permission == "" {
		info["paused"] = paused
		info["dispatch_enabled"] = false
		return
	}
	info["project_permission"] = g.Permission
	info["provider"] = provider
	info["data_scope"] = transferScope
	info["checked_at"] = g.Checked
	changed := projectChanged(g)
	info["project_changed"] = changed
	info["self_check"] = "passed"
	if changed {
		info["self_check"] = "stale"
	}
	info["paused"] = paused
	info["dispatch_enabled"] = !changed && info["key_present"] == true && !paused && info["socket_length_ok"] == true && !projectBlocked(c.dir)
	if info["dispatch_enabled"] == true && info["upstream_permission"] != "unverified" {
		permission := g.Permission
		if info["upstream_permission"] == "read-only" {
			permission = "read-only"
		}
		info["effective_permission"] = permission
	}
}

func projectChanged(g projectGrant) (changed bool) {
	if g.CLI == "" {
		return true
	}
	defer func() {
		if recover() != nil {
			changed = true
		}
	}()
	if portable == "yes" {
		return g.HostCheck == "" || within(g.Directory, g.CLI) || hostCheck(g) != g.HostCheck
	}
	if root != "" {
		if s := loadCore(); s.installed() {
			return !managedGrant(g, s)
		}
	}
	return g.Binary != exe || g.Build != projectBuild(g.CLI)
}

func readSnapshot(ctx context.Context, dir, scope string) (obj, error) {
	return scopedSnapshot(ctx, dir, scope, statusInput{})
}

func executionSummary(evidence []obj) obj {
	commands, succeeded, failed, fileChanges := 0, 0, 0, 0
	for _, e := range evidence {
		switch e["type"] {
		case "commandExecution":
			commands++
			exit, known := e["exit"].(float64)
			if e["status"] == "completed" && known && exit == 0 {
				succeeded++
			}
			if e["status"] == "failed" || (known && exit != 0) {
				failed++
			}
			fileChanges += evidenceFileChanges(e)
		case "fileChange":
			fileChanges++
		}
	}
	return obj{"commands": commands, "succeeded": succeeded, "failed": failed, "file_changes": fileChanges}
}

func evidenceFileChanges(e obj) int {
	switch n := e["file_changes"].(type) {
	case int:
		if n > 0 {
			return n
		}
	case int64:
		if n > 0 && n <= 1<<30 {
			return int(n)
		}
	case float64:
		if n >= 1 && n <= 1<<30 && n == float64(int(n)) {
			return int(n)
		}
	}
	return 0
}

func scopedSnapshot(ctx context.Context, dir, scope string, in statusInput) (obj, error) {
	if in.Task != "" && in.Request != "" || len(in.Task) > 128 || len(in.Request) > 128 {
		return nil, errors.New("invalid_selector")
	}
	tasks := []obj{}
	out := obj{"ledger": "absent", "possibly_stale": true, "tasks": tasks, "unread": 0}
	conn, err := snapshotDB(dir)
	if err != nil || conn == nil {
		return out, err
	}
	defer conn.Close()
	tx := must(conn.BeginTx(ctx, nil))
	defer tx.Rollback()
	var version, unread int
	check(tx.QueryRowContext(ctx, "pragma user_version").Scan(&version))
	if version != 1 {
		return nil, errors.New("unsupported_ledger_version")
	}
	check(tx.QueryRowContext(ctx, "SELECT count(*) FROM events e JOIN tasks t ON t.id=e.task WHERE t.scope=? AND e.ack IS NULL", scope).Scan(&unread))
	query := `SELECT t.id,t.data,e.id FROM tasks t LEFT JOIN events e ON e.task=t.id AND e.ack IS NULL WHERE t.scope=?`
	args := []any{scope}
	if in.Task != "" {
		query += " AND t.id=?"
		args = append(args, in.Task)
	}
	if in.Request != "" {
		query += " AND t.request=?"
		args = append(args, in.Request)
	}
	if in.Unread {
		query += " AND e.id IS NOT NULL"
	}
	rows := must(tx.QueryContext(ctx, query+" ORDER BY t.rowid DESC LIMIT 51", args...))
	defer rows.Close()
	for rows.Next() {
		var id, data string
		var event sql.NullString
		check(rows.Scan(&id, &data, &event))
		var t task
		check(json.Unmarshal([]byte(data), &t))
		row := obj{"task_id": id, "state": t.State, "phase": t.Phase, "unread_event": event.String}
		if t.State == "running" && t.Finished == 0 && len(t.ApprovalNotices) > 0 {
			var pending []approvalNotice
			at := time.Now().UnixMilli()
			for _, notice := range t.ApprovalNotices {
				if notice.DeadlineMS > at {
					pending = append(pending, notice)
				}
			}
			if len(pending) > 0 {
				row["pending_approvals"] = pending
			}
		}
		if in.Task != "" || in.Request != "" {
			if t.DebugMode != "" {
				row["debug"] = t.DebugMode
				row["debug_failed"] = t.DebugFailed
			}
			row["finished"] = t.Finished > 0
			row["template"] = t.Template
			row["model"] = t.Model
			row["effort"] = t.Effort
			row["upgrade"] = t.Upgrade
			if t.TemplateSource != "" {
				row["template_source"] = t.TemplateSource
			}
			row["permission"] = t.Permission
			row["activity"] = t.Activity
			row["reason"] = t.Reason
			row["delivery"] = t.Delivery
			row["untrusted_summary"] = t.Summary
			row["usage"] = t.Usage
			if !in.Compact {
				row["evidence"] = t.Evidence
			}
			row["execution_summary"] = executionSummary(t.Evidence)
			if t.Timing != nil {
				row["phase_timing"] = t.Timing
			}
			if t.FirstWriteSeconds != nil {
				row["first_write_seconds"] = *t.FirstWriteSeconds
			}
			if t.WrapUpStage != 0 {
				row["wrap_up_stage"] = t.WrapUpStage
			}
			if t.Created > 0 && t.Finished >= t.Created {
				row["duration_seconds"] = t.Finished - t.Created
			}
		}
		tasks = append(tasks, row)
	}
	check(rows.Err())
	out["ledger"] = "present"
	out["unread"] = unread
	out["truncated"] = len(tasks) > 50
	out["tasks"] = tasks[:min(len(tasks), 50)]
	return out, nil
}

package main

import (
	"crypto/rand"
	"database/sql"
	"encoding/json"
	_ "modernc.org/sqlite"
	"os"
	"path/filepath"
	"time"
)

var db *sql.DB
var root, workspace, scope, cli, exe string

const maxTaskTimeoutSeconds = 3600

func validExplicitTimeout(seconds int) bool {
	return seconds == 1800 || seconds == maxTaskTimeoutSeconds
}

type task struct {
	approvals                                                                            *pendingApprovals
	ApprovalNotices                                                                      []approvalNotice `json:",omitempty"`
	DebugMode                                                                            string           `json:",omitempty"`
	DebugFailed                                                                          bool             `json:",omitempty"`
	trace                                                                                *debugTrace
	UpstreamIssued                                                                       int64  `json:",omitempty"`
	Project                                                                              string `json:",omitempty"`
	WorkspaceKey                                                                         string `json:",omitempty"`
	ID, Request, Parent, Home, Thread, Turn, Model, Effort, Permission, Template, Config string
	TemplateSource                                                                       string `json:",omitempty"`
	Upgrade                                                                              bool   `json:",omitempty"`
	State, Phase, Reason, Delivery, Summary                                              string
	Baseline, Cumulative                                                                 obj
	Usage                                                                                obj
	Evidence                                                                             []obj
	Timing                                                                               *phaseTiming `json:",omitempty"`
	FirstWriteSeconds                                                                    *int64       `json:",omitempty"`
	WrapUpStage                                                                          int          `json:",omitempty"`
	Created, Finished, Deadline                                                          int64
	PID, Server                                                                          int
	Birth, ServerBirth, Socket                                                           string
	Activity                                                                             string `json:",omitempty"`
	LastActivity                                                                         int64  `json:",omitempty"`
}

func uid() string { return rand.Text()[:20] }
func now() int64  { return time.Now().Unix() }
func mkdir(path string) {
	if e := os.Mkdir(path, 0700); e != nil && !os.IsExist(e) {
		panic(e)
	}
	require(must(os.Lstat(path)).IsDir(), "unsafe_directory")
}
func openDB() {
	mkdir(root)
	private(root)
	for _, s := range []string{"homes", "run", "deliveries"} {
		mkdir(filepath.Join(root, s))
	}
	private(filepath.Join(root, "run"))
	db = must(sql.Open("sqlite", filepath.Join(root, "ledger.sqlite")+"?_pragma=busy_timeout(5000)&_txlock=immediate"))
	db.SetMaxOpenConns(1)
	var version int
	check(db.QueryRow("pragma user_version").Scan(&version))
	require(version <= 1, "ledger_version")
	if version == 0 {
		must(db.Exec(`
 CREATE TABLE IF NOT EXISTS tasks(id TEXT PRIMARY KEY,scope TEXT,request TEXT,digest TEXT,home TEXT,active INTEGER,data TEXT,beat INTEGER,UNIQUE(scope,request));
 CREATE UNIQUE INDEX IF NOT EXISTS occupied ON tasks(home) WHERE active=1;
 CREATE TABLE IF NOT EXISTS events(id TEXT PRIMARY KEY,task TEXT UNIQUE,ack INTEGER);
 CREATE TABLE IF NOT EXISTS controls(task TEXT PRIMARY KEY,action TEXT,body TEXT);
 CREATE TABLE IF NOT EXISTS flags(name TEXT PRIMARY KEY,value TEXT);
 CREATE TABLE IF NOT EXISTS reviews(task TEXT PRIMARY KEY,result TEXT,note TEXT);
 PRAGMA user_version=1;`))
	}
}

type reader interface{ QueryRow(string, ...any) *sql.Row }

func find(q reader, where string, arg string) *task {
	var s string
	e := q.QueryRow("SELECT data FROM tasks WHERE scope=? AND "+where+" ORDER BY rowid DESC LIMIT 1", scope, arg).Scan(&s)
	if e == sql.ErrNoRows {
		return nil
	}
	check(e)
	var t task
	check(json.Unmarshal([]byte(s), &t))
	return &t
}
func get(id string) *task { t := find(db, "id=?", id); require(t != nil, "task_not_found"); return t }
func flag(q reader, k string) string {
	var v string
	e := q.QueryRow("select value from flags where name=?", k).Scan(&v)
	if e != sql.ErrNoRows {
		check(e)
	}
	return v
}
func setFlag(k, v string) { must(db.Exec("insert or replace into flags values(?,?)", k, v)) }
func reserve(req, thread, parent, name, prompt, effort string, write bool) (*task, bool) {
	return reserveTask(req, thread, parent, name, prompt, effort, write, "")
}
func reserveTask(req, thread, parent, name, prompt, effort string, write bool, revision string) (*task, bool) {
	return reserveWithTimeout(req, thread, parent, name, prompt, effort, write, revision, nil)
}
func reserveWithTimeout(req, thread, parent, name, prompt, effort string, write bool, revision string, timeoutSeconds *int) (*task, bool) {
	return reserveDebug(req, thread, parent, name, prompt, effort, write, revision, timeoutSeconds, "", false)
}
func reserveDebug(req, thread, parent, name, prompt, effort string, write bool, revision string, timeoutSeconds *int, mode string, confirm bool) (*task, bool) {
	return reserveDebugUpgrade(req, thread, parent, name, prompt, effort, write, revision, timeoutSeconds, mode, confirm, false)
}
func reserveDebugUpgrade(req, thread, parent, name, prompt, effort string, write bool, revision string, timeoutSeconds *int, mode string, confirm, upgrade bool) (*task, bool) {
	return reserveChoice(req, thread, parent, name, prompt, effort, write, revision, timeoutSeconds, mode, confirm, false, upgrade, upstreamLimit{})
}
func reserveLimited(req, thread, parent, name, prompt, effort string, write bool, revision string, timeoutSeconds *int, mode string, confirm, readOnly bool, limit upstreamLimit) (*task, bool) {
	return reserveChoice(req, thread, parent, name, prompt, effort, write, revision, timeoutSeconds, mode, confirm, readOnly, false, limit)
}
func reserveChoice(req, thread, parent, name, prompt, effort string, write bool, revision string, timeoutSeconds *int, mode string, confirm, readOnly, upgrade bool, limit upstreamLimit) (*task, bool) {
	if root != "" && exists(corePath("state.json")) {
		reservation := coreLock("reservation", 5*time.Second)
		require(reservation != nil, "core_busy_not_accepted")
		defer reservation.Close()
		s := loadCore()
		require(!s.Trying && (!s.installed() || s.Active.verified() == exe), "core_transition_not_accepted")
	}
	if mode == "off" {
		mode = ""
	}
	require((mode == "" || mode == "basic" || mode == "full") && confirm == (mode == "full"), "invalid_debug")
	require(req != "" && len(req) <= 128 && prompt != "", "request_and_prompt_required")
	if timeoutSeconds != nil {
		require(validExplicitTimeout(*timeoutSeconds), "invalid_timeout")
	}
	// Omit the default timeout so requests accepted by older versions keep
	// their original digest; only an explicit override changes deduplication.
	identity := []any{thread, parent, name, prompt, effort, write}
	if timeoutSeconds != nil && *timeoutSeconds != cfg.Timeout {
		identity = append(identity, *timeoutSeconds)
	}
	if mode != "" {
		identity = append(identity, mode)
	}
	if readOnly {
		identity = append(identity, "read-only")
	}
	if upgrade {
		identity = append(identity, "upgrade")
	}
	hash := digest(identity)
	tx := must(db.Begin())
	defer tx.Rollback()
	if old := find(tx, "request=?", req); old != nil {
		require((old.Project != "") == (revision != ""), "request_conflict")
		if old.Project != "" {
			require(old.Project == revision, "project_grant_changed")
			current := projectPermission(tx, localIdentity())
			require(current.effectiveRevision() == revision, "project_grant_changed")
			if limit.Issued != 0 {
				limit.check(current, now())
				require(old.Permission == "read-only" || limit.Permission == "workspace-write", "write_not_authorized")
			}
		}
		var d string
		check(tx.QueryRow("select digest from tasks where id=?", old.ID).Scan(&d))
		require(hash == d, "request_conflict")
		if timeoutSeconds != nil {
			require(old.Template == "develop", "invalid_timeout")
		}
		return old, false
	}
	require(flag(tx, "disabled") == "" && flag(tx, "pause") == "", "dispatch_paused")
	if limit := readLimits(tx).Daily; limit > 0 {
		require(dailyTokens(tx) < limit, "daily_budget_exhausted")
	}
	grant := flag(tx, "grant:"+scope)
	if revision != "" {
		current := projectPermission(tx, localIdentity())
		require(current.effectiveRevision() == revision, "project_grant_changed")
		if current.pinValue != "" {
			must(tx.Exec("insert into flags(name,value) values(?,?)", current.pinKey, current.pinValue))
		}
		grant = current.Permission
		if limit.Issued != 0 {
			limit.check(current, now())
			if limit.Permission == "read-only" {
				grant = "read-only"
			}
		}
	}
	require(grant != "", "authorization_required")
	require(os.Getenv(key) != "", "missing_key")
	require(cli != "", "missing_codex")
	created := now()
	t := &task{ID: uid(), Home: uid(), Thread: thread, Request: req, Parent: parent, State: "pending", Phase: "unsent", Model: model, Created: created}
	t.Project = revision
	t.UpstreamIssued = limit.Issued
	t.WorkspaceKey = digest(workspace)
	if thread != "" {
		old := find(tx, "json_extract(data,'$.Thread')=?", thread)
		require(old != nil && flag(tx, "retired:"+old.Home) == "", "thread_not_found")
		require((old.Project != "") == (revision != ""), "thread_origin_mismatch")
		if old.Project != "" {
			require(old.Project == revision, "project_grant_changed")
		}
		t.Home = old.Home
		t.Baseline = old.Cumulative
		name = old.Template
		t.Permission = old.Permission
		if parent != "" {
			require(parent == old.ID, "not_latest_parent")
			for i, id := 0, parent; id != ""; i++ {
				prev := find(tx, "id=?", id)
				require(prev != nil && prev.Home == old.Home && prev.Finished != 0, "invalid_parent")
				require(i < cfg.Repairs, "repair_limit")
				id = prev.Parent
			}
		}
	} else {
		require(parent == "", "invalid_parent")
	}
	def, ok := resolveTask(workspace, name)
	require(ok, "unknown_task")
	p := def.preset
	require(p.Model == cfg.Default && validEffort(p.Effort) && validEffort(p.Upgrade) && effortRank(p.Upgrade) >= effortRank(p.Effort), "invalid_task")
	if write {
		require(name == "", "template_permission")
		p.Permission = "workspace-write"
	}
	templatePermission := p.Permission
	if t.Permission != "" {
		switch {
		case write:
			require(p.Permission == t.Permission, "permission_mismatch")
		case name == "":
			p.Permission = t.Permission
		case t.Permission == "read-only":
			p.Permission = "read-only"
		case p.Permission == "":
			p.Permission = t.Permission
		case p.Permission == "read-only":
			// Keep the template's stricter permission.
		default:
			require(p.Permission == t.Permission, "permission_mismatch")
		}
	}
	if readOnly {
		p.Permission = "read-only"
	}
	if p.Permission == "" {
		if grant == "workspace-write" {
			p.Permission = "workspace-write"
		} else {
			p.Permission = "read-only"
		}
	}
	require(grant == "workspace-write" || p.Permission == "read-only", "write_not_authorized")
	if effort == "" {
		if upgrade {
			effort = p.Upgrade
		} else {
			effort = p.Effort
		}
	} else {
		require(!upgrade, "invalid_effort")
	}
	require(validEffort(effort), "invalid_effort")
	t.Permission = p.Permission
	t.Upgrade = upgrade
	t.TemplateSource = def.Source
	t.DebugMode = mode
	t.Template = name
	t.Effort = effort
	if timeoutSeconds != nil {
		require(name == "develop" && templatePermission == "workspace-write", "invalid_timeout")
		t.Deadline = created + int64(*timeoutSeconds)
	} else {
		t.Deadline = created + int64(cfg.Timeout)
	}
	t.Config = digest([]any{cfg, p, model, baseURL})
	var count, busy int
	check(tx.QueryRow("select count(*),count(case when home=? then 1 end) from tasks where active=1", t.Home).Scan(&count, &busy))
	require(busy == 0, "thread_busy")
	require(count < cfg.Max, "busy")
	if count > 0 {
		var conflict int
		check(tx.QueryRow(`SELECT count(*) FROM tasks WHERE active=1 AND json_extract(data,'$.WorkspaceKey')=?
			AND (?='workspace-write' OR json_extract(data,'$.Permission')='workspace-write')
			AND (?<>'' OR json_extract(data,'$.Project') IS NOT NULL)`, t.WorkspaceKey, t.Permission, revision).Scan(&conflict))
		require(conflict == 0, "workspace_busy")
	}
	must(tx.Exec("insert into tasks values(?,?,?,?,?,1,?,?)", t.ID, scope, req, hash, t.Home, encode(t), now()))
	check(tx.Commit())
	return t, true
}
func (t *task) usage(total obj) {
	t.Cumulative = total
	t.Usage = nil
	if t.Baseline == nil && t.Thread != "" && flag(db, "used:"+t.Home) != "" {
		return
	}
	for k, v := range total {
		n, ok := v.(float64)
		if !ok {
			continue
		}
		if t.Baseline != nil {
			b, ok := t.Baseline[k].(float64)
			if !ok || b > n {
				continue
			}
			n -= b
		}
		if t.Usage == nil {
			t.Usage = obj{}
		}
		t.Usage[k] = n
	}
}
func (t *task) save(final bool) {
	// Publish only a redacted snapshot on the normal heartbeat. A restored
	// task never recreates a live approval from the ledger.
	t.ApprovalNotices = nil
	if !final && t.State == "running" && t.approvals != nil {
		for _, view := range t.approvals.List(scope) {
			if view.Binding.Task == t.ID {
				t.ApprovalNotices = append(t.ApprovalNotices, approvalNotice{ID: digest(view.Binding), DeadlineMS: view.Deadline.UnixMilli()})
			}
		}
	}
	tx := must(db.Begin())
	defer tx.Rollback()
	if final {
		t.Finished = now()
		must(tx.Exec("insert or replace into flags values(?,?)", "used:"+t.Home, "1"))
	}
	n := must(must(tx.Exec("update tasks set data=?,beat=?,active=? where id=? and scope=? and active=1 and json_extract(data,'$.PID')=?", encode(t), now(), !final, t.ID, scope, t.PID)).RowsAffected())
	require(n == 1, "lost_ownership")
	if final || t.State == "uncertain" {
		must(tx.Exec("insert or ignore into events(id,task) values(?,?)", uid(), t.ID))
		if final {
			must(tx.Exec("update events set ack=null where task=?", t.ID))
			must(tx.Exec("delete from controls where task=?", t.ID))
		}
	}
	check(tx.Commit())
}
func list(unread bool) []obj {
	q := "select data,coalesce(events.id,''),coalesce(reviews.result,''),coalesce(reviews.note,'') from tasks left join events on events.task=tasks.id left join reviews on reviews.task=tasks.id where scope=?"
	if unread {
		q += " and events.id is not null and ack is null"
	}
	rows := must(db.Query(q+" order by tasks.rowid", scope))
	defer rows.Close()
	out := []obj{}
	for rows.Next() {
		var s, event, result, note string
		check(rows.Scan(&s, &event, &result, &note))
		m := unpack(s)
		m["Event"] = event
		m["Review"] = result
		m["Note"] = note
		for _, k := range []string{"Socket", "ServerBirth", "Birth", "PID", "Server", "Baseline", "Cumulative", "Evidence", "Timing", "Config"} {
			delete(m, k)
		}
		out = append(out, m)
	}
	check(rows.Err())
	return out
}

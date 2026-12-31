package main

import (
	"database/sql"
	"testing"
)

func reserveWithReadOnly(req, thread, parent, name, prompt, effort string, write bool, revision string, timeoutSeconds *int, mode string, confirm, readOnly bool) (*task, bool) {
	return reserveLimited(req, thread, parent, name, prompt, effort, write, revision, timeoutSeconds, mode, confirm, readOnly, upstreamLimit{})
}

func upstreamDB(t *testing.T) identity {
	t.Helper()
	oldDB, oldRoot, oldScope, oldCfg, oldTasks := db, root, scope, cfg, tasks
	oldCLI, oldWorkspace, oldBaseURL, oldExe := cli, workspace, baseURL, exe
	database := must(sql.Open("sqlite", ":memory:?_pragma=busy_timeout(5000)&_txlock=immediate"))
	database.SetMaxOpenConns(1)
	t.Cleanup(func() {
		database.Close()
		db, root, scope, cfg, tasks = oldDB, oldRoot, oldScope, oldCfg, oldTasks
		cli, workspace, baseURL, exe = oldCLI, oldWorkspace, oldBaseURL, oldExe
	})
	db = database
	root = "synthetic-upstream-root"
	scope = "upstream-test-scope"
	cfg = settings{Max: 5, Start: 20, Timeout: 1800, Grace: 10, Hook: 1920, Default: "ds-flash", Repairs: 2}
	tasks = map[string]preset{
		"":        {Model: "ds-flash", Permission: "read-only", Effort: "high", Upgrade: "max", Input: "Describe", Output: "Report"},
		"explore": {Model: "ds-flash", Permission: "read-only", Effort: "low", Upgrade: "high", Input: "Describe", Output: "Report"},
		"develop": {Model: "ds-flash", Permission: "workspace-write", Effort: "max", Upgrade: "max", Input: "Describe", Output: "Report"},
	}
	id := localIdentity()
	cli = "synthetic-codex"
	workspace = id.dir
	baseURL = endpoint
	exe = "synthetic-relayfinch"
	t.Setenv(key, "synthetic-key")
	must(db.Exec(`CREATE TABLE tasks(id TEXT PRIMARY KEY,scope TEXT,request TEXT,digest TEXT,home TEXT,active INTEGER,data TEXT,beat INTEGER,UNIQUE(scope,request));
		CREATE UNIQUE INDEX occupied ON tasks(home) WHERE active=1;
		CREATE TABLE events(id TEXT PRIMARY KEY,task TEXT UNIQUE,ack INTEGER);
		CREATE TABLE controls(task TEXT PRIMARY KEY,action TEXT,body TEXT);
		CREATE TABLE flags(name TEXT PRIMARY KEY,value TEXT);
		CREATE TABLE reviews(task TEXT PRIMARY KEY,result TEXT,note TEXT);`))
	setFlag("grant:"+scope, "workspace-write")
	return id
}

func upstreamProject(t *testing.T, id identity, permission, revision string) projectGrant {
	t.Helper()
	g := projectGrant{
		Host: id.host, User: id.uid, Directory: id.dir, Provider: provider, Endpoint: endpoint,
		Model: model, Data: transferScope, Permission: permission, CLI: cli, Binary: exe,
		Build: "synthetic-build", Revision: revision, Checked: now(),
	}
	setFlag(id.projectKey(), encode(g))
	return g
}

func upstreamFinish(t *testing.T, x *task, thread string) {
	t.Helper()
	x.Thread = thread
	x.State = "completed"
	x.Finished = now() + 1
	must(db.Exec("update tasks set active=0,data=? where id=?", encode(x), x.ID))
}

func upstreamCount(t *testing.T) int {
	t.Helper()
	var n int
	check(db.QueryRow("select count(*) from tasks").Scan(&n))
	return n
}

func upstreamTimeoutPtr(n int) *int { return &n }

func upstreamReject(t *testing.T, want string, fn func()) {
	t.Helper()
	defer func() {
		if got := recover(); got != want {
			t.Fatalf("panic = %v, want %q", got, want)
		}
	}()
	fn()
}

func TestUpstreamReadOnlyNarrowing(t *testing.T) {
	id := upstreamDB(t)
	upstreamProject(t, id, "workspace-write", "rev-1")

	plain, fresh := reserveWithReadOnly("legacy", "", "", "develop", "legacy prompt", "", false, "rev-1", nil, "", false, false)
	if !fresh || plain.Permission != "workspace-write" || plain.Template != "develop" {
		t.Fatalf("plain task = %+v", plain)
	}
	var stored string
	check(db.QueryRow("select digest from tasks where id=?", plain.ID).Scan(&stored))
	if stored != digest([]any{"", "", "develop", "legacy prompt", "", false}) {
		t.Fatalf("legacy digest changed: %s", stored)
	}
	upstreamFinish(t, plain, "")

	narrow, fresh := reserveWithReadOnly("narrow", "", "", "develop", "narrow prompt", "", false, "rev-1", upstreamTimeoutPtr(3600), "", false, true)
	if !fresh || narrow.Permission != "read-only" || narrow.Template != "develop" || narrow.Deadline-narrow.Created != 3600 {
		t.Fatalf("narrowed task = %+v", narrow)
	}
	check(db.QueryRow("select digest from tasks where id=?", narrow.ID).Scan(&stored))
	if stored == digest([]any{"", "", "develop", "narrow prompt", "", false, 3600}) {
		t.Fatal("read-only narrowing missing from digest")
	}
	if tasks["develop"].Permission != "workspace-write" || projectPermission(db, id).Permission != "workspace-write" || projectPermission(db, id).Revision != "rev-1" {
		t.Fatal("narrowing changed the template or project grant")
	}
	upstreamFinish(t, narrow, "")

	upstreamProject(t, id, "read-only", "rev-2")
	before := upstreamCount(t)
	upstreamReject(t, "write_not_authorized", func() {
		reserveWithReadOnly("deny", "", "", "develop", "prompt", "", false, "rev-2", nil, "", false, false)
	})
	if upstreamCount(t) != before {
		t.Fatal("rejected write inserted a task")
	}
	allowed, fresh := reserveWithReadOnly("read-only-project", "", "", "develop", "prompt", "", false, "rev-2", nil, "", false, true)
	if !fresh || allowed.Permission != "read-only" || allowed.Template != "develop" {
		t.Fatalf("read-only project task = %+v", allowed)
	}
	if projectPermission(db, id).Permission != "read-only" || tasks["develop"].Permission != "workspace-write" {
		t.Fatal("read-only project execution changed authorization or template")
	}

	setFlag("grant:"+scope, "")
	before = upstreamCount(t)
	upstreamReject(t, "authorization_required", func() {
		reserveWithReadOnly("ungranted", "", "", "develop", "prompt", "", false, "", nil, "", false, true)
	})
	if upstreamCount(t) != before {
		t.Fatal("read-only narrowing granted permission")
	}
}

func TestUpstreamReadOnlyReplayAndConflict(t *testing.T) {
	id := upstreamDB(t)
	upstreamProject(t, id, "workspace-write", "rev-1")

	narrow, fresh := reserveWithReadOnly("narrow", "", "", "develop", "prompt", "", false, "rev-1", nil, "", false, true)
	if !fresh {
		t.Fatal("narrowed task not created")
	}
	again, fresh := reserveWithReadOnly("narrow", "", "", "develop", "prompt", "", false, "rev-1", nil, "", false, true)
	if fresh || again.ID != narrow.ID {
		t.Fatalf("exact narrowed replay = %+v, fresh=%v", again, fresh)
	}

	before := upstreamCount(t)
	upstreamReject(t, "request_conflict", func() {
		reserveWithReadOnly("narrow", "", "", "develop", "prompt", "", false, "rev-1", nil, "", false, false)
	})
	if upstreamCount(t) != before {
		t.Fatal("narrowing conflict inserted a task")
	}
	upstreamFinish(t, narrow, "")

	plain, fresh := reserveWithReadOnly("plain", "", "", "develop", "prompt", "", false, "rev-1", nil, "", false, false)
	if !fresh {
		t.Fatal("plain task not created")
	}
	again, fresh = reserveWithReadOnly("plain", "", "", "develop", "prompt", "", false, "rev-1", nil, "", false, false)
	if fresh || again.ID != plain.ID {
		t.Fatalf("plain replay = %+v, fresh=%v", again, fresh)
	}
	upstreamReject(t, "request_conflict", func() {
		reserveWithReadOnly("plain", "", "", "develop", "prompt", "", false, "rev-1", nil, "", false, true)
	})
	if upstreamCount(t) != before+1 {
		t.Fatal("plain narrowing conflict inserted a task")
	}
	upstreamFinish(t, plain, "")

	timed, fresh := reserveWithReadOnly("timed", "", "", "develop", "prompt", "", false, "rev-1", upstreamTimeoutPtr(3600), "", false, true)
	if !fresh || timed.Permission != "read-only" {
		t.Fatalf("timed narrowed task = %+v", timed)
	}
	again, fresh = reserveWithReadOnly("timed", "", "", "develop", "prompt", "", false, "rev-1", upstreamTimeoutPtr(3600), "", false, true)
	if fresh || again.ID != timed.ID {
		t.Fatalf("timed narrowed replay = %+v, fresh=%v", again, fresh)
	}
	before = upstreamCount(t)
	upstreamReject(t, "request_conflict", func() {
		reserveWithReadOnly("timed", "", "", "develop", "prompt", "", false, "rev-1", nil, "", false, true)
	})
	if upstreamCount(t) != before {
		t.Fatal("timeout replay conflict inserted a task")
	}
}

func TestUpstreamReadOnlyContinuation(t *testing.T) {
	id := upstreamDB(t)
	upstreamProject(t, id, "workspace-write", "rev-1")

	parent, fresh := reserveWithReadOnly("parent", "", "", "develop", "prompt", "", false, "rev-1", nil, "", false, true)
	if !fresh || parent.Permission != "read-only" {
		t.Fatalf("parent = %+v", parent)
	}
	upstreamFinish(t, parent, "thread-narrow")
	child, fresh := reserveWithReadOnly("send-1", "thread-narrow", parent.ID, "", "repair", "", false, "rev-1", nil, "", false, false)
	if !fresh || child.Permission != "read-only" || child.Template != "develop" || child.Parent != parent.ID || child.Thread != "thread-narrow" {
		t.Fatalf("inherited continuation = %+v", child)
	}
	again, fresh := reserveWithReadOnly("send-1", "thread-narrow", parent.ID, "", "repair", "", false, "rev-1", nil, "", false, false)
	if fresh || again.ID != child.ID {
		t.Fatalf("continuation replay = %+v, fresh=%v", again, fresh)
	}
	upstreamFinish(t, child, "thread-narrow")
	next, fresh := reserveWithReadOnly("send-2", "thread-narrow", child.ID, "", "repair again", "", false, "rev-1", nil, "", false, false)
	if !fresh || next.Permission != "read-only" {
		t.Fatalf("continued narrowing = %+v", next)
	}
	upstreamFinish(t, next, "thread-narrow")

	writable, fresh := reserveWithReadOnly("writable", "", "", "develop", "prompt", "", false, "rev-1", nil, "", false, false)
	if !fresh || writable.Permission != "workspace-write" {
		t.Fatalf("writable parent = %+v", writable)
	}
	upstreamFinish(t, writable, "thread-write")
	narrowed, fresh := reserveWithReadOnly("write-send", "thread-write", writable.ID, "", "repair", "", false, "rev-1", nil, "", false, true)
	if !fresh || narrowed.Permission != "read-only" {
		t.Fatalf("narrowed continuation = %+v", narrowed)
	}
	upstreamFinish(t, narrowed, "thread-write")
	stillNarrow, fresh := reserveWithReadOnly("write-send-2", "thread-write", narrowed.ID, "", "repair again", "", false, "rev-1", nil, "", false, false)
	if !fresh || stillNarrow.Permission != "read-only" {
		t.Fatalf("widened continuation = %+v", stillNarrow)
	}
	before := upstreamCount(t)
	upstreamReject(t, "request_conflict", func() {
		reserveWithReadOnly("write-send-2", "thread-write", narrowed.ID, "", "repair again", "", false, "rev-1", nil, "", false, true)
	})
	if upstreamCount(t) != before {
		t.Fatal("continuation digest conflict inserted a task")
	}
}

func TestUpstreamProjectRevisionChecks(t *testing.T) {
	id := upstreamDB(t)
	upstreamProject(t, id, "workspace-write", "rev-1")
	parent, fresh := reserveWithReadOnly("parent", "", "", "develop", "prompt", "", false, "rev-1", nil, "", false, false)
	if !fresh {
		t.Fatal("parent task not created")
	}
	upstreamFinish(t, parent, "thread-revision")
	before := upstreamCount(t)

	upstreamProject(t, id, "workspace-write", "rev-2")
	upstreamReject(t, "project_grant_changed", func() {
		reserveWithReadOnly("parent", "", "", "develop", "prompt", "", false, "rev-2", nil, "", false, false)
	})
	upstreamReject(t, "project_grant_changed", func() {
		reserveWithReadOnly("parent", "", "", "develop", "prompt", "", false, "rev-1", nil, "", false, false)
	})
	upstreamReject(t, "project_grant_changed", func() {
		reserveWithReadOnly("repair", "thread-revision", parent.ID, "", "repair", "", false, "rev-2", nil, "", false, false)
	})
	if upstreamCount(t) != before {
		t.Fatal("revision rejection inserted a task")
	}

	setFlag(id.projectKey(), "")
	upstreamReject(t, "project_grant_changed", func() {
		reserveWithReadOnly("parent", "", "", "develop", "prompt", "", false, "rev-1", nil, "", false, false)
	})
	if upstreamCount(t) != before {
		t.Fatal("revoked replay inserted a task")
	}
	upstreamReject(t, "project_grant_changed", func() {
		reserveWithReadOnly("after-revoke", "thread-revision", parent.ID, "", "repair", "", false, "rev-1", nil, "", false, true)
	})
	if upstreamCount(t) != before {
		t.Fatal("revoked continuation inserted a task")
	}

	upstreamProject(t, id, "workspace-write", "rev-2")
	if _, fresh := reserveWithReadOnly("fresh", "", "", "develop", "prompt", "", false, "rev-2", nil, "", false, false); !fresh {
		t.Fatal("fresh request under current revision rejected")
	}
}

func TestUpstreamReadOnlyPreservesValidation(t *testing.T) {
	id := upstreamDB(t)
	upstreamProject(t, id, "workspace-write", "rev-1")

	setFlag(id.projectKey(), "")
	before := upstreamCount(t)
	upstreamReject(t, "project_grant_changed", func() {
		reserveWithReadOnly("missing-project", "", "", "develop", "prompt", "", false, "rev-1", nil, "", false, true)
	})
	if upstreamCount(t) != before {
		t.Fatal("missing project grant inserted a task")
	}
	upstreamProject(t, id, "workspace-write", "rev-1")

	setFlag("token_limits", encode(obj{"task": "0", "daily": "10"}))
	must(db.Exec("INSERT INTO tasks(id,scope,active,data) VALUES(?,?,0,?)", "used", scope, encode(task{ID: "used", Created: now(), Usage: obj{"totalTokens": float64(10)}})))
	before = upstreamCount(t)
	upstreamReject(t, "daily_budget_exhausted", func() {
		reserveWithReadOnly("over-budget", "", "", "develop", "prompt", "", false, "rev-1", nil, "", false, true)
	})
	setFlag("token_limits", "")
	if upstreamCount(t) != before {
		t.Fatal("budget rejection inserted a task")
	}

	setFlag("pause", "synthetic")
	upstreamReject(t, "dispatch_paused", func() {
		reserveWithReadOnly("paused", "", "", "develop", "prompt", "", false, "rev-1", nil, "", false, true)
	})
	setFlag("pause", "")
	if upstreamCount(t) != before {
		t.Fatal("pause rejection inserted a task")
	}

	upstreamReject(t, "invalid_timeout", func() {
		reserveWithReadOnly("explore-timeout", "", "", "explore", "prompt", "", false, "rev-1", upstreamTimeoutPtr(1800), "", false, true)
	})
	if upstreamCount(t) != before {
		t.Fatal("invalid timeout inserted a task")
	}

	allowed, fresh := reserveWithReadOnly("timed-read-only", "", "", "develop", "prompt", "", false, "rev-1", upstreamTimeoutPtr(3600), "", false, true)
	if !fresh || allowed.Permission != "read-only" || allowed.Deadline-allowed.Created != 3600 {
		t.Fatalf("timed read-only develop = %+v", allowed)
	}
}

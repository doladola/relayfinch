package main

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func timeoutDB(t *testing.T) {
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
	root = "synthetic-timeout-root"
	scope = "timeout-test-scope"
	cfg = settings{Max: 5, Start: 20, Timeout: 1800, Grace: 10, Hook: 1920, Default: "ds-flash", Repairs: 2}
	tasks = map[string]preset{
		"":        {Model: "ds-flash", Permission: "read-only", Effort: "high", Upgrade: "max", Input: "Describe", Output: "Report"},
		"explore": {Model: "ds-flash", Permission: "read-only", Effort: "low", Upgrade: "high", Input: "Describe", Output: "Report"},
		"develop": {Model: "ds-flash", Permission: "workspace-write", Effort: "max", Upgrade: "max", Input: "Describe", Output: "Report"},
	}
	cli = "synthetic-codex"
	workspace = "C:\\synthetic-workspace"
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
}

func timeoutPtr(n int) *int { return &n }

func timeoutCount(t *testing.T) int {
	t.Helper()
	var n int
	check(db.QueryRow("select count(*) from tasks").Scan(&n))
	return n
}

func expectPanic(t *testing.T, want string, fn func()) {
	t.Helper()
	defer func() {
		if got := recover(); got != want {
			t.Fatalf("panic = %v, want %q", got, want)
		}
	}()
	fn()
}

func TestTaskTimeoutReservation(t *testing.T) {
	timeoutDB(t)
	for _, raw := range []string{"0", "-1", "60", "120", "1799", "1801", "3601", "1.5", "abc", ""} {
		expectPanic(t, "invalid_timeout", func() { parseTimeoutSeconds(raw) })
	}
	if parseTimeoutSeconds("1800") != 1800 || parseTimeoutSeconds("3600") != 3600 {
		t.Fatal("valid explicit timeout rejected")
	}

	base, fresh := reserve("r-default", "", "", "develop", "prompt", "", false)
	if !fresh || base.Deadline-base.Created != 1800 {
		t.Fatalf("default deadline = %d", base.Deadline-base.Created)
	}
	legacy := digest([]any{"", "", "develop", "prompt", "", false})
	var stored string
	check(db.QueryRow("select digest from tasks where id=?", base.ID).Scan(&stored))
	if stored != legacy {
		t.Fatalf("legacy digest changed: %s", stored)
	}
	again, fresh := reserveWithTimeout("r-default", "", "", "develop", "prompt", "", false, "", timeoutPtr(1800))
	if fresh || again.ID != base.ID {
		t.Fatal("explicit default did not deduplicate with legacy request")
	}
	expectPanic(t, "request_conflict", func() {
		reserveWithTimeout("r-default", "", "", "develop", "prompt", "", false, "", timeoutPtr(3600))
	})

	long, fresh := reserveWithTimeout("r-long", "", "", "develop", "prompt", "", false, "", timeoutPtr(3600))
	if !fresh || long.Deadline-long.Created != 3600 {
		t.Fatalf("explicit deadline = %d", long.Deadline-long.Created)
	}
	if got, fresh := reserveWithTimeout("r-long", "", "", "develop", "prompt", "", false, "", timeoutPtr(3600)); fresh || got.ID != long.ID {
		t.Fatal("same explicit timeout did not deduplicate")
	}
	expectPanic(t, "request_conflict", func() {
		reserveWithTimeout("r-long", "", "", "develop", "prompt", "", false, "", nil)
	})
	expectPanic(t, "request_conflict", func() {
		reserveWithTimeout("r-long", "", "", "develop", "prompt", "", false, "", timeoutPtr(1800))
	})

	// Replaying an old explore request with an appended default timeout must
	// still reject the explicit timeout instead of bypassing validation via dedup.
	_, fresh = reserve("r-explore", "", "", "explore", "prompt", "", false)
	if !fresh {
		t.Fatal("explore reservation failed")
	}
	before := timeoutCount(t)
	expectPanic(t, "invalid_timeout", func() {
		reserveWithTimeout("r-explore", "", "", "explore", "prompt", "", false, "", timeoutPtr(1800))
	})
	if timeoutCount(t) != before {
		t.Fatal("explore replay inserted a task")
	}

	for i, bad := range []int{0, -1, 60, 120, 1799, 1801, 3601, 86400} {
		expectPanic(t, "invalid_timeout", func() {
			reserveWithTimeout("bad-"+strings.Repeat("x", i+1), "", "", "develop", "prompt", "", false, "", timeoutPtr(bad))
		})
	}
	expectPanic(t, "invalid_timeout", func() {
		reserveWithTimeout("explore-timeout", "", "", "explore", "prompt", "", false, "", timeoutPtr(1800))
	})
	expectPanic(t, "invalid_timeout", func() {
		reserveWithTimeout("default-timeout", "", "", "", "prompt", "", false, "", timeoutPtr(1800))
	})
	expectPanic(t, "invalid_timeout", func() {
		reserveWithTimeout("default-write-timeout", "", "", "", "prompt", "", true, "", timeoutPtr(1800))
	})
	if timeoutCount(t) != before {
		t.Fatal("invalid timeout inserted a task")
	}

	setFlag("token_limits", encode(obj{"task": "0", "daily": "10"}))
	must(db.Exec("INSERT INTO tasks(id,scope,active,data) VALUES(?,?,0,?)", "daily-used", scope, encode(task{ID: "daily-used", Created: now(), Usage: obj{"totalTokens": float64(10)}})))
	before = timeoutCount(t)
	expectPanic(t, "daily_budget_exhausted", func() {
		reserveWithTimeout("over-daily", "", "", "develop", "prompt", "", false, "", timeoutPtr(1800))
	})
	setFlag("token_limits", "")
	if timeoutCount(t) != before {
		t.Fatal("budget rejection inserted a task")
	}

	setFlag("grant:"+scope, "read-only")
	expectPanic(t, "write_not_authorized", func() {
		reserveWithTimeout("read-only-grant", "", "", "develop", "prompt", "", false, "", timeoutPtr(1800))
	})
	setFlag("grant:"+scope, "")
	expectPanic(t, "authorization_required", func() {
		reserveWithTimeout("no-grant", "", "", "develop", "prompt", "", false, "", timeoutPtr(1800))
	})
	setFlag("grant:"+scope, "workspace-write")
	setFlag("pause", "synthetic")
	expectPanic(t, "dispatch_paused", func() {
		reserveWithTimeout("paused", "", "", "develop", "prompt", "", false, "", timeoutPtr(1800))
	})
	setFlag("pause", "")
	if timeoutCount(t) != before {
		t.Fatal("permission or pause rejection inserted a task")
	}
}

func TestTaskTimeoutSendDoesNotInherit(t *testing.T) {
	timeoutDB(t)
	parent, _ := reserveWithTimeout("parent", "", "", "develop", "prompt", "", false, "", timeoutPtr(3600))
	if parent.Deadline-parent.Created != 3600 {
		t.Fatal("parent timeout")
	}
	finish := func(x *task, thread string) {
		t.Helper()
		x.Thread = thread
		x.State = "completed"
		x.Finished = now() + 1
		must(db.Exec("update tasks set active=0,data=? where id=?", encode(x), x.ID))
	}
	finish(parent, "thread-develop")
	repair, fresh := reserveWithTimeout("repair-default", "thread-develop", parent.ID, "", "repair", "", false, "", nil)
	if !fresh || repair.Deadline-repair.Created != 1800 || repair.Template != "develop" || repair.Permission != "workspace-write" {
		t.Fatalf("send inherited deadline or permission: %+v", repair)
	}
	finish(repair, "thread-develop")
	explicit, fresh := reserveWithTimeout("repair-long", "thread-develop", repair.ID, "", "repair", "", false, "", timeoutPtr(3600))
	if !fresh || explicit.Deadline-explicit.Created != 3600 {
		t.Fatalf("send explicit deadline = %d", explicit.Deadline-explicit.Created)
	}
	before := timeoutCount(t)
	expectPanic(t, "invalid_timeout", func() {
		reserveWithTimeout("repair-bad", "thread-develop", explicit.ID, "", "repair", "", false, "", timeoutPtr(60))
	})
	if timeoutCount(t) != before {
		t.Fatal("invalid send inserted a task")
	}

	explore, _ := reserve("explore-parent", "", "", "explore", "prompt", "", false)
	finish(explore, "thread-explore")
	expectPanic(t, "invalid_timeout", func() {
		reserveWithTimeout("explore-repair", "thread-explore", explore.ID, "", "repair", "", false, "", timeoutPtr(1800))
	})
	exploreLegacy, _ := reserve("explore-repair-old", "thread-explore", explore.ID, "", "old repair", "", false)
	finish(exploreLegacy, "thread-explore")
	before = timeoutCount(t)
	expectPanic(t, "invalid_timeout", func() {
		reserveWithTimeout("explore-repair-old", "thread-explore", explore.ID, "", "old repair", "", false, "", timeoutPtr(1800))
	})
	if timeoutCount(t) != before {
		t.Fatal("explore send replay inserted a task")
	}
	readOnly, _ := reserveWithTimeout("explore-default", "thread-explore", exploreLegacy.ID, "", "repair", "", false, "", nil)
	if readOnly.Deadline-readOnly.Created != 1800 || readOnly.Permission != "read-only" {
		t.Fatalf("explore send = %+v", readOnly)
	}
}
func TestTaskTimeoutWrapUpWindow(t *testing.T) {
	created := int64(1000)
	for _, tc := range []struct {
		duration int64
		left     int64
		want     int
	}{
		{3600, 3600, 0}, {3600, 301, 0}, {3600, 300, 1}, {3600, 121, 1}, {3600, 120, 2}, {3600, 1, 2}, {3600, 0, 0},
		{1800, 300, 1}, {1800, 120, 2}, {301, 300, 1}, {300, 300, 0}, {300, 120, 0}, {60, 1, 0},
	} {
		x := &task{Template: "develop", Permission: "workspace-write", State: "running", Phase: "acknowledged", Thread: "t", Turn: "u", Created: created, Deadline: created + tc.duration}
		if stage, _ := x.wrapUpDue(x.Deadline - tc.left); stage != tc.want {
			t.Fatalf("duration %d left %d: stage %d, want %d", tc.duration, tc.left, stage, tc.want)
		}
	}

	timeoutDB(t)
	x := &task{ID: "wrap", Thread: "thread", Turn: "turn", State: "running", Phase: "acknowledged", Template: "develop", Permission: "workspace-write", PID: 42, Created: now() - 3300, Deadline: now() + 300}
	must(db.Exec("INSERT INTO tasks(id,scope,active,data) VALUES(?,?,1,?)", x.ID, scope, encode(x)))
	var sent []string
	send := func(method string, p obj) int {
		if method != "turn/steer" || p["threadId"] != "thread" || p["expectedTurnId"] != "turn" {
			t.Fatal(method, p)
		}
		sent = append(sent, str(p["input"].([]obj)[0], "text"))
		return len(sent)
	}
	x.autoWrapUp(send)
	x.Deadline = now() + 120
	x.Created = x.Deadline - 3600
	x.autoWrapUp(send)
	if len(sent) != 2 || sent[0] != wrapUpSoon || sent[1] != wrapUpNow {
		t.Fatal(sent)
	}
	if got := get(x.ID); got.WrapUpStage != 2 || got.State != "running" || got.Deadline != x.Deadline {
		t.Fatalf("wrap-up state = %+v", got)
	}
	x.State = "completed"
	x.Finished = now() + 1
	x.autoWrapUp(func(string, obj) int { t.Fatal("reminder sent after early finish"); return 0 })
}

func TestDefaultTaskAndHookTimeouts(t *testing.T) {
	oldCfg, oldTasks := cfg, tasks
	t.Cleanup(func() { cfg, tasks = oldCfg, oldTasks })
	configure("../../resources")
	if cfg.Timeout != 1800 || cfg.Hook != 1920 {
		t.Fatalf("defaults changed: task=%d hook=%d", cfg.Timeout, cfg.Hook)
	}
}

func TestProbeReadiness(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "project")
	mkdir(project)
	t.Chdir(project)
	id := localIdentity()
	oldExe, oldCfg, oldTasks, oldWorkspace := exe, cfg, tasks, workspace
	t.Cleanup(func() { exe, cfg, tasks, workspace = oldExe, oldCfg, oldTasks, oldWorkspace })
	exe = filepath.Join(base, "relayfinch.exe")
	check(os.WriteFile(exe, []byte("relayfinch"), 0600))
	cli := filepath.Join(base, "codex.exe")
	check(os.WriteFile(cli, []byte("codex"), 0600))
	cfg = settings{Max: 5, Start: 20, Timeout: 1800, Grace: 10, Hook: 1920, Default: "ds-flash", Repairs: 2}
	tasks = map[string]preset{
		"explore": {Model: "ds-flash", Permission: "read-only", Effort: "low", Upgrade: "high", Input: "input", Output: "output"},
		"develop": {Model: "ds-flash", Permission: "workspace-write", Effort: "max", Upgrade: "max", Input: "input", Output: "output"},
	}
	workspace = id.dir
	t.Setenv(key, "synthetic-key")
	g := projectGrant{Host: id.host, User: id.uid, Directory: id.dir, Provider: provider, Endpoint: endpoint, Model: model, Data: transferScope, Permission: "workspace-write", CLI: cli, Binary: exe, Build: projectBuild(cli), Revision: "rev1", Checked: now()}
	state := filepath.Join(base, "state")
	mkdir(state)
	path := filepath.Join(state, "ledger.sqlite")
	writeGrant := func(g *projectGrant) {
		t.Helper()
		raw := must(sql.Open("sqlite", path))
		must(raw.Exec(`CREATE TABLE IF NOT EXISTS flags(name TEXT PRIMARY KEY,value TEXT);
			CREATE TABLE IF NOT EXISTS tasks(id TEXT PRIMARY KEY,scope TEXT,request TEXT,digest TEXT,home TEXT,active INTEGER,data TEXT,beat INTEGER,UNIQUE(scope,request));`))
		value := ""
		if g != nil {
			value = encode(*g)
		}
		_, err := raw.Exec("INSERT OR REPLACE INTO flags VALUES(?,?)", id.projectKey(), value)
		check(err)
		check(raw.Close())
	}
	writeFlag := func(name, value string) {
		t.Helper()
		raw := must(sql.Open("sqlite", path))
		_, err := raw.Exec("INSERT OR REPLACE INTO flags VALUES(?,?)", name, value)
		check(err)
		check(raw.Close())
	}
	c := &connection{identity: id, home: state, dispatch: true}
	probe := func() obj {
		t.Helper()
		result, output, err := c.call(context.Background(), &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "relayfinch_probe", Meta: mcp.Meta{"threadId": "thread"}}}, statusInput{})
		if err != nil || result != nil {
			t.Fatal("probe call failed", err)
		}
		value, ok := output.(obj)
		if !ok {
			t.Fatalf("probe output = %v", output)
		}
		return value
	}
	writeGrant(&g)
	info := probe()
	wantDispatch := info["socket_length_ok"] == true && info["key_present"] == true && info["paused"] == false &&
		info["project_changed"] == false && info["project_configuration_blocked"] == false
	if info["project_permission"] != "workspace-write" || info["project_changed"] != false || info["self_check"] != "passed" ||
		info["key_present"] != true || info["paused"] != false || info["dispatch_enabled"] != wantDispatch ||
		info["project_configuration_blocked"] != false || info["workspace_active"] != 0 ||
		info["workspace_write_active"] != 0 || info["scope_active"] != 0 {
		t.Fatalf("ready probe = %v", info)
	}
	busy := task{ID: "busy-write", WorkspaceKey: digest(workspace), Template: "develop", Permission: "workspace-write"}
	raw := must(sql.Open("sqlite", path))
	_, err := raw.Exec("INSERT INTO tasks(id,scope,request,digest,home,active,data,beat) VALUES(?,?,?,?,?,?,?,?)",
		busy.ID, "other-scope", "other-request", "", busy.ID, 1, encode(busy), now())
	check(err)
	check(raw.Close())
	info = probe()
	if info["workspace_active"] != 1 || info["workspace_write_active"] != 1 || info["scope_active"] != 0 {
		t.Fatalf("write activity probe = %v", info)
	}
	raw = must(sql.Open("sqlite", path))
	_, err = raw.Exec("DELETE FROM tasks")
	check(err)
	_, err = raw.Exec("INSERT INTO tasks(id,scope,request,digest,home,active,data,beat) VALUES(?,?,?,?,?,?,?,?)",
		"busy-read", c.scopeFor("thread"), "read-request", "", "busy-read", 1,
		encode(task{ID: "busy-read", WorkspaceKey: digest(workspace), Template: "explore", Permission: "read-only"}), now())
	check(err)
	check(raw.Close())
	info = probe()
	if info["workspace_active"] != 1 || info["workspace_write_active"] != 0 || info["scope_active"] != 1 {
		t.Fatalf("read activity probe = %v", info)
	}
	raw = must(sql.Open("sqlite", path))
	_, err = raw.Exec("DELETE FROM tasks")
	check(err)
	check(raw.Close())

	writeFlag("disabled", "yes")
	info = probe()
	if info["paused"] != true || info["dispatch_enabled"] != false {
		t.Fatalf("paused probe = %v", info)
	}
	writeFlag("disabled", "")
	check(os.WriteFile(cli, []byte("changed"), 0600))
	info = probe()
	if info["project_changed"] != true || info["self_check"] != "stale" || info["dispatch_enabled"] != false {
		t.Fatalf("changed program probe = %v", info)
	}
	check(os.WriteFile(cli, []byte("codex"), 0600))
	mkdir(filepath.Join(project, ".codex"))
	check(os.WriteFile(filepath.Join(project, ".codex", "config.toml"), []byte("[x]\n"), 0600))
	info = probe()
	if info["project_changed"] != false || info["dispatch_enabled"] != false || info["project_configuration_blocked"] != true || !projectBlocked(project) {
		t.Fatalf("blocked project probe = %v", info)
	}
	check(os.Rename(filepath.Join(project, ".codex", "config.toml"), filepath.Join(base, "moved.toml")))
	writeGrant(nil)
	info = probe()
	if _, ok := info["project_permission"]; ok || info["paused"] != false || info["dispatch_enabled"] != false || info["project_configuration_blocked"] != false {
		t.Fatalf("revoked probe = %v", info)
	}
}

package main

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPIdentity(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "untrusted")
	c := connection{identity: localIdentity()}
	old := workspace
	defer func() { workspace = old }()
	workspace = c.dir
	for _, meta := range []mcp.Meta{nil, {"threadId": 123}, {"threadId": " "}, {"sessionId": "first"}} {
		if _, err := c.requestScope(meta); err == nil {
			t.Fatal("missing identity accepted")
		}
	}
	for _, thread := range []string{"first", "fork", "first"} {
		if got := must(c.requestScope(mcp.Meta{"threadId": thread})); got != taskScope(thread) {
			t.Fatal("legacy scope mismatch")
		}
	}
	c.host += "other"
	if _, err := c.requestScope(mcp.Meta{"threadId": "first"}); err == nil {
		t.Fatal("host mismatch")
	}
}

func TestMCPConcurrentReaders(t *testing.T) {
	oldRoot, oldDB := root, db
	defer func() { root, db = oldRoot, oldDB }()
	root = filepath.Join(t.TempDir(), "readers #1")
	openDB()
	defer db.Close()
	for _, id := range []string{"one", "two"} {
		must(db.Exec("INSERT INTO tasks(id,scope,data) VALUES(?,?,?)", id, id, encode(task{State: "completed"})))
	}
	var group sync.WaitGroup
	for i := range 16 {
		group.Go(func() {
			id := []string{"one", "two"}[i%2]
			got := must(readSnapshot(t.Context(), root, id))
			rows := got["tasks"].([]obj)
			if len(rows) != 1 || rows[0]["task_id"] != id {
				t.Error("cross-scope read")
			}
		})
	}
	group.Wait()
	tx := must(db.Begin())
	defer tx.Rollback()
	must(tx.Exec("UPDATE tasks SET active=0"))
	if _, err := readSnapshot(t.Context(), root, "one"); err == nil {
		t.Fatal("ignored rollback journal")
	}
}

func TestMCPReadLegacy(t *testing.T) {
	oldRoot, oldDB := root, db
	defer func() { root, db = oldRoot, oldDB }()
	root = filepath.Join(t.TempDir(), "missing # space")
	if got := must(readSnapshot(t.Context(), root, "a")); got["ledger"] != "absent" {
		t.Fatal(got)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("created ledger")
	}
	root = filepath.Join(t.TempDir(), "legacy space")
	openDB()
	defer db.Close()
	must(db.Exec("INSERT INTO tasks(id,scope,data,active,beat) VALUES('expired','a',?,1,1)", encode(task{State: "running", Deadline: 1})))
	must(db.Exec("INSERT INTO events(id,task) VALUES('unread','expired')"))
	if got := must(readSnapshot(t.Context(), root, "a")); got["unread"] != 1 || got["tasks"].([]obj)[0]["state"] != "running" {
		t.Fatal(got)
	}
	if got := must(readSnapshot(t.Context(), root, "b")); got["unread"] != 0 || len(got["tasks"].([]obj)) != 0 {
		t.Fatal(got)
	}
	must(db.Exec("PRAGMA user_version=2"))
	if _, err := readSnapshot(t.Context(), root, "a"); err == nil {
		t.Fatal("accepted unfamiliar schema")
	}
	must(db.Exec("PRAGMA user_version=1"))
	must(db.Exec("PRAGMA journal_mode=WAL"))
	check(db.Close())
	if _, err := readSnapshot(t.Context(), root, "a"); err == nil {
		t.Fatal("opened WAL ledger")
	}
	for _, suffix := range []string{"-shm", "-wal"} {
		if _, err := os.Stat(filepath.Join(root, "ledger.sqlite"+suffix)); !os.IsNotExist(err) {
			t.Fatal("created SQLite sidecar", suffix)
		}
	}
}

func TestMCPExecutionSummary(t *testing.T) {
	usageTestDB(t)
	testScope := scope
	events := []obj{
		{"type": "commandExecution", "status": "completed", "exit": float64(0)},
		{"type": "commandExecution", "status": "failed", "exit": float64(1)},
		{"type": "commandExecution", "status": "completed", "exit": float64(2)},
		{"type": "commandExecution", "status": "failed"},
		{"type": "commandExecution", "status": "completed"},
		{"type": "commandExecution", "status": "unknown", "exit": float64(0)},
		{"type": "commandExecution", "status": "failed", "exit": float64(0)},
		{"type": "fileChange", "status": "completed"},
		{"type": "fileChange", "status": "failed"},
		{"type": "mcpToolCall", "status": "failed", "exit": float64(1)},
	}
	zeros := obj{"commands": 0, "succeeded": 0, "failed": 0, "file_changes": 0}
	cases := []struct {
		id, request string
		evidence    []obj
		want        obj
	}{
		{"detail", "req-detail", events, obj{"commands": 7, "succeeded": 1, "failed": 4, "file_changes": 2}},
		{"nil-evidence", "req-nil", nil, zeros},
		{"legacy-evidence", "req-legacy", []obj{{"status": "completed", "exit": float64(0)}, {"type": "mcpToolCall", "status": "failed"}}, zeros},
	}
	for _, c := range cases {
		x := task{ID: c.id, Request: c.request, State: "running", Evidence: c.evidence}
		must(db.Exec("INSERT INTO tasks(id,scope,request,active,data) VALUES(?,?,?,0,?)", x.ID, testScope, x.Request, encode(x)))
	}
	list := must(scopedSnapshot(t.Context(), root, testScope, statusInput{}))["tasks"].([]obj)
	if len(list) != len(cases) {
		t.Fatalf("list rows = %d, want %d", len(list), len(cases))
	}
	for _, row := range list {
		if _, ok := row["execution_summary"]; ok {
			t.Fatalf("list row exposed execution_summary: %v", row["task_id"])
		}
	}
	for _, c := range cases {
		for _, in := range []statusInput{{Task: c.id}, {Request: c.request}} {
			rows := must(scopedSnapshot(t.Context(), root, testScope, in))["tasks"].([]obj)
			if len(rows) != 1 {
				t.Fatalf("%s detail rows = %d", c.id, len(rows))
			}
			row := rows[0]
			summary, ok := row["execution_summary"].(obj)
			if !ok || len(summary) != 4 || encode(summary) != encode(c.want) {
				t.Fatalf("%s summary = %#v, want %#v", c.id, row["execution_summary"], c.want)
			}
			if encode(row["evidence"]) != encode(c.evidence) {
				t.Fatalf("%s evidence changed", c.id)
			}
		}
	}
	if rows := must(scopedSnapshot(t.Context(), root, "other-scope", statusInput{Task: "detail"}))["tasks"].([]obj); len(rows) != 0 {
		t.Fatal("cross-scope detail")
	}
}

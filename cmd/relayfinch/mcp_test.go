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

package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func withoutEvidence(row obj) obj {
	out := obj{}
	for key, value := range row {
		if key != "evidence" {
			out[key] = value
		}
	}
	return out
}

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
	if got := must(scopedSnapshot(t.Context(), root, "a", statusInput{Compact: true})); got["ledger"] != "absent" || len(got["tasks"].([]obj)) != 0 {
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
	fullRows := must(scopedSnapshot(t.Context(), root, "a", statusInput{Task: "expired"}))["tasks"].([]obj)
	compactRows := must(scopedSnapshot(t.Context(), root, "a", statusInput{Task: "expired", Compact: true}))["tasks"].([]obj)
	if len(fullRows) != 1 || len(compactRows) != 1 {
		t.Fatalf("legacy detail rows = %d/%d", len(fullRows), len(compactRows))
	}
	if _, ok := fullRows[0]["evidence"]; !ok {
		t.Fatal("legacy full detail omitted evidence")
	}
	if _, ok := compactRows[0]["evidence"]; ok {
		t.Fatal("legacy compact detail exposed evidence")
	}
	if encode(compactRows[0]) != encode(withoutEvidence(fullRows[0])) {
		t.Fatalf("legacy compact = %#v, want %#v", compactRows[0], withoutEvidence(fullRows[0]))
	}
	if compactRows[0]["unread_event"] != "unread" || encode(compactRows[0]["execution_summary"]) != encode(obj{"commands": 0, "succeeded": 0, "failed": 0, "file_changes": 0}) {
		t.Fatalf("legacy compact fields = %#v", compactRows[0])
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
			compactIn := in
			compactIn.Compact = true
			compactRows := must(scopedSnapshot(t.Context(), root, testScope, compactIn))["tasks"].([]obj)
			if len(compactRows) != 1 {
				t.Fatalf("%s compact detail rows = %d", c.id, len(compactRows))
			}
			compactRow := compactRows[0]
			if _, ok := compactRow["evidence"]; ok {
				t.Fatalf("%s compact detail exposed evidence", c.id)
			}
			if encode(compactRow) != encode(withoutEvidence(row)) {
				t.Fatalf("%s compact detail = %#v, want %#v", c.id, compactRow, withoutEvidence(row))
			}
		}
	}
	if rows := must(scopedSnapshot(t.Context(), root, "other-scope", statusInput{Task: "detail"}))["tasks"].([]obj); len(rows) != 0 {
		t.Fatal("cross-scope detail")
	}
}

func TestMCPStatusCompact(t *testing.T) {
	usageTestDB(t)
	testScope := scope
	firstWrite := int64(4)
	events := []obj{
		{"type": "commandExecution", "status": "failed", "exit": float64(2), "file_changes": float64(3), "elapsed_seconds": int64(5)},
		{"type": "fileChange", "status": "completed"},
	}
	detailTask := task{
		ID: "compact-detail", Request: "compact-request",
		State: "completed", Phase: "finished", Template: "develop",
		Model: "worker", Effort: "max", Permission: "workspace-write",
		Activity: "checking", Reason: "completed", Delivery: "valid",
		Summary: "untrusted summary", Usage: obj{"totalTokens": float64(99)},
		Evidence: events, FirstWriteSeconds: &firstWrite, WrapUpStage: 2,
		Timing:  &phaseTiming{ToolMS: 123},
		Created: 1000, Finished: 1012,
	}
	quietTask := task{ID: "compact-quiet", Request: "quiet-request", State: "running", Phase: "running"}
	must(db.Exec("INSERT INTO tasks(id,scope,request,active,data) VALUES(?,?,?,0,?)", detailTask.ID, testScope, detailTask.Request, encode(detailTask)))
	must(db.Exec("INSERT INTO tasks(id,scope,request,active,data) VALUES(?,?,?,1,?)", quietTask.ID, testScope, quietTask.Request, encode(quietTask)))
	must(db.Exec("INSERT INTO events(id,task) VALUES('compact-event',?)", detailTask.ID))

	detail := func(in statusInput) obj {
		t.Helper()
		rows := must(scopedSnapshot(t.Context(), root, testScope, in))["tasks"].([]obj)
		if len(rows) != 1 {
			t.Fatalf("detail %#v rows = %d, want 1", in, len(rows))
		}
		return rows[0]
	}

	full := detail(statusInput{Task: detailTask.ID})
	if encode(full["phase_timing"]) != encode(detailTask.Timing) {
		t.Fatal("missing timing snapshot")
	}
	if _, ok := detail(statusInput{Task: quietTask.ID})["phase_timing"]; ok {
		t.Fatal("invented timing for legacy task")
	}
	evidence, ok := full["evidence"].([]obj)
	if !ok || encode(evidence) != encode(events) {
		t.Fatalf("default evidence = %#v, want %#v", full["evidence"], events)
	}
	wantSummary := obj{"commands": 1, "succeeded": 0, "failed": 1, "file_changes": 4}
	if summary, ok := full["execution_summary"].(obj); !ok || encode(summary) != encode(wantSummary) {
		t.Fatalf("default execution_summary = %#v, want %#v", full["execution_summary"], wantSummary)
	}
	for _, c := range []struct {
		name string
		in   statusInput
	}{
		{"task-default", statusInput{Task: detailTask.ID}},
		{"task-false", statusInput{Task: detailTask.ID, Compact: false}},
		{"request-default", statusInput{Request: detailTask.Request}},
		{"request-false", statusInput{Request: detailTask.Request, Compact: false}},
	} {
		if got := detail(c.in); encode(got) != encode(full) {
			t.Fatalf("%s detail = %s, want %s", c.name, encode(got), encode(full))
		}
	}

	compact := withoutEvidence(full)
	for _, key := range []string{"untrusted_summary", "usage", "execution_summary", "first_write_seconds", "wrap_up_stage", "duration_seconds", "unread_event"} {
		if _, ok := compact[key]; !ok {
			t.Fatalf("full detail missing %s", key)
		}
	}
	if compact["untrusted_summary"] != detailTask.Summary || compact["unread_event"] != "compact-event" || compact["duration_seconds"] != int64(12) || compact["first_write_seconds"] != firstWrite {
		t.Fatalf("compact baseline = %#v", compact)
	}
	for _, c := range []struct {
		name string
		in   statusInput
	}{
		{"task-compact", statusInput{Task: detailTask.ID, Compact: true}},
		{"request-compact", statusInput{Request: detailTask.Request, Compact: true}},
		{"task-compact-unread", statusInput{Task: detailTask.ID, Compact: true, Unread: true}},
		{"request-compact-unread", statusInput{Request: detailTask.Request, Compact: true, Unread: true}},
	} {
		got := detail(c.in)
		if _, ok := got["evidence"]; ok {
			t.Fatalf("%s exposed evidence", c.name)
		}
		if encode(got) != encode(compact) {
			t.Fatalf("%s = %s, want %s", c.name, encode(got), encode(compact))
		}
	}
	if rows := must(scopedSnapshot(t.Context(), root, testScope, statusInput{Task: quietTask.ID, Unread: true, Compact: true}))["tasks"].([]obj); len(rows) != 0 {
		t.Fatal("compact unread detail returned read task")
	}

	listDefault := must(scopedSnapshot(t.Context(), root, testScope, statusInput{}))
	listCompact := must(scopedSnapshot(t.Context(), root, testScope, statusInput{Compact: true}))
	if encode(listDefault) != encode(listCompact) {
		t.Fatalf("list compact = %s, want %s", encode(listCompact), encode(listDefault))
	}
	if listDefault["unread"] != 1 {
		t.Fatalf("list unread = %#v, want 1", listDefault["unread"])
	}
	listRows := listDefault["tasks"].([]obj)
	if len(listRows) != 2 {
		t.Fatalf("list rows = %d, want 2", len(listRows))
	}
	for _, row := range listRows {
		if _, ok := row["phase_timing"]; ok {
			t.Fatal("list exposed phase timing")
		}
		if _, ok := row["evidence"]; ok {
			t.Fatal("list exposed evidence")
		}
		if _, ok := row["execution_summary"]; ok {
			t.Fatal("list exposed execution_summary")
		}
	}
	unreadDefault := must(scopedSnapshot(t.Context(), root, testScope, statusInput{Unread: true}))
	unreadCompact := must(scopedSnapshot(t.Context(), root, testScope, statusInput{Unread: true, Compact: true}))
	if encode(unreadDefault) != encode(unreadCompact) {
		t.Fatalf("unread compact = %s, want %s", encode(unreadCompact), encode(unreadDefault))
	}
	unreadRows := unreadDefault["tasks"].([]obj)
	if len(unreadRows) != 1 || unreadRows[0]["task_id"] != detailTask.ID || unreadRows[0]["unread_event"] != "compact-event" {
		t.Fatalf("unread rows = %#v", unreadRows)
	}

	for _, in := range []statusInput{
		{Task: detailTask.ID, Compact: true},
		{Request: detailTask.Request, Compact: true},
		{Unread: true, Compact: true},
	} {
		got := must(scopedSnapshot(t.Context(), root, "other-scope", in))
		if got["unread"] != 0 || len(got["tasks"].([]obj)) != 0 {
			t.Fatalf("scope leak for %#v: %#v", in, got)
		}
	}
	for _, in := range []statusInput{
		{Task: detailTask.ID, Request: detailTask.Request},
		{Task: detailTask.ID, Request: detailTask.Request, Compact: true},
		{Task: strings.Repeat("a", 129)},
		{Task: strings.Repeat("a", 129), Compact: true},
		{Request: strings.Repeat("b", 129)},
		{Request: strings.Repeat("b", 129), Compact: true},
	} {
		if _, err := scopedSnapshot(t.Context(), root, testScope, in); err == nil || err.Error() != "invalid_selector" {
			t.Fatalf("selector %#v err = %v, want invalid_selector", in, err)
		}
	}
}

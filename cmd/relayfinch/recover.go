package main

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// A dead supervisor is evidence of loss of contact, never proof of an idle worker.
func reconcile() {
	rows := must(db.Query("select id from tasks where active=1 and scope=?", scope))
	var ids []string
	for rows.Next() {
		var id string
		check(rows.Scan(&id))
		ids = append(ids, id)
	}
	check(rows.Err())
	check(rows.Close())
	for _, id := range ids {
		t := get(id)
		if t.Finished != 0 || t.State == "uncertain" {
			continue
		}
		if t.PID == 0 {
			if now()-t.Created <= int64(cfg.Start) {
				continue
			}
		} else if !dead(t.PID, t.Birth) {
			continue
		}
		old := encode(t)
		t.State = "uncertain"
		t.Reason = "supervisor_lost"
		tx := must(db.Begin())
		if must(must(tx.Exec("update tasks set data=? where scope=? and id=? and active=1 and data=?", encode(t), scope, id, old)).RowsAffected()) == 1 {
			must(tx.Exec("insert or ignore into events(id,task) values(?,?)", uid(), id))
		}
		check(tx.Commit())
	}
}

// Resume never calls turn/start. A live or unidentifiable process retains its slot.
func resumeTasks() {
	rows := must(db.Query("SELECT id FROM tasks WHERE scope=? AND active=1 ORDER BY rowid", scope))
	var ids []string
	for rows.Next() {
		var id string
		check(rows.Scan(&id))
		ids = append(ids, id)
	}
	check(rows.Err())
	check(rows.Close())
	report := []obj{}
	for _, id := range ids {
		t := get(id)
		if t.State == "uncertain" && dead(t.PID, t.Birth) && dead(t.Server, t.ServerBirth) && (t.Phase == "unsent" || cli != "" && t.Thread != "") {
			if filepath.Dir(t.Socket) == filepath.Join(root, "run") {
				if info, err := os.Lstat(t.Socket); err == nil && info.Mode()&os.ModeSocket != 0 {
					if err := os.Remove(t.Socket); err != nil && !os.IsNotExist(err) {
						check(err)
					}
				}
			}
			t.supervise("")
		}
		report = append(report, obj{"task": id, "state": t.State, "reason": t.Reason, "phase": t.Phase, "deadline": t.Deadline})
	}
	printJSON(obj{"tasks": report, "unread": list(true)})
}
func dead(pid int, stamp string) bool {
	if pid <= 0 {
		return true
	}
	b := birth(pid)
	return b == "" || b != "unknown" && stamp != "" && stamp != "unknown" && b != stamp
}
func (t *task) claim() {
	old := encode(t)
	t.PID = os.Getpid()
	t.Birth = birth(t.PID)
	require(must(must(db.Exec("update tasks set data=? where scope=? and id=? and active=1 and data=?", encode(t), scope, t.ID, old)).RowsAffected()) == 1, "claim_conflict")
}
func (t *task) recoverLive(home string) {
	require(!dead(t.Server, t.ServerBirth) && t.ServerBirth != "unknown" && birth(t.Server) == t.ServerBirth && filepath.Dir(t.Socket) == filepath.Join(root, "run"), "server_lost")
	r := connect(home, t.Socket, time.Now().Add(seconds(cfg.Start)))
	defer r.close()
	r.init()
	t.history(r, true)
}
func (t *task) history(r *rpc, live bool) {
	if live {
		r.request("thread/resume", obj{"threadId": t.Thread, "excludeTurns": true})
	}
	result := r.request("thread/read", obj{"threadId": t.Thread, "includeTurns": true})
	thread := sub(result, "thread")
	require(str(thread, "id") == t.Thread, "history_mismatch")
	turns, _ := thread["turns"].([]any)
	var found obj
	for _, v := range turns {
		turn := v.(obj)
		match := t.Turn != "" && turn["id"] == t.Turn
		if t.Turn == "" {
			items, _ := turn["items"].([]any)
			for _, it := range items {
				m := it.(obj)
				if m["type"] == "userMessage" && strings.Contains(encode(m), "[relayfinch "+t.ID+"]") {
					match = true
				}
			}
		}
		if match {
			require(found == nil, "ambiguous_turn")
			found = turn
		}
	}
	require(found != nil, "no_turn_evidence")
	t.started(found)
	switch found["status"] {
	case "completed":
		items, _ := found["items"].([]any)
		var output string
		for _, it := range items {
			m := it.(obj)
			if m["type"] == "agentMessage" {
				output = str(m, "text")
			}
		}
		require(output != "", "missing_result")
		t.deliver(output)
		t.State = "completed"
	case "failed":
		t.State = "failed"
		t.Reason = classify(encode(found["error"]))
	case "interrupted":
		t.State = "interrupted"
	case "inProgress":
		require(live, "server_lost")
		t.State = "running"
		t.watch(r, -1)
	default:
		panic("unknown_turn")
	}
}

var afterSend = func(*rpc) {}

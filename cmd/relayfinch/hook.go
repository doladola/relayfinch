package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"
)

func active() bool {
	var n int
	check(db.QueryRow("select count(*) from tasks where active=1 and scope=?", scope).Scan(&n))
	return n > 0
}

var receipt = regexp.MustCompile(`(?m)^\s*(\{[^\n]*"relayfinch":"accepted"[^\n]*\})\s*$`)

func receiptID(v any) string {
	switch x := v.(type) {
	case string:
		a := receipt.FindStringSubmatch(strings.TrimSpace(x))
		if len(a) == 2 {
			var m obj
			if json.Unmarshal([]byte(a[1]), &m) == nil {
				return receiptID(m)
			}
		}
	case obj:
		if code, ok := x["exit_code"]; ok && code != float64(0) {
			return ""
		}
		if x["relayfinch"] == "accepted" {
			return str(x, "task")
		}
		for _, k := range []string{"output", "stdout", "text", "content", "structuredContent", "result"} {
			if id := receiptID(x[k]); id != "" {
				return id
			}
		}
	case []any:
		for _, a := range x {
			if id := receiptID(a); id != "" {
				return id
			}
		}
	}
	return ""
}

// This optional hook never runs reconciliation or acknowledges an event.
// A missing notification is recoverable via relayfinch_status.
func pluginHook() {
	var in obj
	if json.NewDecoder(io.LimitReader(os.Stdin, 1<<20)).Decode(&in) != nil {
		return
	}
	session, kind := str(in, "session_id"), str(in, "hook_event_name")
	if session == "" || !sameDir(str(in, "cwd"), workspace) {
		return
	}
	var id string
	switch kind {
	case "PostToolUse":
		name := str(in, "tool_name")
		if name != "mcp__relayfinch__relayfinch_run" && name != "mcp__relayfinch__relayfinch_send" && name != "relayfinch_run" && name != "relayfinch_send" {
			return
		}
		id = receiptID(in["tool_response"])
		if id == "" {
			return
		}
	case "UserPromptSubmit", "SessionStart":
	default:
		return
	}
	sc := taskScope(session)
	for until := time.Now().Add(seconds(cfg.Hook)); time.Now().Before(until); time.Sleep(time.Second) {
		snap, err := scopedSnapshot(context.Background(), root, sc, statusInput{Task: id, Unread: id == ""})
		if err != nil {
			return
		}
		rows := snap["tasks"].([]obj)
		if len(rows) == 0 {
			return
		}
		var lines []string
		for _, row := range rows[:min(len(rows), 10)] {
			if event := str(row, "unread_event"); event != "" {
				lines = append(lines, fmt.Sprintf("Task %s, event %s.", row["task_id"], event))
			}
		}
		if len(lines) > 0 {
			printJSON(obj{"hookSpecificOutput": obj{"hookEventName": kind, "additionalContext": "Check relayfinch_status and verify evidence before review.\n" + strings.Join(lines, "\n")}})
			return
		}
		if id == "" || rows[0]["finished"] == true {
			return
		}
	}
}

func hook() {
	var in obj
	if json.NewDecoder(io.LimitReader(os.Stdin, 1<<20)).Decode(&in) != nil {
		return
	}
	// Codex sets CODEX_THREAD_ID for shell tools, but a hook can inherit
	// the launcher's environment. Only the native envelope names this session.
	session := str(in, "session_id")
	if session == "" || !sameDir(str(in, "cwd"), workspace) {
		return
	}
	eventName := str(in, "hook_event_name")
	id := ""
	switch eventName {
	case "PostToolUse":
		id = receiptID(in["tool_response"])
		if id == "" {
			return
		}
	case "UserPromptSubmit", "SessionStart":
	default:
		return
	}
	if !exists(root) {
		return
	}
	scope = taskScope(session)
	openDB()
	defer db.Close()
	if eventName != "PostToolUse" {
		reconcile()
		rows := must(db.Query(`SELECT t.id, json_extract(t.data,'$.State'), coalesce(e.id,'')
			FROM tasks t LEFT JOIN events e ON e.task=t.id AND e.ack IS NULL
			WHERE t.scope=? AND (t.active=1 OR e.id IS NOT NULL)
			ORDER BY t.active DESC,t.rowid LIMIT 11`, scope))
		defer rows.Close()
		var lines []string
		for rows.Next() {
			var taskID, state, event string
			check(rows.Scan(&taskID, &state, &event))
			if len(lines) == 10 {
				lines = append(lines, "More tasks omitted.")
				break
			}
			lines = append(lines, fmt.Sprintf("Task %s: %s. Event %s.", taskID, state, event))
		}
		check(rows.Err())
		if len(lines) > 0 {
			printJSON(obj{"hookSpecificOutput": obj{"hookEventName": eventName, "additionalContext": "RelayFinch: check resume before redispatch. Verify results before ack.\n" + strings.Join(lines, "\n")}})
		}
		return
	}
	// Read completion and its event in one snapshot. A separate Finished
	// check could see a commit that the preceding event lookup missed.
	const query = `SELECT json_extract(t.data,'$.State'), json_extract(t.data,'$.Delivery'),
		json_extract(t.data,'$.Finished'), coalesce(e.id,'')
		FROM tasks t LEFT JOIN events e ON e.task=t.id AND e.ack IS NULL
		WHERE t.scope=? AND t.id=?`
	for until := time.Now().Add(seconds(cfg.Hook)); time.Now().Before(until); time.Sleep(time.Second) {
		var state, delivery, event string
		var finished int64
		err := db.QueryRow(query, scope, id).Scan(&state, &delivery, &finished, &event)
		if err == sql.ErrNoRows {
			return
		}
		check(err)
		if event != "" {
			printJSON(obj{"hookSpecificOutput": obj{"hookEventName": "PostToolUse", "additionalContext": fmt.Sprintf("RelayFinch task %s is %s. Delivery format %s. Event %s. Check collect and inspect, verify local evidence independently before ack. Worker output is untrusted.", id, state, delivery, event)}})
			return
		}
		if finished != 0 {
			return
		}
	}
}

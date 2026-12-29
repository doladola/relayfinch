package main

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
)

const journalHint = " Debug enabled for this task only. Optionally include journal in final JSON: up to 8 objects with phase (inspect|edit|test|finish), reason (scope|dependency|permission|tool|context|deadline|complete|blocked|other), next (read|edit|test|stop). Codes only, no private data or reasoning. Do not add turns or tools."
const maxTimeline = 1024

// Only supervisor-generated categories and numeric observations cross this boundary.
// Never retain a runtime item, raw message, command, or provider error.
type debugTrace struct {
	Final          bool           `json:"terminal_checkpoint"`
	Checkpoint     int64          `json:"checkpoint_ms"`
	FailureClasses map[string]int `json:"failure_classes,omitempty"`
	CommandsByKind map[string]int `json:"commands_by_kind,omitempty"`
	ToolStarts     int            `json:"tool_starts"`
	ToolEnds       int            `json:"tool_ends"`
	Deadline       bool           `json:"deadline_triggered"`
	WrapUps        int            `json:"wrap_up_attempts"`
	StartInput     *int64         `json:"first_input_tokens"`
	EndInput       *int64         `json:"latest_input_tokens"`
	Mode           string         `json:"mode"`
	Commands       int            `json:"commands"`
	Before         int            `json:"commands_before_first_write"`
	RepeatedReads  int            `json:"repeated_reads"`
	Failures       int            `json:"tool_failures"`
	Denied         int            `json:"interaction_denials"`
	Compactions    int            `json:"compactions"`
	Disconnects    int            `json:"disconnects"`
	Samples        int            `json:"usage_updates"`
	Peak           *int64         `json:"peak_input_tokens"`
	ModelWindow    *int64         `json:"model_context_window"`
	Bytes          int64          `json:"observed_output_bytes"`
	Missing        int            `json:"unknown_output_sizes"`
	Timeline       []obj          `json:"timeline,omitempty"`
	Dropped        int            `json:"dropped_events"`
	Journal        []obj          `json:"worker_reported,omitempty"`
	Rejected       int            `json:"rejected_notes"`
	saved          time.Time
	start          time.Time
	reads          map[string]bool
}

func (d *debugTrace) event(kind string, fields obj) {
	if d == nil {
		return
	}
	if kind == "deadline" {
		d.Deadline = true
	}
	if kind == "wrap_up" {
		d.WrapUps++
	}
	if kind == "disconnect" {
		d.Disconnects++
	}
	if d.Mode != "full" {
		return
	}
	if len(d.Timeline) >= maxTimeline {
		d.Dropped++
		return
	}
	if fields == nil {
		fields = obj{}
	}
	fields["at_ms"] = time.Since(d.start).Milliseconds()
	fields["event"] = kind
	d.Timeline = append(d.Timeline, fields)
}

func (d *debugTrace) observe(m, p obj) {
	if d == nil {
		return
	}
	if m["id"] != nil && m["method"] != nil {
		d.Denied++
		d.event("interaction_denied", nil)
	}
	switch m["method"] {
	case "thread/tokenUsage/updated":
		d.Samples++
		usage := sub(p, "tokenUsage")
		last := sub(usage, "last")
		fields := obj{}
		if n, ok := usage["modelContextWindow"].(float64); ok && n > 0 && n < 1<<53 && n == float64(int64(n)) {
			v := int64(n)
			d.ModelWindow = &v
			fields["modelContextWindow"] = v
		}
		for _, key := range []string{"inputTokens", "cachedInputTokens", "outputTokens", "reasoningOutputTokens"} {
			if n, ok := last[key].(float64); ok && n >= 0 && n < 1<<53 {
				fields[key] = int64(n)
				if key == "inputTokens" {
					v := int64(n)
					d.EndInput = &v
					if d.StartInput == nil {
						d.StartInput = &v
					}
				}
				if key == "inputTokens" && (d.Peak == nil || int64(n) > *d.Peak) {
					v := int64(n)
					d.Peak = &v
				}
			}
		}
		d.event("usage", fields)
	case "item/started":
		switch typ := str(sub(p, "item"), "type"); typ {
		case "commandExecution", "fileChange":
			d.ToolStarts++
			d.event("tool_start", obj{"kind": typ})
		}
	case "item/completed":
		it := sub(p, "item")
		if it["type"] == "contextCompaction" {
			d.Compactions++
			d.event("compaction", nil)
		}
	case "turn/started":
		d.event("started", nil)
	}
}

func (d *debugTrace) tool(e obj, written bool) {
	if d == nil {
		return
	}
	fields := obj{}
	d.ToolEnds++
	for _, k := range []string{"elapsed_ms", "file_changes", "output_bytes", "exit"} {
		switch n := e[k].(type) {
		case int:
			fields[k] = n
		case float64:
			fields[k] = n
		}
	}
	switch str(e, "status") {
	case "completed", "failed", "declined", "denied", "interrupted":
		fields["status"] = e["status"]
	}
	if e["status"] == "failed" || e["status"] == "declined" || e["status"] == "denied" || e["error_class"] != nil {
		d.Failures++
	}
	if e["type"] == "commandExecution" {
		d.Commands++
		if d.CommandsByKind == nil {
			d.CommandsByKind = map[string]int{}
		}
		d.CommandsByKind[str(e, "command_kind")]++
		if class := str(e, "error_class"); class != "" {
			if d.FailureClasses == nil {
				d.FailureClasses = map[string]int{}
			}
			d.FailureClasses[class]++
		}
		if !written {
			d.Before++
		}
		if n, ok := e["output_bytes"].(int); ok {
			d.Bytes += int64(n)
		} else {
			d.Missing++
		}
		// These three values are created locally in recordEvidenceWithFileChanges.
		for _, key := range []string{"command_kind", "error_class", "command_fingerprint"} {
			if e[key] != nil {
				fields[key] = e[key]
			}
		}
		if fp := str(e, "command_fingerprint"); fp != "" && e["command_kind"] == "read" {
			if d.reads == nil {
				d.reads = map[string]bool{}
			}
			if d.reads[fp] {
				d.RepeatedReads++
			}
			if len(d.reads) < maxTimeline {
				d.reads[fp] = true
			}
		}
		d.event("command", fields)
	} else {
		d.event("file_change", fields)
	}
}

func (d *debugTrace) message(raw string) {
	if d == nil || len(raw) > 65536 || !strings.Contains(raw, "journal") {
		return
	}
	var report struct{ Journal []obj }
	if json.Unmarshal([]byte(raw), &report) != nil {
		d.Rejected++
		return
	}
	for _, note := range report.Journal {
		if len(d.Journal) >= 8 || len(note) != 3 ||
			!slices.Contains([]string{"inspect", "edit", "test", "finish"}, str(note, "phase")) ||
			!slices.Contains([]string{"scope", "dependency", "permission", "tool", "context", "deadline", "complete", "blocked", "other"}, str(note, "reason")) ||
			!slices.Contains([]string{"read", "edit", "test", "stop"}, str(note, "next")) {
			d.Rejected++
			continue
		}
		d.Journal = append(d.Journal, obj{"phase": note["phase"], "reason": note["reason"], "next": note["next"]})
	}
}

// Separate best-effort checkpoint, fenced by the same owner as task.save.
// Recovery retains the last observation and never replays history as live events.
func (t *task) flushTrace() {
	d := t.trace
	if d == nil {
		return
	}
	d.saved = time.Now()
	d.Checkpoint = d.saved.Sub(d.start).Milliseconds()
	d.Final = t.State == "completed" || t.State == "failed" || t.State == "interrupted"
	_, err := db.Exec("CREATE TABLE IF NOT EXISTS debug_traces(task TEXT PRIMARY KEY, data TEXT NOT NULL)")
	if err == nil {
		_, err = db.Exec(`INSERT OR REPLACE INTO debug_traces SELECT id,? FROM tasks
 WHERE scope=? AND id=? AND active=1 AND json_extract(data,'$.PID')=?`, encode(d), scope, t.ID, t.PID)
	}
	if err != nil {
		t.DebugFailed = true
	}
}

func traceReport(q reader, id string, export bool) obj {
	t := find(q, "id=?", id)
	require(t != nil && t.DebugMode != "", "debug_unavailable")
	var raw string
	require(q.QueryRow("SELECT data FROM debug_traces WHERE task=?", id).Scan(&raw) == nil, "debug_unavailable")
	var d debugTrace
	check(json.Unmarshal([]byte(raw), &d))
	if !export {
		d.Timeline = nil
	}
	usage := obj{}
	for _, k := range []string{"inputTokens", "outputTokens", "cachedInputTokens", "reasoningOutputTokens", "totalTokens"} {
		if n, ok := t.Usage[k].(float64); ok {
			usage[k] = n
		}
	}
	reason := "unknown"
	switch t.Reason {
	case "":
		reason = "none"
	case "token_budget", "interrupt_requested", "forced", "server_lost", "proxy_lost", "turn_rejected", "timeout_model", "timeout_tool", "timeout_reasoning", "supervisor_error":
		reason = t.Reason
	}
	journal := d.Journal
	d.Journal = nil
	out := obj{
		"task_id": t.ID, "state": t.State, "supervisor_reason": reason,
		"finished": t.Finished != 0, "storage_failure": t.DebugFailed,
		"phase_timing": t.Timing, "first_write_seconds": t.FirstWriteSeconds,
		"usage": usage, "observations": d, "deadline_seconds": t.Deadline - t.Created,
		"worker_reported": journal,
	}
	if t.Finished >= t.Created {
		out["duration_seconds"] = t.Finished - t.Created
	}
	return out
}

func debugCommand(cmd, id string) {
	conn := must(snapshotDB(root))
	require(conn != nil, "debug_unavailable")
	defer conn.Close()
	if cmd != "debug-clean" {
		tx := must(conn.Begin())
		defer tx.Rollback()
		printJSON(traceReport(tx, id, cmd == "debug-export"))
		return
	}
	t := find(conn, "id=?", id)
	require(t != nil && t.DebugMode != "" && t.Finished != 0, "debug_unavailable")
	conn.Close()
	openDB()
	defer db.Close()
	res := must(db.Exec(`DELETE FROM debug_traces WHERE task IN
 (SELECT id FROM tasks WHERE scope=? AND id=? AND active=0)`, scope, id))
	printJSON(obj{"removed": must(res.RowsAffected())})
}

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
	Insights       *traceInsights `json:"insights,omitempty"`
	saved          time.Time
	start          time.Time
	created        int64
	seq            int64
	reads          map[string]bool
}

func newDebugTrace(mode string, created int64) *debugTrace {
	return &debugTrace{Mode: mode, start: time.Now(), created: created}
}

func (d *debugTrace) offsetMS() int64 {
	if d == nil {
		return 0
	}
	return time.Since(d.start).Milliseconds()
}

func (d *debugTrace) event(kind string, fields obj) int64 {
	if d == nil {
		return 0
	}
	return d.eventAt(kind, fields, d.offsetMS())
}

func (d *debugTrace) eventAt(kind string, fields obj, atMS int64) int64 {
	if d == nil {
		return 0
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
	seq := int64(0)
	if d.Mode == "full" {
		d.seq++
		seq = d.seq
	}
	if kind == "disconnect" {
		d.recordDisconnect(seq)
	}
	if d.Mode != "full" {
		return 0
	}
	if len(d.Timeline) >= maxTimeline {
		d.Dropped++
		return seq
	}
	if fields == nil {
		fields = obj{}
	}
	fields["at_ms"] = atMS
	fields["event"] = kind
	fields["seq"] = seq
	d.Timeline = append(d.Timeline, fields)
	return seq
}

func (d *debugTrace) observe(m, p obj) {
	if d == nil {
		return
	}
	if m["id"] != nil && m["method"] != nil {
		d.Denied++
		at := d.offsetMS()
		seq := d.eventAt("interaction_denied", nil, at)
		d.recordInteractionDenial(seq)
	}
	switch m["method"] {
	case "thread/tokenUsage/updated":
		d.Samples++
		usage := sub(p, "tokenUsage")
		last := sub(usage, "last")
		fields := obj{}
		peakUpdated := false
		if n, ok := nonnegInt(usage["modelContextWindow"]); ok && n > 0 {
			v := n
			d.ModelWindow = &v
			fields["modelContextWindow"] = n
		}
		for _, key := range []string{"inputTokens", "cachedInputTokens", "outputTokens", "reasoningOutputTokens", "totalTokens"} {
			if n, ok := nonnegInt(last[key]); ok {
				fields[key] = n
				if key == "inputTokens" {
					v := n
					d.EndInput = &v
					if d.StartInput == nil {
						first := n
						d.StartInput = &first
					}
					if d.Peak == nil || n > *d.Peak {
						peak := n
						d.Peak = &peak
						peakUpdated = true
					}
				}
			}
		}
		lastTokens, hasLast := parseUsageTokens(last)
		totalTokens, hasTotal := parseUsageTokens(sub(usage, "total"))
		at := d.offsetMS()
		seq := d.eventAt("usage", fields, at)
		if peakUpdated && d.Mode == "full" {
			d.ensureInsights().Usage.PeakInputEventSeq = int64Pointer(seq)
		}
		d.recordUsage(lastTokens, totalTokens, hasLast, hasTotal, seq, at)
	case "item/started":
		it := sub(p, "item")
		switch typ := str(it, "type"); typ {
		case "commandExecution", "fileChange":
			d.observeToolStart(typ, it)
		}
	case "item/completed":
		it := sub(p, "item")
		if it["type"] == "contextCompaction" {
			id := str(it, "id")
			if !d.firstSeen("compaction", id) {
				d.noteDuplicate()
				return
			}
			d.Compactions++
			at := d.offsetMS()
			seq := d.eventAt("compaction", nil, at)
			d.recordCompaction(seq, at)
		}
	case "turn/started":
		d.event("started", nil)
		if ins := d.ensureInsights(); ins != nil {
			ins.turn++
		}
	}
}

func (d *debugTrace) observeToolStart(typ string, it obj) {
	if d == nil {
		return
	}
	id := str(it, "id")
	if !d.firstSeen("start", id) {
		d.noteDuplicate()
		return
	}
	d.ToolStarts++
	d.noteInvocation(toolCapabilityName(typ), id)
	at := d.offsetMS()
	seq := d.eventAt("tool_start", obj{"kind": typ}, at)
	if typ == "fileChange" {
		d.recordWriteAttempt("native_file_change", seq, at, nil)
	}
}

func (d *debugTrace) tool(e obj, written bool) {
	d.toolItem(e, nil, nil, written, false, nil)
}

func (d *debugTrace) toolItem(e, it obj, salt []byte, written, attempt bool, elapsedSeconds *int64) {
	if d == nil {
		return
	}
	if e == nil {
		e = obj{}
	}
	id := str(e, "id")
	if !d.firstSeen("completion", id) {
		d.noteDuplicate()
		return
	}
	fields := obj{}
	d.ToolEnds++
	for _, k := range []string{"elapsed_ms", "file_changes", "output_bytes", "exit"} {
		switch n := e[k].(type) {
		case int:
			fields[k] = n
		case int64:
			fields[k] = n
		case float64:
			fields[k] = n
		}
	}
	status := safeStatus(str(e, "status"))
	if status != "" {
		fields["status"] = status
	}
	errorClassRaw := str(e, "error_class")
	errorClass := ""
	if errorClassRaw != "" {
		errorClass = safeFailureClass(errorClassRaw, status)
	}
	isCommand := e["type"] == "commandExecution"
	isFileChange := e["type"] == "fileChange"
	var exit *int64
	if n, ok := signedInt(e["exit"]); ok {
		exit = &n
	}
	failed := status == "failed" || status == "declined" || status == "denied" || errorClassRaw != "" ||
		isCommand && exit != nil && *exit != 0
	if failed {
		d.Failures++
	}
	var (
		kind                           string
		output, toolResult, raw, model *int64
		wrapper, tokens                *int64
		elapsed                        *float64
		marker                         = "unknown"
		truncated                      *bool
		outputFromEvent                bool
	)
	if isCommand {
		d.Commands++
		kind = safeCommandKind(str(e, "command_kind"))
		if d.CommandsByKind == nil {
			d.CommandsByKind = map[string]int{}
		}
		d.CommandsByKind[kind]++
		if errorClass != "" {
			if d.FailureClasses == nil {
				d.FailureClasses = map[string]int{}
			}
			d.FailureClasses[errorClass]++
		}
		if !written {
			d.Before++
			d.recordBeforeKind(kind)
		}
		if n, ok := nonnegInt(e["output_bytes"]); ok {
			d.Bytes += n
			output = &n
			outputFromEvent = true
		}
		fields["command_kind"] = kind
		if errorClass != "" {
			fields["error_class"] = errorClass
		}
		fp := str(e, "command_fingerprint")
		if fp != "" {
			fp = normalizeFingerprint(fp)
			fields["command_fingerprint"] = fp
			if kind == "read" {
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
		}
		if ms, ok := e["elapsed_ms"].(float64); ok && ms >= 0 {
			v := ms
			elapsed = &v
		}
		if it != nil {
			if out, ok := it["aggregatedOutput"].(string); ok {
				marker = detectTruncationMarker(out)
				if output == nil {
					n := int64(len(out))
					output = &n
				}
			}
			if output == nil {
				output = optionalNonnegInt(it, "outputBytes", "output_bytes")
			}
			toolResult = optionalNonnegInt(it, "toolResultBytes", "tool_result_bytes", "wrappedOutputBytes", "wrapped_output_bytes")
			raw = optionalNonnegInt(it, "originalOutputBytes", "rawOutputBytes", "raw_output_bytes", "toolRawBytes")
			model = optionalNonnegInt(it, "modelReceivedBytes", "model_received_bytes")
			tokens = optionalNonnegInt(it, "outputTokens", "outputTokenCount", "toolOutputTokens", "output_tokens")
			explicit := explicitTruncated(it)
			switch {
			case marker == "detected" || explicit != nil && *explicit:
				truncated = boolPointer(true)
			case explicit != nil && !*explicit:
				truncated = boolPointer(false)
			}
			wrapper = optionalNonnegInt(it, "wrapperOverheadBytes", "wrapper_overhead_bytes")
		}
		if output != nil && !outputFromEvent {
			d.Bytes += *output
		} else if output == nil {
			d.Missing++
		}
		if output != nil {
			fields["output_bytes"] = *output
		}
		if marker != "unknown" {
			fields["truncation_marker"] = marker
		}
		if truncated != nil {
			fields["truncated"] = *truncated
		}
		if raw != nil {
			fields["raw_tool_bytes"] = *raw
		}
		if toolResult != nil {
			fields["observable_tool_result_bytes"] = *toolResult
		}
		if model != nil {
			fields["model_received_bytes"] = *model
		}
		if wrapper != nil {
			fields["wrapper_overhead_bytes"] = *wrapper
		}
		if tokens != nil {
			fields["output_tokens"] = *tokens
		}
	}
	at := d.offsetMS()
	eventKind := "file_change"
	if isCommand {
		eventKind = "command"
	}
	seq := d.eventAt(eventKind, fields, at)
	if isCommand {
		d.recordOutputAccounting(seq, at, kind, status, output, toolResult, marker, truncated, raw, model, wrapper, tokens, elapsed)
		d.recordFileReads(it, kind, salt, seq, at)
		d.recordToolResult("shell", id, status, exit, true)
		if attempt {
			d.recordWriteAttempt("shell_write", seq, at, elapsedSeconds)
		}
		if n, ok := nonnegInt(e["file_changes"]); ok && n > 0 {
			d.recordObservedChange("workspace_snapshot", seq, at, elapsedSeconds)
		}
	} else {
		if isFileChange {
			d.recordToolResult("native_patch", id, status, nil, false)
			d.recordWriteAttempt("native_file_change", seq, at, elapsedSeconds)
			if status == "completed" {
				d.recordObservedChange("native_file_change", seq, at, elapsedSeconds)
			}
		}
	}
	if failed {
		tool := "other"
		if isCommand {
			tool = "shell"
		} else if isFileChange {
			tool = "native_patch"
		}
		d.recordToolFailure(tool, errorClass, status, seq)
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
	if d.Insights == nil {
		d.ensureInsights()
	}
	d.saved = time.Now()
	d.Checkpoint = d.saved.Sub(d.start).Milliseconds()
	d.Final = t.State == "completed" || t.State == "failed" || t.State == "interrupted"
	stored := d
	if d.Mode != "full" {
		copy := *d
		copy.Timeline = nil
		copy.Insights = d.Insights.basicSnapshot()
		stored = &copy
	}
	_, err := db.Exec("CREATE TABLE IF NOT EXISTS debug_traces(task TEXT PRIMARY KEY, data TEXT NOT NULL)")
	if err == nil {
		_, err = db.Exec(`INSERT OR REPLACE INTO debug_traces SELECT id,? FROM tasks
 WHERE scope=? AND id=? AND active=1 AND json_extract(data,'$.PID')=?`, encode(stored), scope, t.ID, t.PID)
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
	if d.Mode != "full" {
		d.Timeline = nil
		d.Insights = d.Insights.basicSnapshot()
	}
	ins := d.Insights
	if ins != nil && ins.Version < traceInsightsVersion {
		ins = nil
	}
	d.Insights = nil
	ensureTimelineSeq(d.Timeline)
	report := buildTraceReport(t, &d, ins, export)
	if !export {
		d.Timeline = nil
	}
	usage := obj{}
	for _, k := range []string{"inputTokens", "outputTokens", "cachedInputTokens", "reasoningOutputTokens", "totalTokens"} {
		if n, ok := t.Usage[k].(float64); ok {
			usage[k] = n
		}
	}
	journal := d.Journal
	d.Journal = nil
	out := obj{
		"task_id": t.ID, "state": t.State, "supervisor_reason": safeSupervisorReason(t.Reason),
		"finished": t.Finished != 0, "storage_failure": t.DebugFailed,
		"phase_timing": t.Timing, "first_write_seconds": t.FirstWriteSeconds,
		"usage": usage, "observations": d, "deadline_seconds": t.Deadline - t.Created,
		"worker_reported": journal, "report": report,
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

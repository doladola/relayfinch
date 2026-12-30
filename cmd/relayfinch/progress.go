package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// The supervisor keeps one random key in memory for this task only.
// A fingerprint permits equality checks without persisting a reusable command hash.
func (t *task) recordEvidence(it obj, at int64, salt []byte) {
	t.recordEvidenceWithFileChanges(it, at, salt, 0, false)
}

func (t *task) recordEvidenceWithFileChanges(it obj, at int64, salt []byte, fileChanges int, known bool) {
	e := obj{"id": it["id"], "type": it["type"], "status": it["status"], "exit": it["exitCode"]}
	isFileChange := it["type"] == "fileChange"
	isCommand := it["type"] == "commandExecution"
	var elapsedSeconds *int64
	if t.Created > 0 && at >= t.Created {
		elapsed := at - t.Created
		e["elapsed_seconds"] = elapsed
		elapsedSeconds = &elapsed
		if t.FirstWriteSeconds == nil && (isFileChange && it["status"] == "completed" || isCommand && known && fileChanges > 0) {
			t.FirstWriteSeconds = &elapsed
		}
	}
	if n, ok := t.Usage["totalTokens"].(float64); ok && n >= 0 {
		e["usage_at_event"] = n
	}
	if isCommand {
		if ms, ok := it["durationMs"].(float64); ok && ms >= 0 {
			e["elapsed_ms"] = ms
		}
		if known {
			e["file_changes"] = fileChanges
		}
		cmd := str(it, "command")
		if cmd != "" {
			mac := hmac.New(sha256.New, salt)
			mac.Write([]byte(cmd))
			e["command_fingerprint"] = hex.EncodeToString(mac.Sum(nil)[:12])
		}
		e["command_kind"] = commandKind(it)
		output, known := it["aggregatedOutput"].(string)
		if known {
			e["output_bytes"] = len(output)
		}
		if exit, _ := it["exitCode"].(float64); it["status"] == "failed" || exit != 0 {
			e["error_class"] = commandFailure(output)
		}
	}
	attempt := t.trace != nil && isCommand && isWriteAttempt(it)
	t.trace.toolItem(e, it, salt, t.FirstWriteSeconds != nil, attempt, elapsedSeconds)
	t.Evidence = append(t.Evidence, e)
}

// Classification is diagnostic only. Neither tool arguments nor output are trusted.
func commandKind(it obj) string {
	actions, _ := it["commandActions"].([]any)
	for _, v := range actions {
		action, _ := v.(obj)
		switch str(action, "type") {
		case "read", "search", "listFiles":
			return str(action, "type")
		}
	}
	cmd := " " + strings.ToLower(str(it, "command")) + " "
	for _, pair := range [][2]string{
		{"go test ", "test"}, {"pytest ", "test"}, {"test_plugin.py ", "test"},
		{"go build ", "build"}, {"go vet ", "check"}, {"gofmt ", "format"},
		{"get-content ", "read"}, {"rg ", "search"}, {"select-string ", "search"},
		{"set-content ", "write"}, {"apply_patch ", "write"},
	} {
		if strings.Contains(cmd, " "+pair[0]) {
			return pair[1]
		}
	}
	return "other"
}

func commandFailure(output string) string {
	lower := strings.ToLower(output)
	for _, pair := range [][2]string{
		{"permission denied", "permission_denied"}, {"access is denied", "permission_denied"}, {"拒绝访问", "permission_denied"},
		{"command not found", "tool_missing"}, {"commandnotfoundexception", "tool_missing"}, {"is not recognized as", "tool_missing"},
		{"no such file or directory", "path_missing"}, {"cannot find path", "path_missing"},
		{"build failed", "build_failed"}, {"--- fail:", "test_failed"}, {"timed out", "timeout"},
		{"python was not found; run without arguments to install from the microsoft store", "tool_missing"},
		{"login shell is disabled by config", "shell_disabled"},
		{"requires a utf-8 patch argument", "invalid_patch_argument"},
	} {
		if strings.Contains(lower, pair[0]) {
			return pair[1]
		}
	}
	return "unknown"
}

const (
	wrapUpSoon = "At most five minutes remain. Stop expanding scope. Finish the current safe edit and only essential offline checks. Prepare the required JSON with remaining issues."
	wrapUpNow  = "At most two minutes remain. Stop tool use and return the required JSON now. Report incomplete work as partial and list skipped checks. Do not claim unverified success."
)

// Only the live, acknowledged develop turn may receive a fixed reminder.
// Skip missed stages, short diagnostics, and turns already being stopped.
func (t *task) wrapUpDue(at int64) (int, string) {
	if t.Template != "develop" || t.Permission != "workspace-write" || t.State != "running" ||
		t.Phase != "acknowledged" || t.Thread == "" || t.Turn == "" || t.Reason != "" || t.Finished != 0 ||
		t.Deadline-t.Created <= 300 || at >= t.Deadline {
		return 0, ""
	}
	switch left := t.Deadline - at; {
	case left <= 120 && t.WrapUpStage < 2:
		return 2, wrapUpNow
	case left <= 300 && t.WrapUpStage < 1:
		return 1, wrapUpSoon
	}
	return 0, ""
}

// Fail closed on a changed or unavailable grant without disabling the hard timeout.
func (t *task) wrapUpAllowed() (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	if flag(db, "disabled") != "" || flag(db, "pause") != "" {
		return false
	}
	// The current snapshot was saved before this check. A daily limit can
	// already be reached by other tasks even when this turn has no usage yet.
	limits := readLimits(db)
	total, _ := t.Usage["totalTokens"].(float64)
	if (limits.Task > 0 && int64(total) >= limits.Task) || (limits.Daily > 0 && dailyTokens(db) >= limits.Daily) {
		return false
	}
	if t.Project != "" {
		return verifyProject(db, t.Project).Permission == "workspace-write"
	}
	return flag(db, "grant:"+scope) == "workspace-write"
}

func (t *task) autoWrapUp(send func(string, obj) int) {
	stage, message := t.wrapUpDue(now())
	if stage == 0 {
		return
	}
	// Persist before sending. A lost acknowledgement cannot cause a replay.
	t.WrapUpStage = stage
	t.save(false)
	if !t.wrapUpAllowed() || now() >= t.Deadline {
		return
	}
	t.trace.event("wrap_up", obj{"stage": stage})
	send("turn/steer", obj{"threadId": t.Thread, "expectedTurnId": t.Turn, "input": []obj{{"type": "text", "text": message}}})
}

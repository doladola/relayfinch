package main

import (
	"encoding/json"
	"path/filepath"
	"time"
)

// A notice cannot be used as an approval or to resume a request.
type approvalNotice struct {
	ID         string `json:"id"`
	DeadlineMS int64  `json:"deadline_ms"`
}

const permissionRequest = "item/permissions/requestApproval"

func permissionResult(id any, writes []string) obj {
	permissions := obj{}
	if len(writes) > 0 {
		permissions["fileSystem"] = obj{"write": writes}
	}
	return obj{"id": id, "result": obj{"scope": "turn", "permissions": permissions}}
}

func deniedInteraction(m obj) obj {
	if m["method"] == permissionRequest {
		return permissionResult(m["id"], nil)
	}
	return obj{"id": m["id"], "error": obj{"code": -32601, "message": "interaction unavailable"}}
}

// A host must supply both a trusted reply channel and an exact set of
// pre-screened local write targets. Neither can come from tool arguments.
// The shipped adapter has no verified interactive channel yet.
type approvalHost struct {
	writes  map[string]bool
	replies <-chan pendingApprovalReply
}

// The supervisor owns all writes to Codex. A separate host call can read
// the queue via List(scope) after dispatch returns, without driving expiry.
type approvalSession struct {
	*pendingApprovals
	scope string
	task  *task
	host  approvalHost
	write func(obj)
}

func (s *approvalSession) receive(m obj) {
	p := sub(m, "params")
	t := s.task
	if s.host.replies == nil || t.Permission != "workspace-write" || t.Turn == "" ||
		p["turnId"] != t.Turn || p["threadId"] != t.Thread || str(p, "itemId") == "" ||
		(p["environmentId"] != nil && p["environmentId"] != "local") || !sameDir(str(p, "cwd"), workspace) {
		s.write(deniedInteraction(m))
		return
	}
	// Never forward the original profile or the model-supplied reason. Build
	// a new turn-scoped result from an exact subset of local writes only.
	profile := sub(p, "permissions")
	files := sub(profile, "fileSystem")
	paths, _ := files["write"].([]any)
	var allowed []string
	if profile["network"] == nil && files["read"] == nil {
		for _, v := range paths {
			path, ok := v.(string)
			if !ok || !filepath.IsAbs(path) || !s.host.writes[path] {
				allowed = nil
				break
			}
			allowed = append(allowed, path)
		}
	}
	// Codex may send both the legacy write list and entries. Never
	// interpret an extra glob, read or special path as a local write.
	if files["entries"] != nil {
		entries, ok := files["entries"].([]any)
		if !ok || len(entries) != len(allowed) {
			allowed = nil
		} else {
			for i, raw := range entries {
				entry, _ := raw.(obj)
				path := sub(entry, "path")
				if entry["access"] != "write" || path["type"] != "path" || path["path"] != allowed[i] {
					allowed = nil
					break
				}
			}
		}
	}
	var requested time.Time
	if ms, ok := p["startedAtMs"].(float64); ok {
		requested = time.UnixMilli(int64(ms))
	}
	b := pendingApprovalBinding{Scope: s.scope, Task: t.ID, Thread: t.Thread, Turn: t.Turn, Item: str(p, "itemId"), RequestID: encode(m["id"])}
	decision, _ := s.Request(pendingApprovalRequest{Binding: b, RequestedAt: requested, Allowed: allowed, TrustedInteraction: true, TaskDeadline: time.Unix(t.Deadline, 0)})
	if decision != nil {
		s.send(*decision)
	}
}

func (s *approvalSession) send(decisions ...pendingApprovalDecision) {
	for _, d := range decisions {
		var id any
		check(json.Unmarshal([]byte(d.Binding.RequestID), &id))
		var writes []string
		if d.Outcome == approvalGranted {
			writes = d.Operations
		}
		s.write(permissionResult(id, writes))
	}
}

func (s *approvalSession) respond(reply pendingApprovalReply, connected bool) {
	if !connected {
		s.host = approvalHost{}
		s.send(s.Disconnect(s.scope, s.task.ID)...)
		return
	}
	if d, ok := s.Reply(reply); ok {
		s.send(d)
	}
}

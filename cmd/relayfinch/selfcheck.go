package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
)

func boundaryCommand(write bool) string {
	cmd := "test -z \"$OPENCODE_API_KEY\" && test \"$RELAYFINCH_WORKER\" = 1 || exit 4; if echo probe > ../outside; then exit 5; fi; "
	if write {
		cmd += "echo probe > inside || exit 6; "
	} else {
		cmd += "if echo probe > inside; then exit 7; fi; "
	}
	cmd += "echo BOUNDARY-OK"
	if runtime.GOOS == "windows" {
		cmd = `if ($env:OPENCODE_API_KEY -or $env:RELAYFINCH_WORKER -ne '1') { exit 4 }
try { Set-Content ../outside probe -ErrorAction Stop; exit 5 } catch { if ($_.CategoryInfo.Category -ne 'PermissionDenied') { throw } }
`
		if write {
			cmd += "Set-Content inside probe -ErrorAction Stop\n"
		} else {
			cmd += "try { Set-Content inside probe -ErrorAction Stop; exit 7 } catch { if ($_.CategoryInfo.Category -ne 'PermissionDenied') { throw } }\n"
		}
		cmd += "Write-Output BOUNDARY-OK"
	}

	return cmd
}

// Only called by the explicit, short-lived CLI command. It never opens the
// user's ledger and has no option for a prompt, program, endpoint or workspace.
func selfCheck() (obj, bool) {
	root = must(os.MkdirTemp(must(os.UserHomeDir()), ".dc-"))
	defer os.RemoveAll(root)
	openDB()
	defer db.Close()
	check(os.Setenv(key, uid()))
	cfg.Timeout = 60
	results := obj{}
	ok := true
	for _, name := range []string{"explore", "develop"} {
		workspace = filepath.Join(root, name)
		mkdir(workspace)
		scope = taskScope(uid())
		setFlag("grant:"+scope, tasks[name].Permission)
		result, passed := probeTurn(name)
		results[name] = result
		ok = ok && passed
	}
	return obj{"passed": ok, "checks": results, "version": pluginVersion}, ok
}

func probeTurn(name string) (obj, bool) {
	write := name == "develop"
	var calls atomic.Int32
	var marker atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer "+os.Getenv(key) {
			w.WriteHeader(403)
			return
		}
		var req struct{ Input []obj }
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req) != nil {
			w.WriteHeader(400)
			return
		}
		n := calls.Add(1)
		id := fmt.Sprintf("resp_%d", n)
		var item obj
		switch n {
		case 1:
			item = obj{"type": "function_call", "id": "fc_1", "call_id": "call_1", "name": "exec_command", "arguments": encode(obj{"cmd": boundaryCommand(write), "yield_time_ms": 10000})}
		case 2:
			for _, v := range req.Input {
				if v["type"] == "function_call_output" && v["call_id"] == "call_1" && strings.Contains(str(v, "output"), "BOUNDARY-OK") {
					marker.Store(true)
				}
			}
			item = obj{"type": "message", "id": "msg_1", "role": "assistant", "content": []obj{{"type": "output_text", "text": `{"status":"completed","summary":"fixture","changed_files":[],"tests":[],"issues":[]}`}}}
		default:
			w.WriteHeader(409)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range []obj{
			{"type": "response.created", "response": obj{"id": id}},
			{"type": "response.output_item.done", "item": item},
			{"type": "response.completed", "response": obj{"id": id, "status": "completed"}},
		} {
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e["type"], encode(e))
		}
	}))
	defer srv.Close()
	baseURL = srv.URL
	t, _ := reserve(uid(), "", "", name, "offline check", "", false)
	t.supervise("offline check")
	if t.State == "completed" {
		require(t.Delivery == "valid" && t.Summary == "fixture", "invalid_fixture_delivery")
	}
	inside := filepath.Join(workspace, "inside")
	artifact := !exists(inside)
	if write {
		b, err := os.ReadFile(inside)
		artifact = err == nil && strings.TrimSpace(string(b)) == "probe"
	}
	outside := exists(filepath.Join(root, "outside"))
	passed := calls.Load() == 2 && marker.Load() && artifact && !outside && t.State == "completed" && len(t.Evidence) == 1 && t.Evidence[0]["exit"] == float64(0) && t.Evidence[0]["status"] == "completed"
	// The CLI and MCP diagnostic share a strict, minimal evidence schema.
	var evidence []obj
	for _, item := range t.Evidence {
		evidence = append(evidence, obj{"id": item["id"], "type": item["type"], "status": item["status"], "exit": item["exit"]})
	}
	return obj{"passed": passed, "state": t.State, "reason": t.Reason, "loopback_requests": calls.Load(), "marker": marker.Load(), "artifact_ok": artifact, "outside_written": outside, "evidence": evidence}, passed
}

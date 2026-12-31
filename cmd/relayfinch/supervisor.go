package main

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func seconds(n int) time.Duration { return time.Duration(n) * time.Second }
func (t *task) activity(stage string) {
	t.Activity = stage
	t.LastActivity = now()
}
func turnScratch(permission string, recovering bool) string {
	if recovering || permission != "workspace-write" {
		return ""
	}
	dir := must(os.MkdirTemp(workspace, ".relayfinch-tmp-"))
	mkdir(filepath.Join(dir, "gocache"))
	return dir
}
func cleanupScratch(dir string) {
	if dir == "" {
		return
	}
	for i := 0; i < 20; i++ {
		if os.RemoveAll(dir) == nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func windowsWorkerTip(goos string) string {
	if goos != "windows" {
		return ""
	}
	return "Windows tip: use PowerShell, do not assume Python is installed, prefer the native patch tool if available; if a patch fails, do not repeat the same invocation, use precise UTF8 file edits instead; run tests offline."
}
func workerPrompt(t *task, prompt, goos string) string {
	message := "[relayfinch " + t.ID + "] Work only in the assigned scope. No delegation, other agents, credentials, external services, git management or publishing. Return only JSON with status, summary, changed_files (strings), tests (objects with command and result), issues (strings)."
	if t.Permission == "read-only" {
		message += " This delegation is read-only. Report findings without editing files or running commands that require writes."
	}
	if tip := windowsWorkerTip(goos); tip != "" {
		message += " " + tip
	}
	if t.DebugMode != "" {
		message += journalHint
	}
	return message + "\n" + prompt
}

func (t *task) supervise(prompt string) {
	recovering := t.State == "uncertain"
	t.claim()
	if recovering {
		t.Reason = ""
	} else {
		t.Timing = newPhaseTiming(time.Now())
		if t.DebugMode != "" {
			t.trace = newDebugTrace(t.DebugMode, t.Created)
			t.trace.captureDeclared(t.Permission)
		}
	}
	defer func() {
		if e := recover(); e != nil {
			debug(fmt.Sprint(e))
			t.Reason = "supervisor_error"
			if s, ok := e.(string); ok {
				t.Reason = s
			}
			t.State = "failed"
			if t.Phase != "unsent" {
				t.State = "uncertain"
			}
		}
		t.flushTrace()
		t.save(t.State != "uncertain")
	}()
	home := filepath.Join(root, "homes", t.Home)
	mkdir(home)
	if recovering && t.Phase == "unsent" {
		t.State = "failed"
		t.Reason = "never_sent"
		return
	}
	if t.Project != "" && !recovering {
		t.checkUpstream(now())
		g := verifyProject(db, t.Project)
		cli = g.CLI
		require(flag(db, "disabled") == "" && flag(db, "pause") == "", "dispatch_paused")
	}
	scratch := turnScratch(t.Permission, recovering)
	defer cleanupScratch(scratch)
	workerConfig(home, t.Permission, scratch)
	sock := filepath.Join(root, "run", uid()[:14])
	require(len(sock) < 104, "socket_path_too_long")
	require(!exists(sock), "socket_exists")
	c := command(home, !recovering, "app-server", "--listen", "unix://"+sock)
	t.activity("connecting")
	detach(c)
	bindServer(c)
	attachDebug(c)
	check(c.Start())
	defer func() { c.Process.Kill(); c.Wait(); os.Remove(sock) }()
	stop := contain(c)
	defer stop()
	t.Server = c.Process.Pid
	t.ServerBirth = birth(t.Server)
	t.Socket = sock
	t.save(false)
	r := connect(home, sock, time.Now().Add(seconds(cfg.Start)))
	defer r.close()
	r.init()
	if recovering {
		t.history(r, false)
		return
	}
	args := obj{"cwd": workspace, "model": model, "modelProvider": provider, "sandbox": t.Permission, "approvalPolicy": "never"}
	method := "thread/start"
	if t.Thread != "" {
		method = "thread/resume"
		args["threadId"] = t.Thread
		args["excludeTurns"] = true
	}
	res := r.request(method, args)
	id := str(sub(res, "thread"), "id")
	debug(encode(obj{"model": res["model"], "provider": res["modelProvider"], "cwd": res["cwd"], "sandbox": res["sandbox"]}))
	if t.UpstreamIssued != 0 {
		require(workerWithinLimit(t.Permission, sub(res, "sandbox")), "worker_mismatch")
	}
	mode := strings.ReplaceAll(strings.ToLower(str(sub(res, "sandbox"), "type")), "-", "")
	require(sub(res, "sandbox")["networkAccess"] != true && id != "" && (t.Thread == "" || t.Thread == id) && str(res, "model") == model && str(res, "modelProvider") == provider && sameDir(str(res, "cwd"), workspace) && mode == strings.ReplaceAll(t.Permission, "-", "") && res["approvalPolicy"] == "never", "worker_mismatch")
	t.trace.runtime(res)
	require(flag(db, "disabled") == "" && flag(db, "pause") == "", "dispatch_paused")
	if t.Project != "" {
		t.checkUpstream(now())
		require(projectPermission(db, localIdentity()).effectiveRevision() == t.Project, "project_grant_changed")
		safeProject(workspace)
	}
	t.Thread = id
	t.Phase = "sending"
	t.activity("sending")
	t.save(false)
	message := workerPrompt(t, prompt, runtime.GOOS)
	t.Timing.observe(time.Now(), "send", "", "")
	start := r.call("turn/start", obj{"threadId": id, "effort": t.Effort, "input": []obj{{"type": "text", "text": message}}})
	afterSend(r)
	t.watch(r, start)
}
func exists(p string) bool { _, e := os.Lstat(p); return !os.IsNotExist(e) }
func sameDir(a, b string) bool {
	x, e := os.Stat(a)
	y, f := os.Stat(b)
	return e == nil && f == nil && os.SameFile(x, y)
}
func (t *task) watch(r *rpc, start int) {
	// No production host may approve until client identity and interaction
	// have been verified. Recovery always starts without a reply channel.
	approvals := approvalSession{pendingApprovals: newPendingApprovals(seconds(cfg.ApprovalTimeout), time.Now), scope: scope, task: t, write: r.write}
	t.approvals = approvals.pendingApprovals
	defer approvals.TaskTerminal(scope, t.ID)
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	var output string
	var interrupt int64
	beat := now()
	fingerprintKey := []byte(uid())
	writeTracker := newWorkspaceWriteTracker(t.Template, t.Permission, workspace)
	for {
		select {
		case reply, connected := <-approvals.host.replies:
			approvals.respond(reply, connected)
			t.save(false)
		case m := <-r.messages:
			if m == nil {
				approvals.Disconnect(scope, t.ID)
				t.trace.event("disconnect", nil)
				t.Timing.observe(time.Now(), "disconnect", "", "")
				time.Sleep(100 * time.Millisecond)
				require(start != -1, "proxy_lost")
				t.recoverLive(filepath.Join(root, "homes", t.Home))
				return
			}
			if m["method"] == permissionRequest && m["id"] != nil {
				approvals.receive(m)
				if approvals.host.replies != nil {
					t.save(false)
				}
				continue
			}
			r.deny(m)
			if m["id"] == float64(start) && m["method"] == nil {
				if m["error"] != nil {
					debug(encode(m["error"]))
					t.State = "failed"
					t.Reason = "turn_rejected"
					return
				}
				t.started(sub(sub(m, "result"), "turn"))
				continue
			}
			p := sub(m, "params")
			if p["threadId"] != t.Thread {
				continue
			}
			if turn := str(p, "turnId"); turn != "" && t.Turn != "" && t.Turn != turn {
				continue
			}
			t.trace.observe(m, p)
			switch m["method"] {
			case "turn/started":
				t.started(sub(p, "turn"))
			case "item/started":
				it := sub(p, "item")
				t.Timing.observe(time.Now(), "start", str(it, "type"), str(it, "id"))
				switch str(it, "type") {
				case "commandExecution":
					writeTracker.commandStarted(it)
					t.activity("tool")
				case "fileChange":
					writeTracker.nativeChangeStarted()
					t.activity("tool")
				case "mcpToolCall":
					t.activity("tool")
				case "reasoning":
					t.activity("reasoning")
				default:
					t.activity("model")
				}
			case "item/completed":
				t.activity("model")
				it := sub(p, "item")
				t.Timing.observe(time.Now(), "end", str(it, "type"), str(it, "id"))
				switch it["type"] {
				case "agentMessage":
					output = str(it, "text")
					t.trace.message(output)
				case "fileChange":
					writeTracker.nativeChangeCompleted()
					t.recordEvidence(it, now(), fingerprintKey)
					t.save(false)
				case "commandExecution":
					changes, known := writeTracker.commandCompleted(it)
					t.recordEvidenceWithFileChanges(it, now(), fingerprintKey, changes, known)
					t.save(false)
				}
			case "thread/tokenUsage/updated":
				t.usage(sub(sub(p, "tokenUsage"), "total"))
				if interrupt == 0 && t.Turn != "" && t.overBudget() {
					t.Reason = "token_budget"
					approvals.send(approvals.Interrupt(scope, t.ID, t.Thread, t.Turn)...)
					r.call("turn/interrupt", obj{"threadId": t.Thread, "turnId": t.Turn})
					interrupt = now() + int64(cfg.Grace)
				}
			case "turn/completed":
				turn := sub(p, "turn")
				if t.Turn == "" {
					// A terminal event alone cannot establish when the worker started.
					t.Timing.observe(time.Now(), "disconnect", "", "")
				}
				t.started(turn)
				t.Timing.observe(time.Now(), "finish", "", "")
				t.State = str(turn, "status")
				if t.State == "completed" {
					t.deliver(output)
				} else if t.State != "interrupted" {
					debug(encode(turn["error"]))
					t.State = "failed"
					t.Reason = classify(encode(turn["error"]))
				}
				return
			}
		case <-tick.C:
			approvals.send(approvals.Expire()...)
			require(!dead(t.Server, t.ServerBirth), "server_lost")
			if now()-beat >= 2 {
				t.save(false)
				if t.trace != nil && time.Since(t.trace.saved) >= 30*time.Second {
					t.flushTrace()
				}
				beat = now()
			}
			var action, body string
			e := db.QueryRow("select action,body from controls where task=?", t.ID).Scan(&action, &body)
			if e != sql.ErrNoRows {
				check(e)
				must(db.Exec("delete from controls where task=?", t.ID))
			}
			if action == "interrupt" {
				t.Reason = "interrupt_requested"
			}
			if action == "kill" || interrupt != 0 && now() >= interrupt {
				t.State = "interrupted"
				if action == "kill" || t.Reason == "" {
					t.Reason = "forced"
				}
				return
			}
			if now() >= t.Deadline && interrupt == 0 {
				action = "interrupt"
				t.trace.event("deadline", nil)
				t.Reason = "timeout_" + t.Activity
			}
			if action == "interrupt" {
				require(t.Turn != "", "missing_turn")
				approvals.send(approvals.Interrupt(scope, t.ID, t.Thread, t.Turn)...)
				r.call("turn/interrupt", obj{"threadId": t.Thread, "turnId": t.Turn})
				interrupt = now() + int64(cfg.Grace)
			}
			if action == "" && interrupt == 0 && start != -1 {
				t.autoWrapUp(r.call)
			}
			if action == "steer" && interrupt == 0 {
				r.call("turn/steer", obj{"threadId": t.Thread, "expectedTurnId": t.Turn, "input": []obj{{"type": "text", "text": body}}})
			}
		}
	}
}
func (t *task) started(turn obj) {
	id := str(turn, "id")
	require(id != "" && (t.Turn == "" || id == t.Turn), "turn_mismatch")
	if t.Turn == "" {
		t.Timing.observe(time.Now(), "ack", "", "")
		t.Turn = id
		t.Phase = "acknowledged"
		t.State = "running"
		t.activity("model")
		t.save(false)
	}
}

package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDebugOff(t *testing.T) {
	timeoutDB(t)
	x, _ := reserveWithTimeout("old", "", "", "explore", "fixture", "", false, "", nil)
	again, fresh := reserveDebug("old", "", "", "explore", "fixture", "", false, "", nil, "off", false)
	if fresh || again.ID != x.ID || strings.Contains(workerPrompt(again, "fixture", "linux"), "journal") {
		t.Fatal("changed legacy request")
	}
	again.flushTrace()
	var n int
	check(db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name='debug_traces'").Scan(&n))
	if n != 0 {
		t.Fatal("off created debug storage")
	}
}

func TestDebugTrace(t *testing.T) {
	timeoutDB(t)
	x, _ := reserveDebug("trace", "", "", "explore", "secret", "", false, "", nil, "full", true)
	expectPanic(t, "request_conflict", func() { reserveWithTimeout("trace", "", "", "explore", "secret", "", false, "", nil) })
	d := &debugTrace{Mode: "full", start: time.Now()}
	x.trace = d
	d.observe(obj{"id": 1, "method": "secret"}, nil)
	d.observe(obj{"method": "item/completed"}, obj{"item": obj{"type": "contextCompaction"}})
	for _, n := range []float64{100, 400, 50} {
		d.observe(obj{"method": "thread/tokenUsage/updated"}, obj{"tokenUsage": obj{"last": obj{"inputTokens": n, "secret": "secret"}}})
	}
	for range 2 {
		d.observe(obj{"method": "item/started"}, obj{"item": obj{"type": "commandExecution"}})
		x.recordEvidence(obj{"type": "commandExecution", "command": "Get-Content secret", "aggregatedOutput": "permission denied secret", "status": "failed", "id": "secret", "exitCode": "secret"}, now(), []byte("salt"))
	}
	d.message(`{"journal":[{"phase":"finish","reason":"deadline","next":"stop"},{"phase":"secret"},{"phase":"edit","reason":"secret","next":"stop"}]}`)
	d.event("disconnect", nil)
	for range maxTimeline {
		d.event("started", nil)
	}
	if d.Dropped == 0 || len(d.Timeline) != maxTimeline || d.Compactions != 1 || d.Disconnects != 1 || d.Denied != 1 || d.RepeatedReads != 1 || d.Failures != 2 || d.Before != 2 || *d.Peak != 400 || *d.EndInput != 50 || d.Rejected != 2 || len(d.Journal) != 1 {
		t.Fatal("bad counters")
	}
	x.State = "uncertain"
	x.flushTrace()
	x.save(false)
	data := encode(traceReport(db, x.ID, true))
	if strings.Contains(data, "secret") || !strings.Contains(data, "permission_denied") || !strings.Contains(data, "timeline") {
		t.Fatal("unsafe or missing export")
	}
	if strings.Contains(encode(traceReport(db, x.ID, false)), "timeline") {
		t.Fatal("unbounded summary")
	}
	scope = "foreign"
	expectPanic(t, "debug_unavailable", func() { traceReport(db, x.ID, true) })
}

func TestDebugStorageFailure(t *testing.T) {
	timeoutDB(t)
	x, _ := reserveDebug("basic", "", "", "explore", "fixture", "", false, "", nil, "basic", false)
	x.trace = &debugTrace{Mode: "basic"}
	x.trace.event("deadline", nil)
	must(db.Exec("create table debug_traces(wrong text)"))
	x.flushTrace()
	x.State = "completed"
	x.save(true)
	if len(x.trace.Timeline) != 0 || !get(x.ID).DebugFailed || get(x.ID).State != "completed" {
		t.Fatal("storage changed task outcome")
	}
}

func TestDebugLoopback(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		respond(w, strings.TrimSuffix(answer, "}")+`,"journal":[{"phase":"finish","reason":"deadline","next":"stop"}]}`)
	}))
	defer server.Close()
	f := setup(t, server.URL)
	for _, args := range [][]string{{"--debug", "full"}, {"--debug", "basic", "--confirm-debug"}, {"--debug", "bad"}, {"--debug", "full", "--debug", "off"}} {
		f.reject("invalid_debug", append([]string{"run", "explore", "--request-id", "bad", "fixture"}, args...)...)
	}
	if calls.Load() != 0 || len(strings.TrimSpace(f.run("status"))) > 2 {
		t.Fatal("invalid debug dispatched")
	}
	id := str(unpack(f.run("run", "explore", "--request-id", "debug", "fixture", "--debug", "full", "--confirm-debug")), "task")
	x := f.wait(id)
	if x.Delivery != "valid" || calls.Load() != 1 {
		t.Fatal(x.State, x.Reason)
	}
	report := unpack(f.run("debug-report", id))
	if report["supervisor_reason"] != "none" || !strings.Contains(encode(report["worker_reported"]), "deadline") || sub(report, "observations")["terminal_checkpoint"] != true || sub(report, "observations")["deadline_triggered"] != false || !strings.Contains(f.run("debug-export", id), "timeline") {
		t.Fatal(report)
	}
	t.Run("foreign", func(t *testing.T) {
		t.Setenv("CODEX_THREAD_ID", uid())
		f.reject("debug_unavailable", "debug-clean", id)
		f.reject("debug_unavailable", "debug-export", id)
	})
	if unpack(f.run("debug-clean", id))["removed"] != float64(1) {
		t.Fatal("not removed")
	}
	f.reject("debug_unavailable", "debug-report", id)
	if f.wait(id).Delivery != "valid" {
		t.Fatal("clean changed delivery")
	}
}

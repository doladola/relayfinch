package main

import (
	"encoding/json"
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
	for _, id := range []string{"secret-one", "secret-two"} {
		d.observe(obj{"method": "item/started"}, obj{"item": obj{"type": "commandExecution"}})
		x.recordEvidence(obj{"type": "commandExecution", "command": "Get-Content secret", "aggregatedOutput": "permission denied secret", "status": "failed", "id": id, "exitCode": "secret"}, now(), []byte("salt"))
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
	root := sub(report, "report")
	first := sub(root, "first_write")
	declared := sub(sub(root, "capabilities"), "declared")
	if report["supervisor_reason"] != "none" || !strings.Contains(encode(report["worker_reported"]), "deadline") || sub(report, "observations")["terminal_checkpoint"] != true || sub(report, "observations")["deadline_triggered"] != false || sub(root, "collection")["report_source"] != "trace_insights" || sub(first, "verified_modification")["status"] != "unknown" || declared["native_patch"] != false || declared["shell"] != "shell_command" || sub(root, "file_reads")["status"] != "collected" || sub(root, "usage")["status"] != "collected" {
		t.Fatal(report)
	}
	exported := f.run("debug-export", id)
	if !strings.Contains(exported, "timeline") || !strings.Contains(exported, `"seq"`) {
		t.Fatal("export missing event sequence")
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

func TestDebugModelContextWindow(t *testing.T) {
	timeoutDB(t)
	off, _ := reserveDebug("window-off", "", "", "explore", "fixture", "", false, "", nil, "off", false)
	if off.DebugMode != "" || off.trace != nil {
		t.Fatal("off mode created trace state")
	}
	var absent *debugTrace
	absent.observe(obj{"method": "thread/tokenUsage/updated"}, obj{"tokenUsage": obj{"modelContextWindow": 996147.0}})

	known := &debugTrace{Mode: "full", start: time.Now()}
	update := obj{"method": "thread/tokenUsage/updated"}
	known.observe(update, obj{"tokenUsage": obj{"modelContextWindow": 996147.0, "last": obj{"inputTokens": 12.0}}})
	if known.ModelWindow == nil || *known.ModelWindow != 996147 {
		t.Fatalf("model window = %v", known.ModelWindow)
	}
	if got := known.Timeline[len(known.Timeline)-1]["modelContextWindow"]; got != int64(996147) {
		t.Fatalf("timeline model window = %#v", got)
	}
	known.observe(update, obj{"tokenUsage": obj{"last": obj{"inputTokens": 20.0}}})
	if known.ModelWindow == nil || *known.ModelWindow != 996147 {
		t.Fatalf("known model window lost: %v", known.ModelWindow)
	}

	for name, payload := range map[string]obj{
		"missing":    {"tokenUsage": obj{"last": obj{"inputTokens": 10.0}}},
		"null":       {"tokenUsage": obj{"modelContextWindow": nil}},
		"negative":   {"tokenUsage": obj{"modelContextWindow": -1.0}},
		"zero":       {"tokenUsage": obj{"modelContextWindow": 0.0}},
		"fractional": {"tokenUsage": obj{"modelContextWindow": 996147.5}},
		"string":     {"tokenUsage": obj{"modelContextWindow": "996147"}},
		"overflow":   {"tokenUsage": obj{"modelContextWindow": float64(1 << 53)}},
	} {
		t.Run(name, func(t *testing.T) {
			unknown := &debugTrace{Mode: "full", start: time.Now()}
			unknown.observe(update, payload)
			if unknown.ModelWindow != nil {
				t.Fatalf("unknown model window = %v", *unknown.ModelWindow)
			}
			data := unpack(encode(unknown))
			if value, ok := data["model_context_window"]; !ok || value != nil {
				t.Fatalf("unknown model window = %#v (present=%v)", value, ok)
			}
			if strings.Contains(encode(unknown.Timeline), "modelContextWindow") {
				t.Fatalf("unknown model window added to timeline: %s", encode(unknown.Timeline))
			}
		})
	}

	var legacy debugTrace
	if err := json.Unmarshal([]byte(`{"mode":"full","usage_updates":1,"peak_input_tokens":400}`), &legacy); err != nil {
		t.Fatal(err)
	}
	if legacy.ModelWindow != nil || legacy.Mode != "full" || legacy.Peak == nil || *legacy.Peak != 400 {
		t.Fatalf("legacy trace changed: %+v", legacy)
	}
}

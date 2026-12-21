package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
)

func usageTestDB(t *testing.T) {
	t.Helper()
	oldRoot, oldScope, oldDB := root, scope, db
	root = t.TempDir()
	scope = "usage-test"
	openDB()
	t.Cleanup(func() {
		if db != nil {
			check(db.Close())
		}
		root, scope, db = oldRoot, oldScope, oldDB
	})
}

func addUsageTask(t *testing.T, id string, active bool, created, finished int64, usage obj) {
	t.Helper()
	data := obj{"ID": id, "Created": created, "Finished": finished}
	if usage != nil {
		data["Usage"] = usage
	}
	live := 0
	if active {
		live = 1
	}
	if _, err := db.Exec("insert into tasks values(?,?,?,?,?,?,?,?)", id, scope, id, id, "home-"+id, live, encode(data), 0); err != nil {
		t.Fatal(err)
	}
}

func usageNumber(t *testing.T, o obj, key string, want float64) {
	t.Helper()
	got, ok := o[key].(float64)
	if !ok || got != want {
		t.Fatalf("%s = %v, want %v", key, o[key], want)
	}
}

func TestUsageDuration(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		usageTestDB(t)
		report := unpack(encode(usageReport("day")))
		for _, key := range []string{"period", "since", "tasks", "unknown", "known_usage", "limits", "all_scopes_today"} {
			if _, ok := report[key]; !ok {
				t.Fatalf("missing %s", key)
			}
		}
		duration := sub(report, "duration")
		if duration == nil {
			t.Fatal("missing duration")
		}
		usageNumber(t, duration, "count", 0)
		usageNumber(t, duration, "total_seconds", 0)
		usageNumber(t, duration, "average_seconds", 0)
	})
	t.Run("period and finished boundaries", func(t *testing.T) {
		usageTestDB(t)
		since := dayStart()
		addUsageTask(t, "before", false, since-1, since+50, obj{"totalTokens": 100})
		addUsageTask(t, "boundary", false, since, since+1, obj{"totalTokens": 10})
		addUsageTask(t, "unknown", false, since+10, since+12, nil)
		addUsageTask(t, "zero", false, since+20, since+20, obj{"totalTokens": 3})
		addUsageTask(t, "unknown-finished", false, since+30, since+34, obj{"inputTokens": 5})
		addUsageTask(t, "reversed", false, since+40, since+39, obj{"totalTokens": 7})
		addUsageTask(t, "active", true, since+50, 0, nil)
		report := unpack(encode(usageReport("day")))
		usageNumber(t, report, "tasks", 6)
		usageNumber(t, report, "unknown", 3)
		usageNumber(t, sub(report, "known_usage"), "totalTokens", 20)
		usageNumber(t, report, "all_scopes_today", 20)
		duration := sub(report, "duration")
		usageNumber(t, duration, "count", 4)
		usageNumber(t, duration, "total_seconds", 7)
		usageNumber(t, duration, "average_seconds", 1.75)
	})
	t.Run("all excludes created zero", func(t *testing.T) {
		usageTestDB(t)
		addUsageTask(t, "zero-created", false, 0, 10, obj{"totalTokens": 5})
		addUsageTask(t, "negative-created", false, -5, 10, obj{"totalTokens": 6})
		addUsageTask(t, "zero-duration", false, 10, 10, nil)
		addUsageTask(t, "ten", false, 10, 20, obj{"totalTokens": 7})
		report := unpack(encode(usageReport("all")))
		usageNumber(t, report, "tasks", 3)
		usageNumber(t, report, "unknown", 1)
		duration := sub(report, "duration")
		usageNumber(t, duration, "count", 2)
		usageNumber(t, duration, "total_seconds", 10)
		usageNumber(t, duration, "average_seconds", 5)
	})
}

func TestUsageBudgetAndDashboard(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { respond(w, answer) }))
	defer srv.Close()
	f := setup(t, srv.URL)
	f.reject("invalid_token_limit", "budget", "-1", "1")
	f.run("budget", "1000", "13")
	args := []string{"run", "explore", "--request-id", "budget1", "one"}
	id := str(unpack(f.run(args...)), "task")
	if f.wait(id).State != "completed" {
		t.Fatal("task failed")
	}
	if str(unpack(f.run(args...)), "task") != id {
		t.Fatal("receipt lost")
	}
	f.reject("daily_budget_exhausted", "run", "--request-id", "budget2", "two")
	for _, p := range []string{"day", "week", "month", "all"} {
		report := unpack(f.run("usage", p))
		if sub(report, "known_usage")["totalTokens"] != float64(13) || report["unknown"] != float64(0) {
			t.Fatal(report)
		}
	}
	c := exec.Command(must(os.Executable()), "tui")
	c.Dir = f.work
	c.Stdin = strings.NewReader(id + "\nq\n")
	if out := string(must(c.Output())); !strings.Contains(out, id) || !strings.Contains(out, "completed") {
		t.Fatal(out)
	}
	f.run("budget", "0", "0")
	if read := unpack(f.run("budget")); read["daily"] != float64(0) {
		t.Fatal(read)
	}
	f.run("budget", "1", "0")
	x := f.wait(str(unpack(f.run("run", "explore", "--request-id", "tiny", "tiny")), "task"))
	if x.Reason != "token_budget" || x.Usage["totalTokens"] != float64(13) {
		t.Fatal(x.State, x.Reason, x.Usage)
	}
}

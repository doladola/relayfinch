package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeliveryValidation(t *testing.T) {
	old := root
	root = t.TempDir()
	t.Cleanup(func() { root = old })
	dir := filepath.Join(root, "deliveries")
	mkdir(dir)
	t.Setenv(key, "fixture-secret")

	const valid = `{"status":"done","summary":"ok","changed_files":[],"tests":[],"issues":[]}`
	for _, tc := range []struct {
		name, raw string
	}{
		{"truncated", strings.TrimSuffix(valid, "}")},
		{"empty status", strings.Replace(valid, "done", "", 1)},
		{"empty summary", strings.Replace(valid, "ok", "", 1)},
		{"missing files", strings.Replace(valid, `"changed_files":[],`, "", 1)},
		{"null tests", strings.Replace(valid, `"tests":[]`, `"tests":null`, 1)},
		{"null issues", strings.Replace(valid, `"issues":[]`, `"issues":null`, 1)},
		{"wrong file type", strings.Replace(valid, "[]", "[42]", 1)},
		{"missing command", strings.Replace(valid, `"tests":[]`, `"tests":[{"result":"pass"}]`, 1)},
		{"incomplete second test", strings.Replace(valid, `"tests":[]`, `"tests":[{"command":"a","result":"pass"},{"command":"b"}]`, 1)},
		{"malformed with secret", "unexpected fixture-secret"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			job := task{ID: uid()}
			job.deliver(tc.raw)
			if job.Delivery != "invalid" || job.Summary != "" {
				t.Fatalf("delivery = %q, summary = %q", job.Delivery, job.Summary)
			}
			saved := must(os.ReadFile(filepath.Join(dir, job.ID+".json")))
			if string(saved) != strings.ReplaceAll(tc.raw, "fixture-secret", "[redacted]") {
				t.Fatalf("unexpected diagnostic file %q", saved)
			}
		})
	}

	limit := strings.Repeat("界", 399) + "🚀"
	for summary, want := range map[string]string{
		"ok": "ok", limit: limit, limit + "x": limit + "x",
		limit + "fixture-secret尾部": limit + "[redacted]尾部",
	} {
		job := task{ID: uid()}
		job.deliver(strings.Replace(valid, "ok", summary, 1))
		if job.Delivery != "valid" || job.Summary != want {
			t.Errorf("delivery = %q, summary = %q", job.Delivery, job.Summary)
		}
	}

	job := task{ID: uid()}
	job.deliver(`{"status":"done","summary":"used fixture-secret","changed_files":[],"tests":[{"command":"go test","result":"pass"}],"issues":["fixture-secret"]}`)
	saved := string(must(os.ReadFile(filepath.Join(dir, job.ID+".json"))))
	if job.Delivery != "valid" || job.Summary != "used [redacted]" || strings.Contains(saved, "fixture-secret") || strings.Count(saved, "[redacted]") != 2 {
		t.Fatalf("summary = %q, saved = %q", job.Summary, saved)
	}
}

package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func requestToolNames(m obj) []string {
	var names []string
	tools, _ := m["tools"].([]any)
	for _, raw := range tools {
		tool, _ := raw.(obj)
		name := str(tool, "name")
		if name == "" {
			name = str(sub(tool, "function"), "name")
		}
		if name != "" {
			names = append(names, name)
		}
	}
	return names
}

func TestModelCatalogLoopback(t *testing.T) {
	for _, tc := range []struct {
		name, permission, effort string
		wantApplyPatch           bool
	}{
		{"explore", "read-only", "low", false},
		{"develop", "workspace-write", "max", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			bodies := make(chan string, 8)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				bodies <- string(must(io.ReadAll(r.Body)))
				respond(w, answer)
			}))
			defer srv.Close()
			f := setup(t, srv.URL)
			id := str(unpack(f.run("run", tc.name, "--request-id", "catalog-"+tc.name, "fixture", "--debug", "full", "--confirm-debug")), "task")
			x := f.wait(id)
			if x.State != "completed" || x.Delivery != "valid" || x.Model != model || x.Template != tc.name || x.Permission != tc.permission || x.Effort != tc.effort {
				t.Fatalf("task mismatch: state=%q delivery=%q model=%q template=%q permission=%q effort=%q reason=%q", x.State, x.Delivery, x.Model, x.Template, x.Permission, x.Effort, x.Reason)
			}
			report := unpack(f.run("debug-report", id))
			observations := sub(report, "observations")
			window, known := observations["model_context_window"].(float64)
			if !known || window != 996147 || observations["usage_updates"] == float64(0) {
				t.Fatalf("debug observations = %s", encode(observations))
			}
			capabilities := sub(sub(report, "report"), "capabilities")
			declared := sub(capabilities, "declared")
			nativeType, hasNativeType := declared["native_patch_type"]
			hasNativePatch := hasNativeType && nativeType != nil
			if declared["native_patch"] != tc.wantApplyPatch || hasNativePatch != tc.wantApplyPatch || (hasNativePatch && nativeType != "freeform") {
				t.Fatalf("debug declared capabilities = %s", encode(declared))
			}
			runtimeCapabilities := sub(capabilities, "runtime_reported")
			if runtimeCapabilities["sandbox"] != tc.permission || runtimeCapabilities["model_context_window"] != float64(996147) {
				t.Fatalf("debug runtime capabilities = %s", encode(runtimeCapabilities))
			}
			var body string
			select {
			case body = <-bodies:
			default:
				t.Fatal("missing model request")
			}
			request := unpack(body)
			names := requestToolNames(request)
			if request["model"] != model || sub(request, "reasoning")["effort"] != tc.effort || len(names) == 0 || !slices.Contains(names, "exec_command") {
				t.Fatalf("wire mismatch: model=%v reasoning=%v tools=%v", request["model"], request["reasoning"], names)
			}
			if slices.Contains(names, "apply_patch") != tc.wantApplyPatch {
				t.Fatalf("apply_patch boundary mismatch: tools=%v", names)
			}
			if !strings.Contains(body, "restricted local workspace") || !strings.Contains(body, "sandboxing") {
				t.Fatalf("safe base instructions missing from request: %s", body)
			}
			for _, name := range names {
				lower := strings.ToLower(name)
				if strings.Contains(lower, "agent") || strings.Contains(lower, "web") || strings.Contains(lower, "mcp") || strings.Contains(lower, "plugin") {
					t.Fatalf("unexpected tool %q in %v", name, names)
				}
			}
			time.Sleep(300 * time.Millisecond)
			if calls.Load() != 1 || len(bodies) != 0 {
				t.Fatalf("model requests = %d, queued = %d; want 1", calls.Load(), len(bodies))
			}
		})
	}
}

func TestModelCatalogUpstreamRejection(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		http.Error(w, "synthetic rejection", http.StatusBadRequest)
	}))
	defer srv.Close()
	f := setup(t, srv.URL)
	id := str(unpack(f.run("run", "develop", "--request-id", "catalog-rejection", "fixture")), "task")
	x := f.wait(id)
	if x.State != "failed" || x.Delivery == "valid" {
		t.Fatalf("state=%q reason=%q delivery=%q; want failed without delivery", x.State, x.Reason, x.Delivery)
	}
	time.Sleep(300 * time.Millisecond)
	if calls.Load() != 1 {
		t.Fatalf("model requests = %d; want 1 (no retry)", calls.Load())
	}
}

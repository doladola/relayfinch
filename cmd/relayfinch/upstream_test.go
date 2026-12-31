package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUpstreamWorkerProfile(t *testing.T) {
	for _, tc := range []struct {
		mode   string
		policy obj
		ok     bool
	}{
		{"read-only", obj{"type": "readOnly", "networkAccess": false}, true},
		{"read-only", obj{"type": "readOnly"}, false},
		{"read-only", obj{"type": "readOnly", "networkAccess": true}, false},
		{"read-only", obj{"type": "workspaceWrite", "networkAccess": false}, false},
		{"workspace-write", obj{"type": "workspaceWrite", "networkAccess": false, "excludeTmpdirEnvVar": true, "excludeSlashTmp": true, "writableRoots": []any{}}, true},
		{"workspace-write", obj{"type": "workspaceWrite", "networkAccess": false, "excludeTmpdirEnvVar": true, "excludeSlashTmp": true, "writableRoots": []any{"other"}}, false},
		{"workspace-write", obj{"type": "workspaceWrite", "networkAccess": false}, false},
	} {
		if workerWithinLimit(tc.mode, tc.policy) != tc.ok {
			t.Fatal(tc)
		}
	}
}

func TestUpstreamRejectHTTP(t *testing.T) {
	coreFixture(t)
	svc := &portableService{stop: make(chan struct{})}
	server := httptest.NewServer(svc)
	defer server.Close()
	for _, name := range []string{"relayfinch_run", "relayfinch_send"} {
		for _, u := range []*upstreamLimit{nil, {CLI: "forged", Permission: "workspace-write", Issued: now()}} {
			in := portableCall{Workspace: workspace, Thread: "synthetic", Name: name, Arguments: []byte(`{"approved":true}`), Upstream: u}
			resp := must(server.Client().Post(server.URL+"/v1/call", "application/json", strings.NewReader(encode(in))))
			resp.Body.Close()
			if resp.StatusCode != http.StatusForbidden || svc.active != 0 || exists(root) {
				t.Fatalf("unauthenticated %s: %d", name, resp.StatusCode)
			}
		}
	}
}

func TestUpstreamCeiling(t *testing.T) {
	id := upstreamDB(t)
	g := upstreamProject(t, id, "workspace-write", "one")
	limit := upstreamLimit{CLI: g.CLI, Permission: "read-only", Issued: now()}
	run := func(id string, u upstreamLimit, narrow bool) *task {
		x, _ := reserveLimited(id, "", "", "develop", "fixture", "", false, g.Revision, nil, "", false, narrow, u)
		return x
	}
	for _, bad := range []upstreamLimit{{"wrong", "read-only", now()}, {g.CLI, "read-only", now() - upstreamTTL}, {g.CLI, "read-only", now() + 100}, {g.CLI, "bad", now()}} {
		upstreamReject(t, "upstream_permission_required", func() { run("deny", bad, true) })
	}
	upstreamReject(t, "write_not_authorized", func() { run("deny", limit, false) })
	if upstreamCount(t) != 0 {
		t.Fatal("rejected request reserved")
	}
	read := run("read", limit, true)
	if read.Permission != "read-only" || read.UpstreamIssued != limit.Issued {
		t.Fatal("missing ceiling")
	}
	if !strings.Contains(workerPrompt(read, "fixture", "linux"), "This delegation is read-only") {
		t.Fatal("missing read-only instruction")
	}
	upstreamReject(t, "upstream_permission_expired", func() { read.checkUpstream(limit.Issued + upstreamTTL) })
	upstreamFinish(t, read, "")
	limit.Permission = "workspace-write"
	if run("write", limit, false).Permission != "workspace-write" {
		t.Fatal("write missing")
	}
	limit.Permission = "read-only"
	upstreamReject(t, "write_not_authorized", func() { run("write", limit, false) })
	if upstreamCount(t) != 2 {
		t.Fatal("replay created a task")
	}
}

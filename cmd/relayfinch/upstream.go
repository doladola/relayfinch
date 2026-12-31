package main

import (
	"context"
	"net/http"
)

// A per-call ceiling, never a project grant. Only the verified adapter may
// provide this data. The task already stores scope, project revision, request
// digest and effective permission. Never persist raw sandbox metadata.
type upstreamLimit struct {
	CLI, Permission string
	Issued          int64
}

const upstreamTTL int64 = 120
const upstreamEnv = "RELAYFINCH_UPSTREAM_LIMIT"

func (u upstreamLimit) valid(at int64) bool {
	return u.CLI != "" && (u.Permission == "read-only" || u.Permission == "workspace-write") && u.Issued > 0 && u.Issued <= at && at-u.Issued < upstreamTTL
}

func (u upstreamLimit) check(g projectGrant, at int64) {
	require(u.valid(at) && u.CLI == g.CLI, "upstream_permission_required")
}

func externalCall(name string) bool {
	return name == "relayfinch_run" || name == "relayfinch_send"
}

// The HTTP endpoint cannot accept a model-supplied grant or an adapter from
// another build. Authenticate before starting a subprocess or opening the DB.
func acceptUpstream(r *http.Request, in portableCall) bool {
	switch in.Name {
	case "relayfinch_probe":
		return true
	case "relayfinch_status":
		return in.Upstream == nil
	}
	if !externalCall(in.Name) {
		return in.Upstream == nil && trustedAdapter(r)
	}
	return in.Upstream != nil && in.Upstream.valid(now()) && trustedAdapter(r)
}

func (c *connection) portableLimit(ctx context.Context, sc string) string {
	require(c.upstream != nil && c.upstream.valid(now()), "upstream_permission_required")
	conn, err := snapshotDB(c.home)
	check(err)
	require(conn != nil, "project_authorization_required")
	defer conn.Close()
	tx := must(conn.BeginTx(ctx, nil))
	defer tx.Rollback()
	g := projectPermission(tx, c.identity)
	require(g.Permission != "", "project_authorization_required")
	c.upstream.check(g, now())
	return upstreamEnv + "=" + encode(boundLimit{*c.upstream, g.effectiveRevision(), sc})
}

type boundLimit struct {
	upstreamLimit
	Revision, Scope string
}

// Worker configuration disables network access and both ambient temporary
// roots. Never infer these restrictions from a sandbox name alone.
func workerWithinLimit(permission string, sandbox obj) bool {
	if sandbox["networkAccess"] != false {
		return false
	}
	if roots, ok := sandbox["writableRoots"]; ok {
		values, valid := roots.([]any)
		if !valid || len(values) != 0 {
			return false
		}
	}
	switch permission {
	case "read-only":
		return sandbox["type"] == "readOnly"
	case "workspace-write":
		return sandbox["type"] == "workspaceWrite" && sandbox["excludeTmpdirEnvVar"] == true && sandbox["excludeSlashTmp"] == true
	}
	return false
}

func (t *task) checkUpstream(at int64) {
	if t.UpstreamIssued != 0 || (portable == "yes" && t.Project != "") {
		require(t.UpstreamIssued > 0 && at >= t.UpstreamIssued && at-t.UpstreamIssued < upstreamTTL, "upstream_permission_expired")
	}
}

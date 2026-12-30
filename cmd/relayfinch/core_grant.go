package main

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// A host check is separate from the executable identity. This fingerprint
// never grants permission: projectPermission must still find a live record.
func hostCheck(g projectGrant) string {
	return digest([]string{g.Host, g.User, g.Directory, g.Provider, g.Endpoint, g.Model, g.Data, g.Permission, g.Revision, g.CLI, programHash(g.CLI)})
}

// Collect evidence for pre-manager grants while the original program is
// still available. The ledger is read-only. Missing or stale grants stay stale.
func legacyChecks() map[string]string {
	out := map[string]string{}
	conn := must(snapshotDB(root))
	if conn == nil {
		return out
	}
	defer conn.Close()
	rows := must(conn.Query("SELECT value FROM flags WHERE name LIKE 'plugin-project:%' AND value<>''"))
	defer rows.Close()
	for rows.Next() {
		var raw string
		check(rows.Scan(&raw))
		var g projectGrant
		if json.Unmarshal([]byte(raw), &g) != nil || g.HostCheck != "" || g.Checked <= 0 || g.Revision == "" {
			continue
		}
		if evidence := verifyLegacy(g); evidence != "" {
			out[digest(g)] = evidence
		}
	}
	check(rows.Err())
	return out
}
func verifyLegacy(g projectGrant) (proof string) {
	defer func() {
		if recover() != nil {
			proof = ""
		}
	}()
	if !filepath.IsAbs(g.Binary) || !filepath.IsAbs(g.CLI) || within(g.Directory, g.Binary) || within(g.Directory, g.CLI) {
		return ""
	}
	version := pluginVersion
	manifest := filepath.Join(filepath.Dir(g.Binary), "..", ".codex-plugin", "plugin.json")
	if raw, err := os.ReadFile(manifest); err == nil {
		var m struct{ Version string }
		check(json.Unmarshal(raw, &m))
		version = m.Version
	}
	if digest([]any{version, programHash(g.Binary), programHash(g.CLI), cfg, tasks}) != g.Build {
		return ""
	}
	return hostCheck(g)
}

func managedGrant(g projectGrant, s coreState) bool {
	if s.Trying || !s.installed() || within(g.Directory, g.CLI) {
		return false
	}
	s.Active.verified()
	proof := g.HostCheck
	if proof == "" {
		proof = s.Legacy[digest(g)]
	}
	return proof != "" && proof == hostCheck(g)
}

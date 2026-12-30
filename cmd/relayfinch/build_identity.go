package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	rdebug "runtime/debug"
)

// Plugin builds may come from git archive without a .git directory.
var sourceRevision, sourceModified string

// Diagnostic evidence only. Never infer the running revision from the caller's checkout.
type buildIdentity struct {
	Commit *string `json:"commit"`
	Dirty  *bool   `json:"dirty"`
	SHA256 *string `json:"sha256"`
}

func identifyBuild(info *rdebug.BuildInfo, path string) (id buildIdentity) {
	vcs, revision, modified := "git", sourceRevision, sourceModified
	if revision == "" && info != nil {
		vcs = ""
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs":
				vcs = s.Value
			case "vcs.revision":
				revision = s.Value
			case "vcs.modified":
				modified = s.Value
			}
		}
	}
	if vcs == "git" {
		if _, err := hex.DecodeString(revision); err == nil && (len(revision) == 40 || len(revision) == 64) {
			id.Commit = &revision
		}
		if modified == "true" || modified == "false" {
			dirty := modified == "true"
			id.Dirty = &dirty
		}
	}
	f, err := os.Open(path)
	if err != nil {
		return id
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err == nil {
		sum := hex.EncodeToString(h.Sum(nil))
		id.SHA256 = &sum
	}
	return id
}

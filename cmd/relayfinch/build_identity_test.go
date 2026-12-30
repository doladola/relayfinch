package main

import (
	"os"
	"path/filepath"
	rdebug "runtime/debug"
	"strings"
	"testing"
)

func TestBuildIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "binary")
	if id := identifyBuild(nil, path); id != (buildIdentity{}) {
		t.Fatalf("missing evidence: %+v", id)
	}
	check(os.WriteFile(path, []byte("abc"), 0600))
	revision := strings.Repeat("ab", 20)
	for _, tc := range []struct{ vcs, rev, modified string }{
		{"git", revision, "true"}, {"git", revision, "false"},
		{"git", "invalid", "unknown"}, {"hg", revision, "false"},
	} {
		info := &rdebug.BuildInfo{Settings: []rdebug.BuildSetting{
			{Key: "vcs.revision", Value: tc.rev}, {Key: "vcs.modified", Value: tc.modified}, {Key: "vcs", Value: tc.vcs},
		}}
		id := identifyBuild(info, path)
		if id.SHA256 == nil || *id.SHA256 != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
			t.Fatal("unexpected executable digest")
		}
		if tc.vcs == "git" && tc.rev == revision {
			if id.Commit == nil || *id.Commit != revision || id.Dirty == nil || *id.Dirty != (tc.modified == "true") {
				t.Errorf("incorrect identity for %+v", tc)
			}
		} else if id.Commit != nil || id.Dirty != nil {
			t.Errorf("unexpected VCS evidence for %+v", tc)
		}
	}
}

package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"runtime"
	"strings"
	"testing"
)

func coreZip(files map[string][]byte) ([]byte, string) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for name, data := range files {
		must(must(z.Create(name)).Write(data))
	}
	check(z.Close())
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), hex.EncodeToString(sum[:])
}
func TestCoreMainCandidate(t *testing.T) {
	commit := strings.Repeat("c", 40)
	platform := runtime.GOOS + "-amd64"
	name := "relayfinch-1.2.3-" + platform + "-cli." + map[string]string{"linux": "tar.gz", "windows": "zip"}[runtime.GOOS]
	files := map[string][]byte{"BUILD.json": []byte(encode(obj{"kind": "cli", "platform": platform, "version": "1.2.3", "commit": commit})), "relayfinch/bin/" + coreBinary(): []byte("fixture")}
	for _, resource := range bundleResources {
		files["relayfinch/resources/"+resource] = []byte("test")
	}
	payload, pin := coreZip(files)
	artifact, checksum := coreZip(map[string][]byte{name: payload, "SHA256SUMS": []byte(pin + "  " + name + "\n")})
	run := obj{"id": 123, "path": ".github/workflows/offline.yml", "event": "push", "head_sha": commit, "head_branch": "main", "status": "completed", "conclusion": "success", "run_attempt": 2}
	runner := map[string]string{"windows": "windows-2025", "linux": "ubuntu-22.04"}[runtime.GOOS]
	entry := obj{"id": 42, "name": "relayfinch-" + runner + "-" + commit + "-2", "digest": "sha256:" + checksum, "expired": false}
	downloads := 0
	get := func(path string, _ int64) []byte {
		switch path {
		case "commits/main":
			return []byte(encode(obj{"sha": commit}))
		case "actions/workflows/offline.yml/runs?event=push&branch=main&per_page=1&head_sha=" + commit:
			return []byte(encode(obj{"workflow_runs": []obj{run}}))
		case "actions/runs/123/artifacts?per_page=100":
			return []byte(encode(obj{"artifacts": []obj{entry}, "total_count": 1}))
		case "actions/artifacts/42/zip":
			downloads++
			return artifact
		default:
			t.Fatal(path)
			return nil
		}
	}
	expectPanic(t, "main_commit_changed", func() { downloadMain(get, "other") })
	run["event"] = "pull_request"
	expectPanic(t, "main_ci_not_verified", func() { downloadMain(get, commit) })
	run["event"] = "push"
	entry["expired"] = true
	expectPanic(t, "invalid_main_artifact", func() { downloadMain(get, commit) })
	entry["expired"] = false
	if downloads != 0 {
		t.Fatal("download before verification")
	}
	b, _ := downloadMain(get, commit)
	if b.Commit != commit || b.Archive != pin || downloads != 1 {
		t.Fatal("incorrect selected build")
	}
	artifact[0] ^= 1
	expectPanic(t, "main_artifact_mismatch", func() { downloadMain(get, commit) })
}

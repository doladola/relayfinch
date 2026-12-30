package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"
)

// Network access is exclusive to an explicit main-channel command. Do not
// inherit the provider key, select a mirror, or forward credentials to storage.
type mainCandidate struct {
	Commit        string
	Run, Artifact int64
	Digest        string
}
type candidateGet func(string, int64) []byte

func githubCandidate(path string, limit int64) []byte {
	client := http.Client{Timeout: 2 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 4 || req.URL.Scheme != "https" || !strings.HasSuffix(req.URL.Hostname(), ".blob.core.windows.net") && !strings.HasSuffix(req.URL.Hostname(), ".githubusercontent.com") {
			return errors.New("unexpected candidate redirect")
		}
		req.Header.Del("Authorization")
		return nil
	}}
	req := must(http.NewRequest("GET", "https://api.github.com/repos/doladola/relayfinch/"+path, nil))
	if token := os.Getenv("RELAYFINCH_GITHUB_TOKEN"); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	require(err == nil, "candidate_request_failed")
	defer resp.Body.Close()
	require(resp.StatusCode == http.StatusOK, fmt.Sprintf("candidate_http_%d", resp.StatusCode))
	data := must(io.ReadAll(io.LimitReader(resp.Body, limit+1)))
	require(int64(len(data)) <= limit, "candidate_too_large")
	return data
}
func findMain(get candidateGet) mainCandidate {
	var head struct{ SHA string }
	check(json.Unmarshal(get("commits/main", 4<<20), &head))
	_, err := hex.DecodeString(head.SHA)
	require(len(head.SHA) == 40 && err == nil, "invalid_main_commit")
	var runs struct {
		Runs []struct {
			ID                              int64
			Path, Event, Status, Conclusion string
			Attempt                         int    `json:"run_attempt"`
			Branch                          string `json:"head_branch"`
			SHA                             string `json:"head_sha"`
		} `json:"workflow_runs"`
	}
	check(json.Unmarshal(get("actions/workflows/offline.yml/runs?event=push&branch=main&per_page=1&head_sha="+head.SHA, 2<<20), &runs))
	require(len(runs.Runs) == 1, "main_ci_missing")
	r := runs.Runs[0]
	require(r.ID > 0 && r.Attempt > 0 && r.Path == ".github/workflows/offline.yml" && r.Event == "push" && r.Branch == "main" && r.SHA == head.SHA && r.Status == "completed" && r.Conclusion == "success", "main_ci_not_verified")
	runner := map[string]string{"windows": "windows-2025", "linux": "ubuntu-22.04"}[runtime.GOOS]
	var listing struct {
		Total     int `json:"total_count"`
		Artifacts []struct {
			ID           int64
			Name, Digest string
			Expired      *bool
		}
	}
	check(json.Unmarshal(get(fmt.Sprintf("actions/runs/%d/artifacts?per_page=100", r.ID), 2<<20), &listing))
	require(listing.Total == len(listing.Artifacts), "incomplete_candidate_list")
	name := fmt.Sprintf("relayfinch-%s-%s-%d", runner, head.SHA, r.Attempt)
	result := mainCandidate{Commit: head.SHA, Run: r.ID}
	for _, a := range listing.Artifacts {
		if a.Name != name {
			continue
		}
		require(result.Artifact == 0 && a.ID > 0 && a.Expired != nil && !*a.Expired && strings.HasPrefix(a.Digest, "sha256:") && validHash(a.Digest[7:]), "invalid_main_artifact")
		result.Artifact = a.ID
		result.Digest = a.Digest[7:]
	}
	require(result.Artifact != 0, "main_artifact_missing")
	return result
}

func downloadMain(get candidateGet, commit string) (coreBuild, map[string][]byte) {
	c := findMain(get)
	require(c.Commit == commit, "main_commit_changed")
	raw := get(fmt.Sprintf("actions/artifacts/%d/zip", c.Artifact), 256<<20)
	sum := sha256.Sum256(raw)
	require(hex.EncodeToString(sum[:]) == c.Digest, "main_artifact_mismatch")
	archive := must(zip.NewReader(bytes.NewReader(raw), int64(len(raw))))
	suffix := "-" + runtime.GOOS + "-amd64-cli." + map[string]string{"windows": "zip", "linux": "tar.gz"}[runtime.GOOS]
	var payload, sums []byte
	var name string
	for _, f := range archive.File {
		if f.Name == "SHA256SUMS" {
			require(sums == nil, "duplicate_checksums")
			sums = readCandidateEntry(f, 4096)
		} else if strings.HasSuffix(f.Name, suffix) && strings.HasPrefix(f.Name, "relayfinch-") {
			require(payload == nil, "duplicate_cli_archive")
			name = f.Name
			payload = readCandidateEntry(f, 128<<20)
		}
	}
	require(payload != nil && len(sums) > 0, "missing_cli_archive")
	sum = sha256.Sum256(payload)
	pin := hex.EncodeToString(sum[:])
	require(strings.Count("\n"+string(sums), "\n"+pin+"  "+name+"\n") == 1, "cli_checksum_mismatch")
	b, files := decodeCore(payload, pin)
	require(b.Commit == commit && name == "relayfinch-"+b.Version+suffix, "candidate_commit_mismatch")
	return b, files
}
func readCandidateEntry(f *zip.File, limit int64) []byte {
	r := must(f.Open())
	defer r.Close()
	data := must(io.ReadAll(io.LimitReader(r, limit+1)))
	require(int64(len(data)) <= limit, "candidate_entry_too_large")
	return data
}

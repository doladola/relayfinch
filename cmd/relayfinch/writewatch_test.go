package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func testCommand(id, status string, exit int) obj {
	return obj{"type": "commandExecution", "id": id, "status": status, "exitCode": float64(exit), "command": "private-command"}
}

func TestWorkspaceWriteTrackerRealFiles(t *testing.T) {
	dir := t.TempDir()
	testWriteFile(t, filepath.Join(dir, "modify.txt"), "before")
	testWriteFile(t, filepath.Join(dir, "delete.txt"), "remove")
	testWriteFile(t, filepath.Join(dir, "keep.txt"), "same")
	testWriteFile(t, filepath.Join(dir, ".git", "index"), "git")
	testWriteFile(t, filepath.Join(dir, ".relayfinch-tmp-abc", "gocache", "cache"), "cache")
	testWriteFile(t, filepath.Join(dir, "node_modules", "pkg", "index.js"), "module")
	testWriteFile(t, filepath.Join(dir, "dist", "bundle.js"), "bundle")
	testWriteFile(t, filepath.Join(dir, "build", "artifact"), "artifact")

	tracker := newWorkspaceWriteTracker("develop", "workspace-write", dir)
	tracker.commandStarted(testCommand("cmd-1", "inProgress", 0))
	testWriteFile(t, filepath.Join(dir, "add.txt"), "added")
	testWriteFile(t, filepath.Join(dir, "modify.txt"), "after-modified")
	if err := os.Remove(filepath.Join(dir, "delete.txt")); err != nil {
		t.Fatal(err)
	}
	testWriteFile(t, filepath.Join(dir, ".git", "index"), "changed-git")
	testWriteFile(t, filepath.Join(dir, ".relayfinch-tmp-abc", "gocache", "cache"), "changed-cache")
	testWriteFile(t, filepath.Join(dir, "node_modules", "pkg", "index.js"), "changed-module")
	testWriteFile(t, filepath.Join(dir, "dist", "bundle.js"), "changed-bundle")
	testWriteFile(t, filepath.Join(dir, "build", "artifact"), "changed-artifact")
	if got := tracker.commandCompleted(testCommand("cmd-1", "completed", 0)); got != 3 {
		t.Fatalf("changed files = %d, want 3", got)
	}

	tracker.commandStarted(testCommand("cmd-2", "inProgress", 0))
	if got := tracker.commandCompleted(testCommand("cmd-2", "completed", 0)); got != 0 {
		t.Fatalf("no-op changed files = %d, want 0", got)
	}

	snapshot, ok := captureWorkspaceSnapshot(dir)
	if !ok {
		t.Fatal("snapshot incomplete")
	}
	for _, want := range []string{"add.txt", "keep.txt", "modify.txt"} {
		if _, exists := snapshot[want]; !exists {
			t.Fatalf("snapshot missing %q", want)
		}
	}
	if _, exists := snapshot["delete.txt"]; exists {
		t.Fatal("snapshot retained deleted file")
	}
	for name := range snapshot {
		if strings.HasPrefix(name, ".git/") || strings.HasPrefix(name, ".relayfinch-tmp-") || strings.HasPrefix(name, "node_modules/") || strings.HasPrefix(name, "dist/") || strings.HasPrefix(name, "build/") {
			t.Fatalf("snapshot included skipped path %q", name)
		}
	}
}

func TestWorkspaceWriteTrackerOverlapAndNative(t *testing.T) {
	dir := t.TempDir()
	tracker := newWorkspaceWriteTracker("develop", "workspace-write", dir)
	tracker.commandStarted(testCommand("a", "inProgress", 0))
	testWriteFile(t, filepath.Join(dir, "shared.txt"), "one")
	tracker.commandStarted(testCommand("b", "inProgress", 0))
	testWriteFile(t, filepath.Join(dir, "shared.txt"), "version two")
	testWriteFile(t, filepath.Join(dir, "other.txt"), "other")
	if got := tracker.commandCompleted(testCommand("a", "completed", 0)); got != 0 {
		t.Fatalf("overlapping first completion = %d, want 0", got)
	}
	changes := tracker.commandCompleted(testCommand("b", "failed", 1))
	if changes != 2 {
		t.Fatalf("overlapping batch changes = %d, want 2", changes)
	}

	x := &task{Created: 100}
	x.recordEvidenceWithFileChanges(testCommand("a", "completed", 0), 101, []byte("salt"), 0)
	x.recordEvidenceWithFileChanges(testCommand("b", "failed", 1), 104, []byte("salt"), changes)
	if x.Evidence[0]["file_changes"] != nil || x.Evidence[1]["file_changes"] != 2 {
		t.Fatalf("unexpected batch aggregates: %#v", x.Evidence)
	}
	if got := executionSummary(x.Evidence)["file_changes"]; got != 2 {
		t.Fatalf("summary file_changes = %v, want 2", got)
	}

	tracker.commandStarted(testCommand("c", "inProgress", 0))
	tracker.nativeChangeStarted()
	testWriteFile(t, filepath.Join(dir, "native.txt"), "native")
	tracker.nativeChangeCompleted()
	if got := tracker.commandCompleted(testCommand("c", "failed", 2)); got != 0 {
		t.Fatalf("native-overlap snapshot count = %d, want 0", got)
	}
	x.recordEvidenceWithFileChanges(testCommand("c", "failed", 2), 108, []byte("salt"), 0)
	x.recordEvidence(obj{"type": "fileChange", "id": "fc", "status": "completed"}, 108, nil)
	if got := executionSummary(x.Evidence)["file_changes"]; got != 3 {
		t.Fatalf("combined summary file_changes = %v, want 3", got)
	}
}

func TestWorkspaceWriteTrackerScope(t *testing.T) {
	cases := []struct{ name, template, permission string }{
		{"explore", "explore", "workspace-write"},
		{"read-only", "develop", "read-only"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			tracker := newWorkspaceWriteTracker(c.template, c.permission, dir)
			tracker.commandStarted(testCommand("cmd", "inProgress", 0))
			testWriteFile(t, filepath.Join(dir, "changed.txt"), "changed")
			if got := tracker.commandCompleted(testCommand("cmd", "completed", 0)); got != 0 || tracker.batch != nil {
				t.Fatalf("disabled tracker recorded %d changes", got)
			}
		})
	}
}
func TestWorkspaceSnapshotBoundsAndLinks(t *testing.T) {
	dir := t.TempDir()
	testWriteFile(t, filepath.Join(dir, "a.txt"), "a")
	testWriteFile(t, filepath.Join(dir, "b.txt"), "b")
	if _, ok := captureWorkspaceSnapshotBounded(dir, 1, time.Second); ok {
		t.Fatal("snapshot exceeded entry bound")
	}
	if _, ok := captureWorkspaceSnapshotBounded(filepath.Join(dir, "missing"), 10, time.Second); ok {
		t.Fatal("snapshot accepted missing root")
	}

	outside := t.TempDir()
	testWriteFile(t, filepath.Join(outside, "outside.txt"), "outside")
	if err := os.Symlink(outside, filepath.Join(dir, "linked")); err == nil {
		snapshot, ok := captureWorkspaceSnapshot(dir)
		if !ok {
			t.Fatal("snapshot with skipped symlink failed")
		}
		for name := range snapshot {
			if strings.HasPrefix(name, "linked/") {
				t.Fatalf("snapshot followed symlink: %q", name)
			}
		}
	}
}

func TestExecutionSummaryAggregatesShellFileChanges(t *testing.T) {
	x := &task{ID: "sample"}
	x.recordEvidenceWithFileChanges(testCommand("c1", "completed", 0), 10, []byte("salt"), 2)
	x.recordEvidenceWithFileChanges(testCommand("c2", "failed", 1), 11, []byte("salt"), 3)
	x.recordEvidenceWithFileChanges(testCommand("c3", "completed", 0), 12, []byte("salt"), 0)
	x.recordEvidence(obj{"type": "fileChange", "id": "fc1", "status": "completed"}, 13, nil)
	x.recordEvidence(obj{"type": "fileChange", "id": "fc2", "status": "failed"}, 14, nil)
	if x.Evidence[2]["file_changes"] != nil {
		t.Fatalf("zero aggregate persisted: %#v", x.Evidence[2])
	}
	want := obj{"commands": 3, "succeeded": 2, "failed": 1, "file_changes": 7}
	if got := executionSummary(x.Evidence); encode(got) != encode(want) {
		t.Fatalf("summary = %#v, want %#v", got, want)
	}
	if strings.Contains(encode(x.Evidence), "private-command") {
		t.Fatal("retained raw command")
	}

	loaded := &task{}
	if err := json.Unmarshal([]byte(encode(x)), loaded); err != nil {
		t.Fatal(err)
	}
	if got := executionSummary(loaded.Evidence); encode(got) != encode(want) {
		t.Fatalf("decoded summary = %#v, want %#v", got, want)
	}
	if got := executionSummary([]obj{{"status": "completed"}}); encode(got) != encode(obj{"commands": 0, "succeeded": 0, "failed": 0, "file_changes": 0}) {
		t.Fatalf("legacy summary = %#v", got)
	}
}

func TestFirstWriteTimestampFromCommandChanges(t *testing.T) {
	failed := &task{Created: 100}
	failed.recordEvidenceWithFileChanges(testCommand("c", "failed", 2), 107, []byte("salt"), 1)
	if failed.FirstWriteSeconds == nil || *failed.FirstWriteSeconds != 7 {
		t.Fatalf("failed command first write = %v, want 7", failed.FirstWriteSeconds)
	}
	e := failed.Evidence[0]
	if e["file_changes"] != 1 || e["status"] != "failed" || e["exit"] != float64(2) {
		t.Fatalf("failed command evidence = %#v", e)
	}

	earlier := &task{Created: 100}
	earlier.recordEvidence(obj{"type": "fileChange", "id": "fc", "status": "completed"}, 103, nil)
	earlier.recordEvidenceWithFileChanges(testCommand("c", "completed", 0), 110, []byte("salt"), 4)
	if earlier.FirstWriteSeconds == nil || *earlier.FirstWriteSeconds != 3 {
		t.Fatalf("first write overwritten: %v", earlier.FirstWriteSeconds)
	}
	if earlier.Evidence[1]["file_changes"] != 4 {
		t.Fatalf("aggregate missing: %#v", earlier.Evidence[1])
	}

	noop := &task{Created: 100}
	noop.recordEvidenceWithFileChanges(testCommand("c", "completed", 0), 110, []byte("salt"), 0)
	if noop.FirstWriteSeconds != nil || noop.Evidence[0]["file_changes"] != nil {
		t.Fatalf("no-op recorded write: %#v", noop)
	}
}

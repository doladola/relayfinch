package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	workspaceSnapshotMaxEntries = 4096
	workspaceSnapshotBudget     = 100 * time.Millisecond
	workspaceSnapshotBatch      = 128
	workspaceSnapshotMaxDepth   = 64
)

type workspaceFileState struct {
	size  int64
	mtime int64
}

type workspaceSnapshot map[string]workspaceFileState

var bulkyWorkspaceDirs = map[string]struct{}{
	".cache":        {},
	".dart_tool":    {},
	".gradle":       {},
	".mypy_cache":   {},
	".next":         {},
	".nuxt":         {},
	".pytest_cache": {},
	".ruff_cache":   {},
	".terraform":    {},
	".tox":          {},
	".turbo":        {},
	".venv":         {},
	"__pycache__":   {},
	"build":         {},
	"coverage":      {},
	"dist":          {},
	"node_modules":  {},
	"obj":           {},
	"out":           {},
	"target":        {},
	"vendor":        {},
	"venv":          {},
}

type workspaceSnapshotWalk struct {
	deadline  time.Time
	remaining int
	files     workspaceSnapshot
}

func captureWorkspaceSnapshot(dir string) (snapshot workspaceSnapshot, ok bool) {
	return captureWorkspaceSnapshotBounded(dir, workspaceSnapshotMaxEntries, workspaceSnapshotBudget)
}

func captureWorkspaceSnapshotBounded(dir string, maxEntries int, budget time.Duration) (snapshot workspaceSnapshot, ok bool) {
	defer func() {
		if recover() != nil {
			snapshot = nil
			ok = false
		}
	}()
	if dir == "" || maxEntries <= 0 || budget <= 0 {
		return nil, false
	}
	rootInfo, err := os.Lstat(dir)
	if err != nil || !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 {
		return nil, false
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, false
	}
	defer root.Close()
	opened, err := root.Stat(".")
	if err != nil || !opened.IsDir() || !os.SameFile(rootInfo, opened) {
		return nil, false
	}
	walk := &workspaceSnapshotWalk{
		deadline:  time.Now().Add(budget),
		remaining: maxEntries,
		files:     make(workspaceSnapshot),
	}
	if !walk.readDir(root, "", 0) {
		return nil, false
	}
	return walk.files, true
}

func (walk *workspaceSnapshotWalk) readDir(dir *os.Root, rel string, depth int) bool {
	if depth > workspaceSnapshotMaxDepth {
		return false
	}
	file, err := dir.Open(".")
	if err != nil {
		return false
	}
	defer file.Close()
	for {
		if time.Now().After(walk.deadline) {
			return false
		}
		entries, err := file.ReadDir(workspaceSnapshotBatch)
		for _, entry := range entries {
			if walk.remaining <= 0 || time.Now().After(walk.deadline) {
				return false
			}
			walk.remaining--
			name := entry.Name()
			if name == "." || name == ".." || !filepath.IsLocal(name) {
				return false
			}
			if name == ".git" || strings.HasPrefix(name, ".relayfinch-tmp-") {
				continue
			}
			if entry.Type()&os.ModeSymlink != 0 {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				return false
			}
			if info.Mode()&os.ModeSymlink != 0 {
				continue
			}
			childRel := name
			if rel != "" {
				childRel = filepath.Join(rel, name)
			}
			if info.IsDir() {
				if _, skip := bulkyWorkspaceDirs[name]; skip {
					continue
				}
				child, err := dir.OpenRoot(name)
				if err != nil {
					return false
				}
				opened, err := child.Stat(".")
				if err != nil || !opened.IsDir() || !os.SameFile(info, opened) {
					child.Close()
					return false
				}
				ok := walk.readDir(child, childRel, depth+1)
				child.Close()
				if !ok {
					return false
				}
				continue
			}
			if info.Mode().IsRegular() {
				walk.files[filepath.ToSlash(childRel)] = workspaceFileState{size: info.Size(), mtime: info.ModTime().UnixNano()}
			}
		}
		if err == io.EOF {
			return true
		}
		if err != nil {
			return false
		}
	}
}
func changedWorkspaceFiles(before, after workspaceSnapshot) int {
	if before == nil || after == nil {
		return 0
	}
	changed := 0
	for name, old := range before {
		current, ok := after[name]
		if !ok || current != old {
			changed++
		}
	}
	for name := range after {
		if _, ok := before[name]; !ok {
			changed++
		}
	}
	return changed
}

type workspaceCommandBatch struct {
	before      workspaceSnapshot
	snapshotOK  bool
	native      bool
	ambiguous   bool
	active      map[string]int
	activeCount int
}

type workspaceWriteTracker struct {
	enabled      bool
	dir          string
	batch        *workspaceCommandBatch
	nativeActive int
}

func newWorkspaceWriteTracker(template, permission, dir string) *workspaceWriteTracker {
	return &workspaceWriteTracker{
		enabled: template == "develop" && permission == "workspace-write",
		dir:     dir,
	}
}

func (tracker *workspaceWriteTracker) commandStarted(item obj) {
	if !tracker.enabled {
		return
	}
	if tracker.batch == nil {
		before, ok := captureWorkspaceSnapshot(tracker.dir)
		tracker.batch = &workspaceCommandBatch{
			before:     before,
			snapshotOK: ok,
			active:     make(map[string]int),
		}
	}
	if tracker.nativeActive > 0 {
		tracker.batch.native = true
	}
	id := str(item, "id")
	tracker.batch.active[id]++
	tracker.batch.activeCount++
}

func (tracker *workspaceWriteTracker) commandCompleted(item obj) (int, bool) {
	if !tracker.enabled || tracker.batch == nil {
		return 0, false
	}
	id := str(item, "id")
	if tracker.batch.active[id] <= 0 {
		tracker.batch.ambiguous = true
		return 0, false
	}
	tracker.batch.active[id]--
	if tracker.batch.active[id] == 0 {
		delete(tracker.batch.active, id)
	}
	tracker.batch.activeCount--
	if tracker.batch.activeCount > 0 {
		return 0, false
	}
	batch := tracker.batch
	tracker.batch = nil
	if !batch.snapshotOK || batch.native || batch.ambiguous {
		return 0, false
	}
	after, ok := captureWorkspaceSnapshot(tracker.dir)
	if !ok {
		return 0, false
	}
	return changedWorkspaceFiles(batch.before, after), true
}

func (tracker *workspaceWriteTracker) nativeChangeStarted() {
	if !tracker.enabled {
		return
	}
	tracker.nativeActive++
	if tracker.batch != nil {
		tracker.batch.native = true
	}
}

func (tracker *workspaceWriteTracker) nativeChangeCompleted() {
	if !tracker.enabled {
		return
	}
	if tracker.nativeActive > 0 {
		tracker.nativeActive--
	}
	if tracker.batch != nil {
		tracker.batch.native = true
	}
}

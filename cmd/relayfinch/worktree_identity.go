package main

import (
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type worktreeNode struct {
	path, id  string
	isDir     bool
	created   time.Time
	createdOK bool
	modTime   time.Time
}

const (
	worktreeMetaLimit     = 64 << 10
	worktreeRepositoryTag = "relayfinch-worktree-repository-v1"
	worktreeTreeTag       = "relayfinch-worktree-tree-v1"
)

// trustedWorktree identifies an ordinary non-bare Git worktree. dir must be
// an absolute physical workspace root. IDs include filesystem identities, so
// replacing a worktree or its common directory invalidates old observations.
func trustedWorktree(dir string) (repositoryID, treeID string, ok bool) {
	defer func() {
		if recover() != nil {
			repositoryID, treeID, ok = "", "", false
		}
	}()
	if dir == "" || !filepath.IsAbs(dir) {
		return "", "", false
	}
	tree, err := inspectWorktreeNode(filepath.Clean(dir))
	if err != nil || !tree.isDir || !worktreeOwned(tree.path) {
		return "", "", false
	}
	root, err := os.OpenRoot(tree.path)
	if err != nil {
		return "", "", false
	}
	defer root.Close()
	dotInfo, err := root.Lstat(".git")
	if err != nil || dotInfo.Mode()&os.ModeSymlink != 0 {
		return "", "", false
	}
	dot, err := inspectWorktreeNode(filepath.Join(tree.path, ".git"))
	if err != nil || !worktreeOwned(dot.path) {
		return "", "", false
	}
	if dotInfo.IsDir() && dot.isDir {
		return trustedMainWorktree(tree, dot)
	}
	if dotInfo.Mode().IsRegular() && !dot.isDir {
		return trustedLinkedWorktree(tree, root, dot)
	}
	return "", "", false
}

func trustedMainWorktree(tree, common worktreeNode) (string, string, bool) {
	if !common.isDir || filepath.Base(common.path) != ".git" {
		return "", "", false
	}
	root, err := os.OpenRoot(common.path)
	if err != nil {
		return "", "", false
	}
	defer root.Close()
	if !validateWorktreeCommon(root, common) {
		return "", "", false
	}
	if st, err := root.Lstat("worktrees"); err == nil {
		if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
			return "", "", false
		}
		wt, err := inspectWorktreeNode(filepath.Join(common.path, "worktrees"))
		if err != nil || !wt.isDir || !worktreeOwned(wt.path) {
			return "", "", false
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", "", false
	}
	repositoryID := digest([]any{worktreeRepositoryTag, common.path, common.id, common.created.UTC()})
	treeID := digest([]any{worktreeTreeTag, repositoryID, "main", tree.path, tree.id, tree.created.UTC()})
	return repositoryID, treeID, true
}

func trustedLinkedWorktree(tree worktreeNode, root *os.Root, pointer worktreeNode) (string, string, bool) {
	file, data, ok := worktreeFile(root, tree.path, ".git", worktreeMetaLimit)
	if !ok || file.path != pointer.path || file.id != pointer.id {
		return "", "", false
	}
	raw, ok := parseWorktreeGitfile(data)
	if !ok {
		return "", "", false
	}
	gitdirPath, ok := resolveWorktreePath(tree.path, raw)
	if !ok {
		return "", "", false
	}
	gitdir, err := inspectWorktreeNode(gitdirPath)
	if err != nil || !gitdir.isDir || !worktreeOwned(gitdir.path) {
		return "", "", false
	}
	worktreesPath := filepath.Dir(gitdir.path)
	commonPath := filepath.Dir(worktreesPath)
	name := filepath.Base(gitdir.path)
	if filepath.Base(worktreesPath) != "worktrees" || filepath.Base(commonPath) != ".git" ||
		filepath.Dir(commonPath) == commonPath || name == "" || name == "." || name == ".." {
		return "", "", false
	}
	common, err := inspectWorktreeNode(commonPath)
	if err != nil || !common.isDir || !worktreeOwned(common.path) {
		return "", "", false
	}
	worktrees, err := inspectWorktreeNode(worktreesPath)
	if err != nil || !worktrees.isDir || !worktreeOwned(worktrees.path) {
		return "", "", false
	}
	if common.path != worktreePathKey(commonPath) ||
		worktrees.path != worktreePathKey(filepath.Join(common.path, "worktrees")) ||
		gitdir.path != worktreePathKey(filepath.Join(worktrees.path, name)) {
		return "", "", false
	}
	commonRoot, err := os.OpenRoot(common.path)
	if err != nil {
		return "", "", false
	}
	defer commonRoot.Close()
	if !validateWorktreeCommon(commonRoot, common) {
		return "", "", false
	}
	entry, err := commonRoot.Lstat(filepath.Join("worktrees", name))
	if err != nil || entry.Mode()&os.ModeSymlink != 0 || !entry.IsDir() {
		return "", "", false
	}
	gitdirRoot, err := os.OpenRoot(gitdir.path)
	if err != nil {
		return "", "", false
	}
	defer gitdirRoot.Close()
	_, data, ok = worktreeFile(gitdirRoot, gitdir.path, "HEAD", worktreeMetaLimit)
	if !ok || !validWorktreeHead(data) {
		return "", "", false
	}
	backlink, data, ok := worktreeFile(gitdirRoot, gitdir.path, "gitdir", worktreeMetaLimit)
	if !ok {
		return "", "", false
	}
	raw, ok = worktreeMetaLine(data)
	if !ok {
		return "", "", false
	}
	targetPath, ok := resolveWorktreePath(gitdir.path, raw)
	if !ok || worktreePathKey(targetPath) != worktreePathKey(filepath.Join(tree.path, ".git")) {
		return "", "", false
	}
	target, err := inspectWorktreeNode(targetPath)
	if err != nil || target.isDir || target.path != pointer.path || target.id != pointer.id {
		return "", "", false
	}
	commondir, data, ok := worktreeFile(gitdirRoot, gitdir.path, "commondir", worktreeMetaLimit)
	if !ok {
		return "", "", false
	}
	raw, ok = worktreeMetaLine(data)
	if !ok {
		return "", "", false
	}
	commonTargetPath, ok := resolveWorktreePath(gitdir.path, raw)
	if !ok || worktreePathKey(commonTargetPath) != common.path {
		return "", "", false
	}
	commonTarget, err := inspectWorktreeNode(commonTargetPath)
	if err != nil || !commonTarget.isDir || commonTarget.path != common.path || commonTarget.id != common.id {
		return "", "", false
	}
	if !worktreeRegistrationCurrent(tree, pointer, backlink, commondir) {
		return "", "", false
	}
	repositoryID := digest([]any{worktreeRepositoryTag, common.path, common.id, common.created.UTC()})
	treeID := digest([]any{worktreeTreeTag, repositoryID, "linked", tree.path, tree.id, tree.created.UTC(), gitdir.path, gitdir.id, gitdir.created.UTC()})
	return repositoryID, treeID, true
}

func validateWorktreeCommon(root *os.Root, common worktreeNode) bool {
	if _, err := root.Lstat("commondir"); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	_, data, ok := worktreeFile(root, common.path, "HEAD", worktreeMetaLimit)
	if !ok || !validWorktreeHead(data) {
		return false
	}
	if _, ok := worktreeDir(root, common.path, "objects"); !ok {
		return false
	}
	_, ok = worktreeDir(root, common.path, "refs")
	return ok
}

// On platforms that cannot report directory birth time, this check is
// skipped; filesystem identity in repositoryID/treeID still changes on
// replacement, and callers pin the IDs observed at authorization time.
func worktreeRegistrationCurrent(tree worktreeNode, registrations ...worktreeNode) bool {
	if !tree.createdOK || tree.created.IsZero() {
		return true
	}
	for _, registration := range registrations {
		if registration.modTime.IsZero() {
			continue
		}
		if tree.created.After(registration.modTime) {
			return false
		}
	}
	return true
}

func worktreeOwned(path string) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	checkOwner(path)
	return true
}

func worktreeDir(root *os.Root, base, rel string) (worktreeNode, bool) {
	info, err := root.Lstat(rel)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return worktreeNode{}, false
	}
	node, err := inspectWorktreeNode(filepath.Join(base, rel))
	if err != nil || !node.isDir || !worktreeOwned(node.path) {
		return worktreeNode{}, false
	}
	return node, true
}

func worktreeFile(root *os.Root, base, rel string, limit int64) (worktreeNode, []byte, bool) {
	info, err := root.Lstat(rel)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 ||
		info.Size() < 0 || info.Size() > limit {
		return worktreeNode{}, nil, false
	}
	node, err := inspectWorktreeNode(filepath.Join(base, rel))
	if err != nil || node.isDir || !worktreeOwned(node.path) {
		return worktreeNode{}, nil, false
	}
	f, err := root.Open(rel)
	if err != nil {
		return worktreeNode{}, nil, false
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) ||
		opened.Size() < 0 || opened.Size() > limit {
		return worktreeNode{}, nil, false
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit {
		return worktreeNode{}, nil, false
	}
	return node, data, true
}

func validWorktreeHead(data []byte) bool {
	line, ok := worktreeMetaLine(data)
	if !ok {
		return false
	}
	if ref, ok := strings.CutPrefix(line, "ref: refs/"); ok {
		return ref != "" && !strings.ContainsAny(ref, " \\~^:?*[\t") && !strings.Contains(ref, "..") && !strings.HasSuffix(ref, "/")
	}
	if len(line) != 40 && len(line) != 64 {
		return false
	}
	_, err := hex.DecodeString(line)
	return err == nil
}

func parseWorktreeGitfile(data []byte) (string, bool) {
	line, ok := worktreeMetaLine(data)
	if !ok || !strings.HasPrefix(line, "gitdir: ") {
		return "", false
	}
	path := strings.TrimPrefix(line, "gitdir: ")
	return path, path != ""
}

func worktreeMetaLine(data []byte) (string, bool) {
	if len(data) == 0 || len(data) > worktreeMetaLimit {
		return "", false
	}
	if data[len(data)-1] == '\n' {
		data = data[:len(data)-1]
		if len(data) > 0 && data[len(data)-1] == '\r' {
			data = data[:len(data)-1]
		}
	}
	line := string(data)
	if line == "" || strings.IndexByte(line, 0) >= 0 || strings.ContainsAny(line, "\r\n") {
		return "", false
	}
	return line, true
}

func resolveWorktreePath(base, raw string) (string, bool) {
	if raw == "" || strings.IndexByte(raw, 0) >= 0 {
		return "", false
	}
	path := filepath.FromSlash(raw)
	if !filepath.IsAbs(path) {
		path = filepath.Join(base, path)
	}
	path = filepath.Clean(path)
	return path, filepath.IsAbs(path)
}

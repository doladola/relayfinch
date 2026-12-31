package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func worktreePathKey(path string) string {
	return filepath.Clean(path)
}

func inspectWorktreeNode(path string) (worktreeNode, error) {
	if !filepath.IsAbs(path) {
		return worktreeNode{}, errors.New("worktree_path")
	}
	path = filepath.Clean(path)
	info, err := os.Lstat(path)
	if err != nil {
		return worktreeNode{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return worktreeNode{}, errors.New("worktree_symlink")
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil || real != path {
		return worktreeNode{}, errors.New("worktree_path_mismatch")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return worktreeNode{}, errors.New("worktree_stat")
	}
	created, createdOK := worktreeBirthTime(path)
	return worktreeNode{
		path:      path,
		id:        fmt.Sprintf("%d:%d", uint64(stat.Dev), stat.Ino),
		isDir:     info.IsDir(),
		created:   created,
		createdOK: createdOK,
		modTime:   info.ModTime(),
	}, nil
}

func worktreeBirthTime(path string) (time.Time, bool) {
	var statx unix.Statx_t
	err := unix.Statx(unix.AT_FDCWD, path,
		unix.AT_SYMLINK_NOFOLLOW|unix.AT_STATX_SYNC_AS_STAT, unix.STATX_BTIME, &statx)
	if err != nil || statx.Mask&unix.STATX_BTIME == 0 || statx.Btime.Sec == 0 && statx.Btime.Nsec == 0 {
		return time.Time{}, false
	}
	return time.Unix(statx.Btime.Sec, int64(statx.Btime.Nsec)), true
}

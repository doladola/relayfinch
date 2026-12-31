package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

func worktreePathKey(path string) string {
	return strings.ToLower(filepath.Clean(path))
}

func inspectWorktreeNode(path string) (worktreeNode, error) {
	if !filepath.IsAbs(path) || !localDOSPath(path) {
		return worktreeNode{}, errors.New("worktree_path")
	}
	path = filepath.Clean(path)
	openPath := `\\?\` + path
	name, err := windows.UTF16PtrFromString(openPath)
	if err != nil {
		return worktreeNode{}, err
	}
	handle, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return worktreeNode{}, err
	}
	defer windows.CloseHandle(handle)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return worktreeNode{}, err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return worktreeNode{}, errors.New("worktree_reparse_point")
	}
	buf := make([]uint16, 32768)
	n, err := windows.GetFinalPathNameByHandle(handle, &buf[0], uint32(len(buf)), 0)
	if err != nil || n == 0 || int(n) >= len(buf) {
		return worktreeNode{}, errors.New("worktree_final_path")
	}
	final := windows.UTF16ToString(buf[:n])
	final = strings.TrimPrefix(final, `\\?\`)
	if !localDOSPath(final) || !strings.EqualFold(filepath.Clean(path), filepath.Clean(final)) {
		return worktreeNode{}, errors.New("worktree_path_mismatch")
	}
	created := info.CreationTime.Nanoseconds()
	return worktreeNode{
		path:      worktreePathKey(final),
		id:        fmt.Sprintf("%d:%d:%d", info.VolumeSerialNumber, info.FileIndexHigh, info.FileIndexLow),
		isDir:     info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0,
		created:   time.Unix(0, created),
		createdOK: created > 0,
		modTime:   time.Unix(0, info.LastWriteTime.Nanoseconds()),
	}, nil
}

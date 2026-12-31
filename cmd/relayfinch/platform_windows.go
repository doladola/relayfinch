package main

import (
	"golang.org/x/sys/windows"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

// EvalSymlinks can leave a directory junction in the path. Resolve the
// directory handle to a local DOS path before calculating the task scope.
func physicalWorkspace(path string) string {
	dir := must(finalPath(path))
	require(dir != "", "invalid_cwd")
	require(localDOSPath(dir), "unsupported_workspace")
	return dir
}

func localDOSPath(path string) bool {
	return filepath.IsAbs(path) && len(filepath.VolumeName(path)) == 2
}

func finalPath(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	buf := make([]uint16, 32768)
	n, err := windows.GetFinalPathNameByHandle(windows.Handle(f.Fd()), &buf[0], uint32(len(buf)), 0)
	if err != nil || n == 0 || int(n) >= len(buf) {
		return "", err
	}
	return strings.TrimPrefix(windows.UTF16ToString(buf[:n]), "\\\\?\\"), nil
}

// Look only for native executables. A relative PATH entry or a junction
// into the workspace must not select the program used for self-check.
func findCodex(work string) string {
	candidate := func(dir string) (string, os.FileInfo) {
		if !localDOSPath(dir) || within(work, dir) {
			return "", nil
		}
		path := filepath.Join(dir, "codex.exe")
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return "", nil
		}
		real, err := finalPath(path)
		if err != nil || !localDOSPath(real) || within(work, real) || !strings.EqualFold(filepath.Ext(real), ".exe") {
			return "", nil
		}
		return real, info
	}
	home, _ := os.UserHomeDir()
	dirs := filepath.SplitList(os.Getenv("PATH"))
	if filepath.IsAbs(home) {
		dirs = append(dirs, filepath.Join(home, ".local", "bin"))
	}
	for _, dir := range dirs {
		if path, _ := candidate(dir); path != "" {
			return path
		}
	}
	local := os.Getenv("LOCALAPPDATA")
	if local == "" {
		local = filepath.Join(home, "AppData", "Local")
	}
	if !localDOSPath(local) {
		return ""
	}
	bin := filepath.Join(local, "OpenAI", "Codex", "bin")
	if within(work, bin) {
		return ""
	}
	entries, err := os.ReadDir(bin)
	if err != nil {
		return ""
	}
	// Desktop uses opaque build directories. Prefer the newest executable,
	// not the lexicographically largest directory name.
	var best string
	var newest os.FileInfo
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		path, info := candidate(filepath.Join(bin, entry.Name()))
		if info != nil && within(bin, path) && (newest == nil || info.ModTime().After(newest.ModTime())) {
			best, newest = path, info
		}
	}
	return best
}

func checkOwner(path string) *windows.SID {
	sid := must(windows.GetCurrentProcessToken().GetTokenUser()).User.Sid
	sd := must(windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION))
	owner, _, e := sd.Owner()
	check(e)
	require(owner.Equals(sid), "owner_mismatch")
	return sid
}
func private(path string) {
	sid := checkOwner(path)
	d := must(windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + sid.String() + ")"))
	acl, _, e := d.DACL()
	check(e)
	check(windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil))
}
func hideWindow(c *exec.Cmd) {
	if c.SysProcAttr == nil {
		c.SysProcAttr = &syscall.SysProcAttr{}
	}
	c.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
}
func detach(c *exec.Cmd) {
	hideWindow(c)
	c.SysProcAttr.CreationFlags |= windows.CREATE_NEW_PROCESS_GROUP
}
func bindServer(c *exec.Cmd) {}
func contain(c *exec.Cmd) func() {
	job := must(windows.CreateJobObject(nil, nil))
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, e := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	check(e)
	p := must(windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(c.Process.Pid)))
	defer windows.CloseHandle(p)
	check(windows.AssignProcessToJobObject(job, p))
	return func() { windows.CloseHandle(job) }
}
func birth(pid int) string {
	h, e := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if e == windows.ERROR_INVALID_PARAMETER {
		return ""
	}
	if e != nil {
		return "unknown"
	}
	defer windows.CloseHandle(h)
	var a, b, c, d windows.Filetime
	if windows.GetProcessTimes(h, &a, &b, &c, &d) != nil {
		return "unknown"
	}
	if b.HighDateTime != 0 || b.LowDateTime != 0 {
		return ""
	}
	return encode(a)
}

package main

import (
	"golang.org/x/sys/windows"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"unsafe"
)

// EvalSymlinks can leave a directory junction in the path. Resolve the
// directory handle to a local DOS path before calculating the task scope.
func physicalWorkspace(path string) string {
	f := must(os.Open(path))
	defer f.Close()
	buf := make([]uint16, 32768)
	n := must(windows.GetFinalPathNameByHandle(windows.Handle(f.Fd()), &buf[0], uint32(len(buf)), 0))
	require(n > 0 && int(n) < len(buf), "invalid_cwd")
	dir := strings.TrimPrefix(windows.UTF16ToString(buf[:n]), "\\\\?\\")
	require(len(dir) >= 3 && dir[1:3] == ":\\", "unsupported_workspace")
	return dir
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
func detach(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW}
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

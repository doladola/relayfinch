package main

import (
	"golang.org/x/sys/windows"
	"os"
	"unsafe"
)

func takeCoreLock(f *os.File) error {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
}
func isolateCore() {
	require(!boundCoreJob(), "core_job_bound")
}
func boundCoreJob() bool {
	var job windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	var inJob int32
	ok, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob").Call(uintptr(windows.CurrentProcess()), 0, uintptr(unsafe.Pointer(&inJob)))
	require(ok != 0, "core_job_unknown")
	if inJob != 0 {
		check(windows.QueryInformationJobObject(0, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&job)), uint32(unsafe.Sizeof(job)), nil))
		return job.BasicLimitInformation.LimitFlags&windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE != 0
	}
	return false
}

package main

import (
	"os"
	"syscall"
)

func takeCoreLock(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}
func isolateCore()       { require(syscall.Getpgrp() == os.Getpid(), "core_not_detached") }
func boundCoreJob() bool { return false }

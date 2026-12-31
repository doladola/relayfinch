package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

func confirmProject(identity, string) bool { return false }

func findCodex(_ string) string {
	path, err := exec.LookPath("codex")
	if err != nil {
		path, err = exec.LookPath(filepath.Join(must(os.UserHomeDir()), ".local", "bin", "codex"))
	}
	if err != nil {
		return ""
	}
	return must(filepath.Abs(path))
}

func init()                                { syscall.Umask(0077) }
func physicalWorkspace(path string) string { return path }
func checkOwner(path string) {
	f := must(os.Lstat(path))
	require(f.Sys().(*syscall.Stat_t).Uid == uint32(os.Getuid()), "owner_mismatch")
}
func private(path string) {
	checkOwner(path)
	check(os.Chmod(path, 0700))
}
func detach(c *exec.Cmd)         { c.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
func bindServer(c *exec.Cmd)     { c.SysProcAttr.Pdeathsig = syscall.SIGKILL }
func hideWindow(*exec.Cmd)       {}
func contain(c *exec.Cmd) func() { return func() { syscall.Kill(-c.Process.Pid, syscall.SIGKILL) } }
func birth(pid int) string {
	b, e := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if os.IsNotExist(e) {
		return ""
	}
	if e != nil {
		return "unknown"
	}
	s := string(b)
	f := strings.Fields(s[strings.LastIndex(s, ")")+1:])
	if len(f) < 20 {
		return "unknown"
	}
	if f[0] == "Z" {
		return ""
	}
	return f[19]
}

package main

import (
	"net"
	"os"
	"strconv"
	"syscall"
)

const connectionRefused = syscall.ECONNREFUSED

func installationID() string { return digest(exe) }

func registeredServer(string) bool { return false }
func installPortable(bool, string) { panic("windows_only") }

func persistentCredential(string) (string, error) { return "", nil }

func lockUser() func() {
	l, err := net.Listen("unix", "@relayfinch-"+strconv.Itoa(os.Getuid()))
	require(err == nil, "already_running")
	return func() { l.Close() }
}

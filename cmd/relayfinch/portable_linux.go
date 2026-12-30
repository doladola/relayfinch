package main

import (
	"net"
	"os"
	"strconv"
)

func persistentCredential(string) (string, error) { return "", nil }

func lockUser() func() {
	l, err := net.Listen("unix", "@relayfinch-"+strconv.Itoa(os.Getuid()))
	require(err == nil, "already_running")
	return func() { l.Close() }
}

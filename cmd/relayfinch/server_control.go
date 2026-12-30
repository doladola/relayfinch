package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

// Only send stop over the same connection whose health we verified.
func serverPID(addr string, stop bool) int {
	conn, err := net.DialTimeout("tcp4", addr, time.Second)
	if errors.Is(err, connectionRefused) {
		return 0
	}
	require(err == nil, "server_unreachable")
	defer conn.Close()
	tr := &http.Transport{MaxResponseHeaderBytes: 8192, DialContext: func(context.Context, string, string) (net.Conn, error) {
		if conn == nil {
			return nil, errors.New("connection lost")
		}
		c := conn
		conn = nil
		return c, nil
	}}
	defer tr.CloseIdleConnections()
	client := http.Client{Transport: tr, Timeout: 2 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	base := "http://" + addr + "/v1/"
	resp, err := client.Get(base + "health")
	require(err == nil, "port_conflict")
	body, err := io.ReadAll(io.LimitReader(resp.Body, 256))
	resp.Body.Close()
	pid, e := strconv.Atoi(resp.Header.Get("RelayFinch-Pid"))
	require(err == nil && resp.StatusCode == 200 && string(body) == `{"service":"relayfinch","protocol":1}` && resp.Header.Get("RelayFinch") == "1" && resp.Header.Get("RelayFinch-Installation") == installationID() && e == nil && pid > 0, "port_conflict")
	if stop {
		r, err := client.Post(base+"stop", "application/json", nil)
		require(err == nil, "stop_unconfirmed")
		defer r.Body.Close()
		require(r.StatusCode != 409, "server_busy_or_uncertain")
		require(r.StatusCode == 200 && r.Header.Get("RelayFinch") == "1", "stop_unconfirmed")
	}
	return pid
}

func launchServer() {
	if registeredServer("run") {
		return
	}
	require(!boundCoreJob(), "server_registration_required")
	c := exec.Command(exe, "serve-detached")
	c.Dir = filepath.Dir(exe)
	c.Env = serviceEnv(c.Dir)
	if v, ok := os.LookupEnv(key); ok {
		c.Env = append(c.Env, key+"="+v)
	}
	detach(c)
	require(c.Start() == nil, "server_launch_failed")
	c.Process.Release()
}

func controlServer(action, addr string) {
	if action == "restart" && !registeredServer("verify") {
		require(!boundCoreJob(), "server_registration_required")
	}
	stop := action == "stop" || action == "restart"
	pid := serverPID(addr, stop)
	if stop && pid != 0 {
		// Shutdown closes the listener before releasing the instance lock.
		lock := coreLock("instance", 5*time.Second)
		require(lock != nil, "stop_unconfirmed")
		lock.Close()
		pid = serverPID(addr, false)
		require(pid == 0, "stop_unconfirmed")
	}
	if pid == 0 && (action == "start" || action == "restart") {
		launchServer()
		until := time.Now().Add(5 * time.Second)
		for pid == 0 && time.Now().Before(until) {
			time.Sleep(100 * time.Millisecond)
			pid = serverPID(addr, false)
		}
		require(pid != 0, "server_start_timeout")
	}
	printJSON(obj{"running": pid != 0, "pid": pid, "address": addr})
}

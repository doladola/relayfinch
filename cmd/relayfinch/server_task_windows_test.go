package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestServerTaskDefinition(t *testing.T) {
	path := "C:\\应用 & Test\\relayfinch.exe"
	data := taskXML(path, "S-1-5-21-123")
	if !matchesTask(data, path, "S-1-5-21-123") {
		t.Fatal(data)
	}
	for _, bad := range []string{
		strings.Replace(data, "LeastPrivilege", "HighestAvailable", 1),
		strings.Replace(data, "<Actions", "<Triggers><BootTrigger/></Triggers><Actions", 1),
		strings.Replace(data, "serve", "install", 1),
		strings.Replace(data, "</Actions>", "<Exec/></Actions>", 1),
		strings.Replace(data, "S-1-5", "S-2-5", 1),
		strings.Replace(data, "relayfinch.exe", "other.exe", 1),
	} {
		if matchesTask(bad, path, "S-1-5-21-123") {
			t.Fatal(bad)
		}
	}
}

// Explicit opt-in only. Never call install or edit the user's PATH here.
func TestServerNativeScheduler(t *testing.T) {
	src := os.Getenv("RF_TEST_SCHEDULER_EXE")
	if src == "" {
		t.Skip("requires explicit approval for a temporary Windows task")
	}
	old := exe
	defer func() { exe = old }()
	dir := t.TempDir()
	exe = filepath.Join(dir, "relayfinch.exe")
	check(os.WriteFile(exe, must(os.ReadFile(src)), 0700))
	l := must(net.Listen("tcp4", "127.0.0.1:0"))
	port := l.Addr().(*net.TCPAddr).Port
	check(l.Close())
	check(os.WriteFile(filepath.Join(dir, "relayfinch.yaml"), []byte(fmt.Sprintf("port: %d\n", port)), 0600))
	t.Log(taskName())
	schedulerTask("install")
	defer func() {
		schedulerTask("remove")
		if exists(taskReceipt()) {
			t.Fatal("receipt not removed")
		}
	}()
	defer func() {
		if out, e := exec.Command(exe, "server", "stop").CombinedOutput(); e != nil {
			t.Error(e, string(out))
		}
	}()
	schedulerTask("install")
	call := func(action string) int {
		out, err := exec.Command(exe, "server", action).CombinedOutput()
		t.Log(action, string(out))
		var state struct {
			PID     int
			Running bool
		}
		if err != nil || json.Unmarshal(out, &state) != nil || state.Running != (state.PID > 0) {
			t.Fatal(action, err)
		}
		return state.PID
	}
	if call("status") != 0 {
		t.Fatal("unexpected service")
	}
	// The launcher must be in the kill-on-close job before it starts the CLI.
	helper := exec.Command(os.Args[0], "-test.run=^TestServerJobLauncher$")
	helper.Env = append(os.Environ(), "RF_TEST_JOB_LAUNCHER="+exe)
	in := must(helper.StdinPipe())
	var log bytes.Buffer
	helper.Stdout = &log
	helper.Stderr = &log
	check(helper.Start())
	closeJob := contain(helper)
	in.Close()
	err := helper.Wait()
	closeJob()
	t.Log(log.String())
	if err != nil {
		t.Fatal(err)
	}
	pid := call("status")
	if pid == 0 || call("status") != pid || call("start") != pid {
		t.Fatal("startup")
	}
	next := call("restart")
	if next == 0 || next == pid || call("stop") != 0 || call("status") != 0 {
		t.Fatal("restart or stop")
	}
}

func TestServerJobLauncher(t *testing.T) {
	path := os.Getenv("RF_TEST_JOB_LAUNCHER")
	if path == "" || os.Getenv("RF_TEST_SCHEDULER_EXE") == "" {
		t.Skip("native test helper")
	}
	os.Stdin.Read(make([]byte, 1))
	if !boundCoreJob() {
		t.Fatal("launcher was not job bound")
	}
	cmd := exec.Command(path, "server", "start")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	check(cmd.Run())
}

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
	"golang.org/x/sys/windows"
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
		strings.Replace(data, "<HideAppWindow>true</HideAppWindow>", "", 1),
		strings.Replace(data, "<HideAppWindow>true</HideAppWindow>", "<HideAppWindow>false</HideAppWindow>", 1),
	} {
		if matchesTask(bad, path, "S-1-5-21-123") {
			t.Fatal(bad)
		}
	}
}

func TestServerTaskXMLHidesWindow(t *testing.T) {
	path, sid := `C:\应用 & Test\relayfinch.exe`, "S-1-5-21-123"
	data := taskXML(path, sid)
	if !strings.Contains(data, `version="1.6"`) {
		t.Fatal(data)
	}
	if !strings.Contains(data, "</WorkingDirectory><HideAppWindow>true</HideAppWindow></Exec>") {
		t.Fatal(data)
	}
	if !matchesTask(data, path, sid) || matchesLegacyTask(data, path, sid) {
		t.Fatal("current task")
	}
	legacy := strings.Replace(strings.Replace(data, `version="1.6"`, `version="1.2"`, 1), "<HideAppWindow>true</HideAppWindow>", "", 1)
	if matchesTask(legacy, path, sid) || !matchesLegacyTask(legacy, path, sid) {
		t.Fatal("legacy task")
	}
	// An XML element outside the Exec action cannot satisfy the window check.
	outside := strings.Replace(legacy, "</Settings>", "<HideAppWindow>true</HideAppWindow></Settings>", 1)
	if matchesTask(outside, path, sid) {
		t.Fatal("window element outside Exec")
	}
}

func TestServerTaskLegacyRejectsRun(t *testing.T) {
	path, sid := `C:\应用 & Test\relayfinch.exe`, "S-1-5-21-123"
	current := taskXML(path, sid)
	legacy := strings.Replace(strings.Replace(current, `version="1.6"`, `version="1.2"`, 1), "<HideAppWindow>true</HideAppWindow>", "", 1)
	for _, action := range []string{"run", "verify"} {
		expectPanic(t, "server_install_required", func() { taskUpgrade(action, legacy, path, sid, true) })
	}
	if !taskUpgrade("install", legacy, path, sid, true) {
		t.Fatal("explicit install did not upgrade owned legacy task")
	}
	if taskUpgrade("remove", legacy, path, sid, true) {
		t.Fatal("uninstall must not upgrade")
	}
	if taskUpgrade("run", current, path, sid, true) {
		t.Fatal("current hidden task needs no upgrade")
	}
	expectPanic(t, "server_registration_mismatch", func() { taskUpgrade("install", legacy, path, sid, false) })
	unknown := strings.Replace(legacy, "<Arguments>serve</Arguments>", "<Arguments>other</Arguments>", 1)
	for _, action := range []string{"install", "remove", "run"} {
		expectPanic(t, "server_registration_mismatch", func() { taskUpgrade(action, unknown, path, sid, true) })
	}
}

func TestServerTaskXMLAcceptedByScheduler(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED); err != nil {
		if e, ok := err.(*ole.OleError); !ok || e.Code() != 1 {
			t.Fatal(err)
		}
	}
	defer ole.CoUninitialize()
	obj, err := oleutil.CreateObject("Schedule.Service")
	if err != nil {
		t.Skip("Task Scheduler COM unavailable:", err)
	}
	defer obj.Release()
	service := must(obj.QueryInterface(ole.IID_IDispatch))
	defer service.Release()
	connected, err := oleutil.CallMethod(service, "Connect")
	if err != nil {
		t.Fatal(err)
	}
	connected.Clear()
	def, err := oleutil.CallMethod(service, "NewTask", 0)
	if err != nil {
		t.Fatal(err)
	}
	defer def.Clear()
	path, sid := `C:\应用 & Test\relayfinch.exe`, "S-1-5-21-123"
	set, err := oleutil.PutProperty(def.ToIDispatch(), "XmlText", taskXML(path, sid))
	if err != nil {
		t.Fatal("task XML rejected:", err)
	}
	set.Clear()
	out, err := oleutil.GetProperty(def.ToIDispatch(), "XmlText")
	if err != nil {
		t.Fatal(err)
	}
	defer out.Clear()
	if !matchesTask(out.ToString(), path, sid) {
		t.Fatal(out.ToString())
	}
}

func TestConsoleBackgroundCommandsHidden(t *testing.T) {
	hidden := exec.Command("synthetic")
	hideWindow(hidden)
	if hidden.SysProcAttr == nil || hidden.SysProcAttr.CreationFlags&windows.CREATE_NO_WINDOW == 0 || hidden.SysProcAttr.CreationFlags&windows.CREATE_NEW_PROCESS_GROUP != 0 {
		t.Fatal("hideWindow", hidden.SysProcAttr)
	}
	detached := exec.Command("synthetic")
	detach(detached)
	if detached.SysProcAttr == nil || detached.SysProcAttr.CreationFlags&(windows.CREATE_NO_WINDOW|windows.CREATE_NEW_PROCESS_GROUP) != windows.CREATE_NO_WINDOW|windows.CREATE_NEW_PROCESS_GROUP {
		t.Fatal("detach", detached.SysProcAttr)
	}
	proxy := command("synthetic-home", false, "app-server", "proxy", "--sock", "synthetic.sock")
	if proxy.SysProcAttr == nil || proxy.SysProcAttr.CreationFlags&windows.CREATE_NO_WINDOW == 0 {
		t.Fatal("worker proxy", proxy.SysProcAttr)
	}
}

var getConsoleWindow = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleWindow")

func TestConsoleHiddenChildStreams(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestConsoleHiddenChildHelper$")
	hideWindow(cmd)
	cmd.Env = append(os.Environ(), "RF_TEST_CONSOLE_HELPER=1")
	cmd.Stdin = strings.NewReader("synthetic-stdin")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("hidden child failed: %v\nstdout=%s\nstderr=%s", err, stdout.String(), stderr.String())
	}
	for _, want := range []string{"console=0", "stdin=15"} {
		if !strings.Contains(stdout.String(), want) {
			t.Fatalf("stdout missing %q: %s", want, stdout.String())
		}
	}
	if !strings.Contains(stderr.String(), "stderr=ok") {
		t.Fatalf("stderr: %s", stderr.String())
	}
	failing := exec.Command(os.Args[0], "-test.run=^TestConsoleHiddenChildHelper$")
	hideWindow(failing)
	failing.Env = append(os.Environ(), "RF_TEST_CONSOLE_HELPER=1", "RF_TEST_CONSOLE_EXIT=7")
	var failOut bytes.Buffer
	failing.Stdout = &failOut
	failing.Stderr = &failOut
	err := failing.Run()
	exitErr, ok := err.(*exec.ExitError)
	if !ok || exitErr.ExitCode() != 7 || !strings.Contains(failOut.String(), "console=0 exit=7") {
		t.Fatalf("hidden exit code = %v, output: %s", err, failOut.String())
	}
}

func TestConsoleHiddenChildHelper(t *testing.T) {
	if os.Getenv("RF_TEST_CONSOLE_HELPER") != "1" {
		t.Skip("helper process")
	}
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		t.Fatal(err)
	}
	hwnd, _, _ := getConsoleWindow.Call()
	if hwnd != 0 {
		t.Fatalf("child attached to console window: %#x", hwnd)
	}
	if code := os.Getenv("RF_TEST_CONSOLE_EXIT"); code != "" {
		fmt.Fprintf(os.Stdout, "console=%d exit=%s\n", hwnd, code)
		fmt.Fprintln(os.Stderr, "stderr=ok")
		n, err := strconv.Atoi(code)
		if err != nil {
			os.Exit(9)
		}
		os.Exit(n)
	}
	fmt.Fprintf(os.Stdout, "console=%d stdin=%d\n", hwnd, len(data))
	fmt.Fprintln(os.Stderr, "stderr=ok")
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

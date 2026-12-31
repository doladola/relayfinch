package main

import (
	"bytes"
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
)

func taskName() string {
	return "RelayFinch-" + digest([]string{localIdentity().uid, strings.ToLower(exe)})[:24]
}
func taskReceipt() string { return filepath.Join(filepath.Dir(exe), ".server-task") }

func taskXML(path, sid string) string {
	escape := func(s string) string { var b bytes.Buffer; check(xml.EscapeText(&b, []byte(s))); return b.String() }
	// HideAppWindow requires the Task Scheduler 1.6 XML schema.
	return `<Task version="1.6" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
<Principals><Principal id="User"><UserId>` + escape(sid) + `</UserId><LogonType>InteractiveToken</LogonType><RunLevel>LeastPrivilege</RunLevel></Principal></Principals>
<Settings><MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy><DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries><StopIfGoingOnBatteries>false</StopIfGoingOnBatteries><AllowStartOnDemand>true</AllowStartOnDemand><ExecutionTimeLimit>PT0S</ExecutionTimeLimit></Settings>
<Actions Context="User"><Exec><Command>` + escape(path) + `</Command><Arguments>serve</Arguments><WorkingDirectory>` + escape(filepath.Dir(path)) + `</WorkingDirectory><HideAppWindow>true</HideAppWindow></Exec></Actions></Task>`
}

func matchingTask(data, path, sid string) (hidden bool, ok bool) {
	var task struct {
		XMLName  xml.Name `xml:"Task"`
		Triggers struct {
			Items []struct{} `xml:",any"`
		}
		Principals []struct{ UserId, LogonType, RunLevel string } `xml:"Principals>Principal"`
		Actions    struct {
			Items []struct {
				XMLName                              xml.Name
				Command, Arguments, WorkingDirectory string
				HideAppWindow                        bool
			} `xml:",any"`
		}
	}
	dec := xml.NewDecoder(strings.NewReader(data))
	// Task Scheduler returns a BSTR already converted to UTF-8 by go-ole.
	dec.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	if dec.Decode(&task) != nil || len(task.Triggers.Items) != 0 || len(task.Principals) != 1 || len(task.Actions.Items) != 1 {
		return false, false
	}
	p, a := task.Principals[0], task.Actions.Items[0]
	if p.UserId != sid || p.LogonType != "InteractiveToken" || (p.RunLevel != "" && p.RunLevel != "LeastPrivilege") || a.XMLName.Local != "Exec" || !strings.EqualFold(a.Command, path) || a.Arguments != "serve" || !strings.EqualFold(a.WorkingDirectory, filepath.Dir(path)) {
		return false, false
	}
	return a.HideAppWindow, true
}

func matchesTask(data, path, sid string) bool {
	hidden, ok := matchingTask(data, path, sid)
	return ok && hidden
}

func matchesLegacyTask(data, path, sid string) bool {
	hidden, ok := matchingTask(data, path, sid)
	return ok && !hidden
}

// taskUpgrade reports whether the registered task must be upgraded to hide
// its window. A legacy task (valid definition without HideAppWindow) may only
// be upgraded by an explicit install when both the ownership receipt and the
// legacy definition match. Automatic run/verify paths never upgrade or prompt;
// the actual portable CLI for explicit installation is "relayfinch.exe install"
// (the "server" subcommand accepts only start/restart/status/stop).
func taskUpgrade(action, xmlText, path, sid string, owned bool) bool {
	if matchesTask(xmlText, path, sid) {
		return false
	}
	require(owned && matchesLegacyTask(xmlText, path, sid), "server_registration_mismatch")
	switch action {
	case "install":
		return true
	case "remove":
		// Safe uninstall still removes an owned legacy task.
		return false
	default:
		require(false, "server_install_required")
		return false
	}
}

func schedulerTask(action string) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED); err != nil {
		e, ok := err.(*ole.OleError)
		require(ok && e.Code() == 1, "scheduler_unavailable")
	}
	defer ole.CoUninitialize()
	obj, err := oleutil.CreateObject("Schedule.Service")
	require(err == nil, "scheduler_unavailable")
	defer obj.Release()
	service := must(obj.QueryInterface(ole.IID_IDispatch))
	defer service.Release()
	connected, err := oleutil.CallMethod(service, "Connect")
	require(err == nil, "scheduler_unavailable")
	connected.Clear()
	f, err := oleutil.CallMethod(service, "GetFolder", "\\")
	require(err == nil, "scheduler_unavailable")
	defer f.Clear()
	folder := f.ToIDispatch()
	name, sid := taskName(), localIdentity().uid
	receipt := taskReceipt()
	owned := exists(receipt)
	if owned {
		require(string(must(os.ReadFile(receipt))) == name, "server_registration_mismatch")
	}
	var v *ole.VARIANT
	if owned {
		v, err = oleutil.CallMethod(folder, "GetTask", name)
	}
	created := false
	if !owned || err != nil {
		require(action == "install", "server_registration_required")
		// TASK_CREATE (never overwrite), TASK_LOGON_INTERACTIVE_TOKEN.
		v, err = oleutil.CallMethod(folder, "RegisterTask", name, taskXML(exe, sid), 2, sid, nil, 3)
		require(err == nil, "server_registration_failed")
		created = true
		defer func() {
			if created {
				result, e := oleutil.CallMethod(folder, "DeleteTask", name, 0)
				require(e == nil, "server_registration_cleanup_failed")
				result.Clear()
			}
		}()
	}
	defer v.Clear()
	task := v.ToIDispatch()
	def := must(oleutil.GetProperty(task, "Xml"))
	defer def.Clear()
	xmlText := def.ToString()
	if taskUpgrade(action, xmlText, exe, sid, owned) {
		// The receipt and legacy definition both matched this installation.
		// TASK_UPDATE (4) only; never create or overwrite an unverified task.
		updated, err := oleutil.CallMethod(folder, "RegisterTask", name, taskXML(exe, sid), 4, sid, nil, 3)
		require(err == nil, "server_registration_failed")
		defer updated.Clear()
		updatedDef := must(oleutil.GetProperty(updated.ToIDispatch(), "Xml"))
		defer updatedDef.Clear()
		require(matchesTask(updatedDef.ToString(), exe, sid), "server_registration_mismatch")
		task = updated.ToIDispatch()
	}
	switch action {
	case "install":
		if !owned {
			check(os.WriteFile(receipt, []byte(name), 0600))
		}
		created = false
	case "remove":
		result, err := oleutil.CallMethod(folder, "DeleteTask", name, 0)
		require(err == nil, "server_unregister_failed")
		result.Clear()
		check(os.Remove(receipt))
	case "run":
		// IgnoreNew also covers a previous instance finishing its shutdown.
		until := time.Now().Add(2 * time.Second)
		for {
			state := must(oleutil.GetProperty(task, "State"))
			ready := state.Val == 3
			state.Clear()
			if ready {
				break
			}
			require(time.Now().Before(until), "scheduler_not_ready")
			time.Sleep(100 * time.Millisecond)
		}
		run, err := oleutil.CallMethod(task, "Run", nil)
		require(err == nil, "scheduler_launch_failed")
		run.Clear()
	}
}

func registeredServer(action string) bool {
	if !exists(taskReceipt()) {
		return false
	}
	schedulerTask(action)
	return true
}
func installPortable(add bool, dir string) {
	require(!strings.ContainsAny(dir, ";%"), "invalid_install_path")
	if add {
		schedulerTask("install")
	} else if exists(taskReceipt()) {
		schedulerTask("remove")
	}
	changed := updateUserPath(add, dir)
	printJSON(obj{"changed": changed, "restart_client": changed, "server_registered": add})
}

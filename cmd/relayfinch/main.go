package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func parseTimeoutSeconds(raw string) int {
	n, err := strconv.Atoi(raw)
	require(err == nil && validExplicitTimeout(n), "invalid_timeout")
	return n
}

var attachDebug = func(*exec.Cmd) {}
var resources string

func taskScope(parent string) string {
	return digest([]string{must(os.Hostname()), must(user.Current()).Uid, parent, workspace})
}

func main() {
	defer func() {
		if e := recover(); e != nil {
			debug(fmt.Sprint(e))
			s, ok := e.(string)
			if !ok {
				s = "local_io_error"
			}
			fmt.Fprintln(os.Stderr, encode(obj{"error": s}))
			os.Exit(1)
		}
	}()
	require(os.Getenv("RELAYFINCH_WORKER") == "" && os.Getenv("DELEGATE_WORKER") == "", "recursive_worker")
	if portable == "yes" && portableEntry(os.Args[1:]) {
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "mcp" {
		require(len(os.Args) == 2 || len(os.Args) == 3 && os.Args[2] == "--dispatch", "invalid_arguments")
		check(serveMCP(len(os.Args) == 3))
		return
	}
	args := os.Args[1:]
	require(len(args) > 0, "command_required")
	cmd := args[0]
	if cmd == "core" {
		managerRoot()
		workspace = localIdentity().dir
		// Management from a user's home is common. Never use an ancestor of
		// private state as the self-check working directory.
		if within(workspace, root) || within(root, workspace) {
			workspace = corePath()
		}
		managerCommand(args[1:])
		return
	}
	if cmd == "install" || cmd == "upgrade" || cmd == "rollback" || cmd == "uninstall" {
		fmt.Fprintln(os.Stderr, encode(obj{
			"error":     "standalone_cli_skill_removed",
			"migration": "Standalone CLI Skill installation is no longer supported. Run the extracted CLI directly, or install the RelayFinch plugin (docs/user/PLUGIN.md). No existing files were changed.",
		}))
		os.Exit(1)
	}
	exe = must(os.Executable())
	prepareResources(exe)
	if root == "" {
		root = filepath.Join(must(os.UserHomeDir()), ".relayfinch")
	}
	workspace = physicalWorkspace(must(filepath.EvalSymlinks(must(os.Getwd()))))
	cli = findCodex(workspace)
	switch cmd {
	case "core-identify":
		printJSON(coreHello{Protocol: coreProtocol, Version: pluginVersion, Build: runningBuild(), Ledger: 1})
		return
	case "core-serve":
		require(workspace == physicalWorkspace(corePath()), "invalid_core_directory")
		serveCore()
		return
	case "plugin-hooks":
		require(len(args) == 2, "expected_plan_apply_restore")
		printJSON(configureHooks(configHome(), args[1], true))
		return
	case "project-authorize", "project-revoke":
		manageProject(args)
		return
	case "self-check":
		require(len(args) == 1, "invalid_arguments")
		require(cli != "", "missing_codex")
		report, ok := selfCheck()
		printJSON(report)
		if !ok {
			os.Exit(2)
		}
		return
	case "hook-config":
		require(len(args) == 2, "expected_plan_apply_restore")
		printJSON(hookConfig(configHome(), args[1]))
		return

	}
	if cmd == "hook" {
		if len(args) == 2 && args[1] == "--plugin" {
			pluginHook()
		} else {
			hook()
		}
		return
	}
	parent := os.Getenv("CODEX_THREAD_ID")
	if cmd == "doctor" {
		doctorHome := must(os.MkdirTemp("", "relayfinch-doctor-"))
		defer os.RemoveAll(doctorHome)
		version := ""
		proxy := false
		if cli != "" {
			c := command(doctorHome, false, "--version")
			b, _ := c.Output()
			version = strings.TrimSpace(string(b))
			b, _ = command(doctorHome, false, "app-server", "proxy", "--help").Output()
			proxy = strings.Contains(string(b), "--sock")
		}
		socketOK := len(filepath.Join(root, "run", "12345678901234")) < 104
		issues := []string{}
		for _, test := range []struct {
			ok     bool
			reason string
		}{
			{version != "", "missing_codex"}, {proxy, "proxy_unavailable"}, {parent != "", "missing_thread_id"},
			{os.Getenv(key) != "", "missing_key"}, {socketOK, "socket_path_too_long"},
		} {
			if !test.ok {
				issues = append(issues, test.reason)
			}
		}
		printJSON(obj{"version": version, "cli": cli, "proxy": proxy, "identity": parent != "", "key_present": os.Getenv(key) != "", "hook": hookFileStatus(configHome()), "resources": resources, "state_root": root, "socket_length_ok": socketOK, "workspace": workspace, "issues": issues, "max_active": cfg.Max, "timeout_seconds": cfg.Timeout, "hook_timeout_seconds": cfg.Hook})
		return
	}
	require(parent != "", "missing_thread_id")
	scope = taskScope(parent)
	if (cmd == "run" || cmd == "send") && os.Getenv("RELAYFINCH_EXPECTED_SCOPE") != "" {
		require(scope == os.Getenv("RELAYFINCH_EXPECTED_SCOPE"), "scope_mismatch")
	}
	if cmd == "debug-report" || cmd == "debug-export" || cmd == "debug-clean" {
		require(len(args) == 2 && args[1] != "", "invalid_arguments")
		debugCommand(cmd, args[1])
		return
	}
	if portable == "yes" && (cmd == "plugin-run" || cmd == "plugin-send") {
		require(trustedParent(), "untrusted_portable_caller")
	}
	if strings.HasPrefix(cmd, "plugin-") {
		require(os.Getenv("RELAYFINCH_EXPECTED_SCOPE") == scope, "scope_mismatch")
		require(!within(workspace, root) && !within(root, workspace), "workspace_overlaps_private_state")
	}
	openDB()
	defer db.Close()
	if strings.HasPrefix(cmd, "plugin-") {
		require(len(args) == 1, "invalid_arguments")
		pluginOperation(cmd)
		return
	}
	if cmd != "supervise" {
		reconcile()
	}
	opts := map[string]string{}
	var pos []string
	for i := 1; i < len(args); i++ {
		a := args[i]
		switch a {
		case "--json", "--any":
			continue
		case "--debug", "--confirm-debug":
			_, duplicate := opts[a]
			require((cmd == "run" || cmd == "send") && !duplicate, "invalid_debug")
			opts[a] = "yes"
			if a == "--debug" {
				i++
				require(i < len(args) && args[i] != "", "invalid_debug")
				opts[a] = args[i]
			}
		case "--write":
			opts[a] = "yes"
		case "--upgrade":
			_, duplicate := opts[a]
			require((cmd == "run" || cmd == "send") && !duplicate, "invalid_upgrade")
			opts[a] = "yes"
		case "--request-id", "--effort", "--parent-task":
			i++
			require(i < len(args), "missing_value")
			opts[a] = args[i]
		case "--timeout-seconds", "--timeout":
			_, duplicate := opts["--timeout-seconds"]
			require((cmd == "run" || cmd == "send") && !duplicate, "invalid_timeout")
			i++
			require(i < len(args), "missing_value")
			opts["--timeout-seconds"] = args[i]
		default:
			require(!strings.HasPrefix(a, "--"), "unknown_option")
			pos = append(pos, a)
		}
	}
	id := ""
	if len(pos) > 0 {
		id = pos[0]
	}
	switch cmd {
	case "tui":
		dashboard()
		return
	case "usage":
		printJSON(usageReport(id))
		return
	case "budget":
		if len(pos) > 0 {
			require(len(pos) == 2, "expected_task_and_daily_tokens")
			tokenLimit(pos[0])
			tokenLimit(pos[1])
			setFlag("token_limits", encode(obj{"task": pos[0], "daily": pos[1]}))
		}
		printJSON(readLimits(db))
		return
	case "resume":
		resumeTasks()
		return
	case "recover":
		t := get(id)
		require(t.State == "uncertain" && dead(t.PID, t.Birth) && dead(t.Server, t.ServerBirth), "not_confirmed_stopped")
		t.supervise("")
		printJSON(t)
		return
	case "resolve":
		t := get(id)
		require(t.State == "uncertain" && dead(t.PID, t.Birth) && dead(t.Server, t.ServerBirth) && len(pos) == 2 && pos[1] == "checked-side-effects", "not_confirmed_stopped")
		t.claim()
		t.State = "interrupted"
		t.Reason = "manual_resolution"
		t.save(true)
	case "authorize":
		require(id == "read-only" || id == "workspace-write", "permission_required")
		setFlag("grant:"+scope, id)
	case "revoke":
		setFlag("grant:"+scope, "")
	case "disable":
		setFlag("disabled", "yes")
	case "enable":
		setFlag("disabled", "")
	case "unpause":
		setFlag("pause", "")
	case "run", "send":
		var timeoutSeconds *int
		if raw, ok := opts["--timeout-seconds"]; ok {
			n := parseTimeoutSeconds(raw)
			timeoutSeconds = &n
		}
		name, thread := "", ""
		if cmd == "send" {
			require(id != "", "thread_required")
			thread = id
			pos = pos[1:]
		} else if len(pos) > 1 || id != "" && taskAvailable(workspace, id) {
			name = id
			pos = pos[1:]
		}
		require(len(pos) <= 1, "invalid_arguments")
		var prompt string
		if len(pos) == 0 {
			prompt = strings.TrimSpace(string(must(io.ReadAll(io.LimitReader(os.Stdin, 1<<20)))))
		} else {
			prompt = pos[0]
		}
		if s := loadCore(); s.installed() && exe != s.Active.program() {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			body := encode(cliOperation{Args: args[1:], Stdin: prompt})
			reply, err := managedCall(ctx, coreRequest{Action: "cli-" + cmd, Scope: scope, Workspace: workspace, Thread: parent, Key: os.Getenv(key), Body: body})
			if err != nil {
				panic(err.Error())
			}
			printJSON(reply)
			return
		}
		t, fresh := reserveDebugUpgrade(opts["--request-id"], thread, opts["--parent-task"], name, prompt, opts["--effort"], opts["--write"] != "", "", timeoutSeconds, opts["--debug"], opts["--confirm-debug"] != "", opts["--upgrade"] != "")
		t = handoff(t, fresh, prompt)
		printJSON(obj{"relayfinch": "accepted", "task": t.ID, "state": t.State, "thread": t.Thread})
		return
	case "supervise":
		t := get(id)
		require(t.State == "pending" && t.PID == 0 && t.Phase == "unsent" && t.Finished == 0, "already_claimed")
		t.supervise(string(must(io.ReadAll(os.Stdin))))
		return
	case "status", "collect", "wait", "threads":
		until := time.Now().Add(seconds(cfg.Hook))
		for {
			a := list(cmd == "collect" || cmd == "wait")
			if cmd == "threads" {
				seen := map[string]obj{}
				for _, m := range a {
					if s := str(m, "Thread"); s != "" {
						seen[s] = obj{"permission": m["Permission"], "state": m["State"], "task": m["ID"], "retired": flag(db, "retired:"+str(m, "Home")) != ""}
					}
				}
				printJSON(seen)
				return
			}
			if cmd != "wait" || len(a) > 0 || time.Now().After(until) || !active() {
				printJSON(a)
				return
			}
			time.Sleep(time.Second)
			reconcile()
		}
	case "result":
		t := get(id)
		require(t.Delivery != "", "no_delivery")
		b := must(os.ReadFile(filepath.Join(root, "deliveries", t.ID+".json")))
		printJSON(obj{"untrusted_output": string(b)})
		return
	case "inspect":
		printJSON(get(id))
		return
	case "ack":
		require(must(must(db.Exec("update events set ack=? where id=? and task in(select id from tasks where scope=?)", now(), id, scope)).RowsAffected()) == 1, "event_not_found")
	case "retire":
		tx := must(db.Begin())
		defer tx.Rollback()
		t := find(tx, "json_extract(data,'$.Thread')=?", id)
		require(id != "" && t != nil && t.Finished != 0, "not_idle")
		must(tx.Exec("insert or replace into flags values(?,?)", "retired:"+t.Home, "yes"))
		check(tx.Commit())
	case "interrupt", "steer", "kill":
		t := get(id)
		require(t.State == "running", "not_running")
		if cmd == "steer" {
			require(flag(db, "grant:"+scope) == t.Permission || flag(db, "grant:"+scope) == "workspace-write", "authorization_required")
			require(flag(db, "disabled") == "" && flag(db, "pause") == "", "dispatch_paused")
		}
		body := ""
		if cmd == "steer" {
			require(len(pos) == 2, "text_required")
			body = pos[1]
		}
		require(must(must(db.Exec("insert or ignore into controls select id,?,? from tasks where scope=? and id=? and active=1", cmd, body, scope, id)).RowsAffected()) == 1, "control_busy_or_finished")
	case "review":
		t := get(id)
		require(t.Finished != 0 && len(pos) == 3 && (pos[1] == "pass" || pos[1] == "fail" || pos[1] == "takeover"), "review_arguments")
		must(db.Exec("insert into reviews values(?,?,?)", id, pos[1], pos[2]))
	default:
		panic("unknown_command")
	}
	printJSON(obj{"ok": cmd})
}
func printJSON(x any) { check(json.NewEncoder(os.Stdout).Encode(x)) }

func handoff(t *task, fresh bool, prompt string) *task {
	if fresh {
		c := exec.Command(exe, "supervise", t.ID)
		detach(c)
		c.Stdin = strings.NewReader(prompt)
		attachDebug(c)
		if err := c.Start(); err != nil {
			t.State = "failed"
			t.Reason = "start_failed"
			t.save(true)
			panic("start_failed")
		}
		go c.Wait()
		until := time.Now().Add(seconds(cfg.Start))
		for t.PID == 0 && time.Now().Before(until) {
			time.Sleep(50 * time.Millisecond)
			t = get(t.ID)
		}
		require(t.PID != 0, "handoff_unconfirmed")
	}
	return t
}

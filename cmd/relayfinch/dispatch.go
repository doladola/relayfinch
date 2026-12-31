package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"os"
	"os/exec"
	"strings"
	"time"
)

type dispatchInput struct {
	Request        string `json:"request_id"`
	Template       string `json:"template"`
	Prompt         string `json:"prompt"`
	ReadOnly       bool   `json:"read_only,omitempty"`
	Upgrade        bool   `json:"upgrade,omitempty"`
	Debug          string `json:"debug,omitempty"`
	ConfirmDebug   bool   `json:"confirm_debug,omitempty"`
	TimeoutSeconds *int   `json:"timeout_seconds,omitempty"`
}
type repairInput struct {
	Request        string `json:"request_id"`
	Parent         string `json:"parent_task"`
	Prompt         string `json:"prompt"`
	ReadOnly       bool   `json:"read_only,omitempty"`
	Upgrade        bool   `json:"upgrade,omitempty"`
	Debug          string `json:"debug,omitempty"`
	ConfirmDebug   bool   `json:"confirm_debug,omitempty"`
	TimeoutSeconds *int   `json:"timeout_seconds,omitempty"`
}
type reviewInput struct {
	Task   string `json:"task_id"`
	Event  string `json:"event_id"`
	Result string `json:"result"`
}
type stopInput struct {
	Task string `json:"task_id"`
}

func reviewAndAck() {
	var in reviewInput
	check(json.NewDecoder(os.Stdin).Decode(&in))
	require(in.Result == "pass" || in.Result == "fail" || in.Result == "takeover", "invalid_review")

	tx := must(db.Begin())
	defer tx.Rollback()
	t := find(tx, "id=?", in.Task)
	require(t != nil && t.Finished != 0, "unfinished")
	var ack sql.NullInt64
	var result sql.NullString
	check(tx.QueryRow("SELECT e.ack,r.result FROM events e LEFT JOIN reviews r ON r.task=e.task WHERE e.task=? AND e.id=?", in.Task, in.Event).Scan(&ack, &result))
	if result.Valid {
		require(result.String == in.Result && ack.Valid, "review_conflict")
	} else {
		require(!ack.Valid, "already_acknowledged")
		must(tx.Exec("INSERT INTO reviews VALUES(?,?, '')", in.Task, in.Result))
		must(tx.Exec("UPDATE events SET ack=? WHERE id=? AND task=?", now(), in.Event, in.Task))
	}
	check(tx.Commit())
	printJSON(in)
}

var childEnvExtra []string

func addOperation[T any](s *mcp.Server, c *connection, name, description string, external bool) {
	tool := &mcp.Tool{Name: "relayfinch_" + name, Description: description, Annotations: &mcp.ToolAnnotations{OpenWorldHint: &external, DestructiveHint: new(true)}}
	mcp.AddTool(s, tool, func(ctx context.Context, r *mcp.CallToolRequest, in T) (result *mcp.CallToolResult, output any, err error) {
		defer func() {
			if failure := recover(); failure != nil {
				switch failure {
				case "upstream_permission_required", "project_authorization_required", "core_job_bound", "core_busy_not_accepted", "core_rolled_back_not_accepted", "core_recovery_required", "core_start_failed", "core_start_timeout":
					err = errors.New(failure.(string))
				default:
					err = errors.New("operation_unconfirmed_check_status")
				}
			}
		}()
		sc, e := c.requestScope(r.Params.Meta)
		if e != nil {
			return nil, nil, e
		}
		body := encode(in)
		if len(body) > 65536 {
			return nil, nil, errors.New("input_too_large")
		}
		deadline, cancel := context.WithTimeout(ctx, 35*time.Second)
		defer cancel()
		if portable != "yes" && root != "" && loadCore().installed() {
			req := coreRequest{Action: name, Workspace: c.dir, Thread: r.Params.Meta["threadId"].(string), Scope: sc, Body: body}
			if external {
				req.Key = os.Getenv(key)
			}
			reply, err := managedCall(deadline, req)
			return nil, reply, err
		}
		cmd := exec.CommandContext(deadline, must(os.Executable()), "plugin-"+name)
		hideWindow(cmd)
		cmd.Dir = c.dir
		for _, k := range []string{"WINDIR", "SYSTEMROOT", "USERPROFILE", "HOME", "TEMP", "TMP", "PATHEXT", "COMSPEC", "APPDATA", "LOCALAPPDATA", "USERNAME", "ProgramFiles", "ProgramFiles(x86)", "ProgramData", "GOMODCACHE", "USER", "LANG"} {
			if v, ok := os.LookupEnv(k); ok {
				cmd.Env = append(cmd.Env, k+"="+v)
			}
		}
		cmd.Env = append(cmd.Env, childEnvExtra...)
		cmd.Env = append(cmd.Env, "PATH="+allowedPath(os.Getenv("PATH"), c.dir), "CODEX_THREAD_ID="+r.Params.Meta["threadId"].(string), "RELAYFINCH_EXPECTED_SCOPE="+sc)
		if external {
			if portable == "yes" {
				cmd.Env = append(cmd.Env, c.portableLimit(deadline, sc))
			}
			cmd.Env = append(cmd.Env, key+"="+os.Getenv(key))
		}
		cmd.Stdin = strings.NewReader(body)
		data, e := cmd.Output()
		if e != nil {
			var exit *exec.ExitError
			var failure struct{ Error string }
			if errors.As(e, &exit) && json.Unmarshal(exit.Stderr, &failure) == nil && failure.Error != "" {
				return nil, nil, errors.New(failure.Error)
			}
			return nil, nil, errors.New("operation_unconfirmed_check_status")
		}
		var reply obj
		if json.Unmarshal(data, &reply) != nil {
			return nil, nil, errors.New("invalid_receipt")
		}
		return nil, reply, nil
	})
}

func (c *connection) addDispatch(s *mcp.Server) {
	addOperation[dispatchInput](s, c, "run", "Send an authorized Task to OpenCode Go. Set upgrade=true to use the Task's upgrade effort instead of its default effort. Set read_only=true to restrict this request and subsequent repairs. Optional timeout_seconds is 1800 or 3600 for develop tasks only. Optional debug off/basic/full, full requires explicit user consent and confirm_debug=true. Uses external model quota.", true)
	addOperation[repairInput](s, c, "send", "Send a repair to the original Worker. upgrade=true explicitly selects the Task's upgrade effort for this attempt; otherwise the default effort is used. read_only=true narrows access and cannot be undone by a later repair. Optional timeout_seconds (1800 or 3600, develop only) is per attempt and not inherited. Optional debug off/basic/full, full requires explicit user consent and confirm_debug=true. Uses external model quota.", true)
	addOperation[reviewInput](s, c, "review", "Record pass, fail or takeover and acknowledge the matching event atomically.", false)
	addOperation[stopInput](s, c, "interrupt", "Request interruption of one running task in this conversation.", false)
	c.addSelfCheck(s)
}

func pluginOperation(cmd string) {
	require(os.Getenv("RELAYFINCH_EXPECTED_SCOPE") == scope, "scope_mismatch")
	switch cmd {
	case "plugin-review":
		reviewAndAck()
		return
	case "plugin-interrupt":
		var in stopInput
		check(json.NewDecoder(os.Stdin).Decode(&in))
		require(get(in.Task).State == "running", "not_running")
		require(must(must(db.Exec("insert or ignore into controls select id,'interrupt','' from tasks where scope=? and id=? and active=1", scope, in.Task)).RowsAffected()) == 1, "control_busy_or_finished")
		printJSON(obj{"task_id": in.Task, "interrupt_requested": true})
		return
	}
	var req, prompt, name, thread, parent string
	var mode string
	var confirm bool
	var readOnly, upgrade bool
	var timeoutSeconds *int
	switch cmd {
	case "plugin-run":
		var in dispatchInput
		check(json.NewDecoder(os.Stdin).Decode(&in))
		require(in.Template != "", "unknown_template")
		name, req, prompt, timeoutSeconds = in.Template, in.Request, in.Prompt, in.TimeoutSeconds
		mode, confirm = in.Debug, in.ConfirmDebug
		readOnly = in.ReadOnly
		upgrade = in.Upgrade
	case "plugin-send":
		var in repairInput
		check(json.NewDecoder(os.Stdin).Decode(&in))
		t := get(in.Parent)
		require(t.Project != "" && t.Thread != "" && t.Finished != 0, "invalid_parent")
		thread, parent, req, prompt, timeoutSeconds = t.Thread, t.ID, in.Request, in.Prompt, in.TimeoutSeconds
		mode, confirm = in.Debug, in.ConfirmDebug
		readOnly = in.ReadOnly
		upgrade = in.Upgrade
	default:
		panic("unknown_operation")
	}
	require(strings.TrimSpace(prompt) != "" && len(prompt) <= 65536 && strings.TrimSpace(req) != "" && !strings.ContainsAny(req, "\n\r\x00"), "invalid_input")
	if secret := os.Getenv(key); secret != "" {
		require(!strings.Contains(prompt, secret) && !strings.Contains(req, secret), "credential_in_input")
	}
	var limit boundLimit
	if portable == "yes" {
		require(json.Unmarshal([]byte(os.Getenv(upstreamEnv)), &limit) == nil && limit.Scope == scope && limit.Revision != "", "upstream_permission_required")
	}
	g := verifyProject(db, limit.Revision)
	if portable == "yes" {
		limit.check(g, now())
	}
	cli = g.CLI
	t, fresh := reserveChoice(req, thread, parent, name, prompt, "", false, g.effectiveRevision(), timeoutSeconds, mode, confirm, readOnly, upgrade, limit.upstreamLimit)
	t = handoff(t, fresh, prompt)
	printJSON(obj{"relayfinch": "accepted", "task": t.ID, "task_id": t.ID, "request_id": t.Request, "accepted": true, "state": t.State})
}

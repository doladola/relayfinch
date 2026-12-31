// The Codex adapter owns stdio only. It never opens the task ledger.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.yaml.in/yaml/v3"
	"golang.org/x/sys/windows"
)

var version string
var consentUnknown = errors.New("consent_unconfirmed_no_retry_use_relayfinch_probe")

type adapter struct{ dir, addr string }

var unavailable = errors.New("relayfinch_unavailable_not_dispatched")
var conflict = errors.New("port_conflict_not_dispatched")
var unknown = errors.New("operation_unconfirmed_check_original_request_id")

func canonical(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	buf := make([]uint16, 32768)
	n, err := windows.GetFinalPathNameByHandle(windows.Handle(f.Fd()), &buf[0], uint32(len(buf)), 0)
	if err != nil || n == 0 || int(n) >= len(buf) {
		return "", unavailable
	}
	return strings.TrimPrefix(windows.UTF16ToString(buf), "\\\\?\\"), nil
}

func (a adapter) program() string {
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(dir) || len(filepath.VolumeName(dir)) != 2 {
			continue
		}
		path, err := canonical(filepath.Join(dir, "relayfinch.exe"))
		if err == nil && len(filepath.VolumeName(path)) == 2 && !strings.HasPrefix(strings.ToLower(path), strings.ToLower(filepath.Clean(a.dir)+string(os.PathSeparator))) {
			return path
		}
	}
	return ""
}

type startupGate struct {
	sync.Mutex
	last    time.Time
	failure error
}

var startup startupGate

func hideWindow(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
}

// Only offline execution calls reach the gate. A healthy server always wins.
func (g *startupGate) attempt(since time.Time, launch func() error) error {
	g.Lock()
	defer g.Unlock()
	if g.failure != nil && time.Since(g.last) < 30*time.Second {
		return g.failure
	}
	if g.last.After(since) {
		return g.failure
	}
	g.failure = launch()
	g.last = time.Now()
	return g.failure
}

func (a adapter) launch(ctx context.Context) error {
	program := a.program()
	if program == "" {
		return unavailable
	}
	cmd := exec.CommandContext(ctx, program, "server", "start")
	cmd.Dir = filepath.Dir(program)
	hideWindow(cmd)
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NEW_PROCESS_GROUP
	// Allow the launcher to ask the desktop user about a legacy task.
	// This marker never authorizes a registration change.
	cmd.Env = append(programEnv(), "RELAYFINCH_DESKTOP=1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if err != nil {
		var failure struct{ Error string }
		if json.Unmarshal(stderr.Bytes(), &failure) == nil {
			switch failure.Error {
			case "server_registration_required", "server_registration_mismatch", "server_update_cancelled", "interactive_desktop_required", "scheduler_unavailable", "scheduler_not_ready", "scheduler_launch_failed", "server_control_busy", "server_start_timeout", "port_conflict", "invalid_port", "server_unreachable":
				return errors.New(failure.Error + "_not_dispatched")
			}
		}
		return errors.New("server_launch_failed_not_dispatched")
	}
	var state struct {
		Running bool
		Address string
	}
	if json.Unmarshal(data, &state) != nil || !state.Running || state.Address != a.addr {
		return errors.New("server_address_mismatch_not_dispatched")
	}
	return nil
}

func programEnv() []string {
	var env []string
	for _, k := range strings.Fields("SYSTEMROOT WINDIR PATH USERPROFILE HOME TEMP TMP PATHEXT COMSPEC APPDATA LOCALAPPDATA USERNAME ProgramFiles ProgramFiles(x86) ProgramData USER LANG") {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

func consentPermission(args json.RawMessage) (string, error) {
	args = bytes.TrimSpace(args)
	if len(args) == 0 {
		return "workspace-write", nil
	}
	if args[0] != '{' {
		return "", errors.New("invalid_consent_input")
	}
	var in struct {
		Permission json.RawMessage `json:"permission"`
	}
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.DisallowUnknownFields()
	if dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF {
		return "", errors.New("invalid_consent_input")
	}
	if len(in.Permission) == 0 {
		return "workspace-write", nil
	}
	var permission string
	if json.Unmarshal(in.Permission, &permission) != nil || (permission != "read-only" && permission != "workspace-write") {
		return "", errors.New("invalid_permission")
	}
	return permission, nil
}

type consentResult struct {
	Granted    bool   `json:"granted"`
	Permission string `json:"permission"`
}

func (a adapter) requestConsent(ctx context.Context, permission, dir string) (*mcp.CallToolResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 150*time.Second)
	defer cancel()
	program := a.program()
	if program == "" {
		return nil, unavailable
	}
	// Run the trusted local program directly, never through a shell or HTTP.
	cmd := exec.CommandContext(ctx, program, "project-consent", permission, dir)
	cmd.Dir = dir
	cmd.Env = programEnv()
	hideWindow(cmd)
	data, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		var failure struct{ Error string }
		if errors.As(err, &exit) && json.Unmarshal(exit.Stderr, &failure) == nil {
			switch failure.Error {
			case "interactive_desktop_required", "offline_check_failed", "workspace_changed", "unsafe_display_path", "missing_codex", "project_configuration_blocked", "workspace_overlaps_private_state", "host_changed":
				return nil, errors.New(failure.Error + "_not_dispatched")
			}
		}
		return nil, consentUnknown
	}
	var out struct {
		Granted    *bool   `json:"granted"`
		Permission *string `json:"permission"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&out) != nil || dec.Decode(new(any)) != io.EOF || out.Granted == nil || out.Permission == nil || *out.Permission != permission {
		return nil, consentUnknown
	}
	result := consentResult{Granted: *out.Granted, Permission: *out.Permission}
	text, err := json.Marshal(result)
	if err != nil {
		return nil, consentUnknown
	}
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: string(text)}},
		StructuredContent: result,
	}, nil
}

// Never follow redirects or use an environment proxy. Pin the POST to the
// checked connection: a new listener must not inherit an in-flight request.
func (a adapter) connect(ctx context.Context, read bool) (*http.Client, error) {
	since := time.Now()
	// A cold start may require a user decision about a legacy task.
	limit := 10 * time.Second
	if !read {
		limit = 90 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	started := false
	for {
		conn, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "tcp4", a.addr)
		if err == nil {
			tr := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
				if conn == nil {
					return nil, conflict
				}
				v := conn
				conn = nil
				return v, nil
			}, MaxResponseHeaderBytes: 8192}
			client := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			req, _ := http.NewRequestWithContext(ctx, "GET", "http://"+a.addr+"/v1/health", nil)
			health, done := context.WithTimeout(ctx, 10*time.Second)
			defer done()
			resp, err := client.Do(req.WithContext(health))
			if err != nil {
				return nil, conflict
			}
			data, err := io.ReadAll(io.LimitReader(resp.Body, 256))
			resp.Body.Close()
			if err != nil || resp.StatusCode != 200 || resp.Close || resp.Header.Get("RelayFinch") != "1" || string(data) != `{"service":"relayfinch","protocol":1}` {
				client.CloseIdleConnections()
				return nil, conflict
			}
			return client, nil
		}
		if !errors.Is(err, windows.WSAECONNREFUSED) || read || started {
			return nil, unavailable
		}
		if err := startup.attempt(since, func() error { return a.launch(ctx) }); err != nil {
			return nil, err
		}
		started = true
	}
}

func (a adapter) call(ctx context.Context, r *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	thread, _ := r.Params.Meta["threadId"].(string)
	if thread == "" || len(thread) > 128 || strings.TrimSpace(thread) != thread || strings.ContainsAny(thread, "\r\n\x00") {
		return nil, errors.New("missing_or_invalid_thread_id")
	}
	dir, err := canonical(".")
	if err != nil || dir != a.dir {
		return nil, unavailable
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, noWorkspace
	}
	base := filepath.Dir(filepath.Dir(exe))
	if strings.EqualFold(dir, base) {
		dir, err = threadWorkspace(ctx, base, thread)
		if err != nil {
			return nil, err
		}
		a.dir = dir
	}
	if r.Params.Name == "relayfinch_request_consent" {
		permission, err := consentPermission(r.Params.Arguments)
		if err != nil {
			return nil, err
		}
		return a.requestConsent(ctx, permission, dir)
	}
	read := r.Params.Name == "relayfinch_probe" || r.Params.Name == "relayfinch_status"
	args := r.Params.Arguments
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	body, err := json.Marshal(map[string]any{"Workspace": dir, "Thread": thread, "Name": r.Params.Name, "Arguments": args})
	if err != nil || len(args) > 65536 {
		return nil, errors.New("invalid_input")
	}
	client, err := a.connect(ctx, read)
	if err != nil {
		if read && err == unavailable {
			// A one-shot read does not start the daemon or renew its idle timer.
			program := a.program()
			if program == "" {
				return nil, err
			}
			cmd := exec.CommandContext(ctx, program, "query")
			hideWindow(cmd)
			cmd.Env = programEnv()
			cmd.Dir = dir
			cmd.Stdin = bytes.NewReader(body)
			data, e := cmd.Output()
			var out mcp.CallToolResult
			if e == nil && json.Unmarshal(data, &out) == nil {
				return &out, nil
			}
		}
		return nil, err
	}
	defer client.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(ctx, 170*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "POST", "http://"+a.addr+"/v1/call", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, unknown
	}
	defer resp.Body.Close()
	if resp.StatusCode == 409 || resp.StatusCode == 503 || resp.StatusCode == 400 {
		return nil, errors.New("service_rejected_not_dispatched")
	}
	var result mcp.CallToolResult
	if resp.StatusCode != 200 || resp.Header.Get("RelayFinch") != "1" || json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&result) != nil {
		return nil, unknown
	}
	return &result, nil
}

func requestConsentTool() *mcp.Tool {
	return &mcp.Tool{
		Name:        "relayfinch_request_consent",
		Description: "Ask the local user for RelayFinch project consent through a native prompt. Does not dispatch a task; verify with relayfinch_probe afterwards. Permission defaults to workspace-write.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"permission": map[string]any{
					"type":    "string",
					"enum":    []string{"read-only", "workspace-write"},
					"default": "workspace-write",
				},
			},
			"additionalProperties": false,
		},
	}
}

func run() error {
	if os.Getenv("RELAYFINCH_WORKER") != "" || os.Getenv("DELEGATE_WORKER") != "" {
		return unavailable
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	base := filepath.Dir(filepath.Dir(exe))
	dir, err := canonical(".")
	if err != nil {
		return unavailable
	}
	cfg := struct{ Port int }{8765}
	data, err := os.ReadFile(filepath.Join(base, "adapter.yaml"))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if yaml.Unmarshal(data, &cfg) != nil || cfg.Port <= 0 || cfg.Port > 65535 {
		return errors.New("invalid_port")
	}
	a := adapter{dir, fmt.Sprintf("127.0.0.1:%d", cfg.Port)}
	data, err = os.ReadFile(filepath.Join(base, "tools.json"))
	if err != nil {
		return err
	}
	var tools []*mcp.Tool
	if err = json.Unmarshal(data, &tools); err != nil {
		return err
	}
	tools = append(tools, requestConsentTool())
	s := mcp.NewServer(&mcp.Implementation{Name: "relayfinch", Version: version}, nil)
	for _, tool := range tools {
		s.AddTool(tool, a.call)
	}
	return s.Run(context.Background(), &mcp.StdioTransport{})
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

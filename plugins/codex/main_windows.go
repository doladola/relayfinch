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
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.yaml.in/yaml/v3"
	"golang.org/x/sys/windows"
)

var version string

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

func (a adapter) launch() error {
	program := a.program()
	if program == "" {
		return unavailable
	}
	cmd := exec.Command(program, "serve-detached")
	cmd.Dir = filepath.Dir(program)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW}
	cmd.Env = programEnv()
	if cmd.Start() != nil {
		return unavailable
	}
	go cmd.Wait()
	return nil
}

func programEnv() []string {
	var env []string
	for _, k := range strings.Fields("SYSTEMROOT WINDIR PATH USERPROFILE HOME TEMP TMP PATHEXT COMSPEC APPDATA LOCALAPPDATA USERNAME ProgramFiles ProgramFiles(x86) ProgramData USER LANG OPENCODE_API_KEY") {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// Never follow redirects or use an environment proxy. Pin the POST to the
// checked connection: a new listener must not inherit an in-flight request.
func (a adapter) connect(ctx context.Context, read bool) (*http.Client, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	started := false
	for {
		conn, err := (&net.Dialer{}).DialContext(ctx, "tcp4", a.addr)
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
			resp, err := client.Do(req)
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
		if !errors.Is(err, windows.WSAECONNREFUSED) || read {
			return nil, unavailable
		}
		if !started {
			if err := a.launch(); err != nil {
				return nil, err
			}
			started = true
		}
		select {
		case <-ctx.Done():
			return nil, unavailable
		case <-time.After(100 * time.Millisecond):
		}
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

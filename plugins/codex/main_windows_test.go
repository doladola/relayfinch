package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/sys/windows"
)

type consentInvocation struct {
	Args   []string `json:"args"`
	Cwd    string   `json:"cwd"`
	Secret bool     `json:"secret"`
}

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "project-consent" {
		os.Exit(fakeConsentProcess())
	}
	os.Exit(m.Run())
}

func fakeConsentProcess() int {
	temp := os.Getenv("TEMP")
	mode, err := os.ReadFile(filepath.Join(temp, "consent-mode"))
	if err != nil {
		return 9
	}
	cwd, _ := os.Getwd()
	entry, _ := json.Marshal(consentInvocation{
		Args:   os.Args[1:],
		Cwd:    cwd,
		Secret: os.Getenv("OPENCODE_API_KEY") != "" || os.Getenv("RELAYFINCH_TEST_SECRET") != "",
	})
	f, err := os.OpenFile(filepath.Join(temp, "consent-calls.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return 9
	}
	_, _ = f.Write(append(entry, '\n'))
	_ = f.Close()
	permission := ""
	if len(os.Args) > 2 {
		permission = os.Args[2]
	}
	switch strings.TrimSpace(string(mode)) {
	case "granted":
		_, _ = os.Stdout.WriteString(`{"granted":true,"permission":"` + permission + `"}`)
		return 0
	case "denied":
		_, _ = os.Stdout.WriteString(`{"granted":false,"permission":"` + permission + `"}`)
		return 0
	case "fail":
		_, _ = os.Stdout.WriteString(`{"granted":true,"permission":"` + permission + `"}`)
		return 3
	case "invalid":
		_, _ = os.Stdout.WriteString("not-json")
		return 0
	case "extra":
		_, _ = os.Stdout.WriteString(`{"granted":true,"permission":"` + permission + `","unexpected":true}`)
		return 0
	case "mismatch":
		other := "read-only"
		if permission == other {
			other = "workspace-write"
		}
		_, _ = os.Stdout.WriteString(`{"granted":true,"permission":"` + other + `"}`)
		return 0
	default:
		return 4
	}
}

func TestHiddenChildWindow(t *testing.T) {
	cmd := exec.Command("synthetic")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
	hideWindow(cmd)
	if cmd.SysProcAttr.CreationFlags&(windows.CREATE_NO_WINDOW|windows.CREATE_NEW_PROCESS_GROUP) != windows.CREATE_NO_WINDOW|windows.CREATE_NEW_PROCESS_GROUP {
		t.Fatal(cmd.SysProcAttr)
	}
}

func TestStartupGate(t *testing.T) {
	var g startupGate
	calls := 0
	failed := func() error { calls++; return unavailable }
	if g.attempt(time.Now(), failed) != unavailable || g.attempt(time.Now(), failed) != unavailable || calls != 1 {
		t.Fatal("cooldown")
	}
	g.last = time.Now().Add(-31 * time.Second)
	since := time.Now()
	if g.attempt(since, func() error { calls++; return nil }) != nil || g.attempt(since.Add(-time.Second), failed) != nil || calls != 2 {
		t.Fatal("concurrent launch")
	}
}

func TestCredentialNotForwarded(t *testing.T) {
	t.Setenv("OPENCODE_API_KEY", "synthetic-adapter-secret")
	for _, entry := range programEnv() {
		if strings.HasPrefix(strings.ToUpper(entry), "OPENCODE_API_KEY=") {
			t.Fatal("adapter forwarded provider credential")
		}
	}
}

func TestRequestConsentTool(t *testing.T) {
	tool := requestConsentTool()
	if tool.Name != "relayfinch_request_consent" {
		t.Fatal(tool.Name)
	}
	data, err := json.Marshal(tool.InputSchema)
	if err != nil {
		t.Fatal(err)
	}
	var schema map[string]any
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	if schema["type"] != "object" || schema["additionalProperties"] != false {
		t.Fatalf("schema: %s", data)
	}
	if _, ok := schema["required"]; ok {
		t.Fatalf("permission must be optional: %s", data)
	}
	properties, ok := schema["properties"].(map[string]any)
	if !ok || len(properties) != 1 {
		t.Fatalf("properties: %s", data)
	}
	permission, ok := properties["permission"].(map[string]any)
	if !ok || permission["type"] != "string" || permission["default"] != "workspace-write" {
		t.Fatalf("permission: %s", data)
	}
	enum, ok := permission["enum"].([]any)
	if !ok || len(enum) != 2 || enum[0] != "read-only" || enum[1] != "workspace-write" {
		t.Fatalf("enum: %s", data)
	}
}

func TestRequestConsent(t *testing.T) {
	base := t.TempDir()
	work := filepath.Join(base, "work")
	helper := filepath.Join(base, "helper")
	bin := filepath.Join(base, "bin")
	for _, dir := range []string{work, helper, bin} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	testExe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	exeData, err := os.ReadFile(testExe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "relayfinch.exe"), exeData, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("TEMP", helper)
	t.Setenv("TMP", helper)
	t.Setenv("OPENCODE_API_KEY", "synthetic-consent-secret")
	t.Setenv("RELAYFINCH_TEST_SECRET", "synthetic-other-secret")
	t.Chdir(work)
	dir, err := canonical(".")
	if err != nil {
		t.Fatal(err)
	}
	var httpHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpHits.Add(1)
	}))
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")
	a := adapter{dir, addr}

	logPath := filepath.Join(helper, "consent-calls.jsonl")
	modePath := filepath.Join(helper, "consent-mode")
	setMode := func(t *testing.T, mode string) {
		t.Helper()
		if err := os.WriteFile(modePath, []byte(mode), 0600); err != nil {
			t.Fatal(err)
		}
	}
	resetCalls := func(t *testing.T) {
		t.Helper()
		if err := os.Remove(logPath); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	readCalls := func(t *testing.T) []consentInvocation {
		t.Helper()
		data, err := os.ReadFile(logPath)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			t.Fatal(err)
		}
		var calls []consentInvocation
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if line == "" {
				continue
			}
			var call consentInvocation
			if err := json.Unmarshal([]byte(line), &call); err != nil {
				t.Fatal(err)
			}
			calls = append(calls, call)
		}
		return calls
	}
	callTool := func(name, thread string, args json.RawMessage) (*mcp.CallToolResult, error) {
		params := &mcp.CallToolParamsRaw{Name: name, Meta: mcp.Meta{"threadId": thread}, Arguments: args}
		return a.call(context.Background(), &mcp.CallToolRequest{Params: params})
	}

	t.Run("default workspace-write runs locally without http", func(t *testing.T) {
		setMode(t, "granted")
		resetCalls(t)
		result, err := callTool("relayfinch_request_consent", "synthetic", nil)
		if err != nil {
			t.Fatal(err)
		}
		out, ok := result.StructuredContent.(consentResult)
		if !ok || !out.Granted || out.Permission != "workspace-write" {
			t.Fatalf("result: %#v", result)
		}
		if len(result.Content) != 1 {
			t.Fatalf("content: %#v", result.Content)
		}
		text, ok := result.Content[0].(*mcp.TextContent)
		if !ok || text.Text != `{"granted":true,"permission":"workspace-write"}` {
			t.Fatalf("content: %#v", result.Content)
		}
		calls := readCalls(t)
		if len(calls) != 1 {
			t.Fatalf("calls: %#v", calls)
		}
		call := calls[0]
		if len(call.Args) != 3 || call.Args[0] != "project-consent" || call.Args[1] != "workspace-write" || call.Args[2] != dir {
			t.Fatalf("args: %#v", call.Args)
		}
		if !strings.EqualFold(filepath.Clean(call.Cwd), filepath.Clean(dir)) || call.Secret {
			t.Fatalf("cwd/env: %#v", call)
		}
		if httpHits.Load() != 0 {
			t.Fatalf("http requests: %d", httpHits.Load())
		}
	})

	t.Run("read-only denied", func(t *testing.T) {
		setMode(t, "denied")
		resetCalls(t)
		result, err := callTool("relayfinch_request_consent", "synthetic", json.RawMessage(`{"permission":"read-only"}`))
		if err != nil {
			t.Fatal(err)
		}
		out, ok := result.StructuredContent.(consentResult)
		if !ok || out.Granted || out.Permission != "read-only" {
			t.Fatalf("result: %#v", result)
		}
		calls := readCalls(t)
		if len(calls) != 1 || len(calls[0].Args) != 3 || calls[0].Args[1] != "read-only" {
			t.Fatalf("calls: %#v", calls)
		}
		if httpHits.Load() != 0 {
			t.Fatalf("http requests: %d", httpHits.Load())
		}
	})

	t.Run("reject unknown fields and invalid permission", func(t *testing.T) {
		setMode(t, "granted")
		for _, raw := range []string{
			`{"path":"C:\\outside"}`,
			`{"confirm":true}`,
			`{"permission":"workspace-write","confirm":true}`,
			`{"permission":"danger-full-access"}`,
			`{"permission":null}`,
			`null`,
			`{"permission":"read-only"} trailing`,
		} {
			resetCalls(t)
			result, err := callTool("relayfinch_request_consent", "synthetic", json.RawMessage(raw))
			if err == nil || result != nil {
				t.Fatalf("accepted %s: %#v %v", raw, result, err)
			}
			if calls := readCalls(t); len(calls) != 0 {
				t.Fatalf("executed for %s: %#v", raw, calls)
			}
		}
		if httpHits.Load() != 0 {
			t.Fatalf("http requests: %d", httpHits.Load())
		}
	})

	t.Run("requires thread and matching directory", func(t *testing.T) {
		setMode(t, "granted")
		resetCalls(t)
		params := &mcp.CallToolParamsRaw{Name: "relayfinch_request_consent"}
		if result, err := a.call(context.Background(), &mcp.CallToolRequest{Params: params}); err == nil || result != nil {
			t.Fatalf("missing thread: %#v %v", result, err)
		}
		bad := adapter{filepath.Join(base, "other"), addr}
		params = &mcp.CallToolParamsRaw{Name: "relayfinch_request_consent", Meta: mcp.Meta{"threadId": "synthetic"}}
		if result, err := bad.call(context.Background(), &mcp.CallToolRequest{Params: params}); !errors.Is(err, unavailable) || result != nil {
			t.Fatalf("wrong directory: %#v %v", result, err)
		}
		if calls := readCalls(t); len(calls) != 0 {
			t.Fatalf("calls: %#v", calls)
		}
		if httpHits.Load() != 0 {
			t.Fatalf("http requests: %d", httpHits.Load())
		}
	})

	t.Run("ambiguous failures are not retried", func(t *testing.T) {
		for _, tc := range []struct{ name, mode string }{
			{"nonzero", "fail"},
			{"invalid json", "invalid"},
			{"extra field", "extra"},
			{"permission mismatch", "mismatch"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				setMode(t, tc.mode)
				resetCalls(t)
				result, err := callTool("relayfinch_request_consent", "synthetic", nil)
				if !errors.Is(err, consentUnknown) || result != nil {
					t.Fatalf("result=%#v err=%v", result, err)
				}
				if !strings.Contains(err.Error(), "probe") {
					t.Fatalf("error does not direct probe: %v", err)
				}
				if calls := readCalls(t); len(calls) != 1 {
					t.Fatalf("retried or skipped: %#v", calls)
				}
				if httpHits.Load() != 0 {
					t.Fatalf("http requests: %d", httpHits.Load())
				}
			})
		}
	})

	t.Run("missing program does not use http", func(t *testing.T) {
		t.Setenv("PATH", "")
		resetCalls(t)
		result, err := callTool("relayfinch_request_consent", "synthetic", nil)
		if !errors.Is(err, unavailable) || result != nil {
			t.Fatalf("result=%#v err=%v", result, err)
		}
		if calls := readCalls(t); len(calls) != 0 {
			t.Fatalf("calls: %#v", calls)
		}
		if httpHits.Load() != 0 {
			t.Fatalf("http requests: %d", httpHits.Load())
		}
	})
}

func TestNoReplay(t *testing.T) {
	for _, valid := range []bool{true, false} {
		var posts atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "GET" {
				if valid {
					w.Header().Set("RelayFinch", "1")
					w.Write([]byte(`{"service":"relayfinch","protocol":1}`))
				}
				return
			}
			posts.Add(1)
			c, _, _ := w.(http.Hijacker).Hijack()
			c.Close()
		}))
		dir, err := canonical(".")
		if err != nil {
			t.Fatal(err)
		}
		a := adapter{dir, strings.TrimPrefix(srv.URL, "http://")}
		params := &mcp.CallToolParamsRaw{Name: "relayfinch_run", Meta: mcp.Meta{"threadId": "synthetic"}, Arguments: []byte(`{"request_id":"one","prompt":"fixture"}`)}
		_, err = a.call(context.Background(), &mcp.CallToolRequest{Params: params})
		srv.Close()
		if valid && (!errors.Is(err, unknown) || posts.Load() != 1) {
			t.Fatalf("lost receipt %v posts=%d", err, posts.Load())
		}
		if !valid && (!errors.Is(err, conflict) || posts.Load() != 0) {
			t.Fatalf("wrong service %v posts=%d", err, posts.Load())
		}
	}
}

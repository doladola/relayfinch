package main

import (
	"context"
	"encoding/json"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"relayfinch"
	"strings"
	"sync"
	"time"
)

var portable string

type portableCall struct {
	Workspace, Thread, Name string
	Arguments               json.RawMessage
	Upstream                *upstreamLimit `json:",omitempty"`
}

func portableEntry(args []string) bool {
	exe = must(os.Executable())
	base := filepath.Dir(exe)
	root = filepath.Join(base, "data")
	resources = filepath.Join(base, "config")
	cmd := "serve"
	if len(args) > 0 {
		cmd = args[0]
	}
	action := ""
	switch cmd {
	case "server":
		require(len(args) == 2, "use_server_start_stop_restart_status")
		switch args[1] {
		case "start", "restart", "status", "stop":
			action = args[1]
		default:
			panic("use_server_start_stop_restart_status")
		}
	case "stop":
		require(len(args) == 1, "invalid_arguments")
		action = "stop"
	case "doctor", "run", "send":
		prepareCredential()
	case "serve-detached":
		// A kill-on-close job would make running tasks depend on the client.
		isolateCore()
		cmd = "serve"
	case "install", "uninstall":
		require(len(args) == 1, "invalid_arguments")
		installPortable(cmd == "install", base)
		return true
	case "core", "core-serve", "mcp", "upgrade", "rollback":
		panic("portable_use_serve_or_stop")
	case "tool-list":
		portableTool(nil, false)
		return true
	case "query", "portable-call":
		prepareResources(exe)
		var in portableCall
		if cmd == "portable-call" && adapterPlatform {
			require(trustedParent(), "untrusted_portable_caller")
		}
		check(json.NewDecoder(os.Stdin).Decode(&in))
		require(cmd == "portable-call" || in.Name == "relayfinch_probe" || in.Name == "relayfinch_status", "invalid_query")
		portableTool(&in, cmd == "portable-call")
		return true
	}
	if action != "" && action != "status" {
		initCoreDir()
		lock := coreLock("lifecycle", 6*time.Second)
		require(lock != nil, "server_control_busy")
		defer lock.Close()
	}
	readConfig := action == "status" || action == "stop"
	if !readConfig {
		for _, name := range bundleResources {
			path := filepath.Join(resources, name)
			if _, err := os.Stat(path); os.IsNotExist(err) {
				check(os.MkdirAll(filepath.Dir(path), 0700))
				data := must(relayfinch.Defaults.ReadFile("resources/" + name))
				f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
				if os.IsExist(err) {
					continue
				}
				check(err)
				_, err = f.Write(data)
				check(f.Close())
				check(err)
			}
		}
	}
	if cmd != "serve" && action == "" && cmd != "init" {
		return false
	}
	require(action != "" || len(args) <= 1, "invalid_arguments")
	path := filepath.Join(base, "relayfinch.yaml")
	if !exists(path) && !readConfig {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if !os.IsExist(err) {
			check(err)
			_, err = f.WriteString("port: 8765\n")
			check(f.Close())
			check(err)
		}
	}
	config := struct{ Port int }{8765}
	if exists(path) {
		config.Port = 0
		load(path, &config)
	}
	require(config.Port > 0 && config.Port <= 65535, "invalid_port")
	addr := "127.0.0.1:" + encode(config.Port)
	if action != "" {
		controlServer(action, addr)
		return true
	}
	prepareResources(exe)
	if cmd == "init" {
		printJSON(obj{"config": path, "bound_job": boundCoreJob()})
		return true
	}
	servePortable(addr)
	return true
}

// Reuse the same typed tool definitions and validators for CLI and HTTP.
func portableTool(in *portableCall, online bool) {
	ctx := context.Background()
	c := &connection{identity: localIdentity(), home: root, dispatch: true}
	if in != nil {
		require(c.dir == in.Workspace, "workspace_changed")
		c.upstream = in.Upstream
		switch in.Name {
		case "relayfinch_probe", "relayfinch_run", "relayfinch_send":
			c.keySource = prepareCredential()
			c.serviceOnline = online
		}
	}
	s := c.readServer()
	c.addDispatch(s)
	a, b := mcp.NewInMemoryTransports()
	server := must(s.Connect(ctx, a, nil))
	defer server.Close()
	client := must(mcp.NewClient(&mcp.Implementation{Name: "relayfinch", Version: pluginVersion}, nil).Connect(ctx, b, nil))
	defer client.Close()
	if in == nil {
		printJSON(must(client.ListTools(ctx, nil)).Tools)
		return
	}
	result := must(client.CallTool(ctx, &mcp.CallToolParams{Name: in.Name, Meta: mcp.Meta{"threadId": in.Thread}, Arguments: in.Arguments}))
	printJSON(result)
}

type portableService struct {
	mu       sync.Mutex
	active   int
	stopping bool
	since    time.Time
	stop     chan struct{}
}

func (s *portableService) tryStop(idle bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping || s.active != 0 {
		return false
	}
	gate := coreLock("admission", 0)
	if gate == nil {
		return false
	}
	defer gate.Close()
	n, known := coreActivity()
	if idle && !coreIdleAt(&s.since, time.Now(), !known || n != 0) {
		return false
	}
	if !known || n != 0 {
		return false
	}
	s.stopping = true
	close(s.stop)
	return true
}

func (s *portableService) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Host != r.Context().Value(http.LocalAddrContextKey).(net.Addr).String() || r.Header.Get("Origin") != "" {
		w.WriteHeader(403)
		return
	}
	w.Header().Set("RelayFinch", "1")
	w.Header().Set("Content-Type", "application/json")
	if r.Method == "GET" && r.URL.Path == "/v1/health" {
		w.Header().Set("RelayFinch-Installation", installationID())
		w.Header().Set("RelayFinch-Pid", encode(os.Getpid()))
		io.WriteString(w, `{"service":"relayfinch","protocol":1}`)
		return
	}
	if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" {
		w.WriteHeader(400)
		return
	}
	if r.URL.Path == "/v1/stop" {
		if !s.tryStop(false) {
			w.WriteHeader(409)
			return
		}
		io.WriteString(w, "true")
		return
	}
	var in portableCall
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	dec.DisallowUnknownFields()
	if r.URL.Path != "/v1/call" || dec.Decode(&in) != nil || dec.Decode(new(any)) != io.EOF || !filepath.IsAbs(in.Workspace) || in.Thread == "" || len(in.Thread) > 128 || strings.ContainsAny(in.Thread, "\r\n\x00") || strings.TrimSpace(in.Thread) != in.Thread || len(in.Arguments) > 65536 {
		w.WriteHeader(400)
		return
	}
	read := false
	switch in.Name {
	case "relayfinch_probe", "relayfinch_status":
		read = true
	case "relayfinch_run", "relayfinch_send", "relayfinch_review", "relayfinch_interrupt", "relayfinch_self_check":
	default:
		w.WriteHeader(400)
		return
	}
	if !acceptUpstream(r, in) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	s.mu.Lock()
	if s.stopping || s.active >= 16 {
		s.mu.Unlock()
		w.WriteHeader(503)
		return
	}
	s.active++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.active--
		if !read {
			s.since = time.Now()
		}
		s.mu.Unlock()
	}()
	if (in.Name == "relayfinch_run" || in.Name == "relayfinch_send") && !dispatchReady() {
		w.WriteHeader(409)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 165*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "portable-call")
	cmd.Dir = in.Workspace
	cmd.Env = serviceEnv(in.Workspace)
	hideWindow(cmd)
	if in.Name == "relayfinch_run" || in.Name == "relayfinch_send" || in.Name == "relayfinch_probe" {
		cmd.Env = append(cmd.Env, key+"="+os.Getenv(key))
	}
	cmd.Stdin = strings.NewReader(encode(in))
	data, err := cmd.Output()
	if err != nil || !json.Valid(data) {
		w.WriteHeader(500)
		return
	}
	w.Write(data)
}

func servePortable(addr string) {
	defer lockUser()()
	listener, err := net.Listen("tcp4", addr)
	require(err == nil, "port_in_use")
	defer listener.Close()
	initCoreDir()
	_, known := coreActivity()
	require(known, "ledger_incompatible_or_busy")
	lock := coreLock("instance", 0)
	require(lock != nil, "already_running")
	defer lock.Close()
	s := &portableService{since: time.Now(), stop: make(chan struct{})}
	server := http.Server{Handler: s, ReadTimeout: 5 * time.Second, IdleTimeout: 5 * time.Second, WriteTimeout: 175 * time.Second, MaxHeaderBytes: 8192}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-s.stop:
			check(server.Shutdown(context.Background()))
			return
		case err := <-done:
			panic(err)
		case <-tick.C:
			s.tryStop(true)
		}
	}
}

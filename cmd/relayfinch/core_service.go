package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Keep the long-lived process free of provider keys, thread identity and
// caller-selected environment overrides. An operation receives its own key.
func serviceEnv(dir string) []string {
	var env []string
	for _, k := range strings.Fields("WINDIR SYSTEMROOT USERPROFILE HOME TEMP TMP PATHEXT COMSPEC APPDATA LOCALAPPDATA USERNAME ProgramFiles ProgramFiles(x86) ProgramData GOMODCACHE USER LANG") {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return append(env, "PATH="+allowedPath(os.Getenv("PATH"), dir))
}

type coreService struct {
	mu    sync.Mutex
	since time.Time
	stop  chan struct{}
}

func (s *coreService) handle(r coreRequest) (out coreReply) {
	defer func() {
		if recover() != nil {
			out = coreReply{Error: "operation_unconfirmed_check_status"}
		}
	}()
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.stop:
		return coreReply{Error: "core_stopping_not_accepted"}
	default:
	}
	switch r.Action {
	case "ping":
		return coreReply{Data: json.RawMessage("true")}
	case "stop":
		n, ok := coreActivity()
		if !ok || n != 0 {
			return coreReply{Error: "core_not_idle"}
		}
		close(s.stop)
		return coreReply{Data: json.RawMessage("true")}
	case "run", "send", "review", "interrupt", "cli-run", "cli-send":
	default:
		return coreReply{Error: "unknown_operation"}
	}
	if !filepath.IsAbs(r.Workspace) || within(root, r.Workspace) || within(r.Workspace, root) || !json.Valid([]byte(r.Body)) || r.Thread == "" || len(r.Thread) > 128 || strings.ContainsAny(r.Thread, "\r\n\x00") || strings.TrimSpace(r.Thread) != r.Thread {
		return coreReply{Error: "invalid_core_request"}
	}
	id := localIdentity()
	id.dir = r.Workspace
	if id.scopeFor(r.Thread) != r.Scope {
		return coreReply{Error: "scope_mismatch"}
	}
	if r.Action != "review" && r.Action != "interrupt" && !dispatchReady() {
		return coreReply{Error: "core_reconciliation_required"}
	}
	defer func() { s.since = time.Now() }()
	ctx, cancel := context.WithTimeout(context.Background(), 32*time.Second)
	defer cancel()
	args := []string{"plugin-" + r.Action}
	if strings.HasPrefix(r.Action, "cli-") {
		var in cliOperation
		if json.Unmarshal([]byte(r.Body), &in) != nil {
			return coreReply{Error: "invalid_core_request"}
		}
		args = append([]string{strings.TrimPrefix(r.Action, "cli-")}, in.Args...)
		r.Body = in.Stdin
	} else if len(r.Body) > 65536 {
		return coreReply{Error: "input_too_large"}
	}
	cmd := exec.CommandContext(ctx, exe, args...)
	hideWindow(cmd)
	cmd.Dir = r.Workspace
	cmd.Env = append(serviceEnv(r.Workspace), "CODEX_THREAD_ID="+r.Thread, "RELAYFINCH_EXPECTED_SCOPE="+r.Scope)
	if r.Action != "review" && r.Action != "interrupt" {
		cmd.Env = append(cmd.Env, key+"="+r.Key)
	}
	cmd.Stdin = strings.NewReader(r.Body)
	data, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		var failure struct{ Error string }
		if errors.As(err, &exit) && json.Unmarshal(exit.Stderr, &failure) == nil && failure.Error != "" {
			return coreReply{Error: failure.Error}
		}
		return coreReply{Error: "operation_unconfirmed_check_status"}
	}
	return coreReply{Data: data}
}

func (s *coreService) expire(now time.Time) {
	gate := coreLock("admission", 0)
	if gate == nil {
		return
	}
	defer gate.Close()
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.stop:
		return
	default:
	}
	n, known := coreActivity()
	if coreIdleAt(&s.since, now, !known || n != 0) {
		close(s.stop)
	}
}

func serveCore() {
	isolateCore()
	instance := coreLock("instance", 0)
	require(instance != nil, "core_already_running")
	defer instance.Close()
	l, ep := listenCore()
	defer l.Close()
	require(ep.Birth != "" && ep.Birth != "unknown", "core_identity_unknown")
	s := &coreService{since: time.Now(), stop: make(chan struct{})}
	saveCore(corePath("endpoint.json"), ep)
	defer os.Remove(corePath("endpoint.json"))
	var wg sync.WaitGroup
	slots := make(chan struct{}, 16)
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				s.expire(time.Now())
			case <-s.stop:
				l.Close()
				return
			}
		}
	}()
	for {
		conn, err := l.Accept()
		if err != nil {
			break
		}
		select {
		case slots <- struct{}{}:
			wg.Add(1)
			go func(c net.Conn) { defer wg.Done(); defer func() { <-slots }(); ep.receive(c, s.handle) }(conn)
		default:
			conn.Close()
		}
	}
	wg.Wait()
}

// The caller holds the admission lock through receipt or timeout. A failed
// call is never reissued. On restart the ledger retains its request IDs.
func ensureCore(ctx context.Context, program, dir string) coreEndpoint {
	if ep, ok := readEndpoint(); ok {
		require(ep.Build.SHA256 != nil && *ep.Build.SHA256 == programHash(program), "core_build_mismatch")
		return ep
	}
	require(!boundCoreJob(), "core_job_bound")
	cmd := exec.Command(program, "core-serve")
	cmd.Dir = corePath()
	cmd.Env = serviceEnv(dir)
	detach(cmd)
	check(cmd.Start())
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timer := time.NewTimer(8 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-done:
			panic("core_start_failed")
		case <-ctx.Done():
			panic("core_start_cancelled")
		case <-timer.C:
			panic("core_start_timeout")
		case <-time.After(40 * time.Millisecond):
			if ep, ok := readEndpoint(); ok && ep.PID == cmd.Process.Pid {
				require(ep.Build.SHA256 != nil && *ep.Build.SHA256 == programHash(program), "core_build_mismatch")
				return ep
			}
		}
	}
}

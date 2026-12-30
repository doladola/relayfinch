package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	selfCheckExitPassed          = 0
	selfCheckExitRuntimeError    = 1
	selfCheckExitBoundaryFailure = 2
	selfCheckOutputLimit         = 64 << 10
	selfCheckErrorLimit          = 8 << 10
	selfCheckEvidenceLimit       = 8
)

var selfCheckTimeout = 150 * time.Second
var selfCheckRunning atomic.Bool

func (c *connection) addSelfCheck(s *mcp.Server) {
	external, destructive := false, false
	tool := &mcp.Tool{
		Name:        "relayfinch_self_check",
		Description: "Run an explicit local offline boundary self-check with temporary state, a synthetic credential and a loopback provider. Requires no project consent or API key, never grants project permission and never opens the real ledger.",
		Annotations: &mcp.ToolAnnotations{
			ReadOnlyHint:    false,
			IdempotentHint:  false,
			OpenWorldHint:   &external,
			DestructiveHint: &destructive,
		},
		InputSchema: map[string]any{
			"type":                 "object",
			"properties":           map[string]any{},
			"additionalProperties": false,
		},
	}
	mcp.AddTool(s, tool, c.selfCheckTool)
}

func (c *connection) selfCheckTool(ctx context.Context, r *mcp.CallToolRequest, _ struct{}) (result *mcp.CallToolResult, output any, err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("self_check_failed")
		}
	}()
	if _, err := c.requestScope(r.Params.Meta); err != nil {
		return nil, nil, err
	}
	if os.Getenv("RELAYFINCH_SELF_CHECK") != "" || os.Getenv("RELAYFINCH_WORKER") != "" || os.Getenv("DELEGATE_WORKER") != "" {
		return nil, nil, errors.New("recursive_self_check")
	}
	// requestScope re-resolves the calling identity and real workspace.
	// The CLI report itself does not contain identity fields.
	info, err := os.Stat(exe)
	if err != nil || !info.Mode().IsRegular() || !filepath.IsAbs(exe) {
		return nil, nil, errors.New("invalid_self_check_program")
	}
	if !selfCheckRunning.CompareAndSwap(false, true) {
		return nil, nil, errors.New("self_check_busy")
	}
	defer selfCheckRunning.Store(false)
	if s := loadCore(); s.installed() {
		lock := coreLock("update", 0)
		if lock == nil {
			return nil, nil, errors.New("core_update_in_progress")
		}
		defer lock.Close()
		s = loadCore()
		if s.Trying {
			return nil, nil, errors.New("core_recovery_required")
		}
		report, err := checkCoreVersion(ctx, s.Active.verified(), c.dir, c.home, s.Active.Version)
		return nil, report, err
	}
	report, err := runSelfCheck(ctx, exe, c.dir, c.home)
	return nil, report, err
}

func runSelfCheck(parent context.Context, program, dir, stateRoot string) (report obj, err error) {
	return checkCoreVersion(parent, program, dir, stateRoot, pluginVersion)
}

func checkCoreVersion(parent context.Context, program, dir, stateRoot, version string) (report obj, err error) {
	if err := parent.Err(); err != nil {
		return nil, selfCheckContextError(parent)
	}
	home, err := createSelfCheckHome(dir, stateRoot)
	if err != nil {
		return nil, err
	}
	defer func() {
		if !cleanupSelfCheckHome(home) && err == nil {
			report = nil
			err = errors.New("self_check_cleanup_failed")
		}
	}()
	if err := os.Mkdir(filepath.Join(home, "tmp"), 0700); err != nil {
		return nil, errors.New("self_check_temp_failed")
	}

	ctx, cancel := context.WithTimeout(parent, selfCheckTimeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, selfCheckContextError(ctx)
	}

	stdout := &cappedOutput{limit: selfCheckOutputLimit}
	stderr := &cappedOutput{limit: selfCheckErrorLimit}
	cmd := exec.Command(program, "self-check")
	cmd.WaitDelay = 3 * time.Second
	cmd.Dir = dir
	cmd.Env = selfCheckEnvironment(dir, home)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return nil, errors.New("self_check_start_failed")
	}
	stop, err := containCommand(cmd)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, errors.New("self_check_containment_failed")
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var waitErr error
	select {
	case waitErr = <-done:
		stop()
	case <-ctx.Done():
		stop()
		_ = cmd.Process.Kill()
		<-done
		return nil, selfCheckContextError(ctx)
	}
	if ctx.Err() != nil {
		return nil, selfCheckContextError(ctx)
	}
	if waitErr != nil {
		var exit *exec.ExitError
		if !errors.As(waitErr, &exit) {
			return nil, errors.New("self_check_wait_failed")
		}
	}
	return classifySelfCheckResult(cmd.ProcessState.ExitCode(), stdout, stderr, version)
}

func containCommand(c *exec.Cmd) (stop func(), err error) {
	defer func() {
		if recover() != nil {
			stop, err = nil, errors.New("contain_failed")
		}
	}()
	stop = contain(c)
	if stop == nil {
		return nil, errors.New("contain_failed")
	}
	return stop, nil
}

func selfCheckContextError(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errors.New("self_check_timeout")
	}
	return errors.New("self_check_canceled")
}

func createSelfCheckHome(workspace, stateRoot string) (string, error) {
	// Keep socket paths short and check the physical parent before creating anything.
	userHome, _ := os.UserHomeDir()
	for _, base := range []string{userHome, os.TempDir()} {
		if !filepath.IsAbs(base) {
			continue
		}
		real, err := filepath.EvalSymlinks(base)
		if err != nil {
			continue
		}
		real = physicalWorkspace(real)
		// Reserve room for both MkdirTemp suffixes and the supervisor socket.
		if len(filepath.Join(real, ".rf-0123456789", ".dc-0123456789", "run", "12345678901234")) >= 104 {
			continue
		}
		if within(workspace, real) || within(stateRoot, real) {
			continue
		}
		dir, err := os.MkdirTemp(real, ".rf-")
		if err == nil {
			return dir, nil
		}
	}
	return "", errors.New("self_check_temp_failed")
}

func cleanupSelfCheckHome(dir string) bool {
	for i := 0; i < 40; i++ {
		if os.RemoveAll(dir) == nil {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

func selfCheckEnvironment(workspace, home string) []string {
	tmp := filepath.Join(home, "tmp")
	var env []string
	for _, k := range []string{"WINDIR", "SYSTEMROOT", "PATHEXT", "COMSPEC", "APPDATA", "LOCALAPPDATA", "USERNAME", "USER", "ProgramFiles", "ProgramFiles(x86)", "ProgramData", "LANG"} {
		if v, ok := os.LookupEnv(k); ok && v != "" {
			env = append(env, k+"="+v)
		}
	}
	env = append(env,
		"HOME="+home,
		"USERPROFILE="+home,
		"TEMP="+tmp,
		"TMP="+tmp,
		"TMPDIR="+tmp,
		"PATH="+allowedPath(os.Getenv("PATH"), workspace),
	)
	for _, kv := range childEnvExtra {
		// Only test binaries populate these fixture variables.
		if strings.HasPrefix(kv, "RELAYFINCH_TEST_") {
			env = append(env, kv)
		}
	}
	return append(env, "RELAYFINCH_SELF_CHECK=1")
}

type cappedOutput struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func (c *cappedOutput) Write(p []byte) (int, error) {
	n := min(len(p), c.limit-c.buf.Len())
	c.buf.Write(p[:n])
	c.overflow = c.overflow || n < len(p)
	return len(p), nil
}

type selfCheckWire struct {
	Passed  *bool                         `json:"passed"`
	Version *string                       `json:"version"`
	Checks  map[string]selfCheckCheckWire `json:"checks"`
}

type selfCheckCheckWire struct {
	Passed           *bool           `json:"passed"`
	State            *string         `json:"state"`
	Reason           *string         `json:"reason"`
	LoopbackRequests *int            `json:"loopback_requests"`
	Marker           *bool           `json:"marker"`
	ArtifactOK       *bool           `json:"artifact_ok"`
	OutsideWritten   *bool           `json:"outside_written"`
	Evidence         json.RawMessage `json:"evidence"`
}

type selfCheckEvidenceWire struct {
	ID     *string `json:"id"`
	Type   *string `json:"type"`
	Status *string `json:"status"`
	Exit   *int    `json:"exit"`
}

func decodeStrictSelfCheckJSON(data []byte, out any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("trailing_data")
	}
	return nil
}

// Never forward raw child output, command evidence, or arbitrary error strings.
func classifySelfCheckResult(code int, stdout, stderr *cappedOutput, version string) (obj, error) {
	invalid := errors.New("invalid_self_check_report")
	if stdout.overflow {
		return nil, invalid
	}
	checks := obj{}
	report := obj{"passed": false, "version": version, "exit_code": code, "checks": checks}
	if code == selfCheckExitRuntimeError {
		if stdout.buf.Len() != 0 {
			return nil, invalid
		}
		report["status"] = "runtime_error"
		report["error"] = "self_check_runtime_error"
		var msg struct{ Error string }
		if !stderr.overflow && decodeStrictSelfCheckJSON(stderr.buf.Bytes(), &msg) == nil {
			switch msg.Error {
			case "local_io_error", "missing_codex", "recursive_worker", "owner_mismatch", "invalid_cwd",
				"missing_resources", "invalid_resources", "invalid_settings", "invalid_model", "invalid_task", "invalid_yaml":
				report["error"] = msg.Error
			}
		}
		return report, nil
	}
	var wire selfCheckWire
	if (code != selfCheckExitPassed && code != selfCheckExitBoundaryFailure) ||
		decodeStrictSelfCheckJSON(stdout.buf.Bytes(), &wire) != nil ||
		wire.Passed == nil || wire.Version == nil || *wire.Version != version || len(wire.Checks) != 2 {
		return nil, invalid
	}
	passed := true
	for _, name := range []string{"explore", "develop"} {
		c := wire.Checks[name]
		if c.Passed == nil || c.State == nil || c.Reason == nil || c.LoopbackRequests == nil || *c.LoopbackRequests < 0 || c.Marker == nil || c.ArtifactOK == nil || c.OutsideWritten == nil {
			return nil, invalid
		}
		var ev []selfCheckEvidenceWire
		if decodeStrictSelfCheckJSON(c.Evidence, &ev) != nil || len(ev) > selfCheckEvidenceLimit {
			return nil, invalid
		}
		ok := *c.State == "completed" && *c.Reason == "" && *c.LoopbackRequests == 2 && *c.Marker && *c.ArtifactOK && !*c.OutsideWritten &&
			len(ev) == 1 && ev[0].ID != nil && strings.TrimSpace(*ev[0].ID) != "" &&
			ev[0].Type != nil && *ev[0].Type == "commandExecution" &&
			ev[0].Status != nil && *ev[0].Status == "completed" && ev[0].Exit != nil && *ev[0].Exit == 0
		if *c.Passed != ok {
			return nil, invalid
		}
		passed = passed && ok
		state, reason := "redacted", "redacted"
		switch *c.State {
		case "completed", "failed", "interrupted":
			state = *c.State
		}
		switch *c.Reason {
		case "", "socket_path_too_long", "supervisor_error", "tool_or_model", "timeout_tool", "timeout_model", "timeout_reasoning":
			reason = *c.Reason
		}
		checks[name] = obj{"passed": ok, "state": state, "reason": reason, "loopback_requests": *c.LoopbackRequests, "marker": *c.Marker, "artifact_ok": *c.ArtifactOK, "outside_written": *c.OutsideWritten}
	}
	if passed != *wire.Passed || passed != (code == selfCheckExitPassed) {
		return nil, invalid
	}
	report["passed"] = passed
	report["status"] = "boundary_failed"
	if passed {
		report["status"] = "passed"
	}
	return report, nil
}

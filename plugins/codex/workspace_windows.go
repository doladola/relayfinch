package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

var noWorkspace = errors.New("codex_workspace_unverified_not_dispatched")

// Portable plugin servers can start in their cache directory. Resolve only the
// current thread, without starting a turn or asking for transcript items.
func threadWorkspace(ctx context.Context, base, thread string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	cli, err := exec.LookPath("codex.exe")
	if err != nil || !filepath.IsAbs(cli) {
		return "", noWorkspace
	}
	cmd := exec.CommandContext(ctx, cli, "app-server")
	hideWindow(cmd)
	cmd.Dir = base
	for _, k := range strings.Fields("SYSTEMROOT WINDIR PATH USERPROFILE HOME TEMP TMP PATHEXT COMSPEC APPDATA LOCALAPPDATA USERNAME ProgramFiles ProgramFiles(x86) ProgramData USER LANG") {
		if v, ok := os.LookupEnv(k); ok {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	// Codex does not always forward CODEX_HOME to stdio servers. A custom
	// home is discoverable from its canonical plugins/cache/<market>/<name>/<version>.
	cache := filepath.Clean(filepath.Join(base, "..", "..", ".."))
	if strings.EqualFold(filepath.Base(cache), "cache") && strings.EqualFold(filepath.Base(filepath.Dir(cache)), "plugins") {
		cmd.Env = append(cmd.Env, "CODEX_HOME="+filepath.Dir(filepath.Dir(cache)))
	} else if home := os.Getenv("CODEX_HOME"); filepath.IsAbs(home) {
		cmd.Env = append(cmd.Env, "CODEX_HOME="+home)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return "", noWorkspace
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", noWorkspace
	}
	if cmd.Start() != nil {
		return "", noWorkspace
	}
	defer func() { stdin.Close(); cancel(); cmd.Wait() }()
	enc := json.NewEncoder(stdin)
	dec := json.NewDecoder(io.LimitReader(stdout, 4<<20))
	type row struct {
		ID, Cwd      string
		Environments []struct{ EnvironmentID, Cwd string }
	}
	var reply struct {
		ID     int
		Result struct{ Data []row }
	}
	wait := func(id int) bool {
		for {
			reply.ID = 0
			if dec.Decode(&reply) != nil {
				return false
			}
			if reply.ID == id {
				return true
			}
		}
	}
	if enc.Encode(map[string]any{"id": 1, "method": "initialize", "params": map[string]any{"capabilities": map[string]bool{"experimentalApi": true}, "clientInfo": map[string]string{"name": "relayfinch", "version": version}}}) != nil || !wait(1) {
		return "", noWorkspace
	}
	if enc.Encode(map[string]any{"method": "initialized", "params": map[string]any{}}) != nil {
		return "", noWorkspace
	}
	if enc.Encode(map[string]any{"id": 2, "method": "thread/list", "params": map[string]any{"includedThreadIds": []string{thread}, "useStateDbOnly": true, "limit": 1}}) != nil || !wait(2) || len(reply.Result.Data) != 1 {
		return "", noWorkspace
	}
	item := reply.Result.Data[0]
	if item.ID != thread || len(item.Environments) > 1 {
		return "", noWorkspace
	}
	// Dormant indexed threads omit environments. Require a local drive and
	// reject conflicting live metadata instead of guessing between roots.
	dir := item.Cwd
	if len(item.Environments) == 1 && (item.Environments[0].EnvironmentID != "local" || !strings.EqualFold(dir, item.Environments[0].Cwd)) {
		return "", noWorkspace
	}
	if !filepath.IsAbs(dir) || len(filepath.VolumeName(dir)) != 2 {
		return "", noWorkspace
	}
	actual, err := canonical(dir)
	if err != nil || strings.EqualFold(actual, base) {
		return "", noWorkspace
	}
	return actual, nil
}

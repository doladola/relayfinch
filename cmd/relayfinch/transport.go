package main

import (
	"context"
	"encoding/json"
	"github.com/gorilla/websocket"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type obj = map[string]any

func sub(o obj, k string) obj    { v, _ := o[k].(obj); return v }
func str(o obj, k string) string { v, _ := o[k].(string); return v }

type pipe struct {
	io.ReadCloser
	io.WriteCloser
}

func (p pipe) Close() error                   { p.WriteCloser.Close(); return p.ReadCloser.Close() }
func (pipe) LocalAddr() net.Addr              { return &net.UnixAddr{} }
func (pipe) RemoteAddr() net.Addr             { return &net.UnixAddr{} }
func (pipe) SetDeadline(time.Time) error      { return nil }
func (pipe) SetReadDeadline(time.Time) error  { return nil }
func (pipe) SetWriteDeadline(time.Time) error { return nil }

type rpc struct {
	ws       *websocket.Conn
	proxy    *exec.Cmd
	messages chan obj
	stop     chan struct{}
	id       int
}

func command(home string, server bool, args ...string) *exec.Cmd {
	c := exec.Command(cli, args...)
	hideWindow(c)
	c.Dir = home
	for _, k := range []string{"PATH", "SYSTEMROOT", "WINDIR", "COMSPEC", "PATHEXT", "TEMP", "TMP", "LANG", "USER", "USERNAME", "USERPROFILE", "HOME", "LOCALAPPDATA", "APPDATA", "ProgramFiles", "ProgramFiles(x86)", "ProgramData"} {
		if v, ok := os.LookupEnv(k); ok {
			c.Env = append(c.Env, k+"="+v)
		}
	}
	c.Env = append(c.Env, "CODEX_HOME="+home, "CODEX_SQLITE_HOME="+home, "RELAYFINCH_WORKER=1", "DELEGATE_WORKER=1")
	if server {
		c.Env = append(c.Env, key+"="+os.Getenv(key))
	}
	return c
}
func connect(home, sock string, until time.Time) *rpc {
	for time.Now().Before(until) {
		time.Sleep(100 * time.Millisecond)
		if _, e := os.Lstat(sock); e != nil {
			continue
		}
		cmd := command(home, false, "app-server", "proxy", "--sock", sock)
		p := pipe{must(cmd.StdoutPipe()), must(cmd.StdinPipe())}
		check(cmd.Start())
		d := websocket.Dialer{NetDialContext: func(context.Context, string, string) (net.Conn, error) { return p, nil }}
		timer := time.AfterFunc(3*time.Second, func() { cmd.Process.Kill() })
		ws, _, e := d.Dial("ws://localhost/", nil)
		timer.Stop()
		if e != nil {
			p.Close()
			cmd.Process.Kill()
			cmd.Wait()
			continue
		}
		r := &rpc{ws, cmd, make(chan obj, 128), make(chan struct{}), 0}
		ws.SetReadLimit(32 << 20)
		go func() {
			defer close(r.messages)
			for {
				var m obj
				if ws.ReadJSON(&m) != nil {
					return
				}
				select {
				case r.messages <- m:
				case <-r.stop:
					return
				}
			}
		}()
		return r
	}
	panic("socket_timeout")
}
func (r *rpc) close() { close(r.stop); r.ws.Close(); r.proxy.Process.Kill(); r.proxy.Wait() }
func (r *rpc) write(m obj) {
	timer := time.AfterFunc(5*time.Second, func() { r.ws.Close() })
	defer timer.Stop()
	check(r.ws.WriteJSON(m))
}
func (r *rpc) call(method string, p obj) int {
	r.id++
	r.write(obj{"method": method, "params": p, "id": r.id})
	return r.id
}
func (r *rpc) request(method string, p obj) obj {
	id := r.call(method, p)
	timer := time.NewTimer(time.Duration(cfg.Start) * time.Second)
	defer timer.Stop()
	for {
		select {
		case m := <-r.messages:
			require(m != nil, "proxy_closed")
			if m["id"] == float64(id) && m["method"] == nil {
				if m["error"] != nil {
					debug(encode(m["error"]))
					panic("rpc_" + method)
				}
				return sub(m, "result")
			}
			r.deny(m)
		case <-timer.C:
			panic("timeout_" + method)
		}
	}
}
func (r *rpc) deny(m obj) {
	if m["id"] != nil && m["method"] != nil {
		r.write(obj{"id": m["id"], "error": obj{"code": -32601, "message": "interaction unavailable"}})
	}
}
func (r *rpc) init() {
	r.request("initialize", obj{"clientInfo": obj{"name": "relayfinch", "version": pluginVersion}, "capabilities": obj{"experimentalApi": true}})
	r.write(obj{"method": "initialized", "params": obj{}})
}
func toolPath() string {
	var paths []string
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(dir) {
			continue
		}
		blocked := false
		for _, n := range []string{"codex", "codex.exe", "codex.cmd", "relayfinch", "relayfinch.exe", "delegate", "delegate.exe", "opencode", "opencode.exe", "opencode.cmd"} {
			if _, err := os.Stat(filepath.Join(dir, n)); err == nil {
				blocked = true
				break
			}
		}
		if !blocked {
			paths = append(paths, dir)
		}
	}
	return strings.Join(paths, string(os.PathListSeparator))
}
func forwardGoModCache() string {
	dir := os.Getenv("GOMODCACHE")
	if dir == "" || !filepath.IsAbs(dir) {
		return ""
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return ""
	}
	return dir
}
func workerConfig(home, permission, scratch string) {
	require(permission == "read-only" || permission == "workspace-write", "invalid_permission")
	catalogPath := must(filepath.Abs(filepath.Join(home, workerCatalogFile)))
	check(os.WriteFile(catalogPath, workerModelCatalog(permission), 0600))
	temp := scratch
	env := "DELEGATE_WORKER = \"1\"\nRELAYFINCH_WORKER = \"1\"\nPATH = " + encode(toolPath())
	if temp != "" {
		for _, kv := range [][2]string{{"TEMP", temp}, {"TMP", temp}, {"TMPDIR", temp}, {"GOTMPDIR", temp}, {"GOCACHE", filepath.Join(temp, "gocache")}} {
			env += "\n" + kv[0] + " = " + encode(kv[1])
		}
	}
	if dir := forwardGoModCache(); dir != "" {
		env += "\nGOMODCACHE = " + encode(dir)
	}
	content := `model_provider = "opencode-go"
model = "deepseek-v4.1-flash"
model_catalog_json = ` + encode(catalogPath) + `
approval_policy = "never"
allow_login_shell = false
web_search = "disabled"
sandbox_mode = ` + encode(permission) + `
sqlite_home = ` + encode(home) + `
[windows]
sandbox = "unelevated"
[agents]
enabled = false
[features]
multi_agent = false
multi_agent_v2 = false
apps = false
plugins = false
hooks = false
[shell_environment_policy]
inherit = "core"
exclude = ["*KEY*", "*TOKEN*", "*SECRET*", "*AUTH*", "CODEX_HOME", "CODEX_SQLITE_HOME"]
[shell_environment_policy.set]
` + env + `
[sandbox_workspace_write]
network_access = false
exclude_tmpdir_env_var = true
exclude_slash_tmp = true
[model_providers.opencode-go]
name = "OpenCode Go"
base_url = "` + baseURL + `"
wire_api = "responses"
env_key = "OPENCODE_API_KEY"
request_max_retries = 0
stream_max_retries = 0
`
	check(os.WriteFile(filepath.Join(home, "config.toml"), []byte(strings.TrimSpace(content)), 0600))
}

func unpack(s string) obj { var m obj; check(json.Unmarshal([]byte(s), &m)); return m }

var debug = func(string) {}

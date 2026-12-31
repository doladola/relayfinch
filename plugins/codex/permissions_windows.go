package main

import (
	"bytes"
	"encoding/json"
	"net/url"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const sandboxKey = "codex/sandbox-state"

type fsRule struct {
	Path struct {
		Type  string
		Path  string
		Value struct{ Kind string }
	}
	Access  string
	Missing string `json:"missing_path_behavior"`
}

type sandboxState struct {
	SandboxCwd        string
	PermissionProfile struct {
		Type    string
		Network string
		FS      struct {
			Type    string
			Entries []fsRule
		} `json:"file_system"`
	}
	CodexLinuxSandboxExe      *string
	UseLegacyLandlock, UseMxc bool
}

// Only native profiles representable by the worker are eligible. Ignore
// unrelated extra writable roots, never an exception under our own root.
func ceiling(meta mcp.Meta, dir string) string {
	raw, ok := meta[sandboxKey]
	if !ok {
		return ""
	}
	if mirror, exists := meta[sandboxKey+"-meta"]; exists && !reflect.DeepEqual(raw, mirror) {
		return ""
	}
	data, err := json.Marshal(raw)
	if err != nil || len(data) > 64<<10 {
		return ""
	}
	var s sandboxState
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&s) != nil || s.UseLegacyLandlock || s.UseMxc || s.CodexLinuxSandboxExe != nil {
		return ""
	}
	u, err := url.Parse(s.SandboxCwd)
	if err != nil || u.Scheme != "file" || u.Host != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !strings.HasPrefix(u.Path, "/") {
		return ""
	}
	cwd := filepath.FromSlash(u.Path[1:])
	if !filepath.IsAbs(cwd) || len(filepath.VolumeName(cwd)) != 2 {
		return ""
	}
	real, err := canonical(cwd)
	if err != nil || real != dir {
		return ""
	}
	p := s.PermissionProfile
	if p.Type != "managed" || p.Network != "restricted" || p.FS.Type != "restricted" {
		return ""
	}
	root, write := false, false
	for _, r := range p.FS.Entries {
		if r.Missing != "" && r.Missing != "skip" {
			return ""
		}
		if r.Path.Type == "special" && r.Path.Path == "" {
			switch r.Path.Value.Kind {
			case "root":
				if root || r.Access != "read" || r.Missing != "" {
					return ""
				}
				root = true
			case "tmpdir", "slash_tmp":
				if r.Access != "write" {
					return ""
				}
			default:
				return ""
			}
			continue
		}
		path := r.Path.Path
		if r.Path.Type != "path" || r.Path.Value.Kind != "" || !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 || path != filepath.Clean(path) {
			return ""
		}
		switch r.Access {
		case "write":
			if strings.EqualFold(path, dir) {
				if write || r.Missing != "" {
					return ""
				}
				write = true
			}
		case "read":
			if !strings.EqualFold(filepath.Dir(path), dir) {
				return ""
			}
			switch filepath.Base(path) {
			case ".git", ".codex", ".agents", ".aws":
			default:
				return ""
			}
		default:
			return ""
		}
	}
	if !root {
		return ""
	}
	if write {
		return "workspace-write"
	}
	return "read-only"
}

func hostScope(meta mcp.Meta, dir, host string) map[string]any {
	mode := ceiling(meta, dir)
	if mode == "" || host == "" || !strings.EqualFold(filepath.Base(host), "codex.exe") {
		return nil
	}
	return map[string]any{"CLI": host, "Permission": mode, "Issued": time.Now().Unix()}
}

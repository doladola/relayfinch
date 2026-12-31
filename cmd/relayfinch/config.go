package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"go.yaml.in/yaml/v3"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const endpoint = "https://opencode.ai/inference/go/openai/v1"
const model = "deepseek-v4.1-flash"
const provider = "opencode-go"
const key = "OPENCODE_API_KEY"

var efforts = []string{"none", "low", "high", "max"}
var baseURL = endpoint

type settings struct {
	ApprovalTimeout int    `yaml:"approval_timeout_seconds"`
	Max             int    `yaml:"max_active"`
	Start           int    `yaml:"startup_timeout_seconds"`
	Timeout         int    `yaml:"task_timeout_seconds"`
	Grace           int    `yaml:"interrupt_grace_seconds"`
	Hook            int    `yaml:"hook_timeout_seconds"`
	Default         string `yaml:"default_model"`
	Repairs         int    `yaml:"max_repairs"`
	Wake            bool   `yaml:"auto_wake"`
	Paid            bool   `yaml:"allow_paid_fallback"`
}
type preset struct {
	Model, Permission, Effort, Upgrade, Input, Output string
	Description                                       string   `json:",omitempty"`
	Steps                                             []string `json:",omitempty"`
}

type resolvedTask struct {
	preset
	Source string
}

type legacyTask struct {
	Model      string `yaml:"model"`
	Permission string `yaml:"permission"`
	Effort     string `yaml:"effort"`
	Upgrade    string `yaml:"upgrade"`
	Input      string `yaml:"input"`
	Output     string `yaml:"output"`
}

type controllerTask struct {
	Name        string   `yaml:"name"`
	Description string   `yaml:"description"`
	Model       string   `yaml:"model"`
	Effort      string   `yaml:"effort"`
	Upgrade     string   `yaml:"upgrade"`
	Input       string   `yaml:"input"`
	Steps       []string `yaml:"steps"`
	Output      string   `yaml:"output"`
}

var cfg settings
var tasks = map[string]preset{"": {Model: "ds-flash", Permission: "read-only", Effort: "high", Upgrade: "max", Input: "Describe the task", Output: "Describe findings and evidence"}}

func check(e error) {
	if e != nil {
		panic(e)
	}
}
func require(b bool, code string) {
	if !b {
		panic(code)
	}
}
func must[T any](x T, e error) T { check(e); return x }
func encode(x any) string        { return string(must(json.Marshal(x))) }
func digest(x any) string        { return fmt.Sprintf("%x", sha256.Sum256([]byte(encode(x)))) }

func resourceDir(executable string) string {
	return filepath.Join(filepath.Dir(executable), "..", "resources")
}

func prepareResources(executable string) {
	if resources == "" {
		resources = resourceDir(executable)
	}
	configure(resources)
}

func load(path string, x any) {
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			panic("missing_resources")
		}
		panic("invalid_resources")
	}
	d := yaml.NewDecoder(bytes.NewReader(b))
	d.KnownFields(true)
	require(d.Decode(x) == nil && d.Decode(new(any)) == io.EOF, "invalid_yaml")
}
func configure(dir string) {
	info, err := os.Stat(dir)
	require(err == nil && info.IsDir(), "missing_resources")
	for _, name := range []string{"settings.yaml", "models.yaml", "tasks/explore.yaml", "tasks/develop.yaml"} {
		info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name)))
		require(err == nil && info.Mode().IsRegular(), "missing_resources")
	}
	cfg = settings{ApprovalTimeout: 120}
	load(filepath.Join(dir, "settings.yaml"), &cfg)
	require(cfg.ApprovalTimeout > 0 && cfg.ApprovalTimeout <= 86400, "invalid_settings")
	require(cfg.Max > 0 && cfg.Max <= 100 && cfg.Start > 0 && cfg.Timeout > 0 && cfg.Grace > 0 && cfg.Hook > 0 && cfg.Start <= 300 && cfg.Timeout <= 86400 && cfg.Grace <= 300 && cfg.Hook <= 86400 && cfg.Default == "ds-flash" && cfg.Repairs == 2 && !cfg.Wake && !cfg.Paid, "invalid_settings")
	var m struct {
		Models map[string]struct {
			Provider, Model string
			Efforts         []string
			Base            string `yaml:"base_url"`
			Wire            string `yaml:"wire_api"`
			Key             string `yaml:"env_key"`
		}
	}
	load(filepath.Join(dir, "models.yaml"), &m)
	v := m.Models[cfg.Default]
	require(len(m.Models) == 1 && v.Provider == provider && v.Model == model && v.Base == endpoint && v.Key == key && v.Wire == "responses" && slices.Equal(v.Efforts, efforts), "invalid_model")
	tasks = map[string]preset{"": {Model: "ds-flash", Permission: "read-only", Effort: "high", Upgrade: "max", Input: "Describe the task", Output: "Describe findings and evidence"}}
	for _, file := range must(filepath.Glob(filepath.Join(dir, "tasks", "*.yaml"))) {
		name := strings.TrimSuffix(filepath.Base(file), ".yaml")
		require(validTaskName(name), "invalid_permission")
		info, err := os.Lstat(file)
		require(err == nil && info.Mode().IsRegular(), "invalid_resources")
		p := loadTaskFile(file, name)
		require(p.Permission == "" || name != "explore" || p.Permission == "read-only", "invalid_permission")
		require(p.Permission == "" || name != "develop" || p.Permission == "workspace-write", "invalid_permission")
		// Keep the original built-in execution constraints across upgrades.
		switch name {
		case "explore":
			p.Permission = "read-only"
		case "develop":
			p.Permission = "workspace-write"
		}
		tasks[name] = p
	}
}

func validTaskName(name string) bool {
	return name != "" && len(name) <= 128 && name == strings.TrimSpace(name) && name != "." && name != ".." && !strings.ContainsAny(name, "/\\\x00\r\n\t")
}

func validEffort(effort string) bool {
	return slices.Contains(efforts, effort)
}

func effortRank(effort string) int {
	return slices.Index(efforts, effort)
}

func decodeStrictTask(b []byte, out any) {
	d := yaml.NewDecoder(bytes.NewReader(b))
	d.KnownFields(true)
	require(d.Decode(out) == nil && d.Decode(new(any)) == io.EOF, "invalid_yaml")
}

func parseTaskDefinition(b []byte, name string) preset {
	require(validTaskName(name), "invalid_task")
	var node yaml.Node
	require(yaml.Unmarshal(b, &node) == nil, "invalid_yaml")
	legacy := false
	if len(node.Content) > 0 && node.Content[0].Kind == yaml.MappingNode {
		content := node.Content[0].Content
		for i := 0; i+1 < len(content); i += 2 {
			if content[i].Value == "permission" {
				legacy = true
				break
			}
		}
	}
	if legacy {
		var p legacyTask
		decodeStrictTask(b, &p)
		require(p.Model == cfg.Default && (p.Permission == "read-only" || p.Permission == "workspace-write") && validEffort(p.Effort) && validEffort(p.Upgrade) && effortRank(p.Upgrade) >= effortRank(p.Effort) && strings.TrimSpace(p.Input) != "" && strings.TrimSpace(p.Output) != "", "invalid_task")
		return preset{Model: p.Model, Permission: p.Permission, Effort: p.Effort, Upgrade: p.Upgrade, Input: p.Input, Output: p.Output}
	}
	var p controllerTask
	decodeStrictTask(b, &p)
	require(p.Name == name && strings.TrimSpace(p.Description) != "" && strings.TrimSpace(p.Input) != "" && strings.TrimSpace(p.Output) != "", "invalid_task")
	require(p.Model == cfg.Default && validEffort(p.Effort) && validEffort(p.Upgrade) && effortRank(p.Upgrade) >= effortRank(p.Effort), "invalid_task")
	require(len(p.Steps) > 0, "invalid_task")
	steps := make([]string, len(p.Steps))
	for i, step := range p.Steps {
		require(strings.TrimSpace(step) != "", "invalid_task")
		steps[i] = step
	}
	return preset{Model: p.Model, Effort: p.Effort, Upgrade: p.Upgrade, Input: p.Input, Output: p.Output, Description: p.Description, Steps: steps}
}

func loadTaskFile(path, name string) preset {
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			panic("missing_resources")
		}
		panic("invalid_resources")
	}
	return parseTaskDefinition(b, name)
}

// Resolve project files relative to an open directory, including during reads.
// A link replaced between validation and open must not escape the workspace.
func workspaceTaskDefs(ws string) map[string]resolvedTask {
	out := map[string]resolvedTask{}
	if ws == "" {
		return out
	}
	root, err := os.OpenRoot(ws)
	if errors.Is(err, os.ErrNotExist) {
		return out
	}
	require(err == nil, "unsafe_task_path")
	defer root.Close()
	for _, part := range []string{".relayfinch", "tasks"} {
		info, err := root.Lstat(part)
		if errors.Is(err, os.ErrNotExist) {
			return out
		}
		require(err == nil && info.IsDir(), "unsafe_task_path")
		root, err = root.OpenRoot(part)
		require(err == nil, "unsafe_task_path")
		defer root.Close()
	}
	entries, err := fs.ReadDir(root.FS(), ".")
	require(err == nil, "invalid_task")
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".yaml") {
			continue
		}
		name := strings.TrimSuffix(entry.Name(), ".yaml")
		require(validTaskName(name), "invalid_task")
		info, err := root.Lstat(entry.Name())
		require(err == nil && info.Mode().IsRegular(), "unsafe_task_path")
		b, err := root.ReadFile(entry.Name())
		require(err == nil, "invalid_task")
		def := parseTaskDefinition(b, name)
		require(def.Permission == "", "invalid_task")
		out[name] = resolvedTask{preset: def, Source: "project"}
	}
	return out
}

func taskCatalog(ws string) map[string]resolvedTask {
	out := map[string]resolvedTask{}
	for name, p := range tasks {
		if name != "" {
			out[name] = resolvedTask{preset: p, Source: "user"}
		}
	}
	for name, def := range workspaceTaskDefs(ws) {
		// Only the trusted user layer can carry a legacy restriction.
		def.Permission = out[name].Permission
		out[name] = def
	}
	return out
}

func resolveTask(ws, name string) (resolvedTask, bool) {
	if name == "" {
		p, ok := tasks[""]
		return resolvedTask{preset: p, Source: "builtin"}, ok
	}
	def, ok := taskCatalog(ws)[name]
	return def, ok
}

func taskAvailable(ws, name string) bool {
	_, ok := resolveTask(ws, name)
	return ok
}

func taskGuides(ws string) (out []obj, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = errors.New(fmt.Sprint(p))
		}
	}()
	catalog := taskCatalog(ws)
	names := make([]string, 0, len(catalog))
	for name := range catalog {
		names = append(names, name)
	}
	slices.Sort(names)
	out = make([]obj, 0, len(names))
	for _, name := range names {
		p := catalog[name].preset
		steps := p.Steps
		if steps == nil {
			steps = []string{}
		}
		out = append(out, obj{
			"name": name, "source": catalog[name].Source, "description": p.Description, "model": p.Model,
			"effort": p.Effort, "upgrade": p.Upgrade, "input": p.Input,
			"steps": steps, "output": p.Output,
		})
	}
	return out, nil
}

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"go.yaml.in/yaml/v3"
	"io"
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
	Max     int    `yaml:"max_active"`
	Start   int    `yaml:"startup_timeout_seconds"`
	Timeout int    `yaml:"task_timeout_seconds"`
	Grace   int    `yaml:"interrupt_grace_seconds"`
	Hook    int    `yaml:"hook_timeout_seconds"`
	Default string `yaml:"default_model"`
	Repairs int    `yaml:"max_repairs"`
	Wake    bool   `yaml:"auto_wake"`
	Paid    bool   `yaml:"allow_paid_fallback"`
}
type preset struct{ Model, Permission, Effort, Upgrade, Input, Output string }

var cfg settings
var tasks = map[string]preset{"": {"ds-flash", "read-only", "high", "max", "Describe the task", "Describe findings and evidence"}}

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
	load(filepath.Join(dir, "settings.yaml"), &cfg)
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
	for _, file := range must(filepath.Glob(filepath.Join(dir, "tasks", "*.yaml"))) {
		var p preset
		load(file, &p)
		require(p.Model == cfg.Default && (p.Permission == "read-only" || p.Permission == "workspace-write") && slices.Contains(efforts, p.Effort) && slices.Contains(efforts, p.Upgrade) && p.Input != "" && p.Output != "", "invalid_task")
		name := strings.TrimSuffix(filepath.Base(file), ".yaml")
		require(name != "" && (name != "explore" || p.Permission == "read-only") && (name != "develop" || p.Permission == "workspace-write"), "invalid_permission")
		tasks[name] = p
	}
}

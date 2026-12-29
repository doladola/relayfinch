package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func modelCatalogForTest(t *testing.T, permission string) (string, string, obj) {
	t.Helper()
	home := t.TempDir()
	workerConfig(home, permission, "")
	cfg, err := os.ReadFile(filepath.Join(home, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, workerCatalogFile)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	root := unpack(string(data))
	models, ok := root["models"].([]any)
	if !ok || len(models) != 1 {
		t.Fatalf("models = %#v", root["models"])
	}
	entry, ok := models[0].(obj)
	if !ok {
		t.Fatalf("model entry = %#v", models[0])
	}
	return home, string(cfg), entry
}

func TestModelCatalogConfig(t *testing.T) {
	t.Setenv("GOMODCACHE", "")
	for _, permission := range []string{"workspace-write", "read-only"} {
		t.Run(permission, func(t *testing.T) {
			home, cfg, entry := modelCatalogForTest(t, permission)
			catalogPath := must(filepath.Abs(filepath.Join(home, workerCatalogFile)))
			if got, want := configLine(cfg, "model_catalog_json"), "model_catalog_json = "+encode(catalogPath); got != want {
				t.Errorf("model_catalog_json = %q, want %q", got, want)
			}
			for _, want := range []string{
				"model_provider = \"opencode-go\"",
				"model = \"deepseek-v4.1-flash\"",
				"sandbox_mode = \"" + permission + "\"",
				"web_search = \"disabled\"",
				"agents]",
				"plugins = false",
				"hooks = false",
				"network_access = false",
				"inherit = \"core\"",
			} {
				if !strings.Contains(cfg, want) {
					t.Errorf("config missing %q", want)
				}
			}
			if strings.Contains(cfg, "writable_roots") {
				t.Error("unexpected writable roots")
			}
			for key, want := range map[string]any{
				"slug":                             model,
				"visibility":                       "list",
				"supported_in_api":                 true,
				"priority":                         float64(1),
				"supports_reasoning_summaries":     false,
				"support_verbosity":                false,
				"default_reasoning_level":          "high",
				"shell_type":                       "shell_command",
				"supports_parallel_tool_calls":     true,
				"context_window":                   float64(workerContextWindow),
				"max_context_window":               float64(workerContextWindow),
				"effective_context_window_percent": float64(workerEffectiveContextPercent),
			} {
				if entry[key] != want {
					t.Errorf("%s = %#v, want %#v", key, entry[key], want)
				}
			}
			for _, key := range []string{"display_name", "description", "base_instructions"} {
				if str(entry, key) == "" {
					t.Errorf("%s is empty", key)
				}
			}
			for _, want := range []string{"restricted local workspace", "credentials", "sandboxing", "read-only"} {
				if !strings.Contains(str(entry, "base_instructions"), want) {
					t.Errorf("base instructions missing %q", want)
				}
			}
			levels, ok := entry["supported_reasoning_levels"].([]any)
			if !ok || len(levels) != len(efforts) {
				t.Fatalf("reasoning levels = %#v", entry["supported_reasoning_levels"])
			}
			var gotEfforts []string
			for _, raw := range levels {
				level, ok := raw.(obj)
				if !ok || str(level, "description") == "" {
					t.Fatalf("reasoning level = %#v", raw)
				}
				gotEfforts = append(gotEfforts, str(level, "effort"))
			}
			if !slices.Equal(gotEfforts, efforts) {
				t.Errorf("reasoning efforts = %v, want %v", gotEfforts, efforts)
			}
			truncation, ok := entry["truncation_policy"].(obj)
			if !ok || truncation["mode"] != "tokens" || truncation["limit"] != float64(workerTruncationLimit) {
				t.Errorf("truncation policy = %#v", entry["truncation_policy"])
			}
			if tools, ok := entry["experimental_supported_tools"].([]any); !ok || len(tools) != 0 {
				t.Errorf("experimental tools = %#v", entry["experimental_supported_tools"])
			}
			if modalities, ok := entry["input_modalities"].([]any); !ok || len(modalities) != 1 || modalities[0] != "text" {
				t.Errorf("input modalities = %#v", entry["input_modalities"])
			}
			applyPatch, hasApplyPatch := entry["apply_patch_tool_type"]
			if permission == "workspace-write" {
				if applyPatch != "freeform" {
					t.Errorf("apply_patch_tool_type = %#v", applyPatch)
				}
			} else if hasApplyPatch {
				t.Errorf("read-only catalog enables apply_patch: %#v", applyPatch)
			}
		})
	}
	if got := workerContextWindow * workerEffectiveContextPercent / 100; got != 996147 {
		t.Fatalf("effective window = %d, want 996147", got)
	}
}

func TestModelCatalogRejectsInvalidPermission(t *testing.T) {
	home := t.TempDir()
	defer func() {
		r := recover()
		if r != "invalid_permission" {
			t.Fatalf("panic = %#v", r)
		}
		entries, err := os.ReadDir(home)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("wrote files before rejecting permission: %v", entries)
		}
	}()
	workerConfig(home, "danger-full-access", "")
}

func TestModelCatalogJSONStable(t *testing.T) {
	first := workerModelCatalog("workspace-write")
	second := workerModelCatalog("workspace-write")
	if !bytes.Equal(first, second) || bytes.Contains(first, []byte("null")) {
		t.Fatalf("unstable catalog: %s", first)
	}
}

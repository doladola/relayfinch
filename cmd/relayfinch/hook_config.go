package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func configHome() string {
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		home = filepath.Join(must(os.UserHomeDir()), ".codex")
	}
	require(filepath.IsAbs(home), "absolute_home_required")
	return home
}

func hookFileStatus(home string) string {
	path := filepath.Join(home, "hooks.json")
	if !exists(path) {
		return "no_user_hooks_json"
	}
	b, err := os.ReadFile(path)
	if err != nil || !json.Valid(b) {
		return "unreadable_user_hooks_json"
	}
	if bytes.Contains(b, []byte("relayfinch")) {
		return "possible_handler_unverified"
	}
	return "no_relayfinch_in_user_hooks_json"
}

func replaceConfig(path string, b []byte) {
	f := must(os.CreateTemp(filepath.Dir(path), ".hooks-*"))
	defer os.Remove(f.Name())
	_, e := f.Write(b)
	check(f.Close())
	check(e)
	check(os.Rename(f.Name(), path))
}

func hookConfig(home, action string) obj {
	return configureHooks(home, action, false)
}

func configureHooks(home, action string, plugin bool) obj {
	file := filepath.Join(home, "hooks.json")
	backup := filepath.Join(home, "relayfinch-hooks-backup.json")
	if plugin {
		backup = filepath.Join(home, "relayfinch-plugin-hooks-backup.json")
	}
	var before []byte
	if exists(file) {
		require(must(os.Lstat(file)).Mode().IsRegular(), "unsafe_hook_file")
		before = must(os.ReadFile(file))
	}
	if action == "restore" {
		var saved struct {
			Original  []byte
			Installed string
		}
		check(json.Unmarshal(must(os.ReadFile(backup)), &saved))
		require(saved.Installed == digest(before), "hooks_changed")
		if saved.Original == nil {
			check(os.Remove(file))
		} else {
			replaceConfig(file, saved.Original)
		}
		check(os.Remove(backup))
		return obj{"ok": "restored"}
	}
	require(action == "plan" || action == "apply", "expected_plan_apply_restore")
	binary := filepath.Join(home, "skills", "relayfinch", "bin", filepath.Base(exe))
	if plugin {
		binary = exe
		require(within(filepath.Join(home, "plugins", "cache"), exe), "installed_plugin_required")
	}
	require(!strings.ContainsAny(binary, "\"$\u0060%\n\r!"), "unsafe_command_path")
	cmd := "\"" + filepath.ToSlash(binary) + "\" hook"
	if plugin {
		cmd += " --plugin"
	}
	if runtime.GOOS == "windows" {
		// PowerShell treats a quoted path as a string without the call operator.
		cmd = "& " + cmd
	}
	groups := obj{}
	// A resumed thread also submits a prompt. Register only one inbox trigger.
	for _, event := range []string{"PostToolUse", "UserPromptSubmit"} {
		h := obj{"type": "command", "command": cmd, "timeout": 15}
		if event == "PostToolUse" {
			h["async"] = true
			h["timeout"] = cfg.Hook + 30
		}
		groups[event] = []any{obj{"hooks": []any{h}}}
	}
	if action == "plan" {
		return obj{"hooks": groups}
	}
	require(must(os.Stat(binary)).Mode().IsRegular(), "install_first")
	require(!exists(backup), "backup_exists")
	doc := obj{}
	if before != nil {
		decoder := json.NewDecoder(bytes.NewReader(before))
		decoder.UseNumber()
		require(json.Valid(before) && decoder.Decode(&doc) == nil && doc != nil, "invalid_hook_file")
		require(!bytes.Contains(before, []byte("relayfinch")), "check_existing_handler")
	}
	if _, ok := doc["hooks"]; !ok {
		doc["hooks"] = obj{}
	}
	hooks := sub(doc, "hooks")
	require(hooks != nil, "invalid_hook_file")
	for k, v := range groups {
		old, ok := hooks[k].([]any)
		require(ok || hooks[k] == nil, "invalid_hook_group")
		hooks[k] = append(old, v.([]any)...)
	}
	after := must(json.MarshalIndent(doc, "", "  "))
	f := must(os.OpenFile(backup, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600))
	err := json.NewEncoder(f).Encode(obj{"original": before, "installed": digest(after)})
	check(f.Close())
	check(err)
	replaceConfig(file, after)
	return obj{"ok": "configured", "trust": "review_required", "backup": backup}
}

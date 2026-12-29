package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func copyTestExecutable(t *testing.T, destination string) {
	t.Helper()
	src := must(os.Open(must(os.Executable())))
	defer src.Close()
	dst := must(os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0700))
	_, err := io.Copy(dst, src)
	check(dst.Close())
	check(err)
}

func TestResourcesRequireNewLayoutAndFailBeforeStateWrites(t *testing.T) {
	valid := must(filepath.Abs("../../resources"))
	cases := []struct{ name, errorCode string }{
		{"old_layout_only", "missing_resources"},
		{"missing_template", "missing_resources"},
		{"corrupt_settings", "invalid_yaml"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			app := filepath.Join(base, "relayfinch")
			bin := filepath.Join(app, "bin")
			state := filepath.Join(base, "state")
			home := filepath.Join(base, "home")
			tmp := filepath.Join(base, "tmp")
			for _, dir := range []string{bin, state, home, filepath.Join(home, ".codex"), tmp} {
				check(os.MkdirAll(dir, 0700))
			}
			executable := filepath.Join(bin, filepath.Base(must(os.Executable())))
			copyTestExecutable(t, executable)
			if tc.name == "old_layout_only" {
				check(os.CopyFS(filepath.Join(base, "skill", "relayfinch", "resources"), os.DirFS(valid)))
			} else {
				resources := filepath.Join(app, "resources")
				check(os.CopyFS(resources, os.DirFS(valid)))
				if tc.name == "missing_template" {
					check(os.Remove(filepath.Join(resources, "tasks", "develop.yaml")))
				} else {
					check(os.WriteFile(filepath.Join(resources, "settings.yaml"), []byte("max_active: [\n"), 0600))
				}
			}
			env := overrideEnv(map[string]string{
				"FIXTURE_ROOT":      state,
				"FIXTURE_RESOURCES": "",
				"HOME":              home,
				"USERPROFILE":       home,
				"CODEX_HOME":        filepath.Join(home, ".codex"),
				"TEMP":              tmp,
				"TMP":               tmp,
				"TMPDIR":            tmp,
				"CODEX_THREAD_ID":   "resource-test",
				"OPENCODE_API_KEY":  "synthetic",
				"RELAYFINCH_WORKER": "",
				"DELEGATE_WORKER":   "",
			})
			run := func(args ...string) (string, string, error) {
				c := exec.Command(executable, args...)
				c.Dir = state
				c.Env = env
				var stdout, stderr bytes.Buffer
				c.Stdout, c.Stderr = &stdout, &stderr
				err := c.Run()
				return stdout.String(), stderr.String(), err
			}
			for _, args := range [][]string{
				{"doctor"},
				{"run", "explore", "--request-id", "resource-check", "probe"},
				{"mcp", "--dispatch"},
			} {
				stdout, stderr, err := run(args...)
				if err == nil || stdout != "" || !strings.Contains(stderr, `"error":"`+tc.errorCode+`"`) {
					t.Fatalf("%v: err=%v stdout=%q stderr=%q", args, err, stdout, stderr)
				}
			}
			if got := snapshotTree(t, state); len(got) != 1 || got["."] != "dir" {
				t.Fatalf("resource failure wrote state: %v", got)
			}
		})
	}
}

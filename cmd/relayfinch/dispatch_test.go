package main

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func setupPlugin(t *testing.T, endpoint string) *fixture {
	f := setup(t, endpoint)
	base := must(os.MkdirTemp(must(os.UserHomeDir()), ".project-"))
	t.Cleanup(func() { os.RemoveAll(base) })
	f.work = filepath.Join(base, "project")
	mkdir(f.work)
	mkdir(filepath.Join(f.work, ".git"))
	return f
}

// Only the test executable forwards the loopback server and synthetic home.
func fixtureDispatch(urlString string) {
	u := must(url.Parse(urlString))
	require(u.Scheme == "http" && u.Hostname() == "127.0.0.1" && u.Port() != "" && u.User == nil && u.Path == "" && u.RawQuery == "" && u.Fragment == "", "fixture_only")
	offlineHostCheck = func() {}
	childEnvExtra = []string{"FIXTURE_ROOT=" + root, "FIXTURE_RESOURCES=" + resources, "FIXTURE_URL=" + urlString}
	if len(os.Args) == 2 && os.Args[1] == "fixture-mcp" {
		os.Args = []string{os.Args[0], "mcp", "--dispatch"}
	}
}

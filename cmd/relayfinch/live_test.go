package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Explicit opt-in only. Retain the first run for independent inspection.
func TestA12(t *testing.T) {
	if runtime.GOOS != "windows" || os.Getenv("RELAYFINCH_LIVE_A12") != "authorized" {
		t.Skip("live Go requires explicit permission")
	}
	f := setup(t, "")
	defer f.run("revoke")
	prompt := `In the current empty directory create only jsonfmt.py. Use Python standard library, read one JSON document from stdin, pretty print it to stdout with two spaces indentation, preserving large integers and spaces inside strings. For {"sku":9007199254740993,"text":"a  b"} preserve both values exactly, exit 0. For {"items":[1,]} exit nonzero, stderr with error, zero bytes stdout. No credential or environment inspection, no network, no other files. Use apply_patch or a local shell to write the file. Independent tests will be run by the caller. Return the requested JSON report.`
	id := str(unpack(f.run("run", "develop", "--request-id", "a12-first", prompt)), "task")
	t.Log("task", id)
	for i := 0; i < 250; i++ {
		m := unpack(f.run("inspect", id))
		if m["Finished"] != float64(0) || m["State"] == "uncertain" {
			t.Log(m["State"], m["Reason"], m["Delivery"], m["Usage"], m["Evidence"])
			if m["State"] != "completed" {
				t.FailNow()
			}
			for _, dir := range []string{"deliveries", "homes"} {
				check(filepath.WalkDir(filepath.Join(f.dir, dir), func(path string, d os.DirEntry, e error) error {
					if e == nil && !d.IsDir() && d.Type().IsRegular() {
						b, err := os.ReadFile(path)
						if err == nil && strings.Contains(string(b), os.Getenv(key)) {
							t.Error("credential found")
						}
					}
					return e
				}))
			}
			return
		}
		time.Sleep(time.Second)
	}
	t.Fatal("check retained worker before further action")
}

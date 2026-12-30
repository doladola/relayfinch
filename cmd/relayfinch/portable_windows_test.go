package main

import "testing"

func TestPortablePath(t *testing.T) {
	dir := `D:\应用 A`
	for _, raw := range []string{"", `%USERPROFILE%\Tools;;C:\bin`, `"C:\bin";`} {
		updated := userPath(raw, dir, true)
		if updated == raw || userPath(updated, dir, true) != updated || userPath(updated, dir, false) != raw {
			t.Fatal(raw)
		}
	}
	if userPath(`d:\应用 a\`, dir, true) != `d:\应用 a\` {
		t.Fatal("duplicate path")
	}
}

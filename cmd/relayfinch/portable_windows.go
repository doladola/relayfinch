package main

import (
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"os"
	"path/filepath"
	"strings"
)

func lockUser() func() {
	name := must(windows.UTF16PtrFromString("Global\\RelayFinch-" + localIdentity().uid))
	handle, err := windows.CreateMutex(nil, false, name)
	if err != nil {
		if handle != 0 {
			windows.CloseHandle(handle)
		}
		panic("already_running")
	}
	return func() { windows.CloseHandle(handle) }
}

func init() { editPath = updateUserPath }

func updateUserPath(add bool, dir string) {
	require(!strings.ContainsAny(dir, ";%"), "invalid_install_path")
	k := must(registry.OpenKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE|registry.SET_VALUE))
	defer k.Close()
	raw, kind, err := k.GetStringValue("Path")
	if err == registry.ErrNotExist {
		raw = ""
		kind = registry.EXPAND_SZ
	} else {
		check(err)
	}
	require(kind == registry.SZ || kind == registry.EXPAND_SZ, "unsupported_path_type")
	receipt := filepath.Join(dir, ".path-added")
	if !add && !exists(receipt) {
		printJSON(obj{"changed": false})
		return
	}
	if !add {
		require(string(must(os.ReadFile(receipt))) == dir, "invalid_path_receipt")
	}
	next := userPath(raw, dir, add)
	if next == raw {
		if !add {
			check(os.Remove(receipt))
		}
		printJSON(obj{"changed": false})
		return
	}
	raw = next
	if kind == registry.SZ {
		check(k.SetStringValue("Path", raw))
	} else {
		check(k.SetExpandStringValue("Path", raw))
	}
	if add {
		check(os.WriteFile(receipt, []byte(dir), 0600))
	} else {
		check(os.Remove(receipt))
	}
	printJSON(obj{"changed": true, "restart_client": true})
}

func userPath(raw, dir string, add bool) string {
	if add {
		for _, p := range filepath.SplitList(raw) {
			if strings.EqualFold(filepath.Clean(p), dir) {
				return raw
			}
		}
		if raw == "" {
			return dir
		}
		return raw + ";" + dir
	}
	// Preserve empty entries, registry variables, spelling and quoting.
	fields := strings.Split(raw, ";")
	for i := len(fields) - 1; i >= 0; i-- {
		if fields[i] == dir {
			return strings.Join(append(fields[:i], fields[i+1:]...), ";")
		}
	}
	return raw
}

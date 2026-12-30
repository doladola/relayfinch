package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

const coreIdle = 10 * time.Minute
const coreProtocol = 1

func corePath(parts ...string) string {
	return filepath.Join(append([]string{root, "core"}, parts...)...)
}

func initCoreDir() {
	mkdir(root)
	private(root)
	mkdir(corePath())
	private(corePath())
}

// Locks are held by the kernel and released even on abrupt process exit.
// Never unlink a lock file: a waiter may already have opened it.
func coreLock(name string, timeout time.Duration) *os.File {
	path := corePath(name + ".lock")
	f := must(os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600))
	until := time.Now().Add(timeout)
	for {
		if takeCoreLock(f) == nil {
			return f
		}
		if !time.Now().Before(until) {
			f.Close()
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}
}
func coreGate() *os.File {
	f := coreLock("admission", 5*time.Second)
	require(f != nil, "core_busy_not_accepted")
	return f
}
func saveCore(path string, v any) {
	f := must(os.CreateTemp(filepath.Dir(path), ".pending-"))
	defer os.Remove(f.Name())
	defer f.Close()
	check(json.NewEncoder(f).Encode(v))
	check(f.Sync())
	check(f.Close())
	check(os.Rename(f.Name(), path))
}
func readCore(path string, v any) bool {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return false
	}
	require(err == nil && info.Mode().IsRegular() && info.Size() < 1<<20, "unsafe_core_state")
	checkOwner(path)
	check(json.Unmarshal(must(os.ReadFile(path)), v))
	return true
}

// Incomplete dispatches and uncertain tasks retain their active slot. Fail
// closed on an unknown schema, recovery journal or unreadable snapshot.
func coreActivity() (active int, known bool) {
	defer func() {
		if recover() != nil {
			known = false
		}
	}()
	conn := must(snapshotDB(root))
	if conn == nil {
		return 0, true
	}
	defer conn.Close()
	var version int
	check(conn.QueryRow("pragma user_version").Scan(&version))
	if version != 1 {
		return 0, false
	}
	check(conn.QueryRow("SELECT count(*) FROM tasks WHERE active IS NOT 0 OR json_extract(data,'$.State')='uncertain'").Scan(&active))
	return active, true
}
func coreIdleAt(since *time.Time, now time.Time, busy bool) bool {
	if busy {
		*since = time.Time{}
		return false
	}
	if since.IsZero() {
		*since = now
	}
	return now.Sub(*since) >= coreIdle
}

// A missing supervisor never proves the worker stopped. Reject new work
// until the original scope has reconciled the request and its side effects.
func dispatchReady() (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	conn := must(snapshotDB(root))
	if conn == nil {
		return true
	}
	defer conn.Close()
	var version int
	check(conn.QueryRow("pragma user_version").Scan(&version))
	if version != 1 {
		return false
	}
	rows := must(conn.Query("SELECT data FROM tasks WHERE active=1"))
	defer rows.Close()
	for rows.Next() {
		var raw string
		var t task
		check(rows.Scan(&raw))
		check(json.Unmarshal([]byte(raw), &t))
		if t.State == "uncertain" || t.PID <= 0 || t.Birth == "" || t.Birth == "unknown" || birth(t.PID) != t.Birth {
			return false
		}
	}
	return rows.Err() == nil
}

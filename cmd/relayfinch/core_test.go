package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func coreFixture(t *testing.T) {
	t.Helper()
	oldRoot, oldDir, oldExe, oldDB := root, workspace, exe, db
	t.Cleanup(func() { root, workspace, exe, db = oldRoot, oldDir, oldExe, oldDB })
	dir := t.TempDir()
	root = filepath.Join(dir, "state")
	workspace = filepath.Join(dir, "project")
	mkdir(workspace)
}
func TestCoreIdle(t *testing.T) {
	coreFixture(t)
	if coreStatus()["running"] != false || exists(root) {
		t.Fatal("cold status changed state")
	}
	initCoreDir()
	openDB()
	defer db.Close()
	s := coreService{stop: make(chan struct{})}
	now := time.Now()
	s.expire(now)
	s.expire(now.Add(599 * time.Second))
	select {
	case <-s.stop:
		t.Fatal("early timeout")
	default:
	}
	must(db.Exec(`INSERT INTO tasks(id,scope,active,data) VALUES ('x','another-session',1,'{"State":"running"}')`))
	s.expire(now.Add(coreIdle))
	if !s.since.IsZero() || s.handle(coreRequest{Action: "stop"}).Error != "core_not_idle" {
		t.Fatal("task in another scope ignored")
	}
	must(db.Exec(`UPDATE tasks SET data='{"State":"uncertain"}'`))
	if n, ok := coreActivity(); !ok || n != 1 {
		t.Fatal("uncertain task ignored")
	}
	must(db.Exec(`UPDATE tasks SET active=0,data='{"State":"completed"}'`))
	must(db.Exec("INSERT INTO events(id,task) VALUES('unread','x')"))
	s.expire(now.Add(coreIdle))
	s.handle(coreRequest{Action: "ping"})
	coreStatus()
	gate := coreGate()
	if coreLock("admission", 0) != nil {
		t.Fatal("duplicate lock")
	}
	s.expire(now.Add(2 * coreIdle))
	select {
	case <-s.stop:
		t.Fatal("dispatch race")
	default:
	}
	gate.Close()
	s.expire(now.Add(2 * coreIdle))
	select {
	case <-s.stop:
	default:
		t.Fatal("idle service retained by unread result")
	}
	must(db.Exec("pragma user_version=99"))
	if _, ok := coreActivity(); ok {
		t.Fatal("unknown ledger treated as idle")
	}
}

func TestCoreWire(t *testing.T) {
	coreFixture(t)
	l, ep := listenCore()
	defer l.Close()
	s := coreService{stop: make(chan struct{})}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			ep.receive(conn, s.handle)
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req := coreRequest{Action: "ping"}
	bad := ep
	bad.Token = "wrong"
	if _, err := bad.call(ctx, req); err == nil {
		t.Fatal("wrong client accepted")
	}
	other, fake := listenCore()
	other.Close()
	bad = ep
	bad.Certificate = fake.Certificate
	if _, err := bad.call(ctx, req); err == nil {
		t.Fatal("wrong server accepted")
	}
	if _, err := ep.call(ctx, coreRequest{Action: "run", Thread: "first", Workspace: workspace, Scope: "fake", Body: "{}"}); err == nil || err.Error() != "scope_mismatch" {
		t.Fatal(err)
	}
	if _, err := ep.call(ctx, req); err != nil {
		t.Fatal(err)
	}
	l.Close()
	<-done
	if exists(root) {
		t.Fatal("unauthorized request opened ledger")
	}
}

func fakeSlot(t *testing.T, n string) coreBuild {
	t.Helper()
	b := coreBuild{Archive: digest(n), Version: "1.0.0", Commit: strings.Repeat("1", 40)}
	check(os.MkdirAll(filepath.Dir(b.program()), 0700))
	check(os.WriteFile(b.program(), []byte(n), 0600))
	for _, name := range bundleResources {
		file := filepath.Join(resourceDir(b.program()), name)
		check(os.MkdirAll(filepath.Dir(file), 0700))
		check(os.WriteFile(file, []byte(n), 0600))
	}
	b.SHA256 = programHash(b.program())
	b.Resources = resourceHash(resourceDir(b.program()))
	return b
}

func TestCoreGrantContinuity(t *testing.T) {
	coreFixture(t)
	initCoreDir()
	first, second := fakeSlot(t, "one"), fakeSlot(t, "two")
	exe = first.program()
	program := filepath.Join(root, "codex")
	check(os.WriteFile(program, []byte("original"), 0600))
	g := projectGrant{Host: "host", User: "user", Revision: "r1", CLI: program, Directory: workspace, Permission: "read-only", Binary: exe, Build: projectBuild(program)}
	proof := verifyLegacy(g)
	if proof == "" {
		t.Fatal("legacy proof missing")
	}
	s := coreState{Active: second, Previous: first, Legacy: map[string]string{digest(g): proof}}
	if !managedGrant(g, s) {
		t.Fatal("valid grant invalidated")
	}
	g.Permission = "workspace-write"
	if managedGrant(g, s) {
		t.Fatal("expanded grant")
	}
	g.Permission = "read-only"
	g.HostCheck = hostCheck(g)
	s.Active, s.Previous = s.Previous, s.Active
	if !managedGrant(g, s) {
		t.Fatal("rollback invalidated grant")
	}
	check(os.WriteFile(program, []byte("changed"), 0600))
	if managedGrant(g, s) {
		t.Fatal("changed CLI accepted")
	}
	check(os.WriteFile(first.program(), []byte("tampered"), 0600))
	expectPanic(t, "core_digest_mismatch", func() { s.Active.verified() })
}

func TestCoreArchive(t *testing.T) {
	coreFixture(t)
	file := filepath.Join(workspace, "bundle.zip")
	f := must(os.Create(file))
	w := zip.NewWriter(f)
	entries := map[string]string{"BUILD.json": encode(obj{"commit": strings.Repeat("a", 40), "platform": runtime.GOOS + "-" + runtime.GOARCH, "version": "0.2.5", "kind": "cli"}), "relayfinch/bin/" + coreBinary(): "exe", "../escape": "bad"}
	for _, name := range bundleResources {
		entries["relayfinch/resources/"+name] = "resource"
	}
	for k, v := range entries {
		must(must(w.Create(k)).Write([]byte(v)))
	}
	check(w.Close())
	check(f.Close())
	sum := sha256.Sum256(must(os.ReadFile(file)))
	pin := hex.EncodeToString(sum[:])
	expectPanic(t, "core_archive_mismatch", func() { unpackCore(file, digest("wrong")) })
	b, files := unpackCore(file, pin)
	if b.Archive != pin || files["../escape"] != nil || len(files) != 6 || exists(root) {
		t.Fatal("unexpected extraction")
	}
}

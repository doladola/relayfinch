package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type coreBuild struct {
	Archive, Version, Commit, SHA256, Resources string
}

func coreBinary() string {
	if runtime.GOOS == "windows" {
		return "relayfinch.exe"
	}
	return "relayfinch"
}
func validHash(s string) bool {
	_, err := hex.DecodeString(s)
	return len(s) == 64 && err == nil && s == strings.ToLower(s)
}
func (b coreBuild) dir() string {
	require(validHash(b.Archive), "invalid_core_id")
	return corePath("versions", b.Archive)
}
func (b coreBuild) program() string { return filepath.Join(b.dir(), "bin", coreBinary()) }

var bundleResources = []string{"settings.yaml", "models.yaml", "tasks/explore.yaml", "tasks/develop.yaml"}

func resourceHash(dir string) string {
	sums := map[string]string{}
	for _, name := range bundleResources {
		path := filepath.Join(dir, name)
		require(must(os.Lstat(path)).Mode().IsRegular(), "invalid_core_resource")
		sums[name] = programHash(path)
	}
	require(len(must(filepath.Glob(filepath.Join(dir, "tasks", "*.yaml")))) == 2, "unexpected_core_task")
	return digest(sums)
}
func (b coreBuild) verified() string {
	file := b.program()
	for _, p := range []string{corePath(), corePath("versions"), b.dir(), filepath.Dir(file), resourceDir(file), filepath.Join(resourceDir(file), "tasks")} {
		require(must(os.Lstat(p)).IsDir(), "unsafe_core_path")
		checkOwner(p)
	}
	require(must(os.Lstat(file)).Mode().IsRegular() && programHash(file) == b.SHA256 && resourceHash(resourceDir(file)) == b.Resources, "core_digest_mismatch")
	return file
}

// Only consume the fixed CLI payload. Archive paths never become filesystem paths.
func unpackCore(path, pin string) (coreBuild, map[string][]byte) {
	require(validHash(pin), "expected_archive_sha256")
	f := must(os.Open(path))
	defer f.Close()
	const limit = 128 << 20
	require(must(f.Stat()).Mode().IsRegular(), "invalid_core_archive")
	raw := must(io.ReadAll(io.LimitReader(f, limit+1)))
	return decodeCore(raw, pin)
}

func decodeCore(raw []byte, pin string) (coreBuild, map[string][]byte) {
	const limit = 128 << 20
	require(len(raw) <= limit, "core_archive_too_large")
	sum := sha256.Sum256(raw)
	require(hex.EncodeToString(sum[:]) == pin, "core_archive_mismatch")
	files := map[string][]byte{}
	allowed := map[string]bool{"BUILD.json": true, "relayfinch/bin/" + coreBinary(): true}
	for _, name := range bundleResources {
		allowed["relayfinch/resources/"+name] = true
	}
	remaining := limit
	read := func(name string, r io.Reader) {
		name = strings.TrimPrefix(name, "./")
		if !allowed[name] {
			return
		}
		require(files[name] == nil, "duplicate_core_entry")
		data := must(io.ReadAll(io.LimitReader(r, int64(remaining)+1)))
		remaining -= len(data)
		require(len(data) > 0 && remaining >= 0, "invalid_core_payload")
		files[name] = data
	}
	if bytes.HasPrefix(raw, []byte("PK")) {
		z := must(zip.NewReader(bytes.NewReader(raw), int64(len(raw))))
		for _, entry := range z.File {
			if !entry.Mode().IsRegular() || !allowed[entry.Name] {
				continue
			}
			r := must(entry.Open())
			read(entry.Name, r)
			check(r.Close())
		}
	} else {
		gz := must(gzip.NewReader(bytes.NewReader(raw)))
		defer gz.Close()
		t := tar.NewReader(io.LimitReader(gz, 2*limit))
		for {
			h, err := t.Next()
			if err == io.EOF {
				break
			}
			check(err)
			if h.Typeflag == tar.TypeReg {
				read(h.Name, t)
			}
		}
	}
	require(len(files) == len(allowed), "incomplete_core_archive")
	var info struct{ Commit, Version, Platform, Kind string }
	check(json.Unmarshal(files["BUILD.json"], &info))
	require(info.Kind == "cli" && info.Platform == runtime.GOOS+"-"+runtime.GOARCH && info.Version != "" && len(info.Commit) == 40, "incompatible_core_archive")
	return coreBuild{Archive: pin, Commit: info.Commit, Version: info.Version}, files
}

type coreHello struct {
	Protocol int
	Version  string
	Build    buildIdentity
	Ledger   int
}

func (b coreBuild) checkCompatibility() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, b.verified(), "core-identify")
	hideWindow(cmd)
	cmd.Env = serviceEnv(workspace)
	cmd.Dir = corePath()
	var h coreHello
	check(json.Unmarshal(must(cmd.Output()), &h))
	require(h.Protocol == coreProtocol && h.Ledger == 1 && h.Version == b.Version && h.Build.Commit != nil && *h.Build.Commit == b.Commit && h.Build.Dirty != nil && !*h.Build.Dirty && h.Build.SHA256 != nil && *h.Build.SHA256 == b.SHA256, "incompatible_core_build")
}

func stageCore(b coreBuild, files map[string][]byte, protected ...string) coreBuild {
	versions := corePath("versions")
	mkdir(versions)
	keep := map[string]bool{}
	for _, id := range protected {
		keep[id] = true
	}
	require(!keep[b.Archive], "core_already_retained")
	// The update lock serializes staging. Only unreferenced version slots can
	// be reclaimed, including incomplete extractions after an interrupted write.
	for _, entry := range must(os.ReadDir(versions)) {
		require(validHash(entry.Name()) && entry.IsDir(), "unknown_core_slot")
		if keep[entry.Name()] {
			continue
		}
		var owner string
		require(readCore(filepath.Join(versions, entry.Name(), ".managed"), &owner) && owner == entry.Name(), "unmanaged_core_slot")
		check(os.RemoveAll(filepath.Join(versions, entry.Name())))
	}
	require(len(must(os.ReadDir(versions))) < 3, "no_free_core_slot")
	mkdir(b.dir())
	saveCore(filepath.Join(b.dir(), ".managed"), b.Archive)
	for name, data := range files {
		if name == "BUILD.json" {
			continue
		}
		target := filepath.Join(b.dir(), strings.TrimPrefix(name, "relayfinch/"))
		check(os.MkdirAll(filepath.Dir(target), 0700))
		check(os.WriteFile(target, data, 0700))
	}
	b.SHA256 = programHash(b.program())
	b.Resources = resourceHash(resourceDir(b.program()))
	b.checkCompatibility()
	return b
}

package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const manifest = ".relayfinch-version"

func treeVersion(dir string) string {
	files := map[string]string{}
	check(filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		require(entry.Type().IsRegular(), "unsafe_package")
		rel := must(filepath.Rel(dir, path))
		if rel != manifest {
			files[filepath.ToSlash(rel)] = digest(must(os.ReadFile(path)))
		}
		return nil
	}))
	return digest(files)
}

func verifyPackage(dir string) string {
	version := treeVersion(dir)
	require(version == string(must(os.ReadFile(filepath.Join(dir, manifest)))), "modified_installation")
	return version
}

func manage(cmd string) {
	home := configHome()
	openDB()
	defer db.Close()
	tx := must(db.Begin())
	defer tx.Rollback()
	var active int
	check(tx.QueryRow("select count(*) from tasks where active=1").Scan(&active))
	require(active == 0, "tasks_active")
	printJSON(changePackage(home, filepath.Dir(filepath.Dir(exe)), cmd))
}

func changePackage(home, src, cmd string) obj {
	skills := filepath.Join(home, "skills")
	check(os.MkdirAll(skills, 0700))
	target := filepath.Join(skills, "relayfinch")
	backups := filepath.Join(home, "relayfinch-backups")
	mkdir(backups)
	require(!sameDir(src, target), "run_from_distribution")
	if cmd == "install" {
		require(!exists(target), "already_installed")
	}
	old := ""
	if exists(target) {
		old = verifyPackage(target)
	} else {
		require(cmd == "install" || cmd == "rollback", "not_installed")
	}
	next := ""
	version := ""
	switch cmd {
	case "install", "upgrade":
		next = must(os.MkdirTemp(backups, "stage-"))
		defer os.RemoveAll(next)
		for _, folder := range []string{"resources", "references"} {
			dir := filepath.Join(src, folder)
			require(must(os.Lstat(dir)).IsDir(), "unsafe_package")
			check(os.CopyFS(filepath.Join(next, folder), os.DirFS(dir)))
		}
		mkdir(filepath.Join(next, "bin"))
		for _, rel := range []string{"SKILL.md", filepath.Join("bin", filepath.Base(exe))} {
			path := filepath.Join(src, rel)
			require(must(os.Lstat(path)).Mode().IsRegular(), "unsafe_package")
			check(os.WriteFile(filepath.Join(next, rel), must(os.ReadFile(path)), 0700))
		}
		version = treeVersion(next)
		check(os.WriteFile(filepath.Join(next, manifest), []byte(version), 0600))
	case "rollback":
		name := string(must(os.ReadFile(filepath.Join(backups, "previous"))))
		require(filepath.IsLocal(name) && filepath.Base(name) == name && strings.HasPrefix(name, "saved-"), "invalid_backup")
		next = filepath.Join(backups, name)
		version = verifyPackage(next)
	case "uninstall":
	default:
		panic("unknown_package_action")
	}
	if version == old {
		return obj{"unchanged": true, "version": old}
	}
	saved := ""
	if old != "" {
		saved = filepath.Join(backups, "saved-"+uid())
		check(os.Rename(target, saved))
		defer func() {
			if !exists(target) && cmd != "uninstall" {
				check(os.Rename(saved, target))
			}
		}()
		if err := os.WriteFile(filepath.Join(backups, "previous"), []byte(filepath.Base(saved)), 0600); err != nil {
			check(os.Rename(saved, target))
			check(err)
		}
	}
	if next != "" {
		check(os.Rename(next, target))
	}
	return obj{"ok": cmd, "path": target, "version": version, "backup": saved}
}

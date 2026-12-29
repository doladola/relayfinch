"""Exercise the bootstrap in disposable clones without an installed plugin."""
import hashlib
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

import dev


class BootstrapTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory(prefix="dev test ")
        self.addCleanup(tmp.cleanup)
        self.base = Path(tmp.name).resolve()

    def clone(self, name="main"):
        root = self.base / name
        dev.git(self.base, "init", "-b", "main", str(root))
        dev.git(root, "-c", "user.name=test", "-c", "user.email=test@example.invalid",
                "-c", "commit.gpgSign=false", "commit", "--allow-empty", "-m", "init")
        return root

    def test_linked_tree(self):
        root = self.clone()
        linked = self.base / "other"
        dev.git(root, "worktree", "add", "--detach", str(linked))
        before = set(self.base.iterdir())
        self.assertFalse(dev.inspect_layout(linked)["initialized"])
        self.assertEqual(set(self.base.iterdir()), before)
        first = dev.inspect_layout(linked, create=True)
        self.assertTrue(first["initialized"])
        self.assertEqual(first["main"], str(root))
        marker = self.base / "local/state/iterations/keep"
        marker.write_text("keep")
        self.assertEqual(first, dev.inspect_layout(root, create=True))
        self.assertEqual(marker.read_text(), "keep")
        self.assertEqual(dev.git(linked, "status", "--porcelain"), "")

    def test_native_identity(self):
        host, uid = dev.local_identity()
        self.assertTrue(host)
        self.assertRegex(uid, r"^S-1-" if sys.platform == "win32" else r"^\d+$")

    @patch("dev.local_identity", return_value=("host", "1000"))
    @patch("dev.current_thread", return_value="synthetic")
    def test_preflight(self, thread, identity):
        main = self.clone()
        tree = self.base / "custom tree"
        dev.git(main, "worktree", "add", "-b", "feat/7-topic", str(tree))
        command = [sys.executable, "-I", dev.__file__, "preflight", "7"]
        report = json.loads(subprocess.check_output(command, cwd=tree))
        self.assertEqual(Path(report["worktree"]), tree)
        self.assertEqual(subprocess.run(command, cwd=main, capture_output=True).returncode, 2)
        with self.assertRaises(ValueError):
            dev.preflight(main, 7)
        with self.assertRaises(ValueError):
            dev.preflight(tree, 8, event="start", reason="workspace")
        duplicate = self.base / "duplicate"
        dev.git(main, "worktree", "add", "--force", str(duplicate), "feat/7-topic")
        with self.assertRaises(ValueError):
            dev.preflight(tree, 7)
        dev.git(duplicate, "switch", "--detach")
        probe = self.base / "probe.json"
        for raw in ("broken", "[" * 2000, " " * 65537):
            probe.write_text(raw)
            self.assertEqual(dev.preflight(tree, 7, probe)["modes"], ["independent"])
        data = dict(host="host", uid="1000", workspace=str(tree), dispatch_tools=True,
                    key_present=True, socket_length_ok=True, cli_on_path=True,
                    self_check="passed", dispatch_enabled=True, paused=False,
                    project_permission="read-only")
        wire = json.dumps(["host", "1000", "synthetic", str(tree)], separators=(",", ":"),
                          ensure_ascii=False)
        data["scope"] = hashlib.sha256(wire.encode()).hexdigest()
        probe.write_text(json.dumps(data))
        self.assertEqual(dev.preflight(tree, 7, probe)["delegation"], "read-only")
        for other in (("foreign", "1000"), ("host", "1001")):
            identity.return_value = other
            self.assertEqual(dev.preflight(tree, 7, probe)["delegation"], "scope_mismatch")
        identity.return_value = ("host", "1000")
        identity.side_effect = OSError("identity unavailable")
        self.assertEqual(dev.preflight(tree, 7, probe)["modes"], ["independent"])
        identity.side_effect = None
        thread.return_value = None
        self.assertEqual(dev.preflight(tree, 7, probe)["modes"], ["independent"])
        with self.assertRaises(ValueError):
            dev.preflight(tree, 7, event="approved", reason="delegation")
        thread.return_value = "other"
        self.assertEqual(dev.preflight(tree, 7, probe)["delegation"], "scope_mismatch")
        thread.return_value = "synthetic"
        for change in (dict(paused=True), dict(dispatch_tools=False), dict(self_check="stale"),
                       dict(cli_on_path=False), dict(key_present=False), dict(socket_length_ok=False),
                       dict(dispatch_enabled=False), dict(workspace=str(main)), dict(project_permission="")):
            probe.write_text(json.dumps(data | change))
            self.assertEqual(dev.preflight(tree, 7, probe)["modes"], ["independent"])
        self.assertFalse((self.base / "local").exists())
        for event in ("approved", "blocked"):
            result = dev.preflight(tree, 7, event=event, reason="delegation")
            record = Path(result["record"]).read_text()
            self.assertNotIn("synthetic", record)
            self.assertEqual(json.loads(record)["event"], event)
            self.assertEqual(result["modes"], ["independent"])
        self.assertEqual(len(list((self.base / "local/state/iterations").iterdir())), 2)
        self.assertEqual(dev.git(tree, "status", "--porcelain"), "")

    def test_metrics_cli(self):
        main = self.clone()
        dev.git(main, "remote", "add", "origin", "https://github.com/example/test.git")
        tree = self.base / "custom tree"
        dev.git(main, "worktree", "add", "-b", "feat/7-topic", str(tree))
        iteration = "a" * 32
        directory = self.base / "local/state/iterations"
        command = [sys.executable, "-I", dev.__file__]
        query = command + ["metrics", "7", "--iteration-id", iteration]
        record = command + ["preflight", "7", "--reason", "delegation", "--event"]
        with patch.dict("os.environ", CODEX_THREAD_ID="synthetic"):
            subprocess.check_output(query, cwd=tree)
            for invalid in [
                ["finish"], ["start", "--iteration-id", "../bad"],
                ["usage", "--iteration-id", iteration, "--source", "codex", "--tokens", "-1"],
                ["usage", "--iteration-id", iteration, "--tokens", "2"],
                ["approved", "--iteration-id", iteration, "--tokens", "2"],
            ]:
                self.assertEqual(subprocess.run(record + invalid, cwd=tree, capture_output=True).returncode, 2)
            self.assertFalse(directory.exists())
            for event in [["start"], ["denied"], ["usage", "--source", "relayfinch", "--tokens", "12"], ["finish"]]:
                result = subprocess.check_output(record + event + ["--iteration-id", iteration], cwd=tree)
                self.assertTrue(json.loads(result)["recorded"])
        before = {p: p.read_bytes() for p in directory.iterdir()}
        self.assertEqual(len(before), 4)
        summary = json.loads(subprocess.check_output(query, cwd=tree))
        self.assertEqual(summary["issue"], 7)
        self.assertEqual(summary["events"]["denied"], 1)
        self.assertIsNotNone(summary["wall_seconds"])
        self.assertIsNone(summary["usage"]["codex"])
        self.assertEqual(summary["usage"]["relayfinch"], 12)
        self.assertEqual(before, {p: p.read_bytes() for p in directory.iterdir()})
        self.assertEqual(dev.git(tree, "status", "--porcelain"), "")

    def test_existing_clone_conflict(self):
        root = self.clone("RelayFinch")
        local = self.base / "RelayFinch-local"
        local.mkdir()
        (local / "logs").write_text("keep")
        with self.assertRaises(ValueError):
            dev.inspect_layout(root, create=True)
        self.assertFalse((self.base / "RelayFinch-worktrees").exists())
        self.assertFalse((local / "state").exists())
        self.assertEqual((local / "logs").read_text(), "keep")

    def test_redirected_directory(self):
        root = self.clone()
        link = self.base / "local"
        if sys.platform == "win32":
            subprocess.run(["cmd", "/c", "mklink", "/J", str(link), str(root)], check=True)
        else:
            link.symlink_to(root, target_is_directory=True)
        with self.assertRaises(ValueError):
            dev.inspect_layout(root, create=True)
        self.assertFalse((root / "state").exists())

    def test_outside_path(self):
        fake = self.base / "gh.exe"
        fake.touch()
        with patch("shutil.which", return_value=None), patch("dev.known_tools", return_value={"gh": fake}):
            report = dev.doctor()
            self.assertNotIn("gh", report["missing"])
            self.assertEqual(report["outside_path"], {"gh": str(fake)})

    def test_missing_tools(self):
        with patch("shutil.which", return_value=None), patch("dev.known_tools", return_value={}):
            self.assertEqual(dev.doctor()["missing"], list(dev.TOOLS))


class ReadinessTests(unittest.TestCase):
    def setUp(self):
        self.root = Path.cwd().resolve() / "synthetic-tree"
        self.thread = "synthetic"

    def probe(self, **changes):
        data = dict(
            host="host", uid="1000", workspace=str(self.root), version="test",
            dispatch_tools=True, key_present=True, socket_length_ok=True,
            cli_on_path=True, self_check="passed", dispatch_enabled=True,
            paused=False, project_permission="workspace-write",
            project_changed=False, project_configuration_blocked=False,
            workspace_active=0, workspace_write_active=0, scope_active=0,
        )
        data.update(changes)
        if "scope" not in changes:
            data["scope"] = dev._scope_digest(
                data["host"], data["uid"], self.thread, data["workspace"])
        return data

    def classify(self, data, thread=None, identity=("host", "1000"), identity_error=None):
        reader = lambda _: data
        with patch.dict(dev.RESUME, {"read": reader}):
            if identity_error is not None:
                with patch("dev.local_identity", side_effect=identity_error):
                    return dev._classify_probe("synthetic", thread or self.thread, self.root)
            with patch("dev.local_identity", return_value=identity):
                return dev._classify_probe("synthetic", thread or self.thread, self.root)

    def test_ready_probe_and_legacy_unknowns(self):
        code, readiness = self.classify(self.probe())
        self.assertEqual(code, "workspace-write")
        self.assertEqual(readiness["directory"], "ready")
        self.assertEqual(readiness["identity"], "ready")
        self.assertEqual(readiness["project"], "ready")
        self.assertEqual(readiness["conflict"], {"project_configuration": "none", "concurrency": "clear"})
        self.assertEqual(readiness["tools"]["dispatch"], "ready")
        self.assertEqual(readiness["unknown"], [])

        legacy = self.probe(project_permission="read-only")
        for key in ("project_changed", "project_configuration_blocked",
                    "workspace_active", "workspace_write_active", "scope_active"):
            legacy.pop(key)
        code, readiness = self.classify(legacy)
        self.assertEqual(code, "read-only")
        self.assertEqual(readiness["conflict"]["project_configuration"], "unknown")
        self.assertEqual(readiness["conflict"]["concurrency"], "unknown")
        self.assertIn("project_configuration_blocked", readiness["unknown"])
        self.assertIn("workspace_activity", readiness["unknown"])

    def test_directory_and_identity_diagnostics(self):
        other = self.root.parent / "other-tree"
        data = self.probe(workspace=str(other))
        code, readiness = self.classify(data)
        self.assertEqual(code, "scope_mismatch")
        self.assertEqual(readiness["directory"], "mismatch")
        self.assertEqual(readiness["identity"], "ready")

        code, readiness = self.classify(self.probe(), identity=("foreign", "1000"))
        self.assertEqual(code, "scope_mismatch")
        self.assertEqual(readiness["identity"], "mismatch")

        missing = self.probe()
        missing.pop("host")
        code, readiness = self.classify(missing)
        self.assertEqual(code, "identity_missing")
        self.assertIn("host", readiness["unknown"])

        code, readiness = self.classify(self.probe(), thread="other-session")
        self.assertEqual(code, "scope_mismatch")
        self.assertEqual(readiness["identity"], "mismatch")

        code, readiness = self.classify(self.probe(), identity_error=OSError("unavailable"))
        self.assertEqual(code, "invalid_probe")
        self.assertEqual(readiness["identity"], "unknown")
        self.assertIn("local_identity", readiness["unknown"])

    def test_project_change_pause_credentials_and_tools(self):
        code, readiness = self.classify(self.probe(project_changed=True, self_check="stale",
                                                   dispatch_enabled=False))
        self.assertEqual(code, "check_required")
        self.assertEqual(readiness["project"], "changed")
        self.assertEqual(readiness["self_check"], "stale")

        code, readiness = self.classify(self.probe(project_permission="", dispatch_enabled=False))
        self.assertEqual(code, "disabled")
        self.assertEqual(readiness["project"], "missing")

        code, readiness = self.classify(self.probe(paused=True, dispatch_enabled=False))
        self.assertEqual(code, "disabled")
        self.assertTrue(readiness["paused"])

        code, readiness = self.classify(self.probe(key_present=False, dispatch_enabled=False))
        self.assertEqual(code, "disabled")
        self.assertEqual(readiness["credentials"], "missing")

        code, readiness = self.classify(self.probe(dispatch_tools=False))
        self.assertEqual(code, "query_only")
        self.assertEqual(readiness["tools"]["dispatch"], "missing")

        code, readiness = self.classify(self.probe(cli_on_path=False, dispatch_enabled=False))
        self.assertEqual(code, "disabled")
        self.assertEqual(readiness["tools"]["codex"], "missing")

        code, readiness = self.classify(self.probe(socket_length_ok=False, dispatch_enabled=False))
        self.assertEqual(code, "disabled")
        self.assertEqual(readiness["tools"]["socket"], "too_long")

        malformed = self.probe(key_present="yes", paused="no", project_changed="maybe")
        code, readiness = self.classify(malformed)
        self.assertEqual(code, "disabled")
        for key in ("key_present", "paused", "project_changed"):
            self.assertIn(key, readiness["unknown"])

    def test_conflicts_distinguish_configuration_and_concurrency(self):
        code, readiness = self.classify(self.probe(project_configuration_blocked=True, dispatch_enabled=False))
        self.assertEqual(code, "disabled")
        self.assertEqual(readiness["conflict"]["project_configuration"], "blocked")
        self.assertEqual(readiness["conflict"]["concurrency"], "clear")

        code, readiness = self.classify(self.probe(workspace_active=2, workspace_write_active=1))
        self.assertEqual(code, "disabled")
        self.assertEqual(readiness["conflict"]["concurrency"], "write_busy")

        code, readiness = self.classify(self.probe(workspace_active=1, workspace_write_active=0))
        self.assertEqual(code, "disabled")
        self.assertEqual(readiness["conflict"]["concurrency"], "read_only_active")

        code, readiness = self.classify(self.probe(project_permission="read-only", workspace_active=1,
                                                   workspace_write_active=0))
        self.assertEqual(code, "read-only")
        self.assertEqual(readiness["conflict"]["concurrency"], "read_only_active")

        code, readiness = self.classify(self.probe(project_permission="read-only",
                                                   scope_active=1, workspace_active=1))
        self.assertEqual(code, "read-only")
        code, readiness = self.classify(self.probe(capacity_full=True))
        self.assertEqual(code, "disabled")
        self.assertEqual(readiness["conflict"]["concurrency"], "capacity_full")

        unknown = self.probe(project_permission="read-only")
        unknown.pop("workspace_active")
        unknown.pop("workspace_write_active")
        code, readiness = self.classify(unknown)
        self.assertEqual(code, "read-only")
        self.assertEqual(readiness["conflict"]["concurrency"], "unknown")
        self.assertIn("workspace_activity", readiness["unknown"])

    def test_offline_cache_and_worker_tool_readiness(self):
        fallback = self.root.parent / "fallback-cache"
        with patch.dict("os.environ", {"UV_CACHE_DIR": "relative-cache"}, clear=False):
            with patch("dev._usable_dir", side_effect=lambda path, root: fallback if path == fallback else None):
                self.assertEqual(dev._offline_state("UV_CACHE_DIR", fallback, self.root), "fallback")
            with patch("dev._usable_dir", return_value=None):
                self.assertEqual(dev._offline_state("UV_CACHE_DIR", fallback, self.root), "rejected")

        current = self.root.parent / "worker-cache"
        with patch.dict("os.environ", {"UV_CACHE_DIR": str(current)}, clear=False):
            with patch("dev._usable_dir", side_effect=lambda path, root: current if Path(path) == current else None):
                self.assertEqual(dev._offline_state("UV_CACHE_DIR", fallback, self.root), "ready")
            with patch("dev._usable_dir", return_value=None):
                self.assertEqual(dev._offline_state("UV_CACHE_DIR", fallback, self.root), "missing")

        with patch.dict("os.environ", {"UV_CACHE_DIR": str(self.root / "repo-cache")}, clear=False):
            with patch("dev._usable_dir", return_value=None):
                self.assertEqual(dev._offline_state("UV_CACHE_DIR", fallback, self.root), "rejected")

        with patch("dev._worker_tool", side_effect=lambda name, root: None if name == "uv" else self.root / name), \
             patch("dev._offline_state", side_effect=["ready", "fallback", "missing"]):
            report = dev.worker_readiness(self.root)
        self.assertEqual(report["tools"], {"go": "ready", "gofmt": "ready", "python": "ready", "uv": "missing"})
        self.assertEqual(report["offline"], {"go_modules": "ready", "uv_cache": "fallback", "uv_python": "missing"})

if __name__ == "__main__":
    unittest.main()

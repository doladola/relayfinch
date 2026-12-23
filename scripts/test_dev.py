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


if __name__ == "__main__":
    unittest.main()

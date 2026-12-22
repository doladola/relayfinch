"""Exercise the bootstrap in disposable clones without an installed plugin."""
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

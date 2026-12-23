import hashlib
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import desktop
import upgrade


class DesktopTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.folder = Path(temp.name)
        self.stable = dict(version="0.2.2", slot="old", ready=True, session=None, dispatch=False)
        self.pending = dict(self.stable, version="0.2.3", slot="new")
        for phase in ("baseline", "candidate", "restored"):
            self.write(phase)

    def write(self, phase, thread=None, host="test", **changes):
        pending = self.pending if phase == "candidate" else None
        thread = thread or phase
        workspace = str(Path.cwd().resolve())
        wire = json.dumps([host, "1", thread, workspace], ensure_ascii=False, separators=(",", ":"))
        for char in "&<>\u2028\u2029":
            wire = wire.replace(char, "\\u%04x" % ord(char))
        probe = dict(host=host, uid="1", workspace=workspace, dispatch_tools=False,
                     scope=hashlib.sha256(wire.encode()).hexdigest(),
                     version=(pending or self.stable)["version"], key_present=False,
                     dispatch_enabled=False)
        probe.update(changes)
        state = dict(stable=self.stable, pending=pending)
        for name, data in (("status", state), ("probe", probe)):
            (self.folder / f"{phase}-{name}.json").write_bytes(json.dumps(data).encode())
        (self.folder / f"{phase}-thread.txt").write_bytes(thread.encode())

    def check(self):
        desktop.verify(self.folder, "0.2.2", "0.2.3")

    def test_round_trip(self):
        self.check()

    def test_reject_unsafe_or_stale_probe(self):
        for change in (dict(thread="baseline"), dict(host="other"), dict(scope="stale"),
                       dict(version="0.2.3"), dict(key_present=True), dict(dispatch_tools=True),
                       dict(dispatch_enabled=True), dict(project_permission={})):
            with self.subTest(change=change), self.assertRaises(ValueError):
                self.write("restored", **change)
                self.check()

    def test_interrupted_or_promoted(self):
        self.pending["ready"] = False
        self.write("candidate")
        with self.assertRaises(ValueError):
            self.check()
        self.pending["ready"] = True
        self.write("candidate")
        self.stable["slot"] = "new"
        self.write("restored")
        with self.assertRaises(ValueError):
            self.check()


class CleanupTests(unittest.TestCase):
    def test_interrupted_exercise(self):
        cwd = Path.cwd()
        with patch.object(upgrade.subprocess, "check_output", return_value=b"{}"), \
                patch.object(upgrade, "extract_baseline") as extract, \
                patch.object(upgrade, "build", return_value=()), \
                patch.object(upgrade, "exercise", side_effect=KeyboardInterrupt), \
                patch.dict(os.environ, RF_TEST_SENTINEL="original"):
            with self.assertRaises(KeyboardInterrupt):
                upgrade.main(None)
            self.assertFalse(extract.call_args.args[0].exists())
            self.assertEqual(Path.cwd(), cwd)
            self.assertEqual(os.environ["RF_TEST_SENTINEL"], "original")

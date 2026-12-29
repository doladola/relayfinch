"""Exercise recovery without a real installation, ledger, network or model."""
import hashlib
import json
import os
from pathlib import Path
import shutil
import sqlite3
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

import recover as rf


class RecoveryTests(unittest.TestCase):
    def setUp(self):
        self.base = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        self.home = self.base / "codex"
        self.home.mkdir()
        self.enterContext(patch.dict(os.environ, HOME=str(self.base), USERPROFILE=str(self.base),
                                     CODEX_HOME=str(self.home), CODEX_THREAD_ID="first"))
        self.check = self.enterContext(patch.object(rf, "offline_check"))
        self.cli = self.enterContext(patch.object(rf, "codex", side_effect=self.plugin))
        self.manager = rf.Recovery()
        self.manager.root.mkdir()
        self.cache = self.home / "plugins/cache" / rf.MARKET / "relayfinch"
        self.new = self.market("0.2.4", True)
        self.old = self.market("0.2.3", False)
        self.fail = None

    def market(self, version, dispatch):
        root = self.base / version
        package = root / rf.PACKAGE

        def write(path, data):
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(json.dumps(data))

        write(root / ".agents/plugins/marketplace.json",
              dict(name=rf.MARKET, plugins=[dict(name="relayfinch", source=dict(
                  source="local", path="./plugins/relayfinch"))]))
        write(package / ".codex-plugin/plugin.json",
              dict(name="relayfinch", version=version, mcpServers="./.mcp.json"))
        write(package / ".mcp.json", dict(mcpServers=dict(relayfinch=dict(
            command=str(self.cache / version / rf.BINARY),
            args=["mcp", "--dispatch"] if dispatch else ["mcp"]))))
        write(package / rf.BINARY, version)
        return root

    def plugin(self, home, *args):
        config = home / "config.toml"
        if args[:2] == ("marketplace", "add"):
            self.source = Path(args[2])
            config.write_text(f"[marketplaces.relayfinch-local]\nsource_type='local'\nsource='{self.source}'\n")
        elif args == ("marketplace", "remove", rf.MARKET):
            config.unlink()
        elif args == ("remove", rf.PLUGIN):
            shutil.rmtree(self.cache)
            config.write_text(config.read_text().split("[plugins.")[0])
        else:
            self.assertEqual(args, ("add", rf.PLUGIN))
            if self.fail:
                error, self.fail = self.fail, None
                raise error
            package = self.source / rf.PACKAGE
            version = rf.read(package / ".codex-plugin/plugin.json")["version"]
            shutil.copytree(package, self.cache / version)
            with config.open("a") as stream:
                stream.write(f"[plugins.'{rf.PLUGIN}']\nenabled=true\n")
            return dict(version=version)

    def confirm(self, thread="second"):
        os.environ["CODEX_THREAD_ID"] = thread
        fields = ["host", "uid", thread, str(Path.cwd().resolve())]
        scope = hashlib.sha256(json.dumps(fields, separators=(",", ":")).encode()).hexdigest()
        self.manager.run("confirm", probe=dict(host="host", uid="uid", workspace=fields[-1],
                                               scope=scope, version="0.2.3", dispatch_tools=False))

    def baseline(self):
        self.manager.run("install", self.old)
        self.confirm()
        self.cli.reset_mock()

    def test_confirm_and_restore_corrupt_cache(self):
        self.manager.run("install", self.old)
        with self.assertRaises(ValueError):
            self.confirm("first")
        self.confirm()
        self.manager.run("install", self.new)
        (self.cache / "0.2.4" / rf.BINARY).write_bytes(b"broken")
        with self.assertRaises(ValueError):
            self.confirm("third")
        shutil.rmtree(self.old)
        self.manager.run("rollback")
        self.assertTrue((self.cache / "0.2.3" / rf.BINARY).exists())
        self.assertIsNone(self.manager.load()["pending"])

    def test_interrupt_and_independent_tool(self):
        self.baseline()
        self.fail = KeyboardInterrupt()
        with self.assertRaises(KeyboardInterrupt):
            self.manager.run("install", self.new)
        state = self.manager.load()
        self.assertFalse(state["pending"]["ready"])
        tool = self.manager.market(state["stable"]).parent / "recover.py"
        output = subprocess.check_output([sys.executable, "-I", tool, "status"], cwd=self.base)
        self.assertEqual(json.loads(output), state)
        rf.Recovery().run("rollback")
        self.assertIsNone(self.manager.load()["pending"])


    def test_failed_add_restores(self):
        self.baseline()
        self.fail = OSError("failed install")
        with self.assertRaises(OSError):
            self.manager.run("install", self.new)
        self.manager.installed(self.manager.load()["stable"])
        self.assertIsNone(self.manager.load()["pending"])

    def test_self_check_and_damaged_backup(self):
        self.baseline()
        self.check.side_effect = ValueError("self-check failed")
        with self.assertRaisesRegex(ValueError, "self-check"):
            self.manager.run("install", self.new)
        source = self.manager.market(self.manager.load()["stable"])
        (source / rf.PACKAGE / rf.BINARY).unlink()
        with self.assertRaisesRegex(ValueError, "Damaged"):
            self.manager.run("rollback")
        self.cli.assert_not_called()

    def test_active_busy_and_unknown_ledger(self):
        ledger = self.base / ".relayfinch/ledger.sqlite"
        ledger.parent.mkdir()
        db = sqlite3.connect(ledger)
        db.executescript("pragma user_version=1; create table tasks(active); insert into tasks values(1)")
        db.close()
        with self.assertRaisesRegex(ValueError, "Active"):
            self.manager.run("install", self.old)
        ledger.with_suffix(".sqlite-wal").touch()
        with self.assertRaisesRegex(ValueError, "busy"):
            self.manager.run("install", self.old)
        self.cli.assert_not_called()
        self.check.assert_not_called()

    def test_adopt_and_cancel(self):
        self.plugin(self.home, "marketplace", "add", str(self.old))
        self.plugin(self.home, "add", rf.PLUGIN)
        with self.assertRaises(ValueError):
            self.manager.run("install", self.new)
        self.manager.run("adopt", self.old)
        self.manager.run("rollback")
        self.cli.assert_not_called()

    def test_no_confirmation_wrong_home_and_status(self):
        result = subprocess.run([sys.executable, "-I", rf.__file__, "install", self.old],
                                capture_output=True)
        self.assertEqual(result.returncode, 2)
        (self.old / rf.PACKAGE / ".mcp.json").write_text('{"mcpServers":{"relayfinch":{"args":["mcp"],"command":"bad"}}}')
        with self.assertRaisesRegex(ValueError, "CODEX_HOME"):
            self.manager.run("install", self.old)
        self.assertFalse(self.manager.state.exists())
        self.assertFalse((self.base / ".relayfinch").exists())
        self.check.assert_not_called()
        self.cli.assert_not_called()


class StandaloneRecoveryTests(unittest.TestCase):
    def test_standalone_status_with_host_python(self):
        base = Path(tempfile.gettempdir()) / f"recover-standalone-{os.getpid()}-{os.urandom(4).hex()}"
        base.mkdir()
        self.addCleanup(shutil.rmtree, base, ignore_errors=True)
        host = Path(getattr(sys, "_base_executable", sys.executable))
        if not host.is_file():
            host = Path(sys.executable)
        standalone = base / "standalone"
        standalone.mkdir()
        script = standalone / "recover.py"
        shutil.copy2(Path(rf.__file__), script)
        isolated = base / "host-home"
        codex_home = isolated / ".codex"
        codex_home.mkdir(parents=True)
        keep = "SYSTEMROOT WINDIR COMSPEC PATHEXT PROGRAMFILES PROGRAMDATA LANG"
        env = {key: os.environ[key] for key in keep.split() if key in os.environ}
        env.update(HOME=str(isolated), USERPROFILE=str(isolated), CODEX_HOME=str(codex_home))
        result = subprocess.run(
            [str(host), "-I", "-S", "-B", str(script), "status"],
            cwd=standalone, env=env, capture_output=True, text=True, encoding="utf8",
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(json.loads(result.stdout), {"stable": None, "pending": None})

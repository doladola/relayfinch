"""Offline tests for the Windows installer using temporary homes and synthetic tools."""
from __future__ import annotations

import json
import os
import shutil
import subprocess
import sys
import tempfile
import unittest
import uuid
from pathlib import Path
from unittest.mock import patch

import recover
import windows_setup

SCRIPTS = Path(__file__).resolve().parent
REPO_ROOT = SCRIPTS.parent


@unittest.skipUnless(os.name == "nt", "Windows plugin installer")
class InstallerTestCase(unittest.TestCase):
    def setUp(self):
        self.base = Path(tempfile.gettempdir()).resolve() / f"rf-installer-{os.getpid()}-{uuid.uuid4().hex}"
        self.base.mkdir()
        self.addCleanup(shutil.rmtree, self.base, ignore_errors=True)
        self.user_home = self.base / "home"
        self.codex_home = self.user_home / ".codex"
        self.codex_home.mkdir(parents=True)
        (self.codex_home / "relayfinch-recovery").mkdir()
        self.workspace = self.base / "workspace"
        self.workspace.mkdir()
        original_cwd = Path.cwd()
        os.chdir(self.workspace)
        self.addCleanup(os.chdir, original_cwd)
        self.tool_dir = self.base / "tools"
        self.tool_dir.mkdir()
        self.codex = self.write_text(self.tool_dir / "codex.exe", b"fixture-codex")
        self.release = self.base / "release"

        keep = "SYSTEMROOT WINDIR COMSPEC PATHEXT PROGRAMFILES PROGRAMDATA TEMP TMP PROCESSOR_ARCHITECTURE"
        env = {name: os.environ[name] for name in keep.split() if name in os.environ}
        env.update(
            HOME=str(self.user_home),
            USERPROFILE=str(self.user_home),
            CODEX_HOME=str(self.codex_home),
            LOCALAPPDATA=str(self.user_home / "AppData" / "Local"),
            CODEX_THREAD_ID="install-session",
        )
        env["PATH"] = os.pathsep.join([str(self.tool_dir), env.get("PATH", "")])
        self.env = env
        self.enterContext(patch.dict(os.environ, self.env, clear=True))

    @staticmethod
    def write_text(path: Path, data: bytes | str) -> Path:
        path.parent.mkdir(parents=True, exist_ok=True)
        if isinstance(data, bytes):
            path.write_bytes(data)
        else:
            path.write_text(data, encoding="utf8")
        return path

    def make_release(self, version: str = "0.2.4", *, root: Path | None = None) -> Path:
        release = root or self.release
        if release.exists():
            shutil.rmtree(release)
        release.mkdir(parents=True)
        for name in ("windows_setup.py", "recover.py"):
            shutil.copy2(SCRIPTS / name, release / name)
        shutil.copy2(REPO_ROOT / "build_plugin.py", release / "build_plugin.py")
        market = release / "market"
        package = market / "plugins" / "relayfinch"
        self.write_text(
            market / ".agents/plugins/marketplace.json",
            json.dumps({
                "name": recover.MARKET,
                "plugins": [{
                    "name": "relayfinch",
                    "source": {"source": "local", "path": "./plugins/relayfinch"},
                }],
            }),
        )
        self.write_text(
            package / "plugin.json",
            json.dumps({
                "name": "relayfinch",
                "version": version,
                "description": "fixture",
                "extensions": {"com.openai": {}},
            }),
        )
        self.write_text(
            package / "mcp.json",
            json.dumps({
                "mcpServers": {
                    "relayfinch": {
                        "command": "./bin/relayfinch.exe",
                        "args": ["mcp"],
                    }
                }
            }),
        )
        self.write_text(package / recover.BINARY, f"relayfinch-{version}")
        digest = recover.fingerprint(market)
        self.write_text(
            release / "BUILD.json",
            json.dumps({"version": version, "market_digest": digest}),
        )
        return release

    def run_script(self, script: Path, *args: str, cwd: Path | None = None,
                   env: dict[str, str] | None = None, stdin: str | None = None) -> subprocess.CompletedProcess[str]:
        return subprocess.run(
            [sys.executable, "-I", "-B", str(script), *args],
            cwd=str(cwd or self.workspace),
            env=env or self.env,
            input=stdin,
            capture_output=True,
            text=True,
            encoding="utf8",
        )

    def custom_env(self, **updates: str) -> dict[str, str]:
        env = self.env.copy()
        env.update(updates)
        return env

    def test_status_release_layout_with_isolated_python(self):
        self.make_release("0.2.4")
        result = self.run_script(self.release / "windows_setup.py", "status")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn("Traceback", result.stderr)
        for expected in ("作用域", "当前（stable）", "待确认（pending）", "目标", "0.2.4", "下一步"):
            self.assertIn(expected, result.stdout)

    def test_status_reports_invalid_release_digest(self):
        self.make_release("0.2.4")
        manifest = self.release / "BUILD.json"
        data = json.loads(manifest.read_text(encoding="utf8"))
        data["market_digest"] = "0" * 64
        manifest.write_text(json.dumps(data), encoding="utf8")
        result = self.run_script(self.release / "windows_setup.py", "status")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("市场校验: 失败", result.stdout)
        self.assertIn("market_digest", result.stdout)

    def test_repo_dev_layout_imports_build_plugin_from_parent(self):
        result = self.run_script(SCRIPTS / "windows_setup.py", "status")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn("ModuleNotFoundError", result.stderr)
        self.assertIn("目标版本: 不可用", result.stdout)

    def test_codex_discovery_ignores_cwd_and_relative_path(self):
        self.write_text(self.workspace / "codex.exe", b"untrusted-cwd")
        env = self.custom_env(PATH=os.pathsep.join([".", str(self.workspace), str(self.tool_dir)]))
        found = windows_setup.resolve_codex(env=env, cwd=self.workspace)
        self.assertEqual(found, self.codex.resolve())

    def test_codex_conflict_requires_explicit_choice(self):
        other = self.base / "other-tools" / "codex.exe"
        self.write_text(other, b"fixture-other")
        env = self.custom_env(PATH=os.pathsep.join([str(self.tool_dir), str(other.parent)]))
        with self.assertRaises(windows_setup.SetupError) as caught:
            windows_setup.resolve_codex(env=env, cwd=self.workspace)
        self.assertIn("冲突", str(caught.exception))
        self.assertIn("--codex", str(caught.exception))
        self.assertEqual(windows_setup.resolve_codex(other, env=env, cwd=self.workspace), other.resolve())

    def test_explicit_codex_must_be_absolute_outside_cwd_and_usable(self):
        with self.assertRaises(windows_setup.SetupError) as relative:
            windows_setup.resolve_codex("codex.exe", env=self.env, cwd=self.workspace)
        self.assertIn("绝对路径", str(relative.exception))
        local = self.write_text(self.workspace / "codex.exe", b"local")
        with self.assertRaises(windows_setup.SetupError) as inside:
            windows_setup.resolve_codex(local, env=self.env, cwd=self.workspace)
        self.assertIn("当前工作区", str(inside.exception))
        empty = self.write_text(self.base / "empty" / "codex.exe", b"")
        with self.assertRaises(windows_setup.SetupError) as unusable:
            windows_setup.resolve_codex(empty, env=self.env, cwd=self.workspace)
        self.assertIn("不可用", str(unusable.exception))
        self.assertEqual(windows_setup.resolve_codex(self.codex, env=self.env, cwd=self.workspace), self.codex.resolve())


    def test_codex_environment_pins_cli_and_restores(self):
        self.write_text(self.workspace / "codex.exe", b"untrusted-cwd")
        other = self.write_text(self.base / "other-tools" / "codex.exe", b"other")
        env = self.custom_env(PATH=os.pathsep.join([str(self.workspace), str(other.parent)]))
        env.pop("NoDefaultCurrentDirectoryInExePath", None)
        with patch.dict(os.environ, env, clear=True):
            with windows_setup.codex_environment(self.codex):
                self.assertEqual(os.environ["NoDefaultCurrentDirectoryInExePath"], "1")
                self.assertEqual(Path(os.environ["PATH"].split(os.pathsep)[0]).resolve(), self.tool_dir.resolve())
                self.assertEqual(Path(shutil.which(windows_setup.CLI_NAME)).resolve(), self.codex.resolve())
            self.assertNotIn("NoDefaultCurrentDirectoryInExePath", os.environ)
            self.assertIn(str(self.workspace), os.environ["PATH"])

    def test_tampered_release_and_busy_ledger_refuse_before_switch(self):
        self.make_release("0.2.4")
        (self.release / "market" / recover.PACKAGE / recover.BINARY).write_bytes(b"tampered")
        with self.assertRaises(windows_setup.SetupError) as caught:
            windows_setup.run_install(codex_path=self.codex, root=self.release, dispatch=False)
        self.assertIn("校验失败", str(caught.exception))
        self.assertFalse((self.codex_home / "relayfinch-recovery" / "state.json").exists())

        self.make_release("0.2.4")
        ledger = self.user_home / ".relayfinch"
        ledger.mkdir()
        (ledger / "ledger.sqlite-wal").write_bytes(b"busy")
        with self.assertRaises(windows_setup.SetupError) as busy:
            windows_setup.run_install(codex_path=self.codex, root=self.release, dispatch=False)
        self.assertIn("占用", str(busy.exception))
        self.assertIn("不会自动关闭", str(busy.exception))
        self.assertFalse((self.codex_home / "relayfinch-recovery" / "state.json").exists())

    def test_pending_install_requires_confirm_or_rollback(self):
        self.make_release("0.2.4")
        manager = recover.Recovery()
        manager.save(None, {
            "version": "0.2.4", "dispatch": False, "ready": True,
            "slot": "slot", "tool": "tool", "digest": "digest",
        })
        with self.assertRaises(windows_setup.SetupError) as caught:
            windows_setup.run_install(codex_path=self.codex, root=self.release)
        self.assertIn("尚未确认", str(caught.exception))
        self.assertIn("rollback --yes", str(caught.exception))

    def test_desktop_without_path_and_missing_cli(self):
        store = self.user_home / "Microsoft/WindowsApps"
        self.write_text(store / "python.exe", b"placeholder")
        self.write_text(store / "codex.exe", b"placeholder")
        env = self.custom_env(PATH=str(store))
        with self.assertRaises(windows_setup.SetupError):
            windows_setup.resolve_codex(env=env)
        cli = Path(env["LOCALAPPDATA"]) / "OpenAI/Codex/bin/build/codex.exe"
        self.write_text(cli, b"desktop")
        self.assertEqual(windows_setup.resolve_codex(env=env), cli.resolve())
        with patch("subprocess.run", return_value=subprocess.CompletedProcess([], 0, b"wrong CLI")):
            with self.assertRaises(windows_setup.SetupError):
                windows_setup.check_cli(cli)

    def test_known_check_errors_hide_raw_output(self):
        for reason, expected in ((b"socket_path_too_long", "路径过长"), (b"missing_codex", "--codex")):
            error = subprocess.CalledProcessError(1, ["self-check"], output=reason + b" private")
            message = str(windows_setup.friendly_error(error))
            self.assertIn(expected, message)
            self.assertNotIn("private", message)

    def test_occupied_binary_blocks_before_switch(self):
        self.make_release()
        binary = self.codex_home / "plugins/cache" / recover.MARKET / "relayfinch/0.2.3" / recover.BINARY
        self.write_text(binary, b"original")
        with binary.open("rb"), patch.object(recover.Recovery, "run") as switch:
            # Simulate a Windows sharing violation only on the cached image.
            original = Path.open

            def locked(path, *args, **kwargs):
                if path == binary.resolve() and args == ("r+b",):
                    raise PermissionError()
                return original(path, *args, **kwargs)

            with patch.object(Path, "open", locked), self.assertRaisesRegex(windows_setup.SetupError, "占用"):
                windows_setup.run_install(root=self.release)
            switch.assert_not_called()
        self.assertEqual(binary.read_bytes(), b"original")

    def test_install_confirm_upgrade_interruption_and_rollback(self):
        import hashlib
        from test_recover import RecoveryTests

        self.make_release()
        self.cache = self.codex_home / "plugins/cache" / recover.MARKET / "relayfinch"
        self.fail = None
        other = self.write_text(self.codex_home / "plugins/cache/other/config", b"keep")
        self.enterContext(patch.object(windows_setup, "check_cli"))
        self.enterContext(patch.object(recover, "offline_check"))
        self.enterContext(patch.object(recover, "codex", side_effect=RecoveryTests.plugin.__get__(self)))
        manager = recover.Recovery()
        message = windows_setup.run_install(root=self.release, codex_path=self.codex)
        self.assertIn("RelayFinch.cmd", message)
        self.assertNotIn("python -", message)
        self.assertIsNone(manager.load()["stable"])
        workspace = str(Path.cwd().resolve())
        probe = dict(host="host", uid="uid", workspace=workspace, scope="bad",
                     version="0.2.4", dispatch_tools=False)
        os.environ["CODEX_THREAD_ID"] = "new"
        with self.assertRaises(ValueError):
            windows_setup.run_confirm(probe)
        fields = ["host", "uid", "new", workspace]
        wire = json.dumps(fields, ensure_ascii=False, separators=(",", ":")).replace("&", r"\u0026")
        probe["scope"] = hashlib.sha256(wire.encode()).hexdigest()
        result = self.run_script(self.release / "windows_setup.py", "confirm",
                                 env=self.custom_env(CODEX_THREAD_ID="new"), stdin=json.dumps(probe))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(manager.load()["stable"]["version"], "0.2.4")
        self.make_release("0.2.5")
        self.fail = KeyboardInterrupt()
        with self.assertRaises(KeyboardInterrupt):
            windows_setup.run_install(root=self.release, codex_path=self.codex, dispatch=True)
        self.assertFalse(manager.load()["pending"]["ready"])
        windows_setup.run_rollback(codex_path=self.codex)
        self.assertIsNone(manager.load()["pending"])
        manager.installed(manager.load()["stable"])
        windows_setup.run_install(root=self.release, codex_path=self.codex, dispatch=True)
        self.assertTrue(manager.load()["pending"]["dispatch"])
        windows_setup.run_rollback(codex_path=self.codex)
        self.assertEqual(other.read_bytes(), b"keep")
        manager.installed(manager.load()["stable"])

    def test_cli_requires_yes_and_menu_exits_without_changes(self):
        self.make_release("0.2.4")
        script = self.release / "windows_setup.py"
        for command in ("install", "rollback", "adopt"):
            result = self.run_script(script, command)
            self.assertEqual(result.returncode, 2, result.stderr)
            self.assertIn("--yes", result.stderr)
            self.assertFalse((self.codex_home / "relayfinch-recovery" / "state.json").exists())
        menu = self.run_script(script, stdin="0\n")
        self.assertEqual(menu.returncode, 0, menu.stderr)
        for text in ("请选择操作", "安装当前发布包", "回滚到稳定版本", "接管现有本地安装", "退出"):
            self.assertIn(text, menu.stdout)
        self.assertFalse((self.codex_home / "relayfinch-recovery" / "state.json").exists())


if __name__ == "__main__":
    unittest.main()

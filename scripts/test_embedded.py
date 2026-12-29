"""Offline tests for embedded Python packaging and Windows CI wiring."""
from __future__ import annotations

import hashlib
import io
import os
from pathlib import Path
import secrets
import shutil
import subprocess
import tempfile
import unittest
from unittest.mock import MagicMock, patch
import zipfile

import ci
import embedded
import package_release

SCRIPTS = Path(__file__).resolve().parent
OFFICIAL_SHA256 = "52b9775fe08eb7344068fb2ea161482cd78fdccbbe921603271cd60aaaec5964"


def tempdir(case):
    path = Path(tempfile.gettempdir()) / f"rf-embedded-{os.getpid()}-{secrets.token_hex(8)}"
    path.mkdir()
    case.addCleanup(shutil.rmtree, path, ignore_errors=True)
    return path


def make_archive(path, files):
    with zipfile.ZipFile(path, "w", zipfile.ZIP_DEFLATED) as archive:
        for name, data in files.items():
            archive.writestr(name, data)
    return path


def inventory(root):
    return {path.relative_to(root).as_posix(): path.read_bytes()
            for path in root.rglob("*") if path.is_file()}


def sha256(data):
    return hashlib.sha256(data).hexdigest()


def response(data):
    handle = MagicMock()
    handle.__enter__.return_value = io.BytesIO(data)
    handle.__exit__.return_value = False
    return handle


class EmbeddedRuntimeTests(unittest.TestCase):
    def test_pinned_archive_source_and_digest(self):
        self.assertEqual(embedded.ARCHIVE_NAME, "python-3.14.11-embed-amd64.zip")
        self.assertEqual(
            embedded.URL,
            "https://www.python.org/ftp/python/3.14.11/python-3.14.11-embed-amd64.zip",
        )
        self.assertEqual(embedded.SHA256, OFFICIAL_SHA256)
        self.assertRegex(embedded.SHA256, r"^[0-9a-f]{64}$")

    def test_verify_rejects_missing_and_tampered_archives(self):
        base = tempdir(self)
        path = base / embedded.ARCHIVE_NAME
        with self.assertRaises(SystemExit):
            embedded.verify(path)
        payload = b"official fixture bytes"
        path.write_bytes(payload)
        with self.assertRaises(SystemExit):
            embedded.verify(path)
        with patch.object(embedded, "SHA256", sha256(payload)):
            self.assertEqual(embedded.verify(path), path)

    def test_download_uses_pinned_url_and_removes_unverified_file(self):
        payload = b"download fixture"
        base = tempdir(self)
        destination = base / embedded.ARCHIVE_NAME
        with patch.object(
            embedded.urllib.request, "urlopen", return_value=response(payload)
        ) as fetch, patch.object(embedded, "SHA256", sha256(payload)):
            self.assertEqual(embedded.download(destination), destination)
        fetch.assert_called_once_with(embedded.URL, timeout=120)
        self.assertEqual(destination.read_bytes(), payload)

        rejected = base / ("bad-" + embedded.ARCHIVE_NAME)
        with patch.object(
            embedded.urllib.request, "urlopen", return_value=response(b"tampered")
        ):
            with self.assertRaises(SystemExit):
                embedded.download(rejected)
        self.assertFalse(rejected.exists())

    def test_unpack_preserves_every_archive_file(self):
        files = {
            "python.exe": b"fixture-python",
            "python314.dll": b"fixture-dll",
            "python314._pth": b"python314.zip\n.\n",
            "LICENSE.txt": b"Python license fixture",
            "Lib/site.py": b"# fixture site\n",
        }
        base = tempdir(self)
        runtime_zip = make_archive(base / "runtime.zip", files)
        destination = base / "runtime"
        with patch.object(embedded, "SHA256", sha256(runtime_zip.read_bytes())):
            self.assertEqual(embedded.unpack(runtime_zip, destination), destination)
        self.assertEqual(inventory(destination), files)

    def test_unpack_rechecks_digest_and_runtime_executable(self):
        base = tempdir(self)
        incomplete = make_archive(base / "incomplete.zip", {"LICENSE.txt": b"license"})
        destination = base / "runtime"
        with patch.object(embedded, "SHA256", sha256(incomplete.read_bytes())):
            with self.assertRaises(SystemExit):
                embedded.unpack(incomplete, destination)
        self.assertFalse(destination.exists())

        corrupt = base / "corrupt.zip"
        corrupt.write_bytes(b"not a zip")
        destination = base / "runtime-bad"
        with patch.object(embedded, "SHA256", sha256(corrupt.read_bytes())):
            with self.assertRaises(SystemExit):
                embedded.unpack(corrupt, destination)
        self.assertFalse(destination.exists())

        valid = make_archive(base / "valid.zip", {"python.exe": b"python"})
        with self.assertRaises(SystemExit):
            embedded.unpack(valid, destination)

    def test_unpack_rejects_path_traversal(self):
        base = tempdir(self)
        unsafe = make_archive(base / "unsafe.zip", {
            "python.exe": b"python",
            "../escape.txt": b"escape",
        })
        destination = base / "runtime"
        with patch.object(embedded, "SHA256", sha256(unsafe.read_bytes())):
            with self.assertRaises(SystemExit):
                embedded.unpack(unsafe, destination)
        self.assertFalse(destination.exists())
        self.assertFalse((base / "escape.txt").exists())


class LauncherTests(unittest.TestCase):
    def test_cmd_launcher_contract(self):
        raw = (SCRIPTS / "RelayFinch.cmd").read_bytes()
        self.assertFalse(raw.startswith(b"\xef\xbb\xbf"))
        text = raw.decode("ascii")
        lines = text.splitlines()
        launcher = '"%~dp0runtime\\python.exe" -I -B "%~dp0windows_setup.py" %*'
        self.assertEqual(lines.count(launcher), 1)
        self.assertEqual(lines.count('set "exit_code=%ERRORLEVEL%"'), 1)
        self.assertEqual(lines.count('if "%~1"=="" pause'), 1)
        self.assertEqual(lines.count('exit /b %exit_code%'), 1)
        lowered = text.lower()
        for forbidden in ("set-executionpolicy", "powershell", "pushd", "where ", "py.exe"):
            self.assertNotIn(forbidden, lowered)
        self.assertFalse(any(line.strip().lower().startswith("cd ") for line in lines))

    @unittest.skipUnless(os.name == "nt", "Windows cmd.exe batch contract")
    def test_cmd_call_preserves_exit_code_and_cwd_for_lf_batch(self):
        base = tempdir(self)
        work = base / "work"
        work.mkdir()
        script = base / "probe.cmd"
        output = base / "out.txt"
        script.write_bytes(b'@echo off\nsetlocal\n> "%~1" echo %CD%\nexit /b 7\n')
        result = subprocess.run(
            [os.environ.get("COMSPEC", "cmd.exe"), "/d", "/c", "call", str(script), str(output)],
            cwd=work,
            check=False,
        )
        self.assertEqual(result.returncode, 7)
        self.assertEqual(Path(output.read_text(encoding="utf8").strip()).resolve(), work.resolve())


class CiAndPackagingTests(unittest.TestCase):
    def test_runtime_archive_is_sibling_of_codex_archive(self):
        archive = Path(tempfile.gettempdir()) / "rf-ci-series" / "codex.tgz"
        self.assertEqual(ci.runtime_archive(archive), archive.parent / embedded.ARCHIVE_NAME)

    def test_prepare_downloads_runtime_next_to_codex_archive(self):
        payload = b"codex fixture"
        base = tempdir(self)
        archive = base / "codex.tgz"
        with patch.object(ci.subprocess, "run") as go, patch.object(
            ci.urllib.request, "urlopen", return_value=response(payload)
        ), patch.object(ci, "verify") as verify, patch.object(
            ci.sys, "platform", "win32"
        ), patch.object(ci.embedded, "download") as download:
            ci.prepare(archive)
        go.assert_called_once_with(["go", "mod", "download"], cwd=ci.ROOT, check=True)
        verify.assert_called_once()
        download.assert_called_once_with(archive.parent / embedded.ARCHIVE_NAME)
        self.assertEqual(archive.read_bytes(), payload)

    def test_windows_sources_include_installer_without_changing_linux(self):
        self.assertEqual(
            package_release.source_inputs("linux"),
            ["go.mod", "go.sum", "version.go", "cmd", "plugin", "resources", "build_plugin.py",
             "LICENSE", "docs/user"],
        )
        windows = package_release.source_inputs("windows")
        for name in ("scripts/RelayFinch.cmd", "scripts/windows_setup.py", "scripts/recover.py"):
            self.assertIn(name, windows)

    def test_windows_packaging_rejects_missing_or_corrupt_runtime(self):
        base = tempdir(self)
        output = base / "verified"
        with patch.object(package_release, "SYSTEM", "windows"):
            with self.assertRaises(SystemExit):
                package_release.package(base / "tmp", output)
            corrupt = base / "runtime.zip"
            corrupt.write_bytes(b"corrupt")
            with self.assertRaises(SystemExit):
                package_release.package(base / "tmp", output, corrupt)
        self.assertFalse(output.exists())

    def test_windows_ci_extracts_package_and_uses_isolated_home(self):
        base = tempdir(self).resolve()
        verified = base / "verified"
        verified.mkdir()
        plugin = verified / "relayfinch-1.2.3-windows-amd64-plugin.zip"
        make_archive(plugin, {
            "RelayFinch.cmd": b"@echo off\n",
            "runtime/python.exe": b"MZ-fixture",
        })
        home = base / "outer"
        home.mkdir()
        codex = base / "tools" / "codex.exe"
        codex.parent.mkdir()
        codex.write_bytes(b"fixture-codex")
        env = {
            "PATH": str(codex.parent) + os.pathsep + "C:\\Windows\\System32",
            "COMSPEC": "C:\\Windows\\System32\\cmd.exe",
            "SYSTEMROOT": "C:\\Windows",
            "GOCACHE": str(home / "build"),
        }
        with patch.object(ci.subprocess, "run") as run:
            ci.verify_windows_package(verified, home, codex, env)

        self.assertEqual(run.call_count, 3)
        script = home / "w" / "release" / "RelayFinch.cmd"
        install_home = home / "w" / "h"
        self.assertTrue(script.is_file())
        expected_args = [
            ["status", "--codex", str(codex.resolve())],
            ["install", "--yes", "--codex", str(codex.resolve())],
            ["rollback", "--yes", "--codex", str(codex.resolve())],
        ]
        for call, args in zip(run.call_args_list, expected_args):
            self.assertEqual(
                call.args[0],
                [env["COMSPEC"], "/d", "/c", "call", str(script), *args],
            )
            kwargs = call.kwargs
            self.assertTrue(kwargs["check"])
            self.assertEqual(kwargs["cwd"], install_home)
            isolated = kwargs["env"]
            self.assertEqual(isolated["HOME"], str(install_home))
            self.assertEqual(isolated["USERPROFILE"], str(install_home))
            self.assertEqual(isolated["CODEX_HOME"], str(install_home / ".codex"))
            self.assertEqual(isolated["TEMP"], str(install_home / "tmp"))
            self.assertEqual(isolated["TMP"], str(install_home / "tmp"))
            self.assertEqual(isolated["TMPDIR"], str(install_home / "tmp"))
            self.assertEqual(isolated["NoDefaultCurrentDirectoryInExePath"], "1")
            self.assertNotIn(str(codex.parent), isolated["PATH"])
            self.assertNotIn("python", isolated["PATH"].lower())
            self.assertTrue(install_home.is_relative_to(home))


if __name__ == "__main__":
    unittest.main()

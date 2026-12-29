"""Exercise the Worker test entry with synthetic offline tools."""

import os
from pathlib import Path
import secrets
import shutil
import subprocess
import sys
import tempfile
import unittest

SCRIPT = Path(__file__).with_name("worker-test.ps1")

PROBE_SOURCE = r"""
using System;
using System.Diagnostics;
using System.IO;
using System.Text;

class WorkerProbe
{
    static int Main(string[] args)
    {
        string log = Environment.GetEnvironmentVariable("WORKER_TEST_LOG");
        if (log != null)
        {
            StringBuilder text = new StringBuilder();
            text.Append("exe=").Append(Process.GetCurrentProcess().MainModule.FileName).Append('\n');
            foreach (string arg in args)
            {
                text.Append("arg=").Append(arg.Length).Append(':').Append(arg).Append('\n');
            }
            string[] names = {
                "PATH", "APPDATA", "GOPROXY", "GOTOOLCHAIN", "GONOPROXY", "GOENV", "GOWORK",
                "GOMODCACHE", "GOCACHE", "TEMP", "TMP", "TMPDIR", "GOTMPDIR",
                "UV_OFFLINE", "UV_NO_CONFIG", "UV_PYTHON_DOWNLOADS", "UV_CACHE_DIR", "UV_PYTHON_INSTALL_DIR"
            };
            foreach (string name in names)
            {
                text.Append("env:").Append(name).Append('=')
                    .Append(Environment.GetEnvironmentVariable(name) ?? "<unset>").Append('\n');
            }
            File.WriteAllText(log, text.ToString(), new UTF8Encoding(false));
        }
        string output = Environment.GetEnvironmentVariable("WORKER_TEST_OUTPUT");
        if (output != null) Console.Out.Write(output);
        string error = Environment.GetEnvironmentVariable("WORKER_TEST_ERROR");
        if (error != null) Console.Error.Write(error);
        string exit = Environment.GetEnvironmentVariable("WORKER_TEST_EXIT");
        int code;
        if (exit != null && int.TryParse(exit, out code)) return code;
        return 0;
    }
}
"""


def find_pwsh():
    found = shutil.which("pwsh")
    if found:
        return Path(found)
    for variable in ("ProgramFiles", "ProgramW6432"):
        root = os.environ.get(variable)
        if root:
            candidate = Path(root) / "PowerShell" / "7" / "pwsh.exe"
            if candidate.is_file():
                return candidate
    return None


def worker_tempdir(prefix):
    path = Path(tempfile.gettempdir()) / f"{prefix}{secrets.token_hex(8)}"
    path.mkdir()
    return path


def find_csc():
    root = Path(os.environ.get("SystemRoot", r"C:\Windows"))
    for relative in (
        "Microsoft.NET/Framework64/v4.0.30319/csc.exe",
        "Microsoft.NET/Framework/v4.0.30319/csc.exe",
    ):
        candidate = root / relative
        if candidate.is_file():
            return candidate
    return None


@unittest.skipUnless(sys.platform == "win32", "Windows PowerShell Worker entry")
class WorkerToolsTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.pwsh = find_pwsh()
        cls.csc = find_csc()
        if not cls.pwsh or not cls.csc:
            raise unittest.SkipTest("PowerShell 7 and .NET Framework csc are required")
        cls.compiler_tmp = worker_tempdir("worker-tools-compiler-")
        cls.addClassCleanup(shutil.rmtree, cls.compiler_tmp, ignore_errors=True)
        root = cls.compiler_tmp
        source = root / "probe.cs"
        source.write_text(PROBE_SOURCE, encoding="utf-8")
        cls.probe = root / "probe.exe"
        compile_result = subprocess.run(
            [str(cls.csc), "/nologo", "/target:exe", f"/out:{cls.probe}", str(source)],
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
        )
        if compile_result.returncode:
            raise RuntimeError(compile_result.stdout + compile_result.stderr)

    def setUp(self):
        self.base = worker_tempdir("worker-tools-fixture-")
        self.addCleanup(shutil.rmtree, self.base, ignore_errors=True)
        self.repo = self.base / "repo"
        (self.repo / "scripts").mkdir(parents=True)
        shutil.copy2(SCRIPT, self.repo / "scripts" / "worker-test.ps1")
        self.empty = self.base / "empty"
        self.empty.mkdir()
        self.home = self.base / "home"
        self.home.mkdir()
        self.appdata = self.base / "appdata"
        self.appdata.mkdir()
        self.local = self.base / "local"
        self.local.mkdir()
        self.temp = self.base / "temp"
        self.temp.mkdir()
        self.calls = 0

    def base_env(self):
        required = ("SystemRoot", "WINDIR", "COMSPEC", "ProgramFiles", "ProgramData", "PATHEXT")
        env = {key: os.environ[key] for key in required if key in os.environ}
        env.update(
            PATH=str(self.empty),
            USERPROFILE=str(self.home),
            APPDATA=str(self.appdata),
            LOCALAPPDATA=str(self.local),
            TEMP=str(self.temp),
            TMP=str(self.temp),
            TMPDIR=str(self.temp),
        )
        return env

    def install_probe(self, path):
        path.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(self.probe, path)
        return path

    def run_wrapper(self, *arguments, extra_env=None):
        self.calls += 1
        log = self.base / f"probe-{self.calls}.log"
        env = self.base_env()
        env["WORKER_TEST_LOG"] = str(log)
        if extra_env:
            for key, value in extra_env.items():
                if value is None:
                    env.pop(key, None)
                else:
                    env[key] = str(value)
        command = [
            str(self.pwsh), "-NoProfile", "-File",
            str(self.repo / "scripts" / "worker-test.ps1"), *arguments,
        ]
        result = subprocess.run(
            command, cwd=self.repo, env=env, capture_output=True, text=True,
            encoding="utf-8", errors="replace",
        )
        return result, log

    def read_probe(self, log):
        self.assertTrue(log.is_file(), "probe did not run")
        data = {"args": [], "env": {}}
        for line in log.read_text(encoding="utf-8").splitlines():
            key, value = line.split("=", 1)
            if key == "arg":
                length, text = value.split(":", 1)
                self.assertEqual(int(length), len(text))
                data["args"].append(text)
            elif key == "exe":
                data["exe"] = value
            elif key.startswith("env:"):
                data["env"][key[4:]] = value
        return data

    def assert_same_path(self, actual, expected):
        # Windows runners may expose TEMP via an 8.3 alias while the
        # native process reports its long path. Scratch leaves may not exist.
        self.assertEqual(Path(actual).resolve(), Path(expected).resolve())

    def test_stripped_path_finds_known_tools(self):
        go = self.install_probe(self.home / ".relayfinch-dev/go/bin/go.exe")
        gofmt = self.install_probe(self.home / ".relayfinch-dev/go/bin/gofmt.exe")
        modules = self.home / ".relayfinch-dev/modules"
        modules.mkdir(parents=True)
        python = self.install_probe(
            self.appdata / "uv/python/cpython-3.12.12-windows-x86_64-none/python.exe")
        uv = self.install_probe(self.home / ".local/bin/uv.exe")
        uv_cache = self.home / ".relayfinch-dev/uv-cache"
        uv_cache.mkdir(parents=True)

        result, log = self.run_wrapper("go", "test", "-count=1", "./cmd/relayfinch")
        self.assertEqual(result.returncode, 0, result.stderr)
        data = self.read_probe(log)
        self.assert_same_path(data["exe"], go)
        self.assert_same_path(Path(data["env"]["APPDATA"]).parent, self.temp)
        self.assertEqual(data["args"], ["test", "-count=1", "./cmd/relayfinch"])
        self.assertEqual(data["env"]["GOPROXY"], "off")
        self.assertEqual(data["env"]["GOTOOLCHAIN"], "local")
        self.assertEqual(data["env"]["GONOPROXY"], "none")
        self.assertEqual(data["env"]["GOENV"], "off")
        self.assertEqual(data["env"]["GOWORK"], "off")
        self.assert_same_path(data["env"]["GOMODCACHE"], modules)

        result, log = self.run_wrapper("gofmt", "-l", "cmd/relayfinch/progress.go")
        self.assertEqual(result.returncode, 0, result.stderr)
        data = self.read_probe(log)
        self.assert_same_path(data["exe"], gofmt)
        self.assertEqual(data["args"], ["-l", "cmd/relayfinch/progress.go"])

        result, log = self.run_wrapper(
            "python", "-m", "unittest", "discover", "-s", "scripts",
            "-p", "test_worker_tools.py")
        self.assertEqual(result.returncode, 0, result.stderr)
        data = self.read_probe(log)
        self.assert_same_path(data["exe"], python)
        self.assertEqual(data["args"], [
            "-I", "-B", "-m", "unittest", "discover", "-s", "scripts",
            "-p", "test_worker_tools.py",
        ])

        result, log = self.run_wrapper("uv", "run", "--offline", "support test")
        self.assertEqual(result.returncode, 0, result.stderr)
        data = self.read_probe(log)
        self.assert_same_path(data["exe"], uv)
        self.assertEqual(data["args"], ["run", "--offline", "support test"])
        self.assertEqual(data["env"]["UV_NO_CONFIG"], "1")
        self.assertEqual(data["env"]["UV_OFFLINE"], "1")
        self.assertEqual(data["env"]["UV_PYTHON_DOWNLOADS"], "never")
        self.assert_same_path(data["env"]["UV_CACHE_DIR"], uv_cache)
        self.assert_same_path(data["env"]["UV_PYTHON_INSTALL_DIR"], self.appdata / "uv/python")

    def test_uv_rejects_repository_and_relative_caches(self):
        uv = self.install_probe(self.home / ".local/bin/uv.exe")
        repo_cache = self.repo / "uv-cache"
        repo_python = self.repo / "uv-python"
        repo_cache.mkdir()
        repo_python.mkdir()
        result, log = self.run_wrapper(
            "uv", "sync",
            extra_env={"UV_CACHE_DIR": str(repo_cache),
                       "UV_PYTHON_INSTALL_DIR": str(repo_python)},
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        data = self.read_probe(log)
        self.assert_same_path(data["exe"], uv)
        self.assertEqual(data["env"]["UV_CACHE_DIR"], "<unset>")
        self.assertEqual(data["env"]["UV_PYTHON_INSTALL_DIR"], "<unset>")

        result, log = self.run_wrapper(
            "uv", "sync",
            extra_env={"UV_CACHE_DIR": "relative-cache",
                       "UV_PYTHON_INSTALL_DIR": "relative-python"},
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        data = self.read_probe(log)
        self.assertEqual(data["env"]["UV_CACHE_DIR"], "<unset>")
        self.assertEqual(data["env"]["UV_PYTHON_INSTALL_DIR"], "<unset>")

        fallback_cache = self.home / ".relayfinch-dev/uv-cache"
        fallback_python = self.appdata / "uv/python"
        fallback_cache.mkdir(parents=True)
        fallback_python.mkdir(parents=True)
        result, log = self.run_wrapper(
            "uv", "sync",
            extra_env={"UV_CACHE_DIR": str(repo_cache),
                       "UV_PYTHON_INSTALL_DIR": str(repo_python)},
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        data = self.read_probe(log)
        self.assert_same_path(data["env"]["UV_CACHE_DIR"], fallback_cache)
        self.assert_same_path(data["env"]["UV_PYTHON_INSTALL_DIR"], fallback_python)

        worker_cache = self.base / "worker-uv-cache"
        worker_python = self.base / "worker-uv-python"
        worker_cache.mkdir()
        worker_python.mkdir()
        result, log = self.run_wrapper(
            "uv", "sync",
            extra_env={"UV_CACHE_DIR": str(worker_cache),
                       "UV_PYTHON_INSTALL_DIR": str(worker_python)},
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        data = self.read_probe(log)
        self.assert_same_path(data["env"]["UV_CACHE_DIR"], worker_cache)
        self.assert_same_path(data["env"]["UV_PYTHON_INSTALL_DIR"], worker_python)

    def test_uv_uses_cargo_fallback_and_path_preference(self):
        cargo_uv = self.install_probe(self.home / ".cargo/bin/uv.exe")
        result, log = self.run_wrapper("uv", "--version")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assert_same_path(self.read_probe(log)["exe"], cargo_uv)

        path_bin = self.base / "uv-bin"
        path_uv = self.install_probe(path_bin / "uv.exe")
        result, log = self.run_wrapper(
            "uv", "--version", extra_env={"PATH": str(path_bin)})
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assert_same_path(self.read_probe(log)["exe"], path_uv)

    def test_rejects_relative_and_repository_candidates(self):
        repo_bin = self.repo / "bin"
        self.install_probe(repo_bin / "go.exe")
        self.install_probe(repo_bin / "python.exe")

        for path_value in (str(repo_bin), "bin"):
            with self.subTest(path=path_value):
                result, log = self.run_wrapper(
                    "go", "version", extra_env={"PATH": path_value})
                self.assertEqual(result.returncode, 127)
                self.assertIn("go", result.stderr.lower())
                self.assertFalse(log.exists())

        self.install_probe(self.repo / ".relayfinch-dev/go/bin/go.exe")
        self.install_probe(self.repo / ".local/bin/uv.exe")
        self.install_probe(
            self.repo / "uv/python/cpython-3.12.12-windows-x86_64-none/python.exe")
        for tool in ("go", "python", "uv"):
            with self.subTest(tool=tool):
                result, log = self.run_wrapper(
                    tool, "version",
                    extra_env={"USERPROFILE": str(self.repo), "APPDATA": str(self.repo)},
                )
                self.assertEqual(result.returncode, 127)
                self.assertFalse(log.exists())

    def test_skips_store_python_and_prefers_path(self):
        store = self.local / "Microsoft/WindowsApps"
        self.install_probe(store / "python.exe")
        fallback = self.install_probe(
            self.appdata / "uv/python/cpython-3.12.12-windows-x86_64-none/python.exe")

        result, log = self.run_wrapper(
            "python", "-V", extra_env={"PATH": str(store)})
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assert_same_path(self.read_probe(log)["exe"], fallback)

        good_bin = self.base / "good-bin"
        good_python = self.install_probe(good_bin / "python.exe")
        result, log = self.run_wrapper(
            "python", "-V",
            extra_env={"PATH": os.pathsep.join((str(store), str(good_bin)))},
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assert_same_path(self.read_probe(log)["exe"], good_python)

    def test_preserves_worker_cache_isolation_and_arguments(self):
        self.install_probe(self.home / ".relayfinch-dev/go/bin/go.exe")
        (self.home / ".relayfinch-dev/modules").mkdir(parents=True)
        scratch = self.base / "scratch"
        worker_modules = self.base / "worker-modules"
        worker_modules.mkdir()
        worker_env = {
            "GOMODCACHE": str(worker_modules),
            "GOCACHE": str(scratch / "gocache"),
            "TEMP": str(scratch / "temp"),
            "TMP": str(scratch / "tmp"),
            "TMPDIR": str(scratch / "tmpdir"),
            "GOTMPDIR": str(scratch / "gotmp"),
            "GOPROXY": "https://example.invalid",
            "GOTOOLCHAIN": "auto",
            "GONOPROXY": "*",
            "GOENV": str(self.base / "goenv"),
            "GOWORK": str(self.base / "go.work"),
        }
        arguments = ["test", "", "a b", 'quote"x', "semi;colon", "%PATH%", "--flag=1"]
        result, log = self.run_wrapper("go", *arguments, extra_env=worker_env)
        self.assertEqual(result.returncode, 0, result.stderr)
        data = self.read_probe(log)
        self.assertEqual(data["args"], arguments)
        for key in ("GOMODCACHE", "GOCACHE", "TEMP", "TMP", "TMPDIR", "GOTMPDIR"):
            self.assert_same_path(data["env"][key], worker_env[key])
        self.assertEqual(data["env"]["GOPROXY"], "off")
        self.assertEqual(data["env"]["GOTOOLCHAIN"], "local")
        self.assertEqual(data["env"]["GONOPROXY"], "none")
        self.assertEqual(data["env"]["GOENV"], "off")
        self.assertEqual(data["env"]["GOWORK"], "off")

    def test_tool_failure_and_missing_tool_exit_codes_differ(self):
        go = self.install_probe(self.home / ".relayfinch-dev/go/bin/go.exe")
        result, log = self.run_wrapper(
            "go", "test", "./...",
            extra_env={
                "WORKER_TEST_EXIT": "1",
                "WORKER_TEST_OUTPUT": "partial output",
                "WORKER_TEST_ERROR": "synthetic test failure",
            },
        )
        self.assertEqual(result.returncode, 1)
        self.assertIn("partial output", result.stdout)
        self.assertIn("synthetic test failure", result.stderr)
        self.assertTrue(log.exists())

        go.unlink()
        result, log = self.run_wrapper("go", "version")
        self.assertEqual(result.returncode, 127)
        self.assertNotEqual(result.returncode, 1)
        self.assertIn("missing usable go", result.stderr.lower())
        self.assertFalse(log.exists())

        result, log = self.run_wrapper("uv", "--version")
        self.assertEqual(result.returncode, 127)
        self.assertIn("missing usable uv", result.stderr.lower())
        self.assertFalse(log.exists())


if __name__ == "__main__":
    unittest.main()

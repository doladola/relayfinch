"""Isolated native smoke test. No real Home, model request or authorization."""
import hashlib
import json
import os
from pathlib import Path
import shutil
import socket
import struct
import subprocess
from concurrent.futures import ThreadPoolExecutor
import tempfile
import threading
import time
import unittest
import zipfile
import runpy


def pe_subsystem(path):
    """Read the PE Optional Header Subsystem field from a built Windows binary."""
    with path.open("rb") as binary:
        binary.seek(0x3C)
        pe_offset, = struct.unpack("<I", binary.read(4))
        binary.seek(pe_offset)
        if binary.read(4) != b"PE\0\0":
            raise ValueError("invalid PE signature")
        # COFF file header, then 68 bytes to Subsystem in PE32 and PE32+.
        binary.seek(20 + 68, os.SEEK_CUR)
        return struct.unpack("<H", binary.read(2))[0]


class Portable(unittest.TestCase):
    @staticmethod
    def cleanup_fixture(directory):
        # On Windows, App Server helpers can retain CODEX_HOME beyond 10s
        # after the parent exits. Bound cleanup separately from service startup.
        deadline = time.monotonic() + 60
        delay = .2
        while True:
            try:
                directory.cleanup()
                return
            except OSError as error:
                # A helper writing .tmp/plugins-clone during removal also
                # produces ERROR_DIR_NOT_EMPTY, which isn't a PermissionError.
                if getattr(error, "winerror", None) not in (5, 32, 145) or time.monotonic() >= deadline:
                    raise
                time.sleep(delay)
                delay = min(delay * 2, 2)

    @unittest.skipUnless(os.environ.get("RF_ARTIFACTS"), "requires native artifacts")
    def test_artifacts(self):
        output = Path(os.environ["RF_ARTIFACTS"]).resolve()
        directory = tempfile.TemporaryDirectory(dir=output.parent)
        self.addCleanup(self.cleanup_fixture, directory)
        self.exercise_artifacts(output, Path(directory.name))

    def exercise_artifacts(self, output, base):
        with self.subTest(platform=os.name):
            (base / ".git").mkdir()
            home, app, work = (base / name for name in ("home", "应用 A", "project"))
            for directory in (home, app, work):
                directory.mkdir()
            win = os.name == "nt"
            exe = app / ("relayfinch.exe" if win else "relayfinch")
            shutil.copy2(next(output.glob("*amd64" + (".exe" if win else ""))), exe)
            env = {k: v for k, v in os.environ.items() if k.upper() in
                   "SYSTEMROOT WINDIR PATHEXT COMSPEC TEMP TMP".split()}
            env.update(HOME=str(home), USERPROFILE=str(home), PATH=str(app))
            opts = dict(env=env, cwd=work, text=True, timeout=20, capture_output=True)
            bound = json.loads(subprocess.run([exe, "init"], check=True, **opts).stdout)["bound_job"]
            with socket.socket() as sock:
                sock.bind(("127.0.0.1", 0))
                port = sock.getsockname()[1]
                config = app / "relayfinch.yaml"
                config.write_text(f"port: {port}\n")
                subprocess.run([exe, "init"], check=True, **opts)
                self.assertEqual(config.read_text(), f"port: {port}\n")
                sock.listen()
                self.assertIn("port_in_use", subprocess.run([exe, "serve"], **opts).stderr)
            def server(action):
                result = subprocess.run([exe, "server", action], **opts)
                self.assertEqual(result.returncode, 0, result.stderr)
                return json.loads(result.stdout)

            self.assertFalse(server("status")["running"])
            self.assertFalse((app / "data").exists())
            if not win:
                try:
                    pid = server("start")["pid"]
                    self.assertGreater(pid, 0)
                    self.assertEqual(server("start")["pid"], pid)
                    self.assertNotEqual(server("restart")["pid"], pid)
                finally:
                    self.assertFalse(server("stop")["running"])
                return
            self.assertEqual(pe_subsystem(exe), 3, "CLI must retain its console")
            # A disposable USERPROFILE does not isolate HKCU. Test the release
            # executable with a process key, then replace only registry I/O
            # in a temporary build for the missing-environment cases.
            sentinel = "synthetic-process-credential"
            query = json.dumps(dict(Name="relayfinch_probe", Workspace=str(work),
                                    Thread="fixture", Arguments={}))
            direct = subprocess.run([exe, "query"], input=query, check=True,
                                    **(opts | {"env": dict(env, OPENCODE_API_KEY=sentinel)}))
            self.assertNotIn(sentinel, direct.stdout + direct.stderr)
            self.assertEqual(json.loads(direct.stdout)["structuredContent"]["key_source"], "process")
            root = Path(__file__).resolve().parents[1]
            fake = base / "fixture.go"
            fake.write_text('package main\nfunc persistentCredential(source string) (string,error) {'
                            'return "synthetic-"+source+"-credential", nil }\n', encoding="utf8")
            overlay = base / "overlay.json"
            overlay.write_text(json.dumps({"Replace": {
                str(root / "cmd/relayfinch/credential_windows.go"): str(fake)}}), encoding="utf8")
            with zipfile.ZipFile(next(output.glob("*codex.zip"))) as bundle:
                pin = hashlib.sha256(bundle.read("bin/adapter.exe")).hexdigest()
            subprocess.run(["go", "build", "-overlay", overlay, "-trimpath", "-buildvcs=false",
                            "-ldflags", "-X main.portable=yes -X main.adapterSHA256=" + pin, "-o", exe, "./cmd/relayfinch"],
                           cwd=root, env=dict(os.environ, CGO_ENABLED="0"), check=True)
            plugin = base / "plugin"
            with zipfile.ZipFile(next(output.glob("*codex.zip"))) as z:
                self.assertNotIn("relayfinch.exe", str(z.namelist()))
                z.extractall(plugin)
            (plugin / "adapter.yaml").write_text(config.read_text())
            adapter = plugin / json.loads((plugin / "mcp.json").read_text())["mcpServers"]["relayfinch"]["command"]

            self.assertEqual(pe_subsystem(adapter), 2, "stdio adapter must start without a console")

            def call(name, args, thread="thread-a"):
                messages = [
                    dict(id=1, method="initialize", params=dict(protocolVersion="2025-06-18",
                         capabilities={}, clientInfo=dict(name="fixture", version="1"))),
                    dict(method="notifications/initialized", params={}),
                    dict(id=2, method="tools/list", params={}),
                    dict(id=3, method="tools/call", params={"name": "relayfinch_" + name,
                         "arguments": args, "_meta": {"threadId": thread}})]
                with subprocess.Popen([adapter], env=env, cwd=work, stdin=-1, stdout=-1, text=True,
                                      encoding="utf8") as proc:
                    try:
                        for msg in messages:
                            print(json.dumps(dict(jsonrpc="2.0", **msg)), file=proc.stdin, flush=True)
                            if "id" in msg:
                                result = json.loads(proc.stdout.readline())
                                if msg["id"] == 2:
                                    names = [tool["name"] for tool in result["result"]["tools"]]
                                    self.assertEqual(len(names), 7)
                                    self.assertNotIn("relayfinch_request_consent", names)
                        return result
                    finally:
                        proc.stdin.close()
                        proc.wait(timeout=8)

            args = dict(request_id="unapproved", template="explore", prompt="fixture")
            env["PATH"] = ""
            self.assertIn("upstream_permission_required_not_dispatched", str(call("run", args)))
            env["PATH"] = str(app)
            env["OPENCODE_API_KEY"] = sentinel
            self.assertIn("missing_or_invalid_thread_id", str(call("probe", {}, "")))
            first = call("probe", {})
            self.assertEqual(first["result"]["structuredContent"]["key_source"], "user")
            self.assertNotIn("tasks", first["result"]["structuredContent"])
            project_tasks = work / ".relayfinch/tasks"
            project_tasks.mkdir(parents=True)
            user_tasks = app / "config/tasks"
            guide = (user_tasks / "explore.yaml").read_text(encoding="utf8")
            self.assertNotIn("permission:", guide)
            custom = guide.replace("name: explore", "name: audit")
            (user_tasks / "audit.yaml").write_text(custom, encoding="utf8")
            override = project_tasks / "audit.yaml"
            override.write_text(custom.replace("effort: low", "effort: high"), encoding="utf8")

            def catalog():
                result = call("probe", {"include_tasks": True})["result"]["structuredContent"]
                self.assertFalse(result["service_online"])
                return {item["name"]: item for item in result["tasks"]}

            guides = catalog()
            self.assertEqual(set(guides), {"explore", "develop", "audit"})
            self.assertEqual(guides["audit"]["source"], "project")
            self.assertEqual(guides["audit"]["effort"], "high")
            self.assertTrue(guides["develop"]["steps"])
            self.assertNotIn("permission", guides["explore"])
            override.unlink()
            fallback = catalog()["audit"]
            self.assertEqual((fallback["source"], fallback["effort"]), ("user", "low"))
            self.assertFalse((app / "data").exists())
            self.assertFalse(first["result"]["structuredContent"]["service_online"])
            self.assertNotIn("synthetic-user-credential", str(first))
            self.assertNotIn(sentinel, str(first))
            self.assertIn("dispatch_enabled", str(first))
            self.assertFalse((app / "data/ledger.sqlite").exists())
            manual = None
            if bound:
                rejected = subprocess.run([exe, "serve-detached"], **opts)
                self.assertIn("core_job_bound", rejected.stderr)
                self.assertIn("server_registration_required_not_dispatched", str(call("review", {})))
                manual = subprocess.Popen([exe, "serve"], cwd=work, env=env)
                for _ in range(100):
                    with socket.socket() as client:
                        if not client.connect_ex(("127.0.0.1", port)):
                            break
                    time.sleep(.05)
            try:
                with ThreadPoolExecutor(max_workers=2) as pool:
                    calls = [pool.submit(call, "review", {}, user) for user in ("thread-a", "thread-b")]
                    for future in calls:
                        self.assertTrue(future.result()["result"]["isError"])
                self.assertIn("upstream_permission_required_not_dispatched", str(call("run", args)))
                live = call("probe", {})["result"]["structuredContent"]
                self.assertTrue(live["service_online"])
                self.assertTrue(live["key_present"])
                self.assertFalse(live["dispatch_enabled"])
                self.assertEqual(live["key_source"], "process" if manual else "user")
                self.assertNotIn(sentinel, str(live))
                self.assertNotIn("synthetic-user-credential", str(live))
                self.assertNotEqual(first["result"]["structuredContent"]["scope"],
                                    call("probe", {}, "thread-b")["result"]["structuredContent"]["scope"])
                self.assertNotEqual(subprocess.run([exe, "serve"], **opts).returncode, 0)
            finally:
                stopped = subprocess.run([exe, "stop"], **opts)
                if manual:
                    manual.wait(timeout=10)
                self.assertEqual(stopped.returncode, 0, stopped.stderr)
                for _ in range(60):
                    with socket.socket() as s:
                        if s.connect_ex(("127.0.0.1", port)):
                            break
                    time.sleep(.05)
            # The adapter must release the server binary independently of Codex.
            replacement = app / "replacement.exe"
            shutil.copy2(exe, replacement)
            for i in range(40):
                try:
                    replacement.replace(exe)
                    break
                except PermissionError:
                    if i == 39:
                        raise
                    time.sleep(.05)
            self.assertEqual(config.read_text(), f"port: {port}\n")
            self.assertFalse((home / ".relayfinch").exists())
            if cli := os.environ.get("RF_CODEX_CLI"):
                self.check_codex(Path(cli), env, work, home, plugin, app)

    def check_codex(self, cli, env, work, home, plugin, app):
        # Keep background catalog refreshes offline even in nested App Servers
        # that only inherit the disposable HOME, not Git environment options.
        (home / ".gitconfig").write_text(
            '[protocol]\n    allow = never\n[protocol "file"]\n    allow = always\n', encoding="utf8")
        # A closed loopback fixture makes a synthetic turn indexable without a model.
        config = runpy.run_path(str(Path(__file__).resolve().parents[1] / "test_plugin.py"))["CONFIG"]
        codex = home / "codex"
        codex.mkdir()
        (codex / "config.toml").write_text(config.format(port=1), encoding="utf8")
        market = home / "market"
        catalog = market / ".agents/plugins/marketplace.json"
        catalog.parent.mkdir(parents=True)
        catalog.write_text(json.dumps({"name": "rf-test", "plugins": [{"name": "relayfinch",
            "source": {"source": "local", "path": "./plugins/relayfinch"}}]}))
        shutil.copytree(plugin, market / "plugins/relayfinch")
        isolated = dict(env, CODEX_HOME=str(codex), CODEX_SQLITE_HOME=str(codex), GIT_ALLOW_PROTOCOL="file",
                        PATH=str(app) + os.pathsep + str(cli.parent))
        for args in (["marketplace", "add", market], ["add", "relayfinch@rf-test"]):
            subprocess.run([cli, "plugin", *args, "--json"], cwd=home, env=isolated,
                           check=True, timeout=30, capture_output=True)
        with subprocess.Popen([cli, "app-server"], cwd=home, env=isolated, encoding="utf8",
                              stdin=-1, stdout=-1, stderr=subprocess.DEVNULL) as child:
            timer = threading.Timer(60, child.kill)
            timer.start()

            def send(**msg):
                print(json.dumps(msg), file=child.stdin, flush=True)

            def ask(index, method, **params):
                send(id=index, method=method, params=params)
                for line in child.stdout:
                    reply = json.loads(line)
                    if reply.get("id") == index and "method" not in reply:
                        self.assertNotIn("error", reply)
                        return reply["result"]
                self.fail("App Server stopped before replying")

            try:
                ask(1, "initialize", clientInfo={"name": "fixture", "version": "1"},
                    capabilities={"experimentalApi": True})
                send(method="initialized", params={})
                tid = ask(2, "thread/start", cwd=str(work), modelProvider="fixture")["thread"]["id"]
                ask(3, "turn/start", threadId=tid, input=[{"type": "text", "text": "synthetic"}])
                for i in range(50):
                    if ask(10+i, "thread/list", includedThreadIds=[tid], useStateDbOnly=True)["data"]:
                        break
                    time.sleep(.1)
                servers = ask(4, "mcpServerStatus/list", threadId=tid)["data"]
                server, = [s for s in servers if "relayfinch_probe" in s["tools"]]
                self.assertEqual(len(server["tools"]), 7)
                result = ask(5, "mcpServer/tool/call", threadId=tid, server=server["name"],
                             tool="relayfinch_probe", arguments={})
                probe = json.loads(result["content"][0]["text"])
                self.assertTrue(work.samefile(probe["workspace"]))
                self.assertEqual(probe["key_source"], "user")
                self.assertTrue(probe["key_present"])
                self.assertFalse(probe["service_online"])
                self.assertFalse(probe["dispatch_enabled"])
                self.assertIn(probe["upstream_permission"], ("read-only", "workspace-write"))
                # A real App Server supplies the sandbox via _meta. Exercise the matched
                # adapter and service without a grant, a provider request or a task.
                with subprocess.Popen([app / "relayfinch.exe", "serve"], cwd=work, env=isolated) as service:
                    try:
                        for _ in range(100):
                            status = subprocess.run([app / "relayfinch.exe", "server", "status"],
                                cwd=work, env=isolated, check=True, capture_output=True, timeout=5)
                            if json.loads(status.stdout)["running"]:
                                break
                            time.sleep(.05)
                        denied = ask(6, "mcpServer/tool/call", threadId=tid, server=server["name"],
                                     tool="relayfinch_run", arguments=dict(
                                         request_id="no-grant", template="explore", prompt="fixture"))
                        self.assertIn("project_authorization_required", str(denied))
                    finally:
                        subprocess.run([app / "relayfinch.exe", "stop"], cwd=work, env=isolated, timeout=10)
                        if service.poll() is None:
                            service.terminate()
            finally:
                child.stdin.close()
                try:
                    child.wait(timeout=10)
                finally:
                    timer.cancel()
                    if child.poll() is None:
                        child.kill()


if __name__ == "__main__":
    unittest.main()

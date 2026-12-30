"""Exercise the installed plugin in an isolated local Codex App Server."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import queue
import sys
import shutil
import sqlite3
import subprocess
import tempfile
import threading
import tomllib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

CONFIG = """
model_provider = "fixture"
model = "fixture"
approval_policy = "on-request"
web_search = "disabled"
[features]
plugins = true
apps = false
hooks = false
[agents]
enabled = false
[model_providers.fixture]
name = "Offline"
base_url = "http://127.0.0.1:{port}"
wire_api = "responses"
"""


def check_ledger(base, owner, ids, call):
    root = base / ".relayfinch"
    root.mkdir(mode=0o700)
    path = root / "ledger.sqlite"
    db = sqlite3.connect(path)
    db.executescript("""
        PRAGMA user_version=1;
        CREATE TABLE tasks(id TEXT PRIMARY KEY, scope TEXT, data TEXT, active INTEGER, beat INTEGER);
        CREATE TABLE events(id TEXT PRIMARY KEY, task TEXT UNIQUE, ack INTEGER);
        CREATE TABLE flags(name TEXT PRIMARY KEY, value TEXT);
        INSERT INTO events VALUES('unread','old',NULL),('read','done',1),('foreign','other',NULL);
    """)
    for task, scope in (("old", owner), ("done", owner), ("other", "outside")):
        data = json.dumps(dict(State="running" if task == "old" else "completed",
                               Phase="sent", Config="private-fixture", Deadline=1))
        db.execute("INSERT INTO tasks VALUES(?,?,?,?,1)", (task, scope, data, task == "old"))
    db.commit()
    db.close()
    before = path.read_bytes(), path.stat().st_mtime_ns
    for tid in ids[1:]:
        snap = call(tid, "status")
        assert snap["ledger"] == "present" and not snap["tasks"] and not snap["unread"]
    snap = call(ids[0], "status")
    assert snap["possibly_stale"] and snap["unread"] == 1 and len(snap["tasks"]) == 2
    assert snap["tasks"][1] == dict(task_id="old", state="running", phase="sent", unread_event="unread")
    assert "private-fixture" not in str(snap)
    assert before == (path.read_bytes(), path.stat().st_mtime_ns)
    assert list(root.iterdir()) == [path]


def check_reconnect(binary, env, work, tid, owner, dispatch=False, alias_exists=False):
    alias = work.parent / "alias"
    if alias_exists:
        assert alias.samefile(work)
    elif os.name == "nt":
        subprocess.run(["pwsh.exe", "-NoProfile", "-NonInteractive", "-Command",
                        "New-Item -ItemType Junction -Path alias -Target (Resolve-Path 'project A').Path | Out-Null"],
                       cwd=work.parent, env=env, check=True)
    else:
        alias.symlink_to(work, target_is_directory=True)
    assert alias.samefile(work)
    for cwd in (work, alias):
        args = [binary, "mcp"] + (["--dispatch"] if dispatch else [])
        with subprocess.Popen(args, env=env, cwd=cwd, text=True, encoding="utf8",
                              stdin=subprocess.PIPE, stdout=subprocess.PIPE) as proc:
            def rpc(method, params, request_id=1):
                message = dict(jsonrpc="2.0", method=method, params=params)
                if request_id:
                    message["id"] = request_id
                print(json.dumps(message), file=proc.stdin, flush=True)
                if request_id:
                    return json.loads(proc.stdout.readline())

            rpc("initialize", dict(protocolVersion="2025-06-18", capabilities={},
                                   clientInfo=dict(name="fixture", version="1")))
            rpc("notifications/initialized", {}, None)
            tools = rpc("tools/list", {}, 2)["result"]["tools"]
            expected_tools = {"relayfinch_probe", "relayfinch_status"}
            if dispatch:
                expected_tools.update({"relayfinch_run", "relayfinch_send", "relayfinch_review",
                                       "relayfinch_interrupt", "relayfinch_self_check"})
            assert len(tools) == len(expected_tools) and {t["name"] for t in tools} == expected_tools
            by_name = {t["name"]: t for t in tools}
            for name in ("relayfinch_probe", "relayfinch_status"):
                assert by_name[name]["annotations"]["readOnlyHint"] is True
            if dispatch:
                self_check = by_name["relayfinch_self_check"]
                assert self_check["inputSchema"]["type"] == "object"
                assert self_check["inputSchema"]["properties"] == {}
                assert self_check["inputSchema"]["additionalProperties"] is False
                assert self_check["annotations"]["readOnlyHint"] is False
                assert self_check["annotations"]["openWorldHint"] is False
            for i, (meta, args) in enumerate([({}, {}), ({"threadId": tid}, {"cwd": "fake"}),
                                               ({"threadId": tid}, {"threadId": "fake"})], 3):
                reply = rpc("tools/call", dict(name="relayfinch_status", arguments=args, _meta=meta), i)
                assert "error" in reply or reply["result"].get("isError"), reply
            if dispatch:
                rejections = [
                    ({"threadId": tid}, {"cmd": "whoami"}),
                    ({"threadId": tid}, {"prompt": "fixture"}),
                    ({"threadId": tid}, {"cwd": "fake"}),
                    ({"threadId": tid}, {"endpoint": "http://127.0.0.1"}),
                    ({"threadId": tid}, {"env": {"OPENCODE_API_KEY": "synthetic"}}),
                    ({}, {}),
                ]
                for i, (meta, args) in enumerate(rejections, 10):
                    reply = rpc("tools/call", dict(name="relayfinch_self_check", arguments=args, _meta=meta), i)
                    assert "error" in reply or reply["result"].get("isError"), reply
            for i, name in enumerate(("relayfinch_probe", "relayfinch_status"), 6):
                reply = rpc("tools/call", dict(name=name, arguments={}, _meta={"threadId": tid}), i)
                data = json.loads(reply["result"]["content"][0]["text"])
                if name == "relayfinch_probe":
                    assert data["scope"] == owner
                else:
                    assert data["unread"] == 1
            proc.stdin.close()
            assert proc.wait(timeout=5) == 0


class Fixture(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_POST(self):
        self.rfile.read(int(self.headers["Content-Length"]))
        self.server.posts += 1
        n = str(self.server.posts)
        response = dict(id="resp_" + n)
        if self.server.posts % 2:
            item = dict(type="function_call", id="fc_" + n, call_id="call_" + n,
                        namespace="mcp__relayfinch", name="relayfinch_probe", arguments="{}")
            if getattr(self.server, "decline", False):
                item.update(namespace="mcp__relayfinch", name="relayfinch_run",
                            arguments=json.dumps(dict(template="explore", request_id="denied", prompt="fixture")))
        else:
            item = dict(type="message", role="assistant", id="msg_" + n,
                        content=[dict(type="output_text", text="done")])
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        for event in [dict(type="response.created", response=response),
                      dict(type="response.output_item.done", item=item),
                      dict(type="response.completed", response=dict(response, status="completed"))]:
            self.wfile.write(("data: " + json.dumps(event) + "\n\n").encode())


def exercise(base, market, fixture, portable, approval, previous, check_consent, packaged):
    home = base / "codex home"
    home.mkdir()
    (base / ".git").mkdir()
    if not portable:
        source, market = market, base / "local market"
        builder = source.parent / "build_plugin.py"
        if packaged:
            # Exercise the same portable prepare command the user runs.
            args = [builder, "prepare", market, "--cache-home", home]
        else:
            args = [Path(__file__).with_name("build_plugin.py"), "prepare", market,
                    "--source", source, "--cache-home", home]
        subprocess.run([sys.executable, "-I", "-B", *args, *(["--dispatch"] if approval else [])], check=True)
    (home / "config.toml").write_text(CONFIG.format(port=fixture.server_port), encoding="utf8")
    env = {k: v for k, v in os.environ.items() if k.upper() in
           "SYSTEMROOT PATH USERNAME WINDIR PATHEXT COMSPEC TEMP TMP PROGRAMFILES PROGRAMDATA LANG".split()}
    env.update(CODEX_HOME=str(home), CODEX_SQLITE_HOME=str(home), USERPROFILE=str(base),
               HOME=str(base), CODEX_THREAD_ID="ignored-parent")
    cli = shutil.which("codex.exe" if os.name == "nt" else "codex")
    if not cli:
        raise RuntimeError("Native Codex CLI required")
    opts = dict(cwd=base, env=env, text=True, encoding="utf8")

    def install(*args):
        return json.loads(subprocess.check_output([cli, "plugin", *args, "--json"], **opts))

    install("marketplace", "add", str(market))
    installed = install("add", "relayfinch@relayfinch-local")
    if not portable:
        manifest = source / "plugins/relayfinch/plugin.json"
        assert installed["version"] == json.loads(manifest.read_text(encoding="utf8"))["version"]
        cache = Path(installed["installedPath"])
        launch = json.loads((cache / ".mcp.json").read_text(encoding="utf8"))["mcpServers"]["relayfinch"]
        assert Path(launch["command"]).resolve(strict=True).parent == cache.resolve() / "bin"
        assert launch["args"] == (["mcp", "--dispatch"] if approval else ["mcp"])
    print(installed["pluginId"], installed["version"])
    a, b = base / "project A", base / "project B"
    a.mkdir()
    b.mkdir()
    def launch():
        child = subprocess.Popen([cli, "app-server"], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                                 stderr=subprocess.DEVNULL, **opts)
        channel = queue.Queue()

        def read():
            for line in child.stdout:
                channel.put(json.loads(line))
            channel.put(None)

        threading.Thread(target=read, daemon=True).start()
        return child, channel

    def stop():
        proc.stdin.close()
        try:
            proc.wait(timeout=10)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait()

    proc, messages = launch()
    declined = []
    index = 0
    direct = 0

    def send(msg):
        print(json.dumps(msg), file=proc.stdin, flush=True)

    def ask(method, **params):
        nonlocal index
        probe = None
        index += 1
        send(dict(id=index, method=method, params=params))
        while True:
            msg = messages.get(timeout=165 if params.get("tool") == "relayfinch_self_check" else 30)
            if msg is None:
                raise RuntimeError("App Server exited")
            if "method" in msg and "id" in msg:
                if fixture.decline and msg["method"] == "mcpServer/elicitation/request":
                    declined.append(msg["id"])
                    send(dict(id=msg["id"], result={"action": "decline", "content": None}))
                    continue
                raise RuntimeError("Unexpected server request: " + msg["method"])

            if msg.get("params", {}).get("status") == "failed":
                print(msg["params"].get("error"))
            if method == "turn/start":
                if msg.get("method") == "item/completed":
                    item = msg["params"]["item"]
                    if item["type"] == "mcpToolCall" and not fixture.decline:
                        assert item["status"] == "completed", item
                        probe = json.loads(item["result"]["content"][0]["text"])
                if msg.get("method") == "turn/completed":
                    assert msg["params"]["turn"]["status"] == "completed", msg
                    assert fixture.decline or probe is not None
                    return probe
            if msg.get("id") == index:
                if "error" in msg:
                    raise RuntimeError(msg["error"])
                if method == "turn/start":
                    continue
                return msg["result"]

    try:
        ask("initialize", clientInfo={"name": "fixture", "version": "1.0.0"},
            capabilities={"experimentalApi": True})
        send(dict(method="initialized", params={}))
        skills = ask("skills/list", cwds=[str(a)], forceReload=True)["data"][0]["skills"]
        names = {s["name"] for s in skills}
        detail = ask("plugin/read", marketplacePath=str(market / ".agents/plugins/marketplace.json"),
                     pluginName="relayfinch")["plugin"]
        assert detail["onboardingSkill"]["name"] == "relayfinch:relayfinch-setup"
        assert {"relayfinch:relayfinch", "relayfinch:relayfinch-setup"} <= names
        first = ask("thread/start", cwd=str(a), modelProvider="fixture")["thread"]["id"]
        servers = ask("mcpServerStatus/list", threadId=first)["data"]
        print([(s["name"], list(s["tools"])) for s in servers])
        server, = [s for s in servers if "relayfinch_probe" in s["tools"]]
        expected_tools = {"relayfinch_probe", "relayfinch_status"}
        if approval:
            expected_tools.update({"relayfinch_run", "relayfinch_send", "relayfinch_review",
                                   "relayfinch_interrupt", "relayfinch_self_check"})
        assert set(server["tools"]) == expected_tools

        def call(tid, tool):
            nonlocal direct
            direct += 1
            result = ask("mcpServer/tool/call", threadId=tid, server=server["name"],
                         tool="relayfinch_" + tool, arguments={})
            assert not result.get("isError"), result
            return json.loads(result["content"][0]["text"])

        def start(work):
            return ask("thread/start", cwd=str(work), modelProvider="fixture",
                       sandbox="workspace-write", approvalPolicy="on-request")["thread"]["id"]

        scopes = set()
        ids = []
        binary = Path(installed["installedPath"]) / "bin" / ("relayfinch.exe" if os.name == "nt" else "relayfinch")
        with binary.open("rb") as program:
            expected_sha = hashlib.file_digest(program, "sha256").hexdigest()
        for work in (a, a, b):
            tid = start(work)
            ids.append(tid)
            info = call(tid, "probe")
            assert info["build"]["sha256"] == expected_sha
            if packaged:
                assert info["build"]["commit"] == json.loads((source.parent / "BUILD.json").read_text())["commit"]
                assert info["build"]["dirty"] is False
            expected = json.dumps([info["host"], info["uid"], tid, info["workspace"]],
                                  ensure_ascii=False, separators=(",", ":")).encode()
            assert hashlib.sha256(expected).hexdigest() == info["scope"]
            print(info["host"], info["platform"], info["workspace"], info["scope"][:10])
            assert work.samefile(info["workspace"]) and not info["key_present"]
            assert info["dispatch_tools"] == approval
            assert info["version"] == installed["version"] and not info["dispatch_enabled"]
            scopes.add(info["scope"])
            assert call(tid, "status")["ledger"] == "absent"
        assert len(scopes) == 3
        assert not (base / ".relayfinch").exists()
        owner = call(ids[0], "probe")["scope"]

        if approval:
            # No project consent or API key is present. The installed dispatch package must
            # still run its explicit local offline diagnostic without touching real state.
            report = call(ids[0], "self_check")
            assert report["status"] == "passed" and report["passed"] is True and report["exit_code"] == 0, report
            assert report["version"] == installed["version"]
            assert set(report["checks"]) == {"explore", "develop"}
            assert all(report["checks"][name]["passed"] for name in ("explore", "develop"))
            assert not (base / ".relayfinch").exists()
            assert not list(a.iterdir()) and not list(b.iterdir())
            probe = call(ids[0], "probe")
            assert not probe.get("project_permission") and not probe["dispatch_enabled"]
            assert probe["self_check"] == "unknown" and fixture.posts == 0
            print("PASS: unapproved offline self-check, no ledger, grant, task or workspace side effects")

        def turn(work):
            return ask("turn/start", threadId=ids[0], cwd=str(work),
                       input=[dict(type="text", text="synthetic probe")])

        assert turn(a)["scope"] == owner
        fork = ask("thread/fork", threadId=ids[0], cwd=str(a))["thread"]["id"]
        assert fork != ids[0] and call(fork, "probe")["scope"] not in scopes
        ids.append(fork)
        check_ledger(base, owner, ids, call)
        changed = turn(b)
        assert b.samefile(changed["workspace"]) and changed["scope"] != owner
        assert not call(ids[0], "status")["tasks"]
        assert turn(a)["scope"] == owner
        assert fixture.posts == 6
        check_reconnect(binary, env, a, ids[0], owner, approval)
        if approval:
            ledger = base / ".relayfinch/ledger.sqlite"
            before = ledger.read_bytes(), ledger.stat().st_mtime_ns
            fixture.decline = True
            ask("turn/start", threadId=ids[0], input=[dict(type="text", text="decline fixture")])
            assert len(declined) == 1 and fixture.posts == 8
            assert before == (ledger.read_bytes(), ledger.stat().st_mtime_ns)
            fixture.decline = False
            print("PASS: installed dispatch tool declined, no task or Worker request")
        assert not declined or approval
        print(f"PASS: {direct} direct calls, 3 read-only turns, {fixture.posts} loopback POSTs, {len(declined)} approvals")
    finally:
        stop()
    if not portable:
        # Exercise lifecycle changes on temporary copies only.
        ledger = base / ".relayfinch/ledger.sqlite"
        saved = ledger.read_bytes()
        old_skill = home / "skills/opencode-worker/SKILL.md"
        old_skill.parent.mkdir(parents=True, exist_ok=True)
        old_skill.write_text("preserve", encoding="utf8")
        legacy_skill = home / "skills/relayfinch"
        (legacy_skill / "references").mkdir(parents=True)
        (legacy_skill / "resources/tasks").mkdir(parents=True)
        (legacy_skill / "bin").mkdir()
        (legacy_skill / "SKILL.md").write_text("legacy skill", encoding="utf8")
        (legacy_skill / "references/workflows.md").write_text("legacy reference", encoding="utf8")
        (legacy_skill / "resources/tasks/develop.yaml").write_text("legacy template", encoding="utf8")
        (legacy_skill / "bin" / binary.name).write_bytes(b"legacy binary")
        (legacy_skill / "local-change.txt").write_text("preserve local edit", encoding="utf8")
        legacy_backup = home / "relayfinch-backups/previous"
        legacy_backup.parent.mkdir(parents=True, exist_ok=True)
        legacy_backup.write_text("legacy backup", encoding="utf8")
        # Exercise opt-in notification management only in the temporary Home.
        hooks = home / "hooks.json"
        hooks.write_text('{"hooks":{},"custom":"preserve"}', encoding="utf8")
        original_hooks = hooks.read_bytes()
        for action in ("plan", "apply", "restore"):
            subprocess.check_output([binary, "plugin-hooks", action], **opts)
            if action == "apply":
                assert "hook --plugin" in hooks.read_text(encoding="utf8")
        assert hooks.read_bytes() == original_hooks
        selector = installed["pluginId"]
        config = home / "config.toml"
        active = config.read_text(encoding="utf8")
        switch = f'[plugins."{selector}"]\nenabled = true'
        config.write_text(active.replace(switch, switch.replace("true", "false")), encoding="utf8")
        assert not tomllib.loads(config.read_text(encoding="utf8"))["plugins"][selector]["enabled"]
        proc, messages = launch()
        try:
            ask("initialize", clientInfo={"name": "fixture", "version": "1.0.0"},
                capabilities={"experimentalApi": True})
            send(dict(method="initialized", params={}))
            tid = start(a)
            disabled = ask("mcpServerStatus/list", threadId=tid)["data"]
            assert not any(s["name"] == "relayfinch" for s in disabled)
        finally:
            stop()
        config.write_text(active, encoding="utf8")
        if previous:
            old = shutil.copytree(previous, base / "previous")
            target_cache(old / "plugins/relayfinch", home)
            for source in (old, market, old, market):
                install("remove", selector)
                install("marketplace", "remove", "relayfinch-local")
                install("marketplace", "add", str(source))
                update = install("add", selector)
                assert update["version"] == ("0.1.0" if source == old else installed["version"])
                cache = Path(update["installedPath"])
                exe = cache / "bin" / binary.name
                check_reconnect(exe, env, a, ids[0], owner, approval and source == market,
                                alias_exists=True)
                assert ledger.read_bytes() == saved
            print("PASS: previous and current binaries both read the original scoped ledger")
        if check_consent:
            # No key is provided and no dispatch is attempted. Keep all policy
            # writes separate from even the synthetic migration database.
            # Match the host profile layout, outside the plugin cache and the
            # restrictive Windows TemporaryDirectory used for plugin fixtures.
            private = base.with_name("home-" + base.name[-8:])
            if os.name == "nt":
                private.mkdir()
            else:
                private.mkdir(mode=0o700)
            try:
                policy_env = dict(env, USERPROFILE=str(private), HOME=str(private))
                def policy(*args):
                    return json.loads(subprocess.check_output([binary, *args], cwd=a, env=policy_env))
                grant = policy("project-authorize", "read-only", "confirm-opencode-go")
                assert grant["Permission"] == "read-only" and a.samefile(grant["Directory"])
                assert grant["Checked"] > 0
                assert policy("project-revoke")["revoked"]
                with sqlite3.connect(private / ".relayfinch/ledger.sqlite") as db:
                    assert db.execute("SELECT count(*) FROM tasks").fetchone() == (0,)
                    assert db.execute("SELECT value FROM flags WHERE name LIKE 'plugin-project:%'").fetchall() == [("",)]
                db.close()
                print("PASS: isolated offline self-check, persistent grant and revocation, zero dispatches")
            finally:
                shutil.rmtree(private)
        if not previous:
            install("remove", selector)
            assert not cache.exists()
            update = install("add", selector)
            assert update["version"] == installed["version"]
            cache = Path(update["installedPath"])
            assert (cache / "bin" / binary.name).is_file()
        install("remove", selector)
        install("marketplace", "remove", "relayfinch-local")
        assert not cache.exists() and ledger.read_bytes() == saved
        assert old_skill.read_text(encoding="utf8") == "preserve"
        assert (legacy_skill / "SKILL.md").read_text(encoding="utf8") == "legacy skill"
        assert (legacy_skill / "references/workflows.md").read_text(encoding="utf8") == "legacy reference"
        assert (legacy_skill / "resources/tasks/develop.yaml").read_text(encoding="utf8") == "legacy template"
        assert (legacy_skill / "bin" / binary.name).read_bytes() == b"legacy binary"
        assert (legacy_skill / "local-change.txt").read_text(encoding="utf8") == "preserve local edit"
        assert legacy_backup.read_text(encoding="utf8") == "legacy backup"
        assert tomllib.loads(config.read_text(encoding="utf8"))["model_provider"] == "fixture"
        print("PASS: disable, reinstall, uninstall and existing data preservation")


def linux_stdio(base, market):
    if os.name != "posix":
        raise RuntimeError("Linux only")
    import socket
    work = base / "project A"
    work.mkdir()
    identity = [socket.gethostname(), str(os.getuid()), "first", str(work.resolve())]
    scope = hashlib.sha256(json.dumps(identity, separators=(",", ":"), ensure_ascii=False).encode()).hexdigest()
    root = base / ".relayfinch"
    root.mkdir(mode=0o700)
    db = sqlite3.connect(root / "ledger.sqlite")
    db.executescript("PRAGMA user_version=1; CREATE TABLE tasks(id,scope,data); CREATE TABLE events(id,task,ack);")
    db.execute("INSERT INTO tasks VALUES(1,?,?)", (scope, json.dumps(dict(State="running"))))
    db.execute("INSERT INTO events VALUES(1,1,NULL)")
    db.commit()
    db.close()
    check_reconnect(market / "plugins/relayfinch/bin/relayfinch", {"HOME": str(base)}, work, "first", scope)
    print("PASS: Linux stdio only")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("market", type=Path)
    parser.add_argument("--packaged", action="store_true", help="Run prepare from the trusted extracted package")
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--portable", action="store_true")
    mode.add_argument("--linux-stdio", action="store_true")
    mode.add_argument("--approval", action="store_true", help="Test the installed dispatch package with no credentials and decline a write")
    parser.add_argument("--previous", type=Path, help="Trusted 0.1.0 source package for real rollback and upgrade tests")
    parser.add_argument("--check-consent", action="store_true", help="Run real offline sandbox checks in a disposable Home")
    args = parser.parse_args()
    market = args.market.resolve(strict=True)
    parent = Path(__file__).resolve().parent / "dist" if os.name == "nt" else None
    if parent:
        parent.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(dir=parent, prefix="relayfinch plugin ", ignore_cleanup_errors=True) as tmp:
        if args.linux_stdio:
            linux_stdio(Path(tmp), market)
            raise SystemExit(0)
        with ThreadingHTTPServer(("127.0.0.1", 0), Fixture) as fixture:
            fixture.posts = 0
            fixture.decline = False
            threading.Thread(target=fixture.serve_forever, daemon=True).start()
            try:
                exercise(Path(tmp), market, fixture, args.portable, args.approval, args.previous, args.check_consent, args.packaged)
            finally:
                fixture.shutdown()

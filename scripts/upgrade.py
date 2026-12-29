"""Offline cross-version acceptance using a disposable native Codex installation."""
from contextlib import chdir, closing
import json
import os
from pathlib import Path
import secrets
import shutil
import sqlite3
import subprocess
import sys
import tempfile
import tomllib
from unittest.mock import patch
import zipfile

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "scripts"))
import recover as rf
from version import parts

BASE = "5ef26bf0b20ade5653a55d1a09b2eb4a17cfc577"
OLD = "0.2.2"
PY = [sys.executable, "-I", "-B"]
SYSTEM = "windows" if os.name == "nt" else "linux"


def extract_baseline(base):
    src = base / "src"
    archive = base / "old.zip"
    # The 0.2.2 baseline still reads its resources from skill/relayfinch/resources.
    subprocess.run(["git", "--no-replace-objects", "archive", "--format=zip",
                    "--output", archive, BASE, "--", "go.mod", "go.sum", "cmd",
                    "plugin", "skill", "build_plugin.py"], cwd=ROOT, check=True)
    with zipfile.ZipFile(archive) as source:
        source.extractall(src)


def build(base, home, portable):
    src = base / "src"
    old, new = base / "old", base / "new"
    options = ["--cache-home", home, "--dispatch"]
    subprocess.run([*PY, src / "build_plugin.py", SYSTEM, old, *options], check=True)
    builder = ROOT / "build_plugin.py"
    if portable:
        subprocess.run([*PY, builder, "prepare", new, "--source", portable, *options], check=True)
    else:
        subprocess.run([*PY, builder, SYSTEM, new, *options], check=True)
    version = rf.read(ROOT / "plugin/plugin.json")["version"]
    rf.require(rf.inspect_market(old, home)["version"] == OLD and
               rf.inspect_market(new, home)["version"] == version and
               parts(version) > parts(OLD), "Expected distinct ordered builds")
    print(f"Upgrade {OLD} ({BASE}) -> {version}", flush=True)
    return old, new, version


def session(manager, record, market, thread, exercise=False):
    manager.installed(record)
    cache = manager.home / "plugins/cache" / rf.MARKET / "relayfinch" / record["version"]
    rf.require(rf.fingerprint(cache) == rf.fingerprint(market / rf.PACKAGE), "Cache drift")
    spec = rf.read(cache / ".mcp.json")["mcpServers"]["relayfinch"]
    rf.require(Path(spec["command"]) == cache / rf.BINARY and
               spec["args"] == ["mcp", "--dispatch"], "Wrong launch target")
    with subprocess.Popen([spec["command"], *spec["args"]], stdin=subprocess.PIPE,
                          stdout=subprocess.PIPE, text=True, encoding="utf8",
                          env=dict(os.environ, CODEX_THREAD_ID=thread)) as proc:
        def rpc(index, method, **params):
            msg = dict(jsonrpc="2.0", method=method, params=params)
            if index:
                msg["id"] = index
            print(json.dumps(msg), file=proc.stdin, flush=True)
            if index:
                reply = json.loads(proc.stdout.readline())
                rf.require(reply["id"] == index, "Wrong MCP response")
                return reply["result"]

        def call(index, name, **args):
            result = rpc(index, "tools/call", name="relayfinch_" + name,
                         arguments=args, _meta={"threadId": thread})
            rf.require(not result.get("isError"), str(result))
            return json.loads(result["content"][0]["text"])

        hello = rpc(1, "initialize", protocolVersion="2025-06-18", capabilities={},
                    clientInfo=dict(name="upgrade", version="1"))
        rf.require(hello["serverInfo"]["version"] == record["version"], "Wrong MCP version")
        rpc(None, "notifications/initialized")
        info = call(2, "probe")
        rf.probe_matches(info, record, thread)
        rf.require(info["dispatch_enabled"] is False and info["key_present"] is False
                   and "project_permission" not in info, "Unexpected authorization")
        if exercise:
            report = call(3, "self_check")
            rf.require(report["version"] == record["version"] and report["passed"] is True
                       and report["exit_code"] == 0, str(report))
            for name in ("explore", "develop"):
                task = report["checks"][name]
                rf.require(task["passed"] and task["state"] == "completed"
                           and task["loopback_requests"] == 2 and task["artifact_ok"]
                           and task["marker"] and not task["outside_written"], str(task))
            rf.require(call(4, "probe") == info, "Self-check changed authorization")
        rf.require(call(5, "status")["ledger"] == "absent", "Unexpected ledger")
        proc.stdin.close()
        rf.require(proc.wait(timeout=10) == 0, "MCP exit failure")
    return info


def reject_busy(manager, new, stable):
    ledger = Path.home() / ".relayfinch"
    ledger.mkdir()
    db = ledger / "ledger.sqlite"
    for schema, active, reason in ((2, 0, "Unsupported ledger"), (1, 1, "Active or uncertain tasks")):
        with closing(sqlite3.connect(db)) as conn:
            conn.executescript(f"pragma user_version={schema}; create table tasks(active);"
                               f"insert into tasks values({active})")
        before = rf.fingerprint(ledger)
        for action in (["install", new], ["rollback"]):
            recovery(*action, "--yes", error=reason)
            rf.require(rf.fingerprint(ledger) == before and manager.load() == stable,
                       "Refusal changed data")
            manager.installed(stable["stable"])
        db.unlink()
    ledger.rmdir()


def check_restore(manager, backup, stable, original):
    ledger = Path.home() / ".relayfinch"
    ledger.mkdir()
    db = ledger / "ledger.sqlite"
    with closing(sqlite3.connect(db)) as conn:
        conn.executescript("pragma user_version=1; create table tasks(active); insert into tasks values(0)")
    before = rf.fingerprint(ledger)
    rf.require(recovery("rollback", "--yes", tool=backup) == stable, "Rollback state mismatch")
    manager.installed(stable["stable"])
    config = tomllib.loads((manager.home / "config.toml").read_text(encoding="utf8"))
    rf.require(config == original and rf.fingerprint(ledger) == before, "Configuration or data drift")
    db.unlink()
    ledger.rmdir()


def recovery(*args, thread="installer", error=None, tool=rf.__file__):
    result = subprocess.run([*PY, tool, *args], env=dict(os.environ, CODEX_THREAD_ID=thread),
                            capture_output=True, text=True, timeout=300)
    if error:
        rf.require(result.returncode == 1 and error in result.stderr, result.stderr)
        return
    rf.require(result.returncode == 0, result.stderr)
    return json.loads(result.stdout)


def exercise(base, old, new, version):
    manager = rf.Recovery()
    probe = base / "probe.json"
    initial = recovery("install", old, "--yes")
    rf.require(initial["stable"] is None and initial["pending"]["ready"], "Bad initial state")
    info = session(manager, initial["pending"], old, "baseline")
    probe.write_text(json.dumps(info))
    stable = recovery("confirm", probe, thread="baseline")
    backup = manager.market(stable["stable"]).parent / "recover.py"
    original = tomllib.loads((manager.home / "config.toml").read_text(encoding="utf8"))
    reject_busy(manager, new, stable)

    # Leave the real market removed and pending durable, bypassing exception recovery.
    class Interrupted(rf.Recovery):
        def remove(self, allowed):
            super().remove(allowed)
            raise InterruptedSwitch()

    class InterruptedSwitch(BaseException):
        pass

    try:
        with rf.exclusive(manager.root):
            Interrupted().run("install", new)
    except InterruptedSwitch:
        pass
    interrupted = recovery("status", tool=backup)
    rf.require(interrupted["pending"]["ready"] is False and manager.configured() == (None, None),
               "Did not interrupt between removal and add")
    recovery("confirm", probe, thread="invalid", error="No completed installation")
    check_restore(manager, backup, stable, original)

    state = recovery("install", new, "--yes")
    rf.require(state["stable"] == stable["stable"] and state["pending"]["ready"], "Lost baseline")
    current = session(manager, state["pending"], new, "candidate", exercise=True)
    rf.require(current["scope"] != info["scope"], "Reused scope")
    probe.write_text(json.dumps(current))
    cache = manager.home / "plugins/cache" / rf.MARKET / "relayfinch" / version
    (cache / rf.BINARY).write_bytes(b"broken")
    recovery("confirm", probe, thread="candidate", error="Installed package mismatch")
    rf.require(recovery("status") == state, "Corruption promoted candidate")
    check_restore(manager, backup, stable, original)
    session(manager, stable["stable"], old, "restored")
    rf.require(not (base / ".relayfinch").exists() and not list(Path.cwd().iterdir()),
               "Configuration, ledger or workspace drift")
    print("Verified interruption, corrupt cache, ledger guards, offline tasks and rollback", flush=True)


def main(portable):
    keep = "PATH SYSTEMROOT WINDIR USERNAME USER COMSPEC PATHEXT PROGRAMFILES PROGRAMDATA LANG PROCESSOR_ARCHITECTURE PROCESSOR_ARCHITEW6432"
    env = {k: os.environ[k] for k in keep.split() if k in os.environ}
    caches = subprocess.check_output(["go", "env", "-json", "GOMODCACHE", "GOCACHE"], cwd=ROOT)
    env.update(json.loads(caches), GOFLAGS="-buildvcs=false", GOENV="off", GOWORK="off", GOPROXY="off", GOTOOLCHAIN="local")
    # Windows nested workers need inherited directory permissions.
    parent = Path(tempfile.gettempdir()) if os.name == "nt" else Path("/tmp")
    base = parent.resolve() / secrets.token_hex(4)
    # recover.offline_check and selfCheck each add a directory before the socket.
    socket = base / ".rf-0123456789ab/.dc-0123456789/run/12345678901234"
    rf.require(len(str(socket).encode()) < 104, "Use a shorter temporary directory for upgrade tests")
    if os.name == "nt":
        base.mkdir()
    else:
        base.mkdir(mode=0o700)
    try:
        home, work, tmp = base / ".codex", base / "work", base / "tmp"
        for path in (home, work, tmp):
            path.mkdir()
        env.update(HOME=str(base), USERPROFILE=str(base), CODEX_HOME=str(home),
                   TEMP=str(tmp), TMP=str(tmp), TMPDIR=str(tmp))
        extract_baseline(base)
        with patch.dict(os.environ, env, clear=True), chdir(work):
            exercise(base, *build(base, home, portable))
    finally:
        shutil.rmtree(base)


if __name__ == "__main__":
    main(Path(sys.argv[1]).resolve() if len(sys.argv) > 1 else None)

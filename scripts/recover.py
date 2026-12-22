"""Manage trusted, host-bound RelayFinch markets independently of the plugin."""
import argparse
from contextlib import closing, contextmanager
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import secrets
import shutil
import sqlite3
import subprocess
import sys
import tempfile
import tomllib

MARKET = "relayfinch-local"
PLUGIN = "relayfinch@" + MARKET
PACKAGE = "plugins/relayfinch"
BINARY = "bin/relayfinch.exe" if os.name == "nt" else "bin/relayfinch"


def require(ok, message):
    if not ok:
        raise ValueError(message)


def read(path):
    return json.loads(path.read_bytes())


def plain(path):
    require(not path.is_symlink() and not path.is_junction(), "Unexpected link")


def fingerprint(root):
    plain(root)
    require(root.is_dir(), "Missing package")
    files = {}
    for directory, dirs, names in root.walk(on_error=raise_io):
        for name in dirs + names:
            path = directory / name
            plain(path)
            if name in names:
                require(path.is_file(), "Unexpected special file")
                with path.open("rb") as stream:
                    files[path.relative_to(root).as_posix()] = hashlib.file_digest(stream, "sha256").hexdigest()
    return hashlib.sha256(json.dumps(files, sort_keys=True).encode()).hexdigest()


def raise_io(error):
    raise error


def idle():
    root = Path.home() / ".relayfinch"
    db = root / "ledger.sqlite"
    plain(root)
    plain(db)
    for suffix in ("-journal", "-wal", "-shm"):
        side = db.with_name(db.name + suffix)
        require(not os.path.lexists(side), "Ledger busy or needs recovery")
    try:
        stream = db.open("rb")
    except FileNotFoundError:
        return
    with stream:
        require(stream.read(20)[18:20] == b"\x01\x01", "Unsupported ledger")
    with closing(sqlite3.connect(db.as_uri() + "?mode=ro", uri=True, timeout=0)) as conn:
        conn.execute("BEGIN")
        require(conn.execute("pragma user_version").fetchone() == (1,), "Unsupported ledger")
        require(not conn.execute("select 1 from tasks where active is not 0 limit 1").fetchone(),
                "Active or uncertain tasks")


def offline_check(package, version):
    keep = "PATH SYSTEMROOT WINDIR USERNAME USER COMSPEC PATHEXT PROGRAMFILES PROGRAMDATA LANG"
    env = {k: os.environ[k] for k in keep.split() if k in os.environ}
    # Inherit Windows directory permissions so the nested sandbox can enter.
    home = Path.home() / (".rf-" + secrets.token_hex(6))
    if os.name == "nt":
        home.mkdir()
    else:
        home.mkdir(mode=0o700)
    try:
        tmp = str(home)
        (home / ".codex").mkdir()
        (home / "tmp").mkdir()
        env.update(HOME=tmp, USERPROFILE=tmp, CODEX_HOME=str(home / ".codex"),
                   TEMP=str(home / "tmp"), TMP=str(home / "tmp"), TMPDIR=str(home / "tmp"))
        result = subprocess.check_output([package / BINARY, "self-check"], env=env,
                                         cwd=home, timeout=160)
    finally:
        shutil.rmtree(home)
    report = json.loads(result)
    require(report["version"] == version and report["passed"] is True and
            all(report["checks"][name]["passed"] is True for name in ("explore", "develop")),
            "Offline self-check failed")


def codex(home, *args):
    cli = shutil.which("codex.exe" if os.name == "nt" else "codex")
    require(cli, "Native Codex CLI required")
    return json.loads(subprocess.check_output([cli, "plugin", *args, "--json"],
                                             cwd=home, timeout=60))


def inspect_market(source, home):
    require(platform.system() in ("Linux", "Windows") and
            platform.machine().lower() in ("x86_64", "amd64"), "Unsupported platform")
    digest = fingerprint(source)
    market = read(source / ".agents/plugins/marketplace.json")
    entry, = market["plugins"]
    require(market["name"] == MARKET and entry["name"] == "relayfinch" and
            entry["source"] == {"source": "local", "path": "./plugins/relayfinch"},
            "Unexpected marketplace")
    package = source / PACKAGE
    info = read(package / ".codex-plugin/plugin.json")
    version = info["version"]
    require(re.fullmatch(r"\d+\.\d+\.\d+", version) and info["name"] == "relayfinch"
            and info["mcpServers"] == "./.mcp.json" and "hooks" not in info
            and not (package / "hooks").exists(), "Unexpected plugin")
    server = read(package / ".mcp.json")["mcpServers"]
    args = server["relayfinch"]["args"]
    dispatch = args == ["mcp", "--dispatch"]
    cache = home / "plugins/cache" / MARKET / "relayfinch" / version
    require(list(server) == ["relayfinch"] and (dispatch or args == ["mcp"])
            and Path(server["relayfinch"]["command"]) == cache / BINARY
            and (package / BINARY).is_file(), "Wrong platform, launch mode or CODEX_HOME")
    return dict(version=version, dispatch=dispatch, digest=digest)


def probe_matches(probe, record, thread):
    identity = [probe["host"], probe["uid"], thread, probe["workspace"]]
    wire = json.dumps(identity, ensure_ascii=False, separators=(",", ":"))
    for char in "&<>\u2028\u2029":
        wire = wire.replace(char, "\\u%04x" % ord(char))
    require(thread and (not record["session"] or record["session"] != session_id(thread))
            and probe["scope"] == hashlib.sha256(wire.encode()).hexdigest()
            and probe["version"] == record["version"] and probe["dispatch_tools"] is record["dispatch"]
            and Path(probe["workspace"]) == Path.cwd().resolve(), "Expected matching new-session probe")


def session_id(thread):
    return hashlib.sha256(thread.encode()).hexdigest() if thread else None


@contextmanager
def exclusive(root):
    root.mkdir(mode=0o700, exist_ok=True)
    plain(root / "lock")
    with (root / "lock").open("a+b") as lock:
        lock.seek(0)
        if os.name == "nt":
            import msvcrt
            msvcrt.locking(lock.fileno(), msvcrt.LK_NBLCK, 1)
        else:
            import fcntl
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        yield


class Recovery:
    def __init__(self):
        home = Path(os.environ.get("CODEX_HOME") or Path.home() / ".codex")
        require(home.is_absolute(), "Absolute CODEX_HOME required")
        self.home = home.resolve(strict=True)
        self.root = self.home / "relayfinch-recovery"
        self.state = self.root / "state.json"
        plain(self.root)
        plain(self.state)

    def load(self):
        try:
            return read(self.state)
        except FileNotFoundError:
            return dict(stable=None, pending=None)

    def save(self, stable, pending):
        with tempfile.NamedTemporaryFile(dir=self.root, delete=False) as f:
            f.write(json.dumps(dict(stable=stable, pending=pending)).encode())
            f.flush()
            os.fsync(f.fileno())
        os.replace(f.name, self.state)

    def archive(self, source):
        info = inspect_market(source, self.home)
        require(not self.root.is_relative_to(source), "Source contains recovery directory")
        slot = Path(tempfile.mkdtemp(dir=self.root))
        shutil.copytree(source, slot / "market")
        shutil.copyfile(__file__, slot / "recover.py")
        require(fingerprint(slot / "market") == info["digest"], "Source changed")
        tool = hashlib.sha256((slot / "recover.py").read_bytes()).hexdigest()
        return dict(info, slot=slot.name, tool=tool, session=session_id(os.getenv("CODEX_THREAD_ID")))

    def market(self, record):
        slot = self.root / record["slot"]
        require(slot.parent == self.root and slot.name not in ("", ".", ".."), "Invalid backup")
        plain(slot)
        return slot / "market"

    def verify(self, record):
        source = self.market(record)
        tool = source.parent / "recover.py"
        plain(tool)
        require(hashlib.sha256(tool.read_bytes()).hexdigest() == record["tool"], "Damaged recovery tool")
        require(fingerprint(source) == record["digest"], "Damaged backup")
        return source

    def configured(self):
        try:
            config = tomllib.loads((self.home / "config.toml").read_text(encoding="utf8"))
        except FileNotFoundError:
            config = {}
        market = config.get("marketplaces", {}).get(MARKET)
        plugin = config.get("plugins", {}).get(PLUGIN)
        if market:
            require(market["source_type"] == "local", "Foreign marketplace")
        return Path(market["source"].removeprefix("\\\\?\\")).resolve() if market else None, plugin

    def installed(self, record):
        source = self.verify(record)
        cache = self.home / "plugins/cache" / MARKET / "relayfinch" / record["version"]
        current, plugin = self.configured()
        require(current in (source, Path(record.get("original", source))) and
                plugin and plugin["enabled"] is True and
                fingerprint(cache) == fingerprint(source / PACKAGE), "Installed package mismatch")

    def remove(self, allowed):
        current, plugin = self.configured()
        require(not current or current in allowed, "Unmanaged marketplace")
        idle()
        require(current or plugin is None, "Plugin without marketplace")
        if plugin is not None:
            codex(self.home, "remove", PLUGIN)
        if current:
            codex(self.home, "marketplace", "remove", MARKET)

    def switch(self, record, allowed):
        source = self.verify(record)
        self.remove(allowed)
        codex(self.home, "marketplace", "add", str(source))
        result = codex(self.home, "add", PLUGIN)
        require(result["version"] == record["version"], "Unexpected installed version")
        self.installed(record)

    def run(self, action, source=None, probe=None):
        state = self.load()
        stable, pending = state["stable"], state["pending"]
        if action == "confirm":
            require(pending and pending["ready"], "No completed installation")
            self.installed(pending)
            probe_matches(probe, pending, os.getenv("CODEX_THREAD_ID"))
            self.save(pending, None)
            return
        idle()
        allowed = {self.market(item) for item in (stable, pending) if item}
        if stable:
            self.verify(stable)
            if stable.get("original"):
                allowed.add(Path(stable["original"]))
        if action == "rollback":
            if stable:
                self.switch(stable, allowed)
            elif pending and not pending.get("original"):
                self.remove(allowed)
            else:
                require(pending, "No installation to restore")
            self.save(stable, None)
            return
        require(not pending, "Confirm or roll back first")
        current, plugin = self.configured()
        source = source.resolve(strict=True)
        if action == "adopt":
            require(not stable and current == source, "Expected existing local marketplace")
        elif stable:
            require(current in allowed, "Unexpected marketplace")
            self.installed(stable)
        else:
            require(not current and plugin is None, "Adopt existing installation first")
        candidate = self.archive(source)
        if action == "adopt":
            candidate["original"] = str(source)
            self.installed(candidate)
        offline_check(self.verify(candidate) / PACKAGE, candidate["version"])
        if action == "install":
            candidate["ready"] = False
            self.save(stable, candidate)
            try:
                self.switch(candidate, allowed)
            except Exception:
                if stable:
                    self.switch(stable, allowed | {self.market(candidate)})
                    self.save(stable, None)
                raise
        candidate["ready"] = True
        self.save(stable, candidate)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="action", required=True)
    commands.add_parser("status")
    commands.add_parser("confirm").add_argument("probe", type=Path)
    for name in ("adopt", "install", "rollback"):
        command = commands.add_parser(name)
        if name != "rollback":
            command.add_argument("market", type=Path)
        command.add_argument("--yes", action="store_true", required=True)
    args = parser.parse_args()
    try:
        recovery = Recovery()
        if args.action != "status":
            with exclusive(recovery.root):
                recovery.run(args.action, getattr(args, "market", None),
                             read(args.probe) if args.action == "confirm" else None)
        print(json.dumps(recovery.load()))
    except (OSError, ValueError, TypeError, KeyError, sqlite3.Error, subprocess.SubprocessError) as exc:
        sys.exit(f"Recovery failed ({type(exc).__name__}): {exc}. Check status before retrying.")


if __name__ == "__main__":
    main()

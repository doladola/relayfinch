"""Local development bootstrap. No plugin imports, network or credential access."""
import argparse
from datetime import UTC, datetime
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import uuid

ROOT = Path(__file__).resolve().parents[1]
TOOLS = ("git", "gh", "go", "codex")


def git(root, *args):
    result = subprocess.run(
        ["git", "-C", str(root), *args], capture_output=True, text=True, encoding="utf-8"
    )
    if result.returncode:
        raise ValueError(f"git {args[0]} failed in {root}")
    return result.stdout.rstrip("\n")


def layout(root):
    common = Path(git(root, "rev-parse", "--path-format=absolute", "--git-common-dir"))
    if common.name != ".git" or git(common.parent, "rev-parse", "--is-bare-repository") != "false":
        raise ValueError("Expected an ordinary clone with a .git directory")
    main = common.parent.resolve()
    prefix = "" if main.name == "main" else main.name + "-"
    return main, main.parent / (prefix + "worktrees"), main.parent / (prefix + "local")


def directories(trees, local):
    yield trees
    yield local
    for name in ("state", "state/iterations", "cache", "downloads", "logs",
                 "recovery", "recovery/tools", "recovery/manifests", "recovery/packages", "tools"):
        yield local / name


def inspect_layout(root, create=False):
    main, trees, local = layout(root)
    paths = list(directories(trees, local))
    # Validate every existing component before creating the first missing one.
    for path in paths:
        if path.is_symlink() or path.is_junction() or (path.exists() and not path.is_dir()):
            raise ValueError(f"Unsafe or conflicting path: {path}")
    if create:
        for path in paths:
            path.mkdir(exist_ok=True)
    return dict(main=str(main), worktrees=str(trees), local=str(local),
                initialized=all(path.is_dir() for path in paths))


def known_tools():
    if sys.platform != "win32":
        return {}
    return {
        "gh": Path(os.environ.get("ProgramFiles", "C:/Program Files")) / "GitHub CLI/gh.exe",
        "go": Path.home() / ".relayfinch-dev/go/bin/go.exe",
    }


def doctor():
    missing = [name for name in TOOLS if not shutil.which(name)]
    outside_path = {name: str(path) for name, path in known_tools().items()
                    if name in missing and path.is_file()}
    return dict(python=sys.version.split()[0], outside_path=outside_path,
                missing=[name for name in missing if name not in outside_path])


def local_identity():
    """Match Go os.Hostname and user.Current().Uid without trusting probe fields."""
    if sys.platform != "win32":
        return os.uname().nodename, str(os.getuid())

    import ctypes as c

    host = c.create_unicode_buffer(256)
    size = c.c_ulong(len(host))
    # ComputerNamePhysicalDnsHostname, as used by Go on Windows.
    if not c.windll.kernel32.GetComputerNameExW(5, host, c.byref(size)):
        raise c.WinError()
    # TokenUser starts with a SID pointer. GetCurrentProcessToken is pseudo-handle -4.
    token = c.create_string_buffer(256)
    if not c.windll.advapi32.GetTokenInformation(c.c_void_p(-4), 1, token, len(token), c.byref(size)):
        raise c.WinError()
    sid = c.c_wchar_p()
    if not c.windll.advapi32.ConvertSidToStringSidW(c.c_void_p.from_buffer(token), c.byref(sid)):
        raise c.WinError()
    try:
        return host.value, sid.value
    finally:
        c.windll.kernel32.LocalFree(sid)


def delegation(probe, thread, root):
    if not probe:
        return "no_probe"
    try:
        if not probe.is_file() or probe.stat().st_size > 65536:
            return "invalid_probe"
        data = json.loads(probe.read_bytes())
        host, uid = local_identity()
        if (data["host"], data["uid"]) != (host, uid):
            return "scope_mismatch"
        identity = [host, uid, thread, data["workspace"]]
        if not all(isinstance(value, str) and value for value in identity):
            return "identity_missing"
        # Match Go's JSON encoding of the scope tuple, including HTML escaping.
        wire = json.dumps(identity, ensure_ascii=False, separators=(",", ":"))
        for char in "&<>\u2028\u2029":
            wire = wire.replace(char, "\\u%04x" % ord(char))
        if (data["scope"] != hashlib.sha256(wire.encode()).hexdigest()
                or Path(data["workspace"]) != root):
            return "scope_mismatch"
        if data.get("dispatch_tools") is not True:
            return "query_only"
        if data.get("self_check") != "passed":
            return "check_required"
        permission = data.get("project_permission")
        if (permission in ("read-only", "workspace-write")
                and data.get("key_present") is True and data.get("socket_length_ok") is True
                and data.get("cli_on_path") is True
                and data.get("dispatch_enabled") is True and data.get("paused") is False):
            return permission
        return "disabled"
    except (KeyError, TypeError, ValueError, OSError, RecursionError):
        return "invalid_probe"


def current_thread():
    return os.getenv("CODEX_THREAD_ID")


def preflight(root, issue, probe=None, event=None, reason=None):
    root = root.resolve()
    metadata = Path(git(root, "rev-parse", "--absolute-git-dir"))
    common = Path(git(root, "rev-parse", "--path-format=absolute", "--git-common-dir"))
    branch = git(root, "branch", "--show-current")
    entries = git(root, "worktree", "list", "--porcelain", "-z").split("\0\0")
    matches = [entry.split("\0") for entry in entries
               if f"branch refs/heads/{branch}" in entry.split("\0")]
    if (issue < 1 or metadata.parent != common / "worktrees"
            or len(matches) != 1 or Path(matches[0][0].removeprefix("worktree ")) != root
            or Path(git(root, "rev-parse", "--show-toplevel")) != root
            or not re.fullmatch(rf"(feat|fix|refactor)/{issue}-[a-z0-9]+(-[a-z0-9]+)*", branch)):
        raise ValueError("Expected a linked worktree on the requested issue branch")
    thread = current_thread()
    permission = delegation(probe, thread, root)
    report = dict(issue=issue, branch=branch, worktree=str(root), commit=git(root, "rev-parse", "HEAD"),
                  session=hashlib.sha256(thread.encode()).hexdigest() if thread else None,
                  dependencies=doctor(), writable=os.access(root, os.W_OK),
                  delegation=permission, modes=["independent"])
    if permission in ("read-only", "workspace-write"):
        report["modes"].append("delegated")
    if event or reason:
        if not thread or not event or not reason:
            raise ValueError("Recording requires CODEX_THREAD_ID, event and reason")
        local = Path(inspect_layout(root)["local"])
        directory = local / "state/iterations"
        directory.mkdir(parents=True, exist_ok=True)
        record = directory / f"{issue}-{uuid.uuid4().hex}.json"
        report.update(event=event, reason=reason, time=datetime.now(UTC).isoformat())
        with record.open("x", encoding="utf-8") as stream:
            json.dump(report, stream)
        report["record"] = str(record)
    return report


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="action", required=True)
    for name in ("setup", "status", "doctor"):
        commands.add_parser(name)
    check = commands.add_parser("preflight")
    check.add_argument("issue", type=int)
    check.add_argument("--probe", type=Path)
    check.add_argument("--event", choices=("start", "requested", "approved", "denied", "blocked", "resolved"))
    check.add_argument("--reason", choices=("workspace", "dependency", "git", "network", "delegation", "ci"))
    args = parser.parse_args()
    action = args.action
    try:
        if sys.version_info < (3, 12):
            raise ValueError("Python 3.12+ required")
        if action == "preflight":
            report = preflight(Path.cwd(), args.issue, args.probe, args.event, args.reason)
        elif action == "doctor":
            report = doctor()
        else:
            report = inspect_layout(ROOT, create=action == "setup")
            report.update(branch=git(ROOT, "branch", "--show-current") or None,
                          commit=git(ROOT, "rev-parse", "--short", "HEAD"))
        print(json.dumps(report))
        return 1 if report.get("missing") or report.get("outside_path") else 0
    except (ValueError, OSError) as error:
        print(json.dumps({"error": str(error)}), file=sys.stderr)
        return 2


if __name__ == "__main__":
    sys.exit(main())

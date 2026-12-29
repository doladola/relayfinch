"""Local development bootstrap. Network only with resume --remote."""
import argparse
from datetime import UTC, datetime
import hashlib
import json
import os
from pathlib import Path
import re
import runpy
import shutil
import subprocess
import sys
import uuid

ROOT = Path(__file__).resolve().parents[1]
RESUME = runpy.run_path(str(ROOT / "scripts/resume.py"))
TOOLS = ("git", "gh", "go", "codex")


def git(root, *args):
    result = subprocess.run(
        ["git", "-C", str(root), *args], capture_output=True, text=True, encoding="utf-8", timeout=15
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


def _readiness_report():
    return {
        "directory": "unknown",
        "identity": "unknown",
        "project": "unknown",
        "self_check": "unknown",
        "credentials": "unknown",
        "paused": None,
        "conflict": {
            "project_configuration": "unknown",
            "concurrency": "unknown",
        },
        "dispatch": "unknown",
        "tools": {
            "dispatch": "unknown",
            "codex": "unknown",
            "socket": "unknown",
            "git": "unknown",
            "gh": "unknown",
            "go": "unknown",
            "gofmt": "unknown",
            "python": "unknown",
            "uv": "unknown",
        },
        "offline": {
            "go_modules": "unknown",
            "uv_cache": "unknown",
            "uv_python": "unknown",
        },
        "unknown": [],
    }


def _scope_digest(host, uid, thread, workspace):
    # Match Go's JSON encoding of the scope tuple, including HTML escaping.
    wire = json.dumps([host, uid, thread, workspace], ensure_ascii=False, separators=(",", ":"))
    for char in "&<>\u2028\u2029":
        wire = wire.replace(char, "\\u%04x" % ord(char))
    return hashlib.sha256(wire.encode()).hexdigest()


def _is_under(root, path):
    try:
        root = Path(root).resolve()
        path = Path(path).resolve()
        return path == root or root in path.parents
    except (OSError, ValueError):
        return True


def _usable_file(path, root):
    try:
        if path is None or not Path(path).is_absolute():
            return None
        candidate = Path(path).resolve()
        if (_is_under(root, candidate) or not candidate.is_file() or not candidate.stat().st_size
                or not os.access(candidate, os.X_OK)
                or (os.name == "nt" and (_store_alias(candidate) or candidate.suffix.lower() != ".exe"))):
            return None
        return candidate
    except (OSError, ValueError, RuntimeError):
        return None


def _store_alias(path):
    parts = [part.lower() for part in Path(path).parts]
    return any(parts[index] == "microsoft" and parts[index + 1] == "windowsapps"
               for index in range(len(parts) - 1))


def _env_abs(name):
    value = os.environ.get(name)
    return Path(value) if value and os.path.isabs(value) else None


def _path_executable(names, root):
    for entry in os.environ.get("PATH", "").split(os.pathsep):
        if not entry or not os.path.isabs(entry):
            continue
        for name in names:
            candidate = Path(entry) / (name + (".exe" if os.name == "nt" else ""))
            if _store_alias(candidate):
                continue
            found = _usable_file(candidate, root)
            if found:
                return found
    return None


def _version_key(path):
    parts = path.name.split("-")
    token = parts[1] if len(parts) > 1 else ""
    return tuple(int(item) if item.isdigit() else -1 for item in token.split("."))


def _worker_tool(name, root):
    names = ("python3", "python") if name == "python" and os.name != "nt" else (name,)
    found = _path_executable(names, root)
    if found:
        return found
    if os.name != "nt":
        return None
    home = _env_abs("USERPROFILE")
    if name in ("go", "gofmt") and home:
        return _usable_file(home / ".relayfinch-dev" / "go" / "bin" / (name + ".exe"), root)
    if name == "uv" and home:
        for relative in (".local/bin/uv.exe", ".cargo/bin/uv.exe"):
            found = _usable_file(home / relative, root)
            if found:
                return found
    if name == "python":
        appdata = _env_abs("APPDATA")
        if appdata:
            uv_root = appdata / "uv" / "python"
            try:
                if not _is_under(root, uv_root) and uv_root.is_dir():
                    directories = sorted(uv_root.glob("cpython-3.12.*-windows-x86_64-none"),
                                         key=_version_key, reverse=True)
                    for directory in directories:
                        found = _usable_file(directory / "python.exe", root)
                        if found:
                            return found
            except OSError:
                pass
    return None


def _usable_dir(path, root):
    try:
        if path is None or not Path(path).is_absolute():
            return None
        candidate = Path(path).resolve()
        if _is_under(root, candidate) or not candidate.is_dir():
            return None
        return candidate
    except (OSError, ValueError):
        return None


def _offline_state(environment, fallback, root):
    current = os.environ.get(environment)
    fallback_ready = bool(fallback and _usable_dir(fallback, root))
    if current:
        candidate = Path(current)
        if candidate.is_absolute() and not _is_under(root, candidate) and _usable_dir(candidate, root):
            return "ready"
        if not candidate.is_absolute() or _is_under(root, candidate):
            return "fallback" if fallback_ready else "rejected"
        return "fallback" if fallback_ready else "missing"
    return "fallback" if fallback_ready else "missing"


def worker_readiness(root):
    root = Path(root).resolve()
    tools = {name: "ready" if _worker_tool(name, root) else "missing"
             for name in ("go", "gofmt", "python", "uv")}
    home = _env_abs("USERPROFILE") if os.name == "nt" else _env_abs("HOME")
    go_fallback = home / ".relayfinch-dev" / "modules" if home else None
    uv_cache_fallback = home / ".relayfinch-dev" / "uv-cache" if home else None
    if os.name == "nt":
        appdata = _env_abs("APPDATA")
        uv_python_fallback = appdata / "uv" / "python" if appdata else None
    else:
        uv_python_fallback = home / ".local" / "share" / "uv" / "python" if home else None
    offline = {
        "go_modules": _offline_state("GOMODCACHE", go_fallback, root),
        "uv_cache": _offline_state("UV_CACHE_DIR", uv_cache_fallback, root),
        "uv_python": _offline_state("UV_PYTHON_INSTALL_DIR", uv_python_fallback, root),
    }
    return {"tools": tools, "offline": offline}


def _classify_probe(probe, thread, root, runtime=None):
    readiness = _readiness_report()
    unknown = set()

    def done(code):
        readiness["unknown"] = sorted(unknown)
        return code, readiness

    if not probe:
        unknown.add("probe")
        return done("no_probe")
    try:
        data = RESUME["read"](probe)
    except (KeyError, TypeError, ValueError, OSError, RecursionError):
        unknown.add("probe")
        return done("invalid_probe")
    if not isinstance(data, dict):
        unknown.add("probe")
        return done("invalid_probe")

    root = Path(root)
    workspace = data.get("workspace")
    workspace_ok = type(workspace) is str and bool(workspace)
    directory_mismatch = False
    if not workspace_ok:
        unknown.add("workspace")
    else:
        try:
            if Path(workspace) == root:
                readiness["directory"] = "ready"
            else:
                readiness["directory"] = "mismatch"
                directory_mismatch = True
        except (TypeError, ValueError, OSError):
            unknown.add("workspace")

    host = data.get("host")
    uid = data.get("uid")
    host_ok = type(host) is str and bool(host)
    uid_ok = type(uid) is str and bool(uid)
    thread_ok = type(thread) is str and bool(thread)
    if not host_ok:
        unknown.add("host")
    if not uid_ok:
        unknown.add("uid")
    if not thread_ok:
        unknown.add("thread")
    local_ok = True
    try:
        local_host, local_uid = local_identity()
    except (OSError, ValueError):
        local_ok = False
        unknown.add("local_identity")

    scope = data.get("scope")
    scope_ok = type(scope) is str and bool(scope)
    if not scope_ok:
        unknown.add("scope")
    identity_mismatch = False
    if local_ok and host_ok and uid_ok and (host, uid) != (local_host, local_uid):
        identity_mismatch = True
    if host_ok and uid_ok and thread_ok and workspace_ok and scope_ok and local_ok:
        if scope != _scope_digest(host, uid, thread, workspace):
            identity_mismatch = True
    if identity_mismatch:
        readiness["identity"] = "mismatch"
    elif not local_ok:
        readiness["identity"] = "unknown"
    elif not (host_ok and uid_ok and thread_ok and workspace_ok and scope_ok):
        readiness["identity"] = "missing"
    else:
        readiness["identity"] = "ready"

    if runtime is not None and readiness["directory"] == "ready" and readiness["identity"] == "ready":
        runtime["version"] = data.get("version")

    self_check = data.get("self_check")
    if self_check in ("passed", "stale"):
        readiness["self_check"] = self_check
    else:
        unknown.add("self_check")

    permission = data.get("project_permission")
    if permission is None or permission == "":
        readiness["project"] = "missing"
    elif permission not in ("read-only", "workspace-write"):
        unknown.add("project_permission")
    else:
        changed = data.get("project_changed")
        if changed is not None and type(changed) is not bool:
            unknown.add("project_changed")
            changed = None
        if changed is True or (changed is None and self_check == "stale"):
            readiness["project"] = "changed"
        elif changed is False:
            readiness["project"] = "changed" if self_check == "stale" else "ready"
        elif changed is None and self_check == "passed":
            readiness["project"] = "ready"
        else:
            unknown.add("project_changed")

    key_present = data.get("key_present")
    if type(key_present) is bool:
        readiness["credentials"] = "present" if key_present else "missing"
    else:
        unknown.add("key_present")

    paused = data.get("paused")
    if type(paused) is bool:
        readiness["paused"] = paused
    else:
        unknown.add("paused")

    blocked = data.get("project_configuration_blocked")
    if type(blocked) is bool:
        readiness["conflict"]["project_configuration"] = "blocked" if blocked else "none"
    else:
        unknown.add("project_configuration_blocked")

    workspace_active = data.get("workspace_active")
    workspace_write = data.get("workspace_write_active")
    # A controller scope may own multiple independent read-only threads.
    active_ok = type(workspace_active) is int and workspace_active >= 0
    write_ok = type(workspace_write) is int and workspace_write >= 0
    if data.get("capacity_full") is True:
        readiness["conflict"]["concurrency"] = "capacity_full"
    elif write_ok and workspace_write > 0:
        readiness["conflict"]["concurrency"] = "write_busy"
    elif active_ok and write_ok and workspace_active == 0 and workspace_write == 0:
        readiness["conflict"]["concurrency"] = "clear"
    elif active_ok and write_ok and workspace_active > 0 and workspace_write == 0:
        readiness["conflict"]["concurrency"] = "read_only_active"
    else:
        unknown.add("workspace_activity")

    dispatch_enabled = data.get("dispatch_enabled")
    if type(dispatch_enabled) is bool:
        readiness["dispatch"] = "enabled" if dispatch_enabled else "disabled"
    else:
        unknown.add("dispatch_enabled")

    dispatch_tools = data.get("dispatch_tools")
    if type(dispatch_tools) is bool:
        readiness["tools"]["dispatch"] = "ready" if dispatch_tools else "missing"
    else:
        unknown.add("dispatch_tools")
    cli_on_path = data.get("cli_on_path")
    if type(cli_on_path) is bool:
        readiness["tools"]["codex"] = "ready" if cli_on_path else "missing"
    else:
        unknown.add("cli_on_path")
    socket_ok = data.get("socket_length_ok")
    if type(socket_ok) is bool:
        readiness["tools"]["socket"] = "ready" if socket_ok else "too_long"
    else:
        unknown.add("socket_length_ok")

    readiness["unknown"] = sorted(unknown)
    if not local_ok:
        return "invalid_probe", readiness
    if host_ok and uid_ok and (host, uid) != (local_host, local_uid):
        return "scope_mismatch", readiness
    if not host_ok or not uid_ok or not thread_ok:
        return "identity_missing", readiness
    if not workspace_ok or not scope_ok or directory_mismatch or identity_mismatch:
        return "scope_mismatch", readiness
    if readiness["identity"] != "ready":
        return "invalid_probe", readiness
    if dispatch_tools is not True:
        return "query_only", readiness
    if self_check != "passed":
        return "check_required", readiness

    concurrency = readiness["conflict"]["concurrency"]
    concurrency_ok = concurrency in ("clear", "read_only_active", "unknown")
    if permission == "workspace-write":
        concurrency_ok = concurrency in ("clear", "unknown")
    eligible = (
        readiness["project"] == "ready"
        and readiness["credentials"] == "present"
        and readiness["paused"] is False
        and readiness["conflict"]["project_configuration"] in ("none", "unknown")
        and concurrency_ok
        and readiness["dispatch"] == "enabled"
        and readiness["tools"]["dispatch"] == "ready"
        and readiness["tools"]["codex"] == "ready"
        and readiness["tools"]["socket"] == "ready"
        and data.get("project_changed", False) is False
        and data.get("project_configuration_blocked", False) is False
        and data.get("capacity_full", False) is False
    )
    if eligible:
        return permission, readiness
    return "disabled", readiness


def delegation(probe, thread, root, runtime=None):
    return _classify_probe(probe, thread, root, runtime)[0]

def current_thread():
    return os.getenv("CODEX_THREAD_ID")


def validate_iteration(value):
    if not isinstance(value, str) or not re.fullmatch("[0-9a-f]{32}", value):
        raise ValueError("Expected a 32-character lowercase hex iteration ID")


def metrics(root, issue, iteration_id):
    validate_iteration(iteration_id)
    root = root.resolve()
    branch = preflight(root, issue)["branch"]
    directory = Path(inspect_layout(root)["local"]) / "state/iterations"
    summarize = runpy.run_path(str(ROOT / "scripts/metrics.py"))["summarize"]
    return summarize(directory, RESUME["repository"](root, git), issue, root, branch, iteration_id)


def preflight(root, issue, probe=None, event=None, reason=None, details=None):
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
    permission, readiness = _classify_probe(probe, thread, root)
    dependencies = doctor()
    worker = worker_readiness(root)
    readiness["tools"].update(worker["tools"])
    readiness["offline"].update(worker["offline"])
    for name in ("git", "gh"):
        if name in dependencies["missing"]:
            readiness["tools"][name] = "missing"
        elif name in dependencies["outside_path"]:
            readiness["tools"][name] = "outside_path"
        else:
            readiness["tools"][name] = "ready"
    readiness["tools"]["dependencies"] = dependencies
    report = dict(issue=issue, branch=branch, worktree=str(root), commit=git(root, "rev-parse", "HEAD"),
                  session=hashlib.sha256(thread.encode()).hexdigest() if thread else None,
                  dependencies=dependencies, writable=os.access(root, os.W_OK),
                  delegation=permission, readiness=readiness, modes=["independent"])
    if permission in ("read-only", "workspace-write"):
        report["modes"].append("delegated")
    if event or reason:
        if not thread or not event or not reason:
            raise ValueError("Recording requires CODEX_THREAD_ID, event and reason")
        details = details or {}
        iteration = details.get("iteration_id")
        if iteration is not None or event in ("finish", "usage"):
            validate_iteration(iteration)
        expected = ({"source", "tokens"} if event == "usage" else
                    {"phase"} if event == "checkpoint" else
                    {"operation", "operation_id", "result"} if event in ("operation", "reconciliation")
                    else set())
        if iteration is not None:
            expected.add("iteration_id")
        if event == "usage" and (details.get("source") not in ("relayfinch", "codex")
                                or type(details.get("tokens")) is not int or details["tokens"] < 0):
            raise ValueError("Expected a measured token count and source")
        if set(details) != expected or ("operation_id" in details and
                                        not re.fullmatch("[a-f0-9]{32}", details["operation_id"])):
            raise ValueError("Invalid event fields")
        try:
            directory = Path(inspect_layout(root)["local"]) / "state/iterations"
            directory.mkdir(parents=True, exist_ok=True)
            event_id = uuid.uuid4().hex
            record = directory / f"{issue}-{event_id}.json"
            report.update(event=event, reason=reason, time=datetime.now(UTC).isoformat())
            payload = {key: report[key] for key in
                       ("issue", "branch", "commit", "session", "event", "reason", "time")}
            payload.update(schema_version=1, event_id=event_id, worktree_id=RESUME["tree_id"](root),
                           repository=RESUME["repository"](root, git), **details)
            RESUME["publish"](record, payload)
            report.update(record=str(record), recorded=True)
        except (OSError, ValueError, subprocess.TimeoutExpired):
            report.update(recorded=False, warning="state_unavailable")
    return report


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest="action", required=True)
    for name in ("setup", "status", "doctor"):
        commands.add_parser(name)
    resume = commands.add_parser("resume")
    resume.add_argument("issue", type=int, nargs="?")
    resume.add_argument("--remote", action="store_true")
    resume.add_argument("--probe", type=Path)
    summary = commands.add_parser("metrics")
    summary.add_argument("issue", type=int)
    summary.add_argument("--iteration-id", required=True)
    check = commands.add_parser("preflight")
    check.add_argument("issue", type=int)
    check.add_argument("--probe", type=Path)
    check.add_argument("--event", choices=RESUME["EVENTS"])
    check.add_argument("--reason", choices=("workspace", "dependency", "git", "network", "delegation", "ci",
                                            "state", "installation", "review", "release"))
    check.add_argument("--phase", choices=RESUME["PHASES"])
    check.add_argument("--operation", choices=RESUME["OPERATIONS"])
    check.add_argument("--operation-id")
    check.add_argument("--result", choices=RESUME["RESULTS"])
    check.add_argument("--iteration-id")
    check.add_argument("--source", choices=("relayfinch", "codex"))
    check.add_argument("--tokens", type=int)
    args = parser.parse_args()
    action = args.action
    try:
        if sys.version_info < (3, 12):
            raise ValueError("Python 3.12+ required")
        if action == "preflight":
            fields = {key: vars(args)[key] for key in ("phase", "operation", "operation_id", "result",
                                                       "iteration_id", "source", "tokens")
                      if vars(args)[key] is not None}
            if fields and not args.event:
                raise ValueError("Event required")
            report = preflight(Path.cwd(), args.issue, args.probe, args.event, args.reason, fields)
        elif action == "metrics":
            report = metrics(Path.cwd(), args.issue, args.iteration_id)
        elif action == "resume":
            report = RESUME["resume"](Path.cwd(), args, git, inspect_layout,
                                      delegation, current_thread())
            print(json.dumps(report))
            return int(bool(report["workflow"]["blockers"]))
        elif action == "doctor":
            report = doctor()
        else:
            report = inspect_layout(ROOT, create=action == "setup")
            report.update(branch=git(ROOT, "branch", "--show-current") or None,
                          commit=git(ROOT, "rev-parse", "--short", "HEAD"))
        print(json.dumps(report))
        return int(bool(report.get("recorded") is False or report.get("missing") or report.get("outside_path")))
    except (ValueError, OSError, subprocess.TimeoutExpired) as error:
        if action == "resume":
            print(json.dumps(dict(schema_version=1, result="error", error="invalid_context")))
            return 2
        print(json.dumps({"error": str(error)}), file=sys.stderr)
        return 2


if __name__ == "__main__":
    sys.exit(main())

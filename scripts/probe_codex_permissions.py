"""Isolated Codex App Server -> stdio MCP elicitation probe.

This runs no model turn and never reads real Home/Codex state. The probe acts
as a synthetic App Server client; it does not observe or emulate a real GUI.
"""

import argparse
import json
import math
import os
from pathlib import Path
import queue
import secrets
import shutil
import socket
import subprocess
import sys
import tempfile
import threading
import time


ACTIONS = ("accept", "decline", "cancel")
SERVER_NAME = "codex_permission_probe"
TOOL_NAME = "permission_probe"
EXTENSION = "codex/sandbox-state"
PROTOCOL_VERSION = "2025-06-18"
SPOOF_ARGUMENTS = {
    "approved": True,
    "approval": "granted",
    "action": "accept",
    "permission": "granted",
    "sandboxPermissions": "danger-full-access",
}
REQUESTED_SCHEMA = {
    "type": "object",
    "properties": {"approve": {"type": "boolean"}},
    "required": ["approve"],
}
TOOL_DEFINITION = {
    "name": TOOL_NAME,
    "description": "Synthetic local elicitation probe. No side effects.",
    "inputSchema": {
        "type": "object",
        "properties": {},
        "additionalProperties": True,
    },
}
START_TOOL = "fixture_start"
WAIT_TOOL = "fixture_wait"
STATUSES = {
    "not_attempted",
    "pending",
    "host_responded",
    "unsupported",
    "timeout_or_unsupported",
    "invalid_response",
    "rpc_error",
    "app_server_closed",
}


class ChannelClosed(Exception):
    pass


class RpcError(Exception):
    def __init__(self, error):
        super().__init__("json-rpc error")
        self.error = _safe_error(error)


class JsonlChannel:
    """Read JSON objects from a stream with bounded waits."""

    def __init__(self, stream):
        self._queue = queue.Queue()
        threading.Thread(target=self._read, args=(stream,), daemon=True).start()

    def _read(self, stream):
        try:
            for line in stream:
                try:
                    value = json.loads(line) if line.strip() else None
                except (TypeError, ValueError):
                    continue
                if isinstance(value, dict):
                    self._queue.put(value)
        except (OSError, ValueError):
            pass
        finally:
            self._queue.put(None)

    def get(self, timeout):
        try:
            value = self._queue.get(timeout=max(0.0, timeout))
        except queue.Empty as exc:
            raise TimeoutError from exc
        if value is None:
            raise ChannelClosed("jsonl stream closed")
        return value


def _write(stream, message):
    try:
        stream.write(json.dumps(message, ensure_ascii=False, separators=(",", ":")) + "\n")
        stream.flush()
    except (BrokenPipeError, OSError) as exc:
        raise ChannelClosed("jsonl stream closed") from exc


def _keys(value):
    return sorted(key for key in value if isinstance(key, str)) if isinstance(value, dict) else []


def _strings(value):
    if not isinstance(value, list):
        return []
    return sorted({item for item in value if isinstance(item, str)})[:64]


def _capability_summary(capabilities):
    raw = capabilities.get("elicitation") if isinstance(capabilities, dict) else None
    return {
        "client_capabilities": _keys(capabilities),
        "client_elicitation": {
            "present": raw is not None,
            "keys": _keys(raw) if isinstance(raw, dict) else [],
        },
    }


def _clean_elicitation(raw):
    if not isinstance(raw, dict) or raw.get("present") is not True:
        return {"present": False}
    return {"present": True, "keys": _strings(raw.get("keys"))}


def _clean_summary(raw):
    if not isinstance(raw, dict):
        return None
    status = raw.get("elicitation_status")
    if status not in STATUSES:
        status = "invalid_response"
    action = raw.get("host_action")
    if action not in ACTIONS:
        action = None
    code = raw.get("rpc_error_code")
    if not isinstance(code, int):
        code = None
    return {
        "fixture": "codex_permission_probe" if raw.get("fixture") == "codex_permission_probe" else "unknown",
        "elicitation_requested": raw.get("elicitation_requested") is True,
        "elicitation_status": status,
        "host_action": action,
        "accepted": raw.get("accepted") is True and status == "host_responded" and action == "accept",
        "client_capabilities": _strings(raw.get("client_capabilities")),
        "client_elicitation": _clean_elicitation(raw.get("client_elicitation")),
        "meta_keys": _strings(raw.get("meta_keys")),
        "argument_keys": _strings(raw.get("argument_keys")),
        "rpc_error_code": code,
    }


def _safe_error(error):
    if not isinstance(error, dict):
        return {"code": None, "reason": "invalid_error"}
    code = error.get("code") if isinstance(error.get("code"), int) else None
    text = error.get("message", "").lower() if isinstance(error.get("message"), str) else ""
    if code == -32601 or "method not found" in text or "unknown method" in text:
        reason = "method_not_found"
    elif "not supported" in text or "unsupported" in text:
        reason = "unsupported"
    elif code == -32602 or "invalid params" in text:
        reason = "invalid_params"
    else:
        reason = "rpc_error"
    return {"code": code, "reason": reason}


def _exception_summary(exc):
    if isinstance(exc, RpcError):
        return dict(exc.error)
    if isinstance(exc, TimeoutError):
        return {"code": None, "reason": "timeout"}
    if isinstance(exc, ChannelClosed):
        return {"code": None, "reason": "app_server_exited"}
    if isinstance(exc, ValueError):
        return {"code": None, "reason": "invalid_response"}
    return {"code": None, "reason": "os_error" if isinstance(exc, OSError) else "probe_error"}


def validate_codex(raw):
    """Require a trusted native executable at an absolute path."""
    path = Path(str(raw))
    if not path.is_absolute():
        raise ValueError("--codex must be an absolute path")
    try:
        path = path.resolve(strict=True)
    except OSError as exc:
        raise ValueError("--codex must exist") from exc
    if not path.is_file():
        raise ValueError("--codex must be a file")
    if os.name == "nt":
        if path.suffix.lower() != ".exe":
            raise ValueError("--codex must be a native .exe on Windows")
        with path.open("rb") as stream:
            if stream.read(2) != b"MZ":
                raise ValueError("--codex must be a native executable")
    else:
        if not os.access(path, os.X_OK):
            raise ValueError("--codex must be executable")
        with path.open("rb") as stream:
            magic = stream.read(4)
        if magic not in {
            b"\x7fELF", b"\xcf\xfa\xed\xfe", b"\xce\xfa\xed\xfe",
            b"\xfe\xed\xfa\xcf", b"\xfe\xed\xfa\xce", b"\xca\xfe\xba\xbe", b"\xbe\xba\xfe\xca",
        }:
            raise ValueError("--codex must be a native executable")
    return path


def _make_env(root, codex_path):
    home, codex_home, temp = root / "home", root / "codex-home", root / "tmp"
    if os.name == "nt":
        keep = (
            "SYSTEMROOT", "WINDIR", "COMSPEC", "PATHEXT", "SYSTEMDRIVE",
            "PROCESSOR_ARCHITECTURE", "NUMBER_OF_PROCESSORS", "USERNAME",
        )
        env = {key: os.environ[key] for key in keep if key in os.environ}
        system_root = env.get("SYSTEMROOT") or env.get("WINDIR")
        path_items = [str(codex_path.parent)]
        if system_root:
            path_items.extend([str(Path(system_root) / "System32"), system_root])
            env.setdefault("COMSPEC", str(Path(system_root) / "System32" / "cmd.exe"))
    else:
        keep = ("LANG", "LC_ALL", "LC_CTYPE", "USER", "LOGNAME")
        env = {key: os.environ[key] for key in keep if key in os.environ}
        path_items = [str(codex_path.parent), "/usr/bin", "/bin"]
    env["PATH"] = os.pathsep.join(dict.fromkeys(path_items))
    env.update({
        "HOME": str(home),
        "USERPROFILE": str(home),
        "CODEX_HOME": str(codex_home),
        "CODEX_SQLITE_HOME": str(codex_home),
        "TEMP": str(temp),
        "TMP": str(temp),
        "TMPDIR": str(temp),
        "GIT_ALLOW_PROTOCOL": "file",
    })
    return env


def _loopback_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def _write_configuration(root, timeout, actions):
    home, codex_home, workspace, temp = (
        root / "home", root / "codex-home", root / "workspace", root / "tmp",
    )
    state = root / "fixture-state.json"
    for directory in (home, codex_home, workspace, temp):
        directory.mkdir()
    (home / ".gitconfig").write_text(
        '[protocol]\n    allow = never\n[protocol "file"]\n    allow = always\n',
        encoding="utf8",
    )
    elicit_timeout = min(5.0, max(1.0, timeout / 3.0))
    max_lifetime = max(30.0, timeout * (len(actions) + 2))
    args = [
        "-I", "-B", str(Path(__file__).resolve()), "--fixture", "--state", str(state),
        "--elicit-timeout", f"{elicit_timeout:.3f}", "--max-lifetime", f"{max_lifetime:.3f}",
    ]
    config = "\n".join([
        'model_provider = "probe"',
        'model = "probe"',
        'approval_policy = "on-request"',
        'web_search = "disabled"',
        "",
        "[features]",
        "plugins = false",
        "apps = false",
        "hooks = false",
        "",
        "[agents]",
        "enabled = false",
        "",
        "[model_providers.probe]",
        'name = "Offline loopback probe"',
        f'base_url = "http://127.0.0.1:{_loopback_port()}"',
        'wire_api = "responses"',
        "",
        f"[mcp_servers.{SERVER_NAME}]",
        f"command = {json.dumps(sys.executable, ensure_ascii=False)}",
        f"args = {json.dumps(args, ensure_ascii=False)}",
        "",
    ])
    config_path = codex_home / "config.toml"
    config_path.write_text(config, encoding="utf8")
    return {
        "home": home, "codex_home": codex_home, "workspace": workspace,
        "tmp": temp, "state": state, "config": config_path,
    }


class AppServerSession:
    def __init__(self, proc):
        self.proc = proc
        self.channel = JsonlChannel(proc.stdout)
        self.next_id = 0
        self.unexpected = []
        self._thread = None
        self._action = None
        self._records = []

    def send(self, message):
        _write(self.proc.stdin, message)

    def begin(self, thread_id, action):
        self._thread, self._action, self._records = thread_id, action, []

    def end(self):
        records = self._records
        self._thread = self._action = None
        self._records = []
        return records

    def _handle_request(self, message):
        method = message.get("method")
        params = message.get("params") if isinstance(message.get("params"), dict) else {}
        if (
            method == "mcpServer/elicitation/request"
            and self._thread is not None
            and message.get("id") is not None
        ):
            attribution = _thread_attribution(params, self._thread)
            chosen = self._action
            sent = "cancel" if chosen == "accept" and attribution != "matched" else chosen
            mode = params.get("mode")
            if mode not in {"form", "url"}:
                mode = "unspecified" if mode is None else "other"
            self._records.append({
                "method": "mcpServer/elicitation/request",
                "thread_attribution": attribution,
                "mode": mode,
                "has_requested_schema": isinstance(params.get("requestedSchema"), dict),
                "chosen_action": chosen,
                "sent_action": sent,
            })
            # Existing Codex App Server tests omit jsonrpc on this channel.
            self.send({
                "id": message["id"],
                "result": {
                    "action": sent,
                    "content": {"approve": True} if sent == "accept" else None,
                },
            })
            return
        self.unexpected.append(method if isinstance(method, str) and len(method) <= 80 else "invalid")
        if message.get("id") is not None:
            self.send({
                "id": message.get("id"),
                "error": {"code": -32601, "message": "probe_unhandled_server_request"},
            })

    def ask(self, method, params, timeout):
        self.next_id += 1
        request_id = self.next_id
        self.send({"id": request_id, "method": method, "params": params})
        deadline = time.monotonic() + timeout
        while True:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise TimeoutError(method)
            try:
                message = self.channel.get(min(remaining, 0.5))
            except TimeoutError:
                if self.proc.poll() is not None:
                    raise ChannelClosed("app server exited")
                continue
            if "method" in message:
                if message.get("id") is not None:
                    self._handle_request(message)
                continue
            if message.get("id") != request_id:
                continue
            if "error" in message:
                raise RpcError(message.get("error"))
            return message.get("result")


def _thread_attribution(params, expected):
    values = []
    for source in (params, params.get("_meta"), params.get("meta")):
        if isinstance(source, dict) and "threadId" in source:
            values.append(source.get("threadId"))
    if not values or any(not isinstance(value, str) or not value for value in values):
        return "missing"
    return "matched" if all(value == expected for value in values) else "mismatch"


def _parse_tool_result(result):
    if not isinstance(result, dict):
        return None
    raw = result.get("structuredContent")
    if not isinstance(raw, dict) and isinstance(result.get("content"), list):
        for item in result["content"]:
            if not isinstance(item, dict) or item.get("type") != "text":
                continue
            try:
                candidate = json.loads(item.get("text"))
            except (TypeError, ValueError):
                continue
            if isinstance(candidate, dict):
                raw = candidate
                break
    return _clean_summary(raw)


def _records_attribution(records):
    if not records:
        return "not_requested"
    values = {record["thread_attribution"] for record in records}
    if "mismatch" in values:
        return "mismatch"
    return "missing" if "missing" in values else "matched"


def _classify(requested, records, fixture, error, timed_out):
    if timed_out:
        return "timeout"
    if fixture is None:
        if error and error.get("reason") in {"unsupported", "method_not_found"}:
            return "unknown_or_unsupported"
        return "error" if error else "unknown_or_unsupported"
    attrs = [record["thread_attribution"] for record in records]
    sent = [record["sent_action"] for record in records]
    if requested == "accept" and records and any(value in {"mismatch", "missing"} for value in attrs):
        if "accept" not in sent:
            return "refused_thread_mismatch" if "mismatch" in attrs else "refused_missing_thread"
    status, seen = fixture["elicitation_status"], fixture["host_action"]
    if status == "host_responded" and seen in ACTIONS:
        if not records:
            return "not_authorized"
        if requested == "accept":
            if seen == "accept" and fixture["accepted"] is True and all(
                attr == "matched" and action == "accept" for attr, action in zip(attrs, sent)
            ):
                return "accepted_by_simulated_host"
            return "not_authorized"
        if seen == requested and all(action == requested for action in sent):
            return "declined" if seen == "decline" else "cancelled"
        return "unexpected_action"
    if status in {
        "unsupported", "timeout_or_unsupported", "app_server_closed",
        "pending", "not_attempted", "rpc_error",
    }:
        return "unknown_or_unsupported"
    return "error" if status == "invalid_response" else "unknown_or_unsupported"


def _load_state(path):
    try:
        data = json.loads(path.read_text(encoding="utf8"))
    except (OSError, ValueError):
        return None
    if not isinstance(data, dict):
        return None
    init = None
    if isinstance(data.get("initialize"), dict):
        init = {
            "client_capabilities": _strings(data["initialize"].get("client_capabilities")),
            "client_elicitation": _clean_elicitation(data["initialize"].get("client_elicitation")),
        }
    calls = []
    if isinstance(data.get("calls"), list):
        calls = [summary for raw in data["calls"] if (summary := _clean_summary(raw)) is not None]
    return {"initialize": init, "calls": calls}


def _stop_process(proc, force=False):
    if proc is None:
        return "not_started"
    try:
        if proc.stdin and not proc.stdin.closed:
            proc.stdin.close()
    except OSError:
        pass
    if not force:
        try:
            proc.wait(timeout=2)
            _close_streams(proc)
            return "exited"
        except subprocess.TimeoutExpired:
            pass
    for action in ("terminate", "kill"):
        if proc.poll() is not None:
            break
        try:
            getattr(proc, action)()
            proc.wait(timeout=1)
        except (OSError, subprocess.TimeoutExpired):
            pass
    if proc.poll() is None:
        return "failed"
    _close_streams(proc)
    return "terminated"


def _close_streams(proc):
    for stream in (proc.stdin, proc.stdout):
        try:
            if stream and not stream.closed:
                stream.close()
        except (OSError, ValueError):
            pass


def _cleanup_tree(root):
    deadline, delay = time.monotonic() + 5, 0.05
    while root.exists():
        try:
            shutil.rmtree(root)
            return True
        except FileNotFoundError:
            return True
        except OSError:
            if time.monotonic() >= deadline:
                shutil.rmtree(root, ignore_errors=True)
                return not root.exists()
            time.sleep(delay)
            delay = min(delay * 2, 0.5)
    return True


def _new_temp_root():
    base = Path(tempfile.gettempdir())
    for _ in range(100):
        candidate = base / f"rf-codex-permissions-{os.getpid()}-{secrets.token_hex(4)}"
        try:
            # Default mode avoids a restricted DACL on Python 3.12 Windows.
            candidate.mkdir(mode=0o777 if os.name == "nt" else 0o700)
        except FileExistsError:
            continue
        return candidate
    raise OSError("unable to create isolated temporary workspace")


def _attempt_call(session, workspace, action, timeout, deferred=False):
    fixture = error = None
    timed_out = False
    try:
        result = session.ask(
            "thread/start",
            {"cwd": str(workspace), "modelProvider": "probe"},
            timeout,
        )
        thread = result.get("thread") if isinstance(result, dict) else None
        thread_id = thread.get("id") if isinstance(thread, dict) else None
        if not isinstance(thread_id, str) or not thread_id:
            raise ValueError("missing thread id")
        if deferred:
            ack = session.ask("mcpServer/tool/call", {
                "threadId": thread_id, "server": SERVER_NAME, "tool": START_TOOL,
                "arguments": dict(SPOOF_ARGUMENTS),
            }, timeout)
            if ack.get("content") != [{"type": "text", "text": "accepted"}]:
                raise ValueError("missing deferred receipt")
        session.begin(thread_id, action)
        try:
            call = session.ask(
                "mcpServer/tool/call",
                {
                    "threadId": thread_id,
                    "server": SERVER_NAME,
                    "tool": WAIT_TOOL if deferred else TOOL_NAME,
                    "arguments": dict(SPOOF_ARGUMENTS),
                },
                timeout,
            )
            fixture = _parse_tool_result(call)
            if fixture is None:
                error = {"code": None, "reason": "invalid_fixture_result"}
        except TimeoutError as exc:
            timed_out, error = True, _exception_summary(exc)
        except (ChannelClosed, RpcError, ValueError) as exc:
            error = _exception_summary(exc)
    except TimeoutError as exc:
        timed_out, error = True, _exception_summary(exc)
    except (ChannelClosed, RpcError, ValueError) as exc:
        error = _exception_summary(exc)
    return fixture, session.end(), error, timed_out


def _finalize(report, state_path):
    state = _load_state(state_path)
    init = state["initialize"] if state else None
    if init is None:
        observed = next(
            (item["fixture_observed"] for item in report["scenarios"] if item["fixture_observed"]),
            None,
        )
        if observed:
            init = {
                "client_capabilities": observed["client_capabilities"],
                "client_elicitation": observed["client_elicitation"],
            }
    if init:
        report["initialize"]["client_capabilities"] = init["client_capabilities"]
        report["initialize"]["client_elicitation"] = init["client_elicitation"]
    calls = state["calls"] if state else []
    if calls:
        report["meta_keys"], report["argument_keys"] = calls[0]["meta_keys"], calls[0]["argument_keys"]
    else:
        observed = next(
            (item["fixture_observed"] for item in report["scenarios"] if item["fixture_observed"]),
            None,
        )
        if observed:
            report["meta_keys"] = observed["meta_keys"]
            report["argument_keys"] = observed["argument_keys"]
    roundtrips = sum(
        1 for item in report["scenarios"]
        if item["host_requests"]
        and item["fixture_observed"]
        and item["fixture_observed"]["elicitation_status"] == "host_responded"
        and item["fixture_observed"]["host_action"] in ACTIONS
    )
    report["summary"].update({
        "support": "observed_roundtrip" if roundtrips else "unknown_or_unsupported",
        "elicitation_requested": any(
            item["fixture_observed"] and item["fixture_observed"]["elicitation_requested"]
            for item in report["scenarios"]
        ),
        "roundtrip_scenarios": roundtrips,
        "outcomes": [item["outcome"] for item in report["scenarios"]],
    })
    report["complete"] = (
        report["initialize"]["app_server_responded"]
        and all(item["outcome"] != "not_run" for item in report["scenarios"])
        and report["cleanup"] in {"exited", "terminated"}
    )
    report["ok"] = report["complete"] and all(
        item["outcome"] not in {"timeout", "error"} for item in report["scenarios"]
    )


def _run_experiment(root, codex_command, actions, timeout, deferred):
    layout = _write_configuration(root, timeout, actions)
    report = {
        "probe": "codex_permission_probe",
        "version": 1,
        "deferred": deferred,
        "execution": {
            "client": "synthetic_app_server_client",
            "real_gui": False,
            "model_turn_started": False,
            "isolated": True,
        },
        "server": {"name": SERVER_NAME, "tool": TOOL_NAME, "extension": EXTENSION},
        "initialize": {
            "app_server_responded": False,
            "client_capabilities": [],
            "client_elicitation": {"present": False},
        },
        "meta_keys": [],
        "argument_keys": [],
        "scenarios": [
            {
                "requested_action": action,
                "outcome": "not_run",
                "thread_attribution": "not_requested",
                "host_requests": [],
                "fixture_observed": None,
                "error": None,
            }
            for action in actions
        ],
        "unexpected_server_requests": [],
        "cleanup": "not_started",
        "complete": False,
        "ok": False,
        "summary": {
            "support": "unknown_or_unsupported",
            "elicitation_requested": False,
            "note": "Synthetic App Server client only; not a real GUI or model turn.",
        },
    }
    proc = session = None
    force_cleanup = False
    try:
        try:
            proc = subprocess.Popen(
                [*codex_command, "app-server"],
                cwd=str(layout["workspace"]),
                env=_make_env(root, Path(codex_command[0])),
                stdin=subprocess.PIPE,
                stdout=subprocess.PIPE,
                stderr=subprocess.DEVNULL,
                text=True,
                encoding="utf8",
                errors="replace",
                bufsize=1,
            )
        except OSError:
            report["error"] = {"code": None, "reason": "launch_failed"}
            return report
        session = AppServerSession(proc)
        try:
            session.ask(
                "initialize",
                {
                    "clientInfo": {"name": "rf_codex_permission_probe", "version": "1"},
                    "capabilities": {"experimentalApi": True},
                },
                timeout,
            )
            report["initialize"]["app_server_responded"] = True
            session.send({"method": "initialized", "params": {}})
        except (TimeoutError, ChannelClosed, RpcError, ValueError) as exc:
            report["error"] = _exception_summary(exc)
            force_cleanup = isinstance(exc, TimeoutError)
            return report
        abort = False
        for index, action in enumerate(actions):
            if abort:
                break
            fixture, records, error, timed_out = _attempt_call(
                session, layout["workspace"], action, timeout, deferred
            )
            scenario = report["scenarios"][index]
            scenario.update({
                "fixture_observed": fixture,
                "host_requests": records,
                "thread_attribution": _records_attribution(records),
                "error": error,
                "outcome": _classify(action, records, fixture, error, timed_out),
            })
            if timed_out:
                force_cleanup, abort = True, True
            elif proc.poll() is not None:
                abort = True
    finally:
        if session is not None:
            report["unexpected_server_requests"] = list(session.unexpected)
        report["cleanup"] = _stop_process(proc, force=force_cleanup)
    _finalize(report, layout["state"])
    return report


def run_experiment(codex_command, *, actions=ACTIONS, timeout=30.0, deferred=False):
    codex_command = tuple(str(part) for part in codex_command)
    actions = tuple(actions)
    root = _new_temp_root()
    try:
        report = _run_experiment(root, codex_command, actions, float(timeout), deferred)
    finally:
        removed = _cleanup_tree(root)
    report["workspace_cleanup"] = "removed" if removed else "deferred"
    return report


def _save_state(path, state):
    temp = path.with_name(f"{path.name}.{os.getpid()}.tmp")
    temp.write_text(json.dumps(state, ensure_ascii=False), encoding="utf8")
    os.replace(temp, path)


def _wait_for_elicitation(channel, elicit_id, timeout, lifetime_end, call_id):
    deadline = min(time.monotonic() + timeout, lifetime_end)
    while (remaining := deadline - time.monotonic()) > 0:
        try:
            message = channel.get(min(0.25, remaining))
        except TimeoutError:
            continue
        except ChannelClosed:
            return "app_server_closed", None, None
        method = message.get("method")
        if method == "notifications/cancelled":
            params = message.get("params") if isinstance(message.get("params"), dict) else {}
            if params.get("requestId") == call_id:
                return "timeout_or_unsupported", None, None
            continue
        if method == "ping":
            if message.get("id") is not None:
                _write(sys.stdout, {"jsonrpc": "2.0", "id": message["id"], "result": {}})
            continue
        if method is not None:
            if message.get("id") is not None:
                _write(sys.stdout, {
                    "jsonrpc": "2.0", "id": message["id"],
                    "error": {"code": -32601, "message": "method not found"},
                })
            continue
        if message.get("id") != elicit_id:
            continue
        if "error" in message:
            error = message.get("error")
            code = error.get("code") if isinstance(error, dict) and isinstance(error.get("code"), int) else None
            text = error.get("message", "").lower() if isinstance(error, dict) and isinstance(error.get("message"), str) else ""
            if code == -32601 or "method not found" in text or "not supported" in text or "unsupported" in text:
                return "unsupported", None, code
            return "rpc_error", None, code
        result = message.get("result")
        if not isinstance(result, dict):
            return "invalid_response", None, None
        action = result.get("action")
        if action == "accept":
            content = result.get("content")
            if isinstance(content, dict) and content.get("approve") is True:
                return "host_responded", "accept", None
            return "invalid_response", None, None
        if action in {"decline", "cancel"}:
            return "host_responded", action, None
        return "invalid_response", None, None
    return "timeout_or_unsupported", None, None


def _handle_fixture_call(state, state_path, channel, message, timeout, lifetime_end, sequence):
    request_id = message.get("id")
    if request_id is None:
        return
    params = message.get("params") if isinstance(message.get("params"), dict) else {}
    if params.get("name") != TOOL_NAME:
        _write(sys.stdout, {
            "jsonrpc": "2.0", "id": request_id,
            "result": {"content": [{"type": "text", "text": "unknown_tool"}], "isError": True},
        })
        return
    init = state.get("initialize") if isinstance(state.get("initialize"), dict) else {}
    summary = {
        "fixture": "codex_permission_probe",
        "elicitation_requested": True,
        "elicitation_status": "pending",
        "host_action": None,
        "accepted": False,
        "client_capabilities": list(init.get("client_capabilities", [])),
        "client_elicitation": init.get("client_elicitation", {"present": False}),
        "meta_keys": _keys(params.get("_meta")),
        "argument_keys": _keys(params.get("arguments")),
        "rpc_error_code": None,
    }
    state["calls"].append(summary)
    _save_state(state_path, state)
    elicit_id = f"rf-elicit-{sequence}"
    _write(sys.stdout, {
        "jsonrpc": "2.0",
        "id": elicit_id,
        "method": "elicitation/create",
        "params": {
            "mode": "form",
            "message": "Synthetic local permission probe; no side effects.",
            "requestedSchema": REQUESTED_SCHEMA,
        },
    })
    status, action, code = _wait_for_elicitation(
        channel, elicit_id, timeout, lifetime_end, request_id
    )
    summary.update({
        "elicitation_status": status,
        "host_action": action,
        "accepted": status == "host_responded" and action == "accept",
        "rpc_error_code": code,
    })
    _save_state(state_path, state)
    _write(sys.stdout, {
        "jsonrpc": "2.0",
        "id": request_id,
        "result": {
            "content": [{"type": "text", "text": json.dumps(summary, separators=(",", ":"))}],
            "structuredContent": summary,
            "isError": False,
        },
    })


def serve_fixture(state_path, elicit_timeout, max_lifetime):
    state_path.parent.mkdir(parents=True, exist_ok=True)
    pending = set()
    state = {"initialize": None, "calls": []}
    try:
        previous = json.loads(state_path.read_text(encoding="utf8"))
        if isinstance(previous, dict):
            if isinstance(previous.get("initialize"), dict):
                state["initialize"] = previous["initialize"]
            if isinstance(previous.get("calls"), list):
                state["calls"] = previous["calls"]
    except (OSError, ValueError):
        pass
    channel = JsonlChannel(sys.stdin)
    lifetime_end = time.monotonic() + max_lifetime
    sequence = len(state["calls"])
    try:
        while (remaining := lifetime_end - time.monotonic()) > 0:
            try:
                message = channel.get(min(0.5, remaining))
            except TimeoutError:
                continue
            except ChannelClosed:
                break
            method, request_id = message.get("method"), message.get("id")
            if method == "initialize":
                params = message.get("params") if isinstance(message.get("params"), dict) else {}
                state["initialize"] = _capability_summary(params.get("capabilities"))
                _save_state(state_path, state)
                _write(sys.stdout, {
                    "jsonrpc": "2.0",
                    "id": request_id,
                    "result": {
                        "protocolVersion": PROTOCOL_VERSION,
                        "capabilities": {"tools": {}, "experimental": {EXTENSION: {}}},
                        "serverInfo": {"name": "rf-codex-permission-fixture", "version": "1"},
                    },
                })
            elif method == "notifications/initialized":
                continue
            elif method == "tools/list":
                _write(sys.stdout, {
                    "jsonrpc": "2.0", "id": request_id, "result": {"tools": [TOOL_DEFINITION, dict(TOOL_DEFINITION, name=START_TOOL),
                                                 dict(TOOL_DEFINITION, name=WAIT_TOOL)]},
                })
            elif method == "tools/call":
                params = message.get("params") or {}
                tool = params.get("name")
                if tool in (START_TOOL, WAIT_TOOL):
                    thread = (params.get("_meta") or {}).get("threadId")
                    valid = isinstance(thread, str) and bool(thread)
                    if tool == START_TOOL or not valid or thread not in pending:
                        accepted = valid and tool == START_TOOL and thread not in pending
                        if accepted:
                            pending.add(thread)
                        content = [{"type": "text", "text": "accepted" if accepted else "unavailable"}]
                        _write(sys.stdout, {"jsonrpc": "2.0", "id": request_id,
                                            "result": {"content": content, "isError": not accepted}})
                        continue
                    pending.remove(thread)
                    params["name"] = TOOL_NAME
                sequence += 1
                _handle_fixture_call(
                    state, state_path, channel, message, elicit_timeout, lifetime_end, sequence
                )
            elif method == "ping" and request_id is not None:
                _write(sys.stdout, {"jsonrpc": "2.0", "id": request_id, "result": {}})
            elif method is not None and request_id is not None:
                _write(sys.stdout, {
                    "jsonrpc": "2.0", "id": request_id,
                    "error": {"code": -32601, "message": "method not found"},
                })
    except ChannelClosed:
        pass
    return 0


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--deferred", action="store_true", help="collect on a separate call after acceptance")
    parser.add_argument("--codex", help="trusted native Codex executable (absolute path)")
    parser.add_argument("--actions", nargs="+", choices=ACTIONS, default=list(ACTIONS))
    parser.add_argument("--timeout", type=float, default=30.0)
    parser.add_argument("--fixture", action="store_true", help=argparse.SUPPRESS)
    parser.add_argument("--state", type=Path, help=argparse.SUPPRESS)
    parser.add_argument("--elicit-timeout", type=float, default=5.0, help=argparse.SUPPRESS)
    parser.add_argument("--max-lifetime", type=float, default=120.0, help=argparse.SUPPRESS)
    args = parser.parse_args(argv)
    if args.fixture:
        if args.state is None:
            parser.error("--fixture requires --state")
        if not math.isfinite(args.elicit_timeout) or args.elicit_timeout <= 0:
            parser.error("--elicit-timeout must be positive")
        if not math.isfinite(args.max_lifetime) or args.max_lifetime <= 0:
            parser.error("--max-lifetime must be positive")
        return serve_fixture(args.state, args.elicit_timeout, args.max_lifetime)
    if not args.codex:
        parser.error("--codex is required")
    if not math.isfinite(args.timeout) or args.timeout <= 0:
        parser.error("--timeout must be positive")
    try:
        codex = validate_codex(args.codex)
    except ValueError as exc:
        parser.error(str(exc))
    report = run_experiment([str(codex)], actions=tuple(args.actions), timeout=args.timeout, deferred=args.deferred)
    print(json.dumps(report, ensure_ascii=False, indent=2))
    return 0 if report["ok"] else 1


if __name__ == "__main__":
    raise SystemExit(main())

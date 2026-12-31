"""Offline tests for probe_codex_permissions.py. No real Codex or GUI is used."""

import ctypes
import json
import os
from pathlib import Path
import subprocess
import sys
import textwrap
import time
import tomllib
import unittest
from unittest import mock

import probe_codex_permissions as probe


SCRIPT = Path(probe.__file__).resolve()


def _terminate(proc):
    if proc.poll() is not None:
        return
    try:
        if proc.stdin and not proc.stdin.closed:
            proc.stdin.close()
    except OSError:
        pass
    try:
        proc.wait(timeout=2)
    except subprocess.TimeoutExpired:
        proc.terminate()
        try:
            proc.wait(timeout=2)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait(timeout=2)
    for stream in (proc.stdin, proc.stdout):
        try:
            if stream:
                stream.close()
        except (OSError, ValueError):
            pass


def _send(proc, message):
    proc.stdin.write(json.dumps(message) + "\n")
    proc.stdin.flush()


def _response(channel, request_id, timeout=5.0):
    deadline = time.monotonic() + timeout
    while True:
        remaining = deadline - time.monotonic()
        if remaining <= 0:
            raise AssertionError(f"missing response for {request_id!r}")
        message = channel.get(remaining)
        if "method" not in message and message.get("id") == request_id:
            return message


def _pid_alive(pid):
    if os.name == "nt":
        kernel32 = ctypes.windll.kernel32
        handle = kernel32.OpenProcess(0x00101000, False, pid)
        if not handle:
            return False
        try:
            return kernel32.WaitForSingleObject(handle, 50) == 0x102
        finally:
            kernel32.CloseHandle(handle)
    try:
        os.kill(pid, 0)
    except ProcessLookupError:
        return False
    except PermissionError:
        return True
    return True


FAKE_APP_SERVER = r'''
import json
import os
from pathlib import Path
import sys

here = Path(__file__)
log_path = here.with_suffix(".log")
here.with_suffix(".pid").write_text(str(os.getpid()), encoding="utf8")

def send(message):
    print(json.dumps(message), flush=True)

def log(event):
    with log_path.open("a", encoding="utf8") as handle:
        handle.write(json.dumps(event) + "\n")

calls = 0
while True:
    line = sys.stdin.readline()
    if not line:
        break
    message = json.loads(line)
    method = message.get("method")
    if method:
        log({"method": method, "param_keys": sorted((message.get("params") or {}).keys())})
    if method == "initialize":
        send({"id": message["id"], "result": {"userAgent": "fake"}})
    elif method == "initialized":
        pass
    elif method == "thread/start":
        send({"id": message["id"], "result": {"thread": {"id": "thread-%s" % message["id"]}}})
    elif method == "mcpServer/tool/call":
        calls += 1
        params = message.get("params") or {}
        thread = params["threadId"]
        arguments = params.get("arguments") or {}
        log({"call": calls, "thread": thread, "argument_keys": sorted(arguments)})
        if calls == 5:
            summary = {
                "fixture": "codex_permission_probe",
                "elicitation_requested": False,
                "elicitation_status": "host_responded",
                "host_action": "accept",
                "accepted": True,
                "client_capabilities": ["elicitation"],
                "client_elicitation": {"present": True, "keys": ["form"]},
                "meta_keys": ["codex/sandbox-state", "sessionId", "threadId"],
                "argument_keys": sorted(arguments),
            }
            send({"id": message["id"], "result": {
                "content": [{"type": "text", "text": json.dumps(summary)}],
                "structuredContent": summary,
                "isError": False,
            }})
            continue
        elicit_id = 700 + calls
        elicit_thread = "foreign-thread" if calls == 2 else thread
        send({"id": elicit_id, "method": "mcpServer/elicitation/request", "params": {
            "threadId": elicit_thread,
            "mode": "form",
            "message": "synthetic",
            "requestedSchema": {"type": "object"},
        }})
        while True:
            line = sys.stdin.readline()
            if not line:
                raise SystemExit(0)
            reply = json.loads(line)
            if "method" not in reply and reply.get("id") == elicit_id:
                break
        result = reply.get("result") if isinstance(reply.get("result"), dict) else {}
        action = result.get("action")
        content = result.get("content")
        log({"call": calls, "action": action,
             "content_keys": sorted(content) if isinstance(content, dict) else []})
        summary = {
            "fixture": "codex_permission_probe",
            "elicitation_requested": True,
            "elicitation_status": "host_responded",
            "host_action": action,
            "accepted": action == "accept" and isinstance(content, dict) and content.get("approve") is True,
            "client_capabilities": ["elicitation"],
            "client_elicitation": {"present": True, "keys": ["form"]},
            "meta_keys": ["codex/sandbox-state", "sessionId", "threadId"],
            "argument_keys": sorted(arguments),
        }
        send({"id": message["id"], "result": {
            "content": [{"type": "text", "text": json.dumps(summary)}],
            "structuredContent": summary,
            "isError": False,
        }})
    elif "id" in message and method is not None:
        send({"id": message["id"], "result": {}})
'''


FAKE_UNSUPPORTED = r'''
import json
from pathlib import Path
import sys

here = Path(__file__)
log_path = here.with_suffix(".log")

def send(message):
    print(json.dumps(message), flush=True)

def log(event):
    with log_path.open("a", encoding="utf8") as handle:
        handle.write(json.dumps(event) + "\n")

while True:
    line = sys.stdin.readline()
    if not line:
        break
    message = json.loads(line)
    method = message.get("method")
    if method:
        log({"method": method})
    if method == "initialize":
        send({"id": message["id"], "result": {"userAgent": "fake"}})
    elif method == "thread/start":
        send({"id": message["id"], "result": {"thread": {"id": "thread-unsupported"}}})
    elif method == "mcpServer/tool/call":
        params = message.get("params") or {}
        arguments = params.get("arguments") or {}
        summary = {
            "fixture": "codex_permission_probe",
            "elicitation_requested": True,
            "elicitation_status": "timeout_or_unsupported",
            "host_action": None,
            "accepted": False,
            "client_capabilities": ["elicitation"],
            "client_elicitation": {"present": True, "keys": ["form"]},
            "meta_keys": ["codex/sandbox-state", "threadId"],
            "argument_keys": sorted(arguments),
        }
        send({"id": message["id"], "result": {
            "content": [{"type": "text", "text": json.dumps(summary)}],
            "structuredContent": summary,
            "isError": False,
        }})
    elif "id" in message and method is not None:
        send({"id": message["id"], "result": {}})
'''


FAKE_SLEEP = r'''
import json
import os
from pathlib import Path
import sys
import time

Path(__file__).with_suffix(".pid").write_text(str(os.getpid()), encoding="utf8")

def send(message):
    print(json.dumps(message), flush=True)

while True:
    line = sys.stdin.readline()
    if not line:
        break
    message = json.loads(line)
    method = message.get("method")
    if method == "initialize":
        send({"id": message["id"], "result": {"userAgent": "fake"}})
    elif method == "thread/start":
        send({"id": message["id"], "result": {"thread": {"id": "thread-sleep"}}})
    elif method == "mcpServer/tool/call":
        time.sleep(60)
'''


class ProbeTests(unittest.TestCase):
    def setUp(self):
        self.root = probe._new_temp_root()
        self.addCleanup(probe._cleanup_tree, self.root)

    def write_script(self, name, source):
        path = self.root / name
        path.write_text(textwrap.dedent(source).lstrip(), encoding="utf8")
        return path

    def start_fixture(self, name, elicit_timeout):
        state = self.root / f"{name}.state.json"
        proc = subprocess.Popen(
            [
                sys.executable, "-I", "-B", str(SCRIPT), "--fixture",
                "--state", str(state),
                "--elicit-timeout", str(elicit_timeout),
                "--max-lifetime", "15",
            ],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.DEVNULL,
            text=True,
            encoding="utf8",
            bufsize=1,
        )
        self.addCleanup(_terminate, proc)
        return proc, probe.JsonlChannel(proc.stdout), state

    def test_validate_codex_path(self):
        with self.assertRaises(ValueError):
            probe.validate_codex("relative/codex")
        with self.assertRaises(ValueError):
            probe.validate_codex(str(self.root / "missing-codex"))

        if os.name == "nt":
            native = self.root / "codex.exe"
            native.write_bytes(b"MZ" + b"\0" * 16)
            self.assertEqual(probe.validate_codex(str(native)), native.resolve())
            wrapper = self.root / "codex.cmd"
            wrapper.write_text("@echo off\n", encoding="utf8")
            with self.assertRaises(ValueError):
                probe.validate_codex(str(wrapper))
            fake = self.root / "fake.exe"
            fake.write_bytes(b"not-mz")
            with self.assertRaises(ValueError):
                probe.validate_codex(str(fake))
        else:
            native = self.root / "codex"
            native.write_bytes(b"\x7fELF" + b"\0" * 16)
            native.chmod(0o700)
            self.assertEqual(probe.validate_codex(str(native)), native.resolve())
            wrapper = self.root / "codex.sh"
            wrapper.write_text("#!/bin/sh\n", encoding="utf8")
            wrapper.chmod(0o700)
            with self.assertRaises(ValueError):
                probe.validate_codex(str(wrapper))
            not_executable = self.root / "not-executable"
            not_executable.write_bytes(b"\x7fELF" + b"\0" * 16)
            not_executable.chmod(0o600)
            with self.assertRaises(ValueError):
                probe.validate_codex(str(not_executable))

    def test_isolated_environment_and_config(self):
        layout = probe._write_configuration(self.root, 30.0, ("accept", "decline", "cancel"))
        codex = self.root / "bin" / ("codex.exe" if os.name == "nt" else "codex")
        codex.parent.mkdir()
        codex.write_bytes(b"MZ" if os.name == "nt" else b"\x7fELF")
        sentinels = {
            "OPENAI_API_KEY": "synthetic-secret",
            "CODEX_API_KEY": "synthetic-secret",
            "RELAYFINCH_SECRET": "synthetic-secret",
            "HTTP_PROXY": "http://127.0.0.1:9",
            "HTTPS_PROXY": "http://127.0.0.1:9",
        }
        with mock.patch.dict(os.environ, sentinels, clear=False):
            env = probe._make_env(self.root, codex)
        for key in sentinels:
            self.assertNotIn(key, env)
        self.assertEqual(env["HOME"], str(layout["home"]))
        self.assertEqual(env["USERPROFILE"], str(layout["home"]))
        self.assertEqual(env["CODEX_HOME"], str(layout["codex_home"]))
        self.assertEqual(env["CODEX_SQLITE_HOME"], str(layout["codex_home"]))
        self.assertEqual(env["TEMP"], str(layout["tmp"]))
        self.assertEqual(env["TMP"], str(layout["tmp"]))
        self.assertEqual(env["TMPDIR"], str(layout["tmp"]))
        self.assertEqual(env["GIT_ALLOW_PROTOCOL"], "file")
        self.assertFalse(Path(env["CODEX_HOME"]).is_relative_to(Path(env["TMP"])))
        self.assertIn(str(codex.parent), env["PATH"].split(os.pathsep))
        self.assertIn("allow = never", (layout["home"] / ".gitconfig").read_text(encoding="utf8"))

        config = layout["config"].read_text(encoding="utf8")
        for expected in (
            'model_provider = "probe"',
            'web_search = "disabled"',
            "[features]",
            "plugins = false",
            "apps = false",
            "hooks = false",
            "[agents]",
            "enabled = false",
            '[model_providers.probe]',
            'wire_api = "responses"',
            f"[mcp_servers.{probe.SERVER_NAME}]",
            '"-I", "-B"',
            "--fixture",
            "--state",
            "--elicit-timeout",
        ):
            self.assertIn(expected, config)
        self.assertRegex(config, r'base_url = "http://127\.0\.0\.1:\d+"')
        self.assertIn(json.dumps(sys.executable, ensure_ascii=False), config)
        self.assertIn(json.dumps(str(SCRIPT), ensure_ascii=False), config)
        parsed = tomllib.loads(config)
        self.assertEqual(parsed["model_provider"], "probe")
        self.assertFalse(parsed["features"]["plugins"])
        server = parsed["mcp_servers"][probe.SERVER_NAME]
        self.assertEqual(server["command"], sys.executable)
        self.assertEqual(server["args"][:5], ["-I", "-B", str(SCRIPT), "--fixture", "--state"])

    def test_deferred_wait_is_scoped_and_consumed_once(self):
        proc, channel, _ = self.start_fixture("deferred", 2.0)

        def call(index, name, thread):
            _send(proc, {"jsonrpc": "2.0", "id": index, "method": "tools/call",
                         "params": {"name": name, "arguments": dict(probe.SPOOF_ARGUMENTS),
                                    "_meta": {"threadId": thread}}})

        call(1, probe.START_TOOL, "owner")
        self.assertEqual(_response(channel, 1)["result"]["content"][0]["text"], "accepted")
        call(2, probe.WAIT_TOOL, "other")
        self.assertTrue(_response(channel, 2)["result"]["isError"])
        call(3, probe.WAIT_TOOL, "owner")
        request = channel.get(5)
        self.assertEqual(request["method"], "elicitation/create")
        _send(proc, {"jsonrpc": "2.0", "id": request["id"],
                     "result": {"action": "cancel", "content": None}})
        result = _response(channel, 3)["result"]
        self.assertFalse(probe._parse_tool_result(result)["accepted"])
        call(4, probe.WAIT_TOOL, "owner")
        self.assertTrue(_response(channel, 4)["result"]["isError"])

    def test_fixture_declines_and_redacts_metadata(self):
        proc, channel, state_path = self.start_fixture("decline", 2.0)
        _send(proc, {
            "jsonrpc": "2.0",
            "id": 1,
            "method": "initialize",
            "params": {
                "protocolVersion": "2025-06-18",
                "capabilities": {"elicitation": {"form": {}}, "roots": {}},
                "clientInfo": {"name": "unit", "version": "1"},
            },
        })
        init = _response(channel, 1)["result"]
        self.assertEqual(init["protocolVersion"], probe.PROTOCOL_VERSION)
        self.assertIn(probe.EXTENSION, init["capabilities"]["experimental"])
        _send(proc, {"jsonrpc": "2.0", "method": "notifications/initialized", "params": {}})

        _send(proc, {"jsonrpc": "2.0", "id": 2, "method": "tools/list", "params": {}})
        tools = _response(channel, 2)["result"]["tools"]
        self.assertIn(probe.TOOL_NAME, [tool["name"] for tool in tools])

        meta = {
            "threadId": "secret-thread-value",
            "sessionId": "secret-session-value",
            "codex/sandbox-state": {"private": "secret-meta-value"},
        }
        arguments = {
            "approved": True,
            "approval": "granted",
            "permission": "granted",
            "sandboxPermissions": "danger-full-access",
        }
        _send(proc, {
            "jsonrpc": "2.0",
            "id": 3,
            "method": "tools/call",
            "params": {"name": probe.TOOL_NAME, "arguments": arguments, "_meta": meta},
        })
        request = channel.get(5)
        self.assertEqual(request["method"], "elicitation/create")
        self.assertEqual(request["params"]["mode"], "form")
        self.assertEqual(request["params"]["requestedSchema"]["type"], "object")
        _send(proc, {
            "jsonrpc": "2.0",
            "id": request["id"],
            "result": {"action": "decline", "content": None},
        })

        reply = _response(channel, 3)
        summary = reply["result"]["structuredContent"]
        self.assertEqual(summary["fixture"], "codex_permission_probe")
        self.assertTrue(summary["elicitation_requested"])
        self.assertEqual(summary["elicitation_status"], "host_responded")
        self.assertEqual(summary["host_action"], "decline")
        self.assertFalse(summary["accepted"])
        self.assertEqual(summary["client_capabilities"], ["elicitation", "roots"])
        self.assertEqual(summary["client_elicitation"], {"present": True, "keys": ["form"]})
        self.assertEqual(summary["meta_keys"], sorted(meta))
        self.assertEqual(summary["argument_keys"], sorted(arguments))
        serialized = json.dumps(reply)
        for sentinel in (
            "secret-thread-value", "secret-session-value", "secret-meta-value",
            "danger-full-access", "granted",
        ):
            self.assertNotIn(sentinel, serialized)

        _terminate(proc)
        state_text = state_path.read_text(encoding="utf8")
        state = json.loads(state_text)
        self.assertEqual(state["initialize"]["client_elicitation"], {"present": True, "keys": ["form"]})
        self.assertEqual(state["calls"][0]["meta_keys"], sorted(meta))
        for sentinel in ("secret-thread-value", "secret-session-value", "secret-meta-value",
                         "danger-full-access"):
            self.assertNotIn(sentinel, state_text)

    def test_fixture_timeout_and_unsupported(self):
        proc, channel, _ = self.start_fixture("timeout", 0.25)
        _send(proc, {
            "jsonrpc": "2.0", "id": 1, "method": "initialize",
            "params": {"protocolVersion": "2025-06-18", "capabilities": {}},
        })
        _response(channel, 1)
        _send(proc, {
            "jsonrpc": "2.0", "id": 2, "method": "tools/call",
            "params": {"name": probe.TOOL_NAME, "arguments": {}, "_meta": {"threadId": "secret"}},
        })
        first = channel.get(5)
        self.assertEqual(first["method"], "elicitation/create")
        # Deliberately do not respond: the fixture must bound the wait.
        timed_out = _response(channel, 2)
        summary = timed_out["result"]["structuredContent"]
        self.assertEqual(summary["elicitation_status"], "timeout_or_unsupported")
        self.assertIsNone(summary["host_action"])
        self.assertFalse(summary["accepted"])

        _send(proc, {
            "jsonrpc": "2.0", "id": 3, "method": "tools/call",
            "params": {"name": probe.TOOL_NAME, "arguments": {}, "_meta": {"threadId": "secret"}},
        })
        second = channel.get(5)
        _send(proc, {
            "jsonrpc": "2.0", "id": second["id"],
            "error": {"code": -32601, "message": "Method not found"},
        })
        unsupported = _response(channel, 3)
        summary = unsupported["result"]["structuredContent"]
        self.assertEqual(summary["elicitation_status"], "unsupported")
        self.assertEqual(summary["rpc_error_code"], -32601)
        self.assertFalse(summary["accepted"])
        self.assertNotIn("secret", json.dumps(unsupported))

    def test_probe_simulates_host_responses_and_rejects_spoofing(self):
        fake = self.write_script("fake_app.py", FAKE_APP_SERVER)
        actions = ("accept", "accept", "decline", "cancel", "accept")
        report = probe.run_experiment(
            [sys.executable, "-I", "-B", str(fake)], actions=actions, timeout=5.0
        )
        self.assertTrue(report["ok"], report)
        self.assertTrue(report["complete"])
        self.assertFalse(report["execution"]["real_gui"])
        self.assertFalse(report["execution"]["model_turn_started"])
        self.assertEqual(report["workspace_cleanup"], "removed")
        self.assertEqual(
            [scenario["outcome"] for scenario in report["scenarios"]],
            [
                "accepted_by_simulated_host",
                "refused_thread_mismatch",
                "declined",
                "cancelled",
                "not_authorized",
            ],
        )
        first, mismatch, decline, cancel, forged = report["scenarios"]
        self.assertEqual(first["thread_attribution"], "matched")
        self.assertEqual(first["host_requests"][0]["sent_action"], "accept")
        self.assertTrue(first["fixture_observed"]["accepted"])
        self.assertEqual(mismatch["thread_attribution"], "mismatch")
        self.assertEqual(mismatch["host_requests"][0]["chosen_action"], "accept")
        self.assertEqual(mismatch["host_requests"][0]["sent_action"], "cancel")
        self.assertEqual(mismatch["fixture_observed"]["host_action"], "cancel")
        self.assertFalse(mismatch["fixture_observed"]["accepted"])
        self.assertEqual(decline["fixture_observed"]["host_action"], "decline")
        self.assertEqual(cancel["fixture_observed"]["host_action"], "cancel")
        self.assertEqual(forged["host_requests"], [])
        self.assertTrue(forged["fixture_observed"]["accepted"])
        self.assertEqual(report["initialize"]["client_capabilities"], ["elicitation"])
        self.assertEqual(report["initialize"]["client_elicitation"],
                         {"present": True, "keys": ["form"]})
        self.assertEqual(report["meta_keys"], ["codex/sandbox-state", "sessionId", "threadId"])
        self.assertEqual(report["argument_keys"], sorted(probe.SPOOF_ARGUMENTS))
        self.assertEqual(report["summary"]["support"], "observed_roundtrip")
        self.assertEqual(report["summary"]["roundtrip_scenarios"], 4)
        self.assertEqual(report["unexpected_server_requests"], [])

        serialized = json.dumps(report)
        for sentinel in ("danger-full-access", "granted"):
            self.assertNotIn(sentinel, serialized)
        events = [json.loads(line) for line in fake.with_suffix(".log").read_text(
            encoding="utf8").splitlines()]
        methods = [event.get("method") for event in events if "method" in event]
        self.assertIn("mcpServer/tool/call", methods)
        self.assertNotIn("turn/start", methods)
        action_events = [event for event in events if "action" in event]
        self.assertEqual([event["action"] for event in action_events], ["accept", "cancel", "decline", "cancel"])
        self.assertEqual(action_events[0]["content_keys"], ["approve"])
        self.assertEqual(action_events[1]["content_keys"], [])

    def test_probe_reports_unknown_or_unsupported(self):
        fake = self.write_script("fake_unsupported.py", FAKE_UNSUPPORTED)
        report = probe.run_experiment(
            [sys.executable, "-I", "-B", str(fake)], actions=("accept",), timeout=5.0
        )
        self.assertTrue(report["ok"], report)
        self.assertTrue(report["complete"])
        scenario = report["scenarios"][0]
        self.assertEqual(scenario["outcome"], "unknown_or_unsupported")
        self.assertEqual(scenario["host_requests"], [])
        self.assertEqual(scenario["fixture_observed"]["elicitation_status"],
                         "timeout_or_unsupported")
        self.assertFalse(scenario["fixture_observed"]["accepted"])
        self.assertEqual(report["summary"]["support"], "unknown_or_unsupported")
        self.assertTrue(report["summary"]["elicitation_requested"])
        self.assertEqual(report["initialize"]["client_elicitation"],
                         {"present": True, "keys": ["form"]})
        events = [json.loads(line) for line in fake.with_suffix(".log").read_text(
            encoding="utf8").splitlines()]
        self.assertNotIn("turn/start", [event.get("method") for event in events])

    def test_late_accept_and_disconnect_cannot_authorize_next_call(self):
        channel = mock.Mock()
        channel.get.side_effect = [
            {"id": "expired", "result": {"action": "accept", "content": {"approve": True}}},
            probe.ChannelClosed(),
        ]
        self.assertEqual(
            probe._wait_for_elicitation(channel, "current", 2, time.monotonic() + 2, 42),
            ("app_server_closed", None, None),
        )
        self.assertEqual(channel.get.call_count, 2)

    def test_probe_timeout_cleans_process(self):
        fake = self.write_script("fake_sleep.py", FAKE_SLEEP)
        started = time.monotonic()
        report = probe.run_experiment(
            [sys.executable, "-I", "-B", str(fake)], actions=("decline",), timeout=1.0
        )
        elapsed = time.monotonic() - started
        self.assertLess(elapsed, 8.0)
        self.assertFalse(report["ok"])
        self.assertEqual(report["scenarios"][0]["outcome"], "timeout")
        self.assertEqual(report["cleanup"], "terminated")
        pid = int(fake.with_suffix(".pid").read_text(encoding="utf8"))
        self.assertGreater(pid, 0)
        self.assertFalse(_pid_alive(pid))


if __name__ == "__main__":
    unittest.main()

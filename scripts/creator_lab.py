"""Build and exercise two disposable Windows Plugin Creator candidates offline."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import subprocess
import tempfile
import threading
import zipfile

ROOT = Path(__file__).resolve().parents[1]
NAME = "relayfinch-lab"
TOOL = "relayfinch_lab_probe"
SCHEMA = "https://agent-plugins.org/schemas/1.0.0/"
EXE = "bin/relayfinch-lab.exe"
SKILL = "skills/lab-check/SKILL.md"


def require(ok, message):
    if not ok:
        raise ValueError(message)


def build(out, version):
    manifest = {"$schema": SCHEMA + "plugin.schema.json", "name": NAME, "version": version,
                "description": "Read-only Windows distribution test for RelayFinch",
                "extensions": {"com.openai": {"interface": {"displayName": "RelayFinch Lab"}}}}
    mcp = {"$schema": SCHEMA + "mcp.schema.json", "mcpServers": {
        NAME: {"type": "stdio", "command": "${PLUGIN_ROOT}/" + EXE, "args": []}}}
    skill = f"""---
name: lab-check
description: Check the RelayFinch Lab test build in an isolated Windows session.
---
Call {TOOL} once. Compare its version with {version} and report the working
directory category and dispatch flag. If unavailable, report the missing tool.
Do not install anything or authorize a project.
"""
    archive = out / f"{NAME}-{version}.zip"
    with tempfile.TemporaryDirectory() as tmp:
        binary = Path(tmp) / "lab.exe"
        subprocess.run(["go", "build", "-trimpath", "-buildvcs=false",
                        "-ldflags", f"-s -w -X main.version={version}",
                        "-o", binary, "./scripts/testdata/creator"], cwd=ROOT, check=True,
                       env=dict(os.environ, GOOS="windows", GOARCH="amd64", CGO_ENABLED="0",
                                GOPROXY="off", GOTOOLCHAIN="local", GOFLAGS="", GOWORK="off"))
        with zipfile.ZipFile(archive, "x", zipfile.ZIP_DEFLATED) as z:
            z.writestr("plugin.json", json.dumps(manifest))
            z.writestr("mcp.json", json.dumps(mcp))
            z.writestr(SKILL, skill)
            z.writestr(EXE, binary.read_bytes())
        with zipfile.ZipFile(archive) as z:
            require(z.namelist() == ["plugin.json", "mcp.json", SKILL, EXE]
                    and json.loads(z.read("plugin.json")) == manifest
                    and json.loads(z.read("mcp.json")) == mcp
                    and z.read(SKILL).decode() == skill
                    and z.read(EXE) == binary.read_bytes(), "Unexpected archive contents")
    print(archive.name, hashlib.sha256(archive.read_bytes()).hexdigest())
    return archive


def exercise(package, work, version):
    spec = json.loads((package / "mcp.json").read_bytes())["mcpServers"][NAME]
    command = spec["command"].replace("${PLUGIN_ROOT}", str(package))
    requests = [
        ("initialize", {"protocolVersion": "2025-06-18", "capabilities": {},
                        "clientInfo": {"name": "offline", "version": "1"}}),
        ("notifications/initialized", {}),
        ("tools/list", {}),
        ("tools/call", {"name": TOOL, "arguments": {}}),
        ("tools/call", {"name": "relayfinch_run", "arguments": {}}),
    ]
    messages = []
    for i, (method, params) in enumerate(requests):
        msg = dict(jsonrpc="2.0", method=method, params=params)
        if i != 1:
            msg["id"] = i
        messages.append(json.dumps(msg) + "\n")
    env = dict(SYSTEMROOT=os.environ["SYSTEMROOT"], HOME=str(work), USERPROFILE=str(work),
               TEMP=str(work), TMP=str(work))
    replies = []
    with subprocess.Popen([command, *spec["args"]], cwd=work, env=env,
                          stdin=subprocess.PIPE, stdout=subprocess.PIPE) as proc:
        timer = threading.Timer(15, proc.kill)
        timer.start()
        try:
            for i, message in enumerate(messages):
                proc.stdin.write(message.encode())
                proc.stdin.flush()
                if i != 1:
                    replies.append(json.loads(proc.stdout.readline()))
            proc.stdin.close()
            require(proc.wait(timeout=5) == 0, "MCP shutdown failed")
        finally:
            timer.cancel()
            if proc.poll() is None:
                proc.kill()
    r = {item["id"]: item for item in replies}
    require(len(replies) == 4 and r[0]["result"]["serverInfo"]["version"] == version
            and [t["name"] for t in r[2]["result"]["tools"]] == [TOOL]
            and r[3]["result"]["structuredContent"] == dict(
                version=version, cwd="plugin-root" if work == package else "other",
                dispatch_enabled=False)
            and "error" in r[4], "Unexpected MCP response")
    print(version, r[3]["result"]["structuredContent"], "relayfinch_run rejected")


def verify(a, b):
    with tempfile.TemporaryDirectory(prefix="lab check ") as tmp:
        root = Path(tmp)
        work = root / "project"
        work.mkdir()
        sentinel = work / "user.txt"
        sentinel.write_bytes(b"preserve")
        for archive, version in [(a, "0.1.0"), (b, "0.2.0"), (a, "0.1.0"), (b, "0.2.0")]:
            with tempfile.TemporaryDirectory(dir=root) as slot:
                package = Path(slot)
                with zipfile.ZipFile(archive) as z:
                    z.extractall(package)
                exercise(package, work, version)
                exercise(package, package, version)
                if archive == b:
                    (package / EXE).unlink()
                    try:
                        exercise(package, work, version)
                    except FileNotFoundError:
                        print("Missing B executable detected")
                    else:
                        raise RuntimeError("Unexpected fallback")
            require(not package.exists() and sentinel.read_bytes() == b"preserve", "Cleanup failed")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    require(os.name == "nt", "Run on Windows amd64")
    args.output.mkdir(parents=True)
    verify(build(args.output, "0.1.0"), build(args.output, "0.2.0"))

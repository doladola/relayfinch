"""Compare CLI installation paths or build and exercise a standalone MCP ZIP."""

import argparse
import json
import os
from pathlib import Path
import secrets
import shutil
import subprocess
import tempfile
from zipfile import ZIP_DEFLATED, ZipFile


NAME = "rf-zip-probe"
MARKET = "rf-probe-local"
SKILL = "skills/zip-check/SKILL.md"
FILES = {
    "plugin.json": json.dumps({
        "$schema": "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json",
        "name": NAME, "version": "0.1.0",
        "description": "RelayFinch ZIP installation probe",
    }),
    SKILL: """---
name: zip-check
description: Respond only when explicitly asked to check the RelayFinch test ZIP.
---

Reply with RF_ZIP_OK. Do not use tools.
""",
}


def build(path):
    with ZipFile(path, "w") as archive:
        for name, content in FILES.items():
            archive.writestr(name, content)


def probe(cli, archive, base, mode):
    home = base / "codex"
    home.mkdir()
    env = {k: v for k, v in os.environ.items() if k.upper() in
           "SYSTEMROOT PATH USERNAME WINDIR PATHEXT COMSPEC TEMP TMP PROGRAMFILES PROGRAMDATA LANG".split()}
    env.update(CODEX_HOME=str(home), CODEX_SQLITE_HOME=str(home),
               HOME=str(base), USERPROFILE=str(base))

    def run(*args):
        result = subprocess.run([cli, "plugin", *args, "--json"], cwd=base, env=env,
                                capture_output=True, text=True, encoding="utf8", timeout=30)
        print(mode, *args, "exit", result.returncode)
        if result.returncode:
            print(result.stderr.strip() or result.stdout.strip())
        return result

    if mode == "direct":
        result = run("add", str(archive))
    else:
        source = archive
        if mode == "control":
            source = base / "market"
            catalog = source / ".agents/plugins/marketplace.json"
            catalog.parent.mkdir(parents=True)
            catalog.write_text(json.dumps({"name": MARKET, "plugins": [{
                "name": NAME, "source": {"source": "local", "path": "./plugins/" + NAME},
            }]}), encoding="utf8")
            with ZipFile(archive) as package:
                for member in FILES:
                    package.extract(member, source / "plugins" / NAME)
        added = run("marketplace", "add", str(source))
        added.check_returncode()
        result = run("add", NAME + "@" + json.loads(added.stdout)["marketplaceName"])
    result.check_returncode()
    installed = json.loads(result.stdout)
    path = Path(installed["installedPath"]).resolve()
    if not path.is_relative_to(home.resolve()) or installed["pluginId"].split("@")[0] != NAME:
        raise RuntimeError("Unexpected installation location or plugin ID")
    if (path / SKILL).read_bytes() != FILES[SKILL].encode():
        raise RuntimeError("Installed skill differs from the probe")
    print(mode, "verified", installed["pluginId"], installed["version"])


def verify_stdio(command, cwd, proof):
    calls = [
        ("initialize", {"protocolVersion": "2025-06-18", "capabilities": {},
                        "clientInfo": {"name": "probe", "version": "1"}}),
        ("notifications/initialized", {}),
        ("tools/list", {}),
        ("tools/call", {"name": "unknown"}),
        ("tools/call", {"name": "rf_zip_ping", "arguments": {}}),
    ]
    lines = []
    for index, (method, params) in enumerate(calls):
        request = dict(jsonrpc="2.0", method=method, params=params)
        if not method.startswith("notifications/"):
            request["id"] = index
        lines.append(json.dumps(request))
    run = subprocess.run([command], cwd=cwd, input="\n".join(lines) + "\n", text=True,
                         capture_output=True, timeout=10, check=True,
                         env={"SystemRoot": os.environ["SystemRoot"]})
    replies = [json.loads(line) for line in run.stdout.splitlines()]
    if ([r["id"] for r in replies] != [0, 2, 3, 4]
            or replies[0]["result"]["protocolVersion"] != "2025-06-18"
            or [t["name"] for t in replies[1]["result"]["tools"]] != ["rf_zip_ping"]
            or replies[2]["error"]["code"] != -32602
            or replies[3]["result"]["content"] != [{"type": "text", "text": "RF_MCP_OK " + proof}]):
        raise RuntimeError("Unexpected MCP response")


def build_mcp(dist):
    if os.name != "nt":
        raise SystemExit("Run this Windows smoke test on Windows x64")
    name = "rf-mcp-probe"
    proof = secrets.token_hex(8)
    binary = "bin/" + name + ".exe"
    manifest = dict(json.loads(FILES["plugin.json"]), name=name,
                    description="Windows bundled stdio MCP verification")
    spec = {"$schema": "https://agent-plugins.org/schemas/1.0.0/mcp.schema.json",
            "mcpServers": {name: {"type": "stdio", "command": "./" + binary, "args": []}}}
    with tempfile.TemporaryDirectory(dir=dist) as tmp:
        root = Path(tmp)
        exe = root / "probe.exe"
        subprocess.run(["go", "build", "-trimpath", "-buildvcs=false", "-ldflags",
                        "-s -w -X main.proof=" + proof, "-o", exe, "./scripts/testdata/mcp-probe"],
                       cwd=dist.parent, check=True, env=dict(os.environ, GOOS="windows",
                                                          GOARCH="amd64", CGO_ENABLED="0"))
        archive = root / (name + "-windows-amd64.zip")
        with ZipFile(archive, "w", compression=ZIP_DEFLATED) as package:
            package.writestr("plugin.json", json.dumps(manifest))
            package.writestr("mcp.json", json.dumps(spec))
            package.write(exe, binary)
        installed = root / "测试 plugin"
        with ZipFile(archive) as package:
            package.extractall(installed)
        server = json.loads((installed / "mcp.json").read_bytes())["mcpServers"][name]
        verify_stdio(installed / server["command"], root, proof)
        target = dist / archive.name
        # Moving from TemporaryDirectory preserves its private Windows ACL.
        # Stage beside the target to inherit dist permissions before replacement.
        with tempfile.NamedTemporaryFile(dir=dist, delete=False) as output:
            staged = Path(output.name)
        try:
            shutil.copyfile(archive, staged)
            staged.replace(target)
        finally:
            staged.unlink(missing_ok=True)
        target.with_suffix(".expected.txt").write_text("RF_MCP_OK " + proof, encoding="ascii")
        print(target, "stdio verified")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--mcp", action="store_true", help="build and test Windows MCP ZIP only")
    args = parser.parse_args()
    dist = Path(__file__).resolve().parents[1] / "dist"
    dist.mkdir(exist_ok=True)
    if args.mcp:
        return build_mcp(dist)
    archive = dist / (NAME + ".zip")
    build(archive)
    print(archive)
    cli = shutil.which("codex.exe" if os.name == "nt" else "codex")
    if not cli:
        raise SystemExit("Native Codex CLI required")
    subprocess.run([cli, "--version"], check=True)
    expected = {
        "direct": "plugin requires --marketplace",
        "archive-source": "local marketplace source must be a directory",
    }
    for mode in (*expected, "control"):
        with tempfile.TemporaryDirectory(dir=dist) as tmp:
            try:
                probe(cli, archive, Path(tmp), mode)
            except subprocess.CalledProcessError as error:
                if mode not in expected or expected[mode] not in error.stderr:
                    raise
                print(mode, "ZIP rejected by CLI")


if __name__ == "__main__":
    main()

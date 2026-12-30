"""Build a fresh local marketplace without touching the legacy distribution."""
import argparse
import json
import os
import platform
import re
from pathlib import Path
import shutil
import subprocess

MODULE = Path(__file__).resolve().parent


def write(path, data):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(data, indent=2) + "\n", encoding="utf8")


def target_cache(package, home, dispatch=False):
    """Generate the compatibility layout before installing on the intended host."""
    manifest = package / "plugin.json"
    info = json.loads(manifest.read_text(encoding="utf8"))
    spec = package / "mcp.json"
    server = json.loads(spec.read_text(encoding="utf8"))["mcpServers"]["relayfinch"]
    binary = Path(server["command"]).name
    if (platform.machine().lower() not in ("amd64", "x86_64")
            or platform.system() not in ("Windows", "Linux")
            or binary != ("relayfinch.exe" if os.name == "nt" else "relayfinch")):
        raise ValueError("Build the compatibility package on its target platform")
    if info["name"] != "relayfinch" or not (package / "bin" / binary).is_file():
        raise ValueError("Unexpected package or missing executable")
    cache = home.resolve() / "plugins/cache/relayfinch-local/relayfinch" / info["version"]
    write(package / ".mcp.json", {"mcpServers": {"relayfinch": {
        "command": str(cache / "bin" / binary), "args": ["mcp", "--dispatch"] if dispatch else ["mcp"],
        "env_vars": ["RELAYFINCH_WORKER"] + (["OPENCODE_API_KEY"] if dispatch else []),
        "default_tools_approval_mode": "writes"
    }}})
    write(package / ".codex-plugin/plugin.json", {
        "name": info["name"], "version": info["version"], "description": info["description"],
        "skills": "./skills/", "mcpServers": "./.mcp.json", "extensions": info["extensions"], **info["extensions"]["com.openai"]
    })
    manifest.unlink()
    spec.unlink()


def prepare(source, destination, home, dispatch):
    """Bind a trusted prebuilt marketplace without compiling or installing anything."""
    source = source.resolve(strict=True)
    destination = destination.resolve()
    if destination.is_relative_to(source):
        raise ValueError("Choose a destination outside the source package")
    home = home or Path(os.environ.get("CODEX_HOME") or Path.home() / ".codex")
    if not home.is_absolute():
        raise ValueError("Use an absolute CODEX_HOME")
    shutil.copytree(source, destination)
    target_cache(destination / "plugins/relayfinch", home, dispatch)


def revision_flags(archive_commit=None):
    if archive_commit is not None:
        revision, dirty = archive_commit, False
    elif (MODULE / ".git").exists():
        try:
            revision = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=MODULE).decode("ascii").strip()
            dirty = bool(subprocess.check_output(["git", "status", "--porcelain"], cwd=MODULE))
        except (OSError, subprocess.CalledProcessError, UnicodeError):
            return []
    else:
        return []
    if not re.fullmatch(r"[0-9a-f]{40}(?:[0-9a-f]{24})?", revision):
        raise ValueError("Expected full Git commit")
    return ["-ldflags", f"-X main.sourceRevision={revision} -X main.sourceModified={str(dirty).lower()}"]


def build(dest, system, home=None, dispatch=False, archive_commit=None):
    if dispatch and not home:
        raise ValueError("Dispatch requires a host-specific --cache-home")
    flags = revision_flags(archive_commit)
    dest = dest.resolve()
    dest.mkdir(parents=True, exist_ok=False)
    package = dest / "plugins/relayfinch"
    shutil.copytree(MODULE / "plugin", package)
    shutil.copytree(MODULE / "resources", package / "resources")
    binary = "relayfinch.exe" if system == "windows" else "relayfinch"
    subprocess.run(["go", "build", "-trimpath", "-buildvcs=false", *flags, "-o", package / "bin" / binary,
                    "./cmd/relayfinch"], cwd=MODULE, check=True,
                   env=dict(os.environ, GOOS=system, GOARCH="amd64", CGO_ENABLED="0"))
    write(package / "mcp.json", {
        "$schema": "https://agent-plugins.org/schemas/1.0.0/mcp.schema.json",
        "mcpServers": {"relayfinch": {"type": "stdio",
                       "command": "./bin/" + binary, "args": ["mcp"]}}
    })
    if home:
        target_cache(package, home, dispatch)
    write(dest / ".agents/plugins/marketplace.json", {
        "name": "relayfinch-local",
        "interface": {"displayName": "RelayFinch Local"},
        "plugins": [{"name": "relayfinch",
                     "source": {"source": "local", "path": "./plugins/relayfinch"},
                     "policy": {"installation": "AVAILABLE", "authentication": "ON_INSTALL"}}]
    })


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("system", choices=["windows", "linux", "prepare"])
    parser.add_argument("destination", type=Path)
    parser.add_argument("--cache-home", type=Path, help="Target CODEX_HOME for compatibility mode")
    parser.add_argument("--source", type=Path, help="Trusted prebuilt marketplace for prepare")
    parser.add_argument("--archive-commit", help="Full Git commit of the exported source archive")
    parser.add_argument("--dispatch", action="store_true", help="Include gated tools and forward the host key to the broker")
    args = parser.parse_args()
    if args.system == "prepare":
        if args.archive_commit is not None:
            parser.error("--archive-commit is only available for builds")
        prepare(args.source or MODULE / "market", args.destination, args.cache_home, args.dispatch)
    else:
        if args.source:
            parser.error("--source is only available with prepare")
        build(args.destination, args.system, args.cache_home, args.dispatch, args.archive_commit)

"""Build native portable artifacts and verify them outside the source tree."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import zipfile

ROOT = Path(__file__).resolve().parents[1]
WIN = sys.platform == "win32"
PLATFORM = ("windows" if WIN else "linux") + "-amd64"
SUFFIX = ".exe" if WIN else ""


def build(output):
    version = json.loads((ROOT / "plugin/plugin.json").read_bytes())["version"]
    revision = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, text=True).strip()
    dirty = bool(subprocess.check_output(["git", "status", "--porcelain"], cwd=ROOT))
    prefix = "relayfinch-" + version + "-" + PLATFORM
    output.mkdir(parents=True, exist_ok=False)
    program = output / (prefix + SUFFIX)
    env = dict(os.environ, CGO_ENABLED="0", GOARCH="amd64")
    flags = ["go", "build", "-trimpath", "-buildvcs=false"]
    with tempfile.TemporaryDirectory() as tmp:
        base = Path(tmp)
        ldflags = f"-X main.portable=yes -X main.sourceRevision={revision} -X main.sourceModified={str(dirty).lower()}"
        if WIN:
            adapter = base / "adapter.exe"
            subprocess.run([*flags, "-ldflags", "-H=windowsgui -X main.version=" + version,
                            "-o", adapter, "./plugins/codex"], cwd=ROOT, env=env, check=True)
            ldflags += " -X main.adapterSHA256=" + hashlib.sha256(adapter.read_bytes()).hexdigest()
        subprocess.run([*flags, "-ldflags", ldflags, "-o", program, "./cmd/relayfinch"],
                       cwd=ROOT, env=env, check=True)
        exe = base / ("relayfinch" + SUFFIX)
        shutil.copy2(program, exe)
        subprocess.run([exe, "init"], cwd=output, check=True)
        if not (base / "config/tasks/develop.yaml").is_file():
            raise RuntimeError("Missing embedded defaults")
        if WIN:
            tools = subprocess.check_output([exe, "tool-list"], cwd=output)
            if len(json.loads(tools)) != 7:
                raise RuntimeError("Unexpected tool count")
            source = ROOT / "plugins/codex"
            manifest = json.loads((source / "plugin.json").read_bytes())
            manifest["version"] = version
            with zipfile.ZipFile(output / (prefix + "-codex.zip"), "w", zipfile.ZIP_DEFLATED) as z:
                z.writestr("plugin.json", json.dumps(manifest))
                z.write(source / "mcp.json", "mcp.json")
                z.write(source / "adapter.yaml", "adapter.yaml")
                z.write(adapter, "bin/adapter.exe")
                z.writestr("tools.json", tools)
                z.write(source / "skills/relayfinch/SKILL.md", "skills/relayfinch/SKILL.md")
    sums = {p.name: hashlib.sha256(p.read_bytes()).hexdigest() for p in sorted(output.iterdir())}
    (output / "BUILD.json").write_text(json.dumps(dict(commit=revision, version=version,
        platform=PLATFORM, kind="portable", files=sums)), encoding="utf8")
    (output / "SHA256SUMS").write_bytes("".join(f"{v}  {k}\n" for k, v in sums.items()).encode())


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path)
    build(parser.parse_args().output.resolve())

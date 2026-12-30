"""Build a skill-only ZIP and compare Codex CLI installation paths in disposable homes."""

import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
from zipfile import ZipFile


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


def main():
    dist = Path(__file__).resolve().parents[1] / "dist"
    dist.mkdir(exist_ok=True)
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

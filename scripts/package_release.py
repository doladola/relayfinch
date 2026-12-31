"""Build from tracked sources and test both archives before exporting either."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile
import zipfile


SCRIPTS = Path(__file__).resolve().parent
if str(SCRIPTS) not in sys.path:
    sys.path.insert(0, str(SCRIPTS))

import embedded
import recover


SYSTEM = "windows" if os.name == "nt" else "linux"
EXE = "relayfinch.exe" if os.name == "nt" else "relayfinch"
PY = [sys.executable, "-I", "-B"]


def require(ok, message):
    if not ok:
        raise SystemExit(message)


def digest(path):
    with path.open("rb") as f:
        return hashlib.file_digest(f, "sha256").hexdigest()


def inventory(folder):
    return {p.relative_to(folder).as_posix(): digest(p)
            for p in folder.rglob("*") if p.is_file()}


def notices(src):
    template = '{{if .Module}}{{if not .Module.Main}}{{.Module.Path}}@{{.Module.Version}}|{{.Module.Dir}}{{end}}{{end}}'
    modules = subprocess.check_output(["go", "list", "-deps", "-f", template, "./cmd/relayfinch"],
                                      cwd=src, text=True, env=dict(os.environ, CGO_ENABLED="0"))
    result = []
    for line in sorted(set(modules.splitlines()) - {""}):
        name, directory = line.split("|", 1)
        files = sorted(p for p in Path(directory).iterdir() if p.is_file()
                       and p.name.upper().startswith(("LICENSE", "NOTICE", "COPYING")))
        require(files, f"Missing license for {name}")
        for p in files:
            result.append(f"{name} / {p.name}\n{p.read_text(encoding='utf8')}")
    goroot = subprocess.check_output(["go", "env", "GOROOT"], text=True).strip()
    result.append("Go runtime and standard library\n" + (Path(goroot) / "LICENSE").read_text(encoding="utf8"))
    return "\n\n".join(result)


def source_inputs(system):
    inputs = ["go.mod", "go.sum", "version.go", "cmd", "plugin", "resources", "build_plugin.py",
              "LICENSE", "docs/user"]
    if system == "windows":
        inputs.extend(["scripts/RelayFinch.cmd", "scripts/windows_setup.py", "scripts/recover.py"])
    return inputs


def verify_core_archive(tmp, exe, archive, revision):
    home, work = tmp / "core-home", tmp / "core-work"
    home.mkdir()
    work.mkdir()
    env = {k: v for k, v in os.environ.items() if k.upper() in
           "SYSTEMROOT PATH USERNAME WINDIR PATHEXT COMSPEC TEMP TMP PROGRAMFILES PROGRAMDATA LANG USER".split()}
    env.update(HOME=str(home), USERPROFILE=str(home), CODEX_HOME=str(home / ".codex"))

    def core(*args):
        return json.loads(subprocess.check_output([exe, "core", *args], cwd=work, env=env, timeout=210))

    status = core("status")
    pin = digest(archive)
    require(core("inspect", archive, pin)["candidate"]["Commit"] == revision, "Unexpected CLI commit")
    require(not (home / ".relayfinch").exists(), "Cold query wrote state")
    if SYSTEM == "windows" and status["host_job_bound"]:
        print("Host Job ties child lifetime to CI. Core startup rejection covered by TestCoreProcess.", flush=True)
        return
    installed = core("install", archive, pin)
    require(not installed["running"] and installed["active"]["Archive"] == pin, "Invalid cold installation")
    try:
        started = core("start")
        require(started["running"] and started["build"]["commit"] == revision, "Unexpected running Core")
        require(core("doctor")["pid"] == started["pid"], "Unexpected Core restart")
    finally:
        require(not core("stop")["running"], "Core did not stop")
    require(not (home / ".relayfinch/ledger.sqlite").exists(), "Core validation initialized ledger")


def package(tmp, output, runtime=None):
    if SYSTEM == "windows":
        require(runtime is not None, "Windows packaging requires --runtime embedded Python archive")
        runtime = embedded.verify(runtime)
    inputs = source_inputs(SYSTEM)
    # Exclude local binaries, caches, credentials and untracked project files.
    revision = subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip()
    subprocess.run(["git", "diff", "--exit-code", "--quiet", revision, "--", *inputs], check=True)
    src = tmp / "src"
    with (tmp / "source.zip").open("wb") as stream:
        subprocess.run(["git", "archive", "--format=zip", revision, "--", *inputs], stdout=stream, check=True)
    with zipfile.ZipFile(tmp / "source.zip") as source:
        source.extractall(src)
    version = json.loads((src / "plugin/plugin.json").read_text(encoding="utf8"))["version"]
    require(re.fullmatch(r"\d+\.\d+\.\d+", version), "Invalid version")
    release = f"relayfinch-{version}-{SYSTEM}-amd64"
    info = {"commit": revision, "version": version, "platform": SYSTEM + "-amd64",
            "go": subprocess.check_output(["go", "version"], text=True).strip()}
    third_party = notices(src)
    plugin = tmp / "plugin"
    subprocess.run([*PY, "build_plugin.py", SYSTEM, plugin / "market", "--archive-commit", revision], cwd=src, check=True)
    shutil.copy2(src / "build_plugin.py", plugin)
    market_digest = None
    if SYSTEM == "windows":
        for name in ("RelayFinch.cmd", "windows_setup.py", "recover.py"):
            shutil.copy2(src / "scripts" / name, plugin / name)
        embedded.unpack(runtime, plugin / "runtime")
        market_digest = recover.fingerprint(plugin / "market")
    server = plugin / "market/plugins/relayfinch"
    spec = json.loads((server / "mcp.json").read_text())["mcpServers"]["relayfinch"]
    require(spec["command"] == "./bin/" + EXE and spec["args"] == ["mcp"]
            and not (server / ".mcp.json").exists(), "Expected portable query template")
    cli = tmp / "cli"
    shutil.copytree(src / "resources", cli / "relayfinch/resources")
    shutil.copytree(server / "bin", cli / "relayfinch/bin")
    verified = tmp / "verified"
    verified.mkdir()
    sums = []
    for folder in (cli, plugin):
        kind = folder.name
        shutil.copy2(src / "LICENSE", folder)
        shutil.copytree(src / "docs/user", folder / "docs/user")
        (folder / "THIRD_PARTY_NOTICES.txt").write_text(third_party, encoding="utf8")
        manifest = dict(info, kind=kind)
        if kind == "plugin" and market_digest is not None:
            manifest["market_digest"] = market_digest
        (folder / "BUILD.json").write_text(json.dumps(manifest, indent=2), encoding="utf8")
        if folder == cli:
            start = f"运行 `./relayfinch/bin/{EXE} doctor`，详见 [CLI 手册](docs/user/CLI.md)。"
        elif SYSTEM == "windows":
            start = "双击 `RelayFinch.cmd` 启动安装器；详见 [插件手册](docs/user/PLUGIN.md)。"
        else:
            start = "按[插件手册](docs/user/PLUGIN.md)的预编译包步骤运行 `prepare`，再安装生成的本机市场。"
        (folder / "README.md").write_text(f"# {release} / {kind}\n\n{start}\n", encoding="utf8")
        shutil.copy2(src / "logo.svg", folder / "logo.svg")
        fmt = "zip" if SYSTEM == "windows" else "gztar"
        archive = Path(shutil.make_archive(str(verified / f"{release}-{kind}"), fmt, folder))
        checksum = digest(archive)
        if kind == "cli":
            cli_archive = archive
        dest = tmp / ("unpacked " + kind)
        shutil.unpack_archive(archive, dest, **({"filter": "data"} if fmt == "gztar" else {}))
        require(inventory(folder) == inventory(dest), "Extracted files differ")
        require(digest(archive) == checksum, "Archive changed during verification")
        sums.append(f"{checksum}  {archive.name}\n")
        print("Verified", archive.name, flush=True)

    cli_root = tmp / "unpacked cli/relayfinch"
    exe = cli_root / "bin" / EXE
    plugin_root = tmp / "unpacked plugin"
    market = plugin_root / "market"
    binary = market / "plugins/relayfinch/bin" / EXE
    require(os.access(exe, os.X_OK) and os.access(binary, os.X_OK), "Missing executable permission")
    require(not (cli_root / "SKILL.md").exists() and not (cli_root / "references").exists(),
            "Standalone CLI Skill must not be packaged")
    require(all((cli_root / "resources" / name).is_file()
                for name in ("settings.yaml", "models.yaml", "tasks/explore.yaml", "tasks/develop.yaml")),
            "Missing shared CLI resources")
    require((market / ".agents/plugins/marketplace.json").is_file(), "Missing marketplace")
    if SYSTEM == "windows":
        for name in ("RelayFinch.cmd", "windows_setup.py", "recover.py", "build_plugin.py"):
            require((plugin_root / name).is_file(), f"Missing {name} in Windows plugin package")
        require((plugin_root / "runtime/python.exe").is_file(), "Missing embedded Python runtime")
        manifest = json.loads((plugin_root / "BUILD.json").read_text(encoding="utf8"))
        require(manifest.get("market_digest") == recover.fingerprint(market),
                "Invalid market_digest in Windows plugin package")
        readme = (plugin_root / "README.md").read_text(encoding="utf8")
        require("双击" in readme and "RelayFinch.cmd" in readme,
                "Windows plugin README must instruct double-clicking RelayFinch.cmd")
    doctor = json.loads(subprocess.check_output([exe, "doctor"], cwd=tmp))
    require(doctor["proxy"] and doctor["version"] and not doctor["key_present"]
            and Path(doctor["resources"]).resolve() == (cli_root / "resources").resolve()
            and set(doctor["issues"]) <= {"missing_thread_id", "missing_key"}, "Unexpected doctor result")
    legacy_home = tmp / "legacy-home"
    legacy_home.mkdir()
    legacy_env = dict(os.environ, HOME=str(legacy_home), USERPROFILE=str(legacy_home),
                      CODEX_HOME=str(legacy_home / ".codex"))
    legacy = subprocess.run([exe, "install"], cwd=tmp, env=legacy_env, capture_output=True, text=True)
    require(legacy.returncode != 0 and "standalone_cli_skill_removed" in legacy.stderr
            and not (legacy_home / ".codex").exists(), "Legacy CLI install must reject without writes")
    result = json.loads(subprocess.check_output([exe, "self-check"], cwd=tmp))
    require(result["passed"] and result["version"] == version, "CLI offline checks failed")
    verify_core_archive(tmp, exe, cli_archive, revision)
    test = [*PY, "test_plugin.py", market, "--packaged"]
    if SYSTEM == "linux":
        subprocess.run([*test, "--linux-stdio"], check=True)
    subprocess.run(test, check=True)
    subprocess.run([*test, "--approval", "--check-consent"], check=True)
    export_verified(market, verified, sums, output)


def export_verified(market, verified, sums, output):
    subprocess.run([*PY, "scripts/upgrade.py", market], check=True)
    (verified / "SHA256SUMS").write_text("".join(sums), encoding="ascii", newline="\n")
    shutil.copytree(verified, output)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path)
    parser.add_argument("--runtime", type=Path, help="Official embedded Python archive for Windows")
    args = parser.parse_args()
    output = args.output.resolve()
    require(not output.exists(), "Use a fresh output directory")
    with tempfile.TemporaryDirectory(prefix="pack-") as tmp:
        package(Path(tmp), output, args.runtime)

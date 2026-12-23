"""Build from tracked sources and test both archives before exporting either."""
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


SYSTEM = "windows" if os.name == "nt" else "linux"
EXE = "relayfinch.exe" if os.name == "nt" else "relayfinch"
PY = [sys.executable, "-I"]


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


def package(tmp, output):
    inputs = ["go.mod", "go.sum", "version.go", "cmd", "plugin", "skill", "build_plugin.py", "LICENSE", "docs/user"]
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
    subprocess.run([*PY, "build_plugin.py", SYSTEM, plugin / "market"], cwd=src, check=True)
    shutil.copy2(src / "build_plugin.py", plugin)
    server = plugin / "market/plugins/relayfinch"
    spec = json.loads((server / "mcp.json").read_text())["mcpServers"]["relayfinch"]
    require(spec["command"] == "./bin/" + EXE and spec["args"] == ["mcp"]
            and not (server / ".mcp.json").exists(), "Expected portable query template")
    cli = tmp / "cli"
    shutil.copytree(src / "skill/relayfinch", cli / "relayfinch")
    shutil.copytree(server / "bin", cli / "relayfinch/bin")
    verified = tmp / "verified"
    verified.mkdir()
    sums = []
    for folder in (cli, plugin):
        kind = folder.name
        shutil.copy2(src / "LICENSE", folder)
        shutil.copytree(src / "docs/user", folder / "docs/user")
        manual = folder / "docs/user/CLI.md"
        link = "[Skill](../../skill/relayfinch/SKILL.md)"
        target = "[Skill](../../relayfinch/SKILL.md)" if folder == cli else "Skill"
        manual.write_text(manual.read_text(encoding="utf8").replace(link, target), encoding="utf8")
        (folder / "THIRD_PARTY_NOTICES.txt").write_text(third_party, encoding="utf8")
        (folder / "BUILD.json").write_text(json.dumps(dict(info, kind=kind), indent=2), encoding="utf8")
        start = (f"运行 `./relayfinch/bin/{EXE} doctor`，详见 [CLI 手册](docs/user/CLI.md)。"
                 if folder == cli else "按[插件手册](docs/user/PLUGIN.md)的预编译包步骤运行 `prepare`，再安装生成的本机市场。")
        (folder / "README.md").write_text(f"# {release} / {kind}\n\n{start}\n", encoding="utf8")
        fmt = "zip" if SYSTEM == "windows" else "gztar"
        archive = Path(shutil.make_archive(str(verified / f"{release}-{kind}"), fmt, folder))
        checksum = digest(archive)
        dest = tmp / ("unpacked " + kind)
        shutil.unpack_archive(archive, dest, **({"filter": "data"} if fmt == "gztar" else {}))
        require(inventory(folder) == inventory(dest), "Extracted files differ")
        require(digest(archive) == checksum, "Archive changed during verification")
        sums.append(f"{checksum}  {archive.name}\n")
        print("Verified", archive.name, flush=True)

    exe = tmp / "unpacked cli/relayfinch/bin" / EXE
    market = tmp / "unpacked plugin/market"
    binary = market / "plugins/relayfinch/bin" / EXE
    require(os.access(exe, os.X_OK) and os.access(binary, os.X_OK), "Missing executable permission")
    require((market / ".agents/plugins/marketplace.json").is_file(), "Missing marketplace")
    doctor = json.loads(subprocess.check_output([exe, "doctor"], cwd=tmp))
    require(doctor["proxy"] and doctor["version"] and not doctor["key_present"]
            and set(doctor["issues"]) <= {"missing_thread_id", "missing_key"}, "Unexpected doctor result")
    result = json.loads(subprocess.check_output([exe, "self-check"], cwd=tmp))
    require(result["passed"] and result["version"] == version, "CLI offline checks failed")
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
    output = Path(sys.argv[1]).resolve()
    require(not output.exists(), "Use a fresh output directory")
    with tempfile.TemporaryDirectory(prefix="pack-") as tmp:
        package(Path(tmp), output)

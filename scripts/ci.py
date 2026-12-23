"""Prepare public dependencies separately from the offline native tests."""

import argparse
import base64
import hashlib
import os
from pathlib import Path
import secrets
import shutil
import subprocess
import sys
import tarfile
import urllib.request


ROOT = Path(__file__).resolve().parents[1]
VERSION = "0.178.0-alpha.5"
# SHA-512 values for the platform-specific @openai/codex npm tarballs.
PACKAGES = {
    "win32": ("x86_64-pc-windows-msvc",
              "giYYNejtLotjRwzjqlVSUbWA7wDKACc1Ktd9RduuiHQ+mUrf+RXpTMZpFie0rj+qBMdjFkThsvI+64FW0gEuDQ=="),
    "linux": ("x86_64-unknown-linux-musl",
              "Z41/8pgtEqUXewtv/tKClqCL29GAY/EMHJ0MbVKoGrDdZsimKOTIaiX7w/pd6Zak/Zb6SQRSHrOJQU5Rr+guQQ=="),
}


def verify(stream):
    if hashlib.file_digest(stream, "sha512").digest() != base64.b64decode(PACKAGES[sys.platform][1]):
        raise SystemExit("Codex CLI archive SHA-512 mismatch")
    stream.seek(0)


def prepare(archive):
    subprocess.run(["go", "mod", "download"], cwd=ROOT, check=True)
    url = f"https://registry.npmjs.org/@openai/codex/-/codex-{VERSION}-{sys.platform}-x64.tgz"
    with urllib.request.urlopen(url, timeout=120) as source, archive.open("xb+") as dest:
        shutil.copyfileobj(source, dest)
        dest.seek(0)
        verify(dest)


def use_runner_owner():
    # Elevated Windows runners can default new files to Administrators.
    # Use the token's own user SID for this process and its children only.
    import ctypes as ct
    from ctypes import wintypes as wt

    kernel = ct.WinDLL("kernel32", use_last_error=True)
    security = ct.WinDLL("advapi32", use_last_error=True)
    token = wt.HANDLE()
    query, adjust_default = 0x0008, 0x0080
    if not security.OpenProcessToken(wt.HANDLE(-1), query | adjust_default, ct.byref(token)):
        raise ct.WinError(ct.get_last_error())
    try:
        user = ct.create_string_buffer(256)  # TOKEN_USER followed by the SID
        size = wt.DWORD()
        if not security.GetTokenInformation(token, 1, user, ct.sizeof(user), ct.byref(size)):
            raise ct.WinError(ct.get_last_error())
        owner = ct.c_void_p.from_buffer(user)
        if not security.SetTokenInformation(token, 4, ct.byref(owner), ct.sizeof(owner)):
            raise ct.WinError(ct.get_last_error())
    finally:
        kernel.CloseHandle(token)


def test(archive, home, output):
    with archive.open("rb") as stream:
        verify(stream)
        with tarfile.open(fileobj=stream, mode="r:gz") as package:
            package.extractall(home, filter="data")
    binary = home / "package/vendor" / PACKAGES[sys.platform][0] / "bin"
    windows = sys.platform == "win32"
    cli = binary / ("codex.exe" if windows else "codex")
    if not cli.is_file():
        raise SystemExit("Missing native Codex CLI")

    # Carry over tool locations and public Go caches, never model credentials,
    # personal Codex settings, live-test switches or CI tokens.
    keep = "PATH SYSTEMROOT WINDIR COMSPEC PATHEXT PROGRAMFILES PROGRAMDATA USERNAME USER LANG"
    env = {k: os.environ[k] for k in keep.split() if k in os.environ}
    env.update(GOWORK="off", GOENV="off", GOTOOLCHAIN="local", GOPROXY="off")
    # Resolve the prepared module cache before switching to the disposable home.
    cache_env = {k: os.environ[k] for k in ("HOME", "USERPROFILE", "GOPATH", "GOMODCACHE")
                 if k in os.environ}
    env["GOMODCACHE"] = subprocess.check_output(
        ["go", "env", "GOMODCACHE"], cwd=ROOT, env=env | cache_env, text=True
    ).strip()
    env["GOCACHE"] = str(home / "build")
    # Codex refuses to create helper binaries when CODEX_HOME is under TMPDIR.
    (home / ".codex").mkdir()
    tmp = home / "tmp"
    tmp.mkdir()
    env.update(PATH=str(binary) + os.pathsep + env["PATH"], CODEX_HOME=str(home / ".codex"),
               HOME=str(home), USERPROFILE=str(home), TEMP=str(tmp), TMP=str(tmp), TMPDIR=str(tmp))

    def run(*args):
        print("+", *args, flush=True)
        subprocess.run(args, check=True, cwd=ROOT, env=env)

    run(sys.executable, "-I", "-B", "-m", "unittest", "discover", "-s", "scripts", "-p", "test_desktop.py")
    run(cli, "--version")
    run("go", "version")
    run("go", "mod", "verify")
    unformatted = subprocess.check_output(["gofmt", "-l", "cmd", "version.go"], cwd=ROOT, env=env)
    if unformatted:
        raise SystemExit("Run gofmt on:\n" + unformatted.decode())
    run("go", "vet", "./...")
    run("go", "test", "-count=1", "-timeout=7m", "-skip=^TestA12$", "./...")
    market = home / "local-market"
    run(sys.executable, "-I", "build_plugin.py", "windows" if os.name == "nt" else "linux",
        market, "--cache-home", home / ".codex")
    recovery = [sys.executable, "-I", "scripts/recover.py"]
    run(*recovery, "install", market, "--yes")
    run(*recovery, "rollback", "--yes")
    run(sys.executable, "-I", "scripts/package_release.py", output or home / "verified")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("phase", choices=["prepare", "test"])
    parser.add_argument("archive", type=Path)
    parser.add_argument("--output", type=Path, help="New directory for verified native packages")
    args = parser.parse_args()
    if args.phase == "prepare":
        prepare(args.archive)
    else:
        # Match test_plugin.py's consent fixture. Windows TemporaryDirectory
        # can prevent the sandboxed shell from entering a child workspace.
        home = Path.home() / (".rf-" + secrets.token_hex(5))
        if os.name == "nt":
            if os.environ.get("GITHUB_ACTIONS") == "true":
                use_runner_owner()
            home.mkdir()
        else:
            home.mkdir(mode=0o700)
        try:
            test(args.archive, home, args.output.resolve() if args.output else None)
        finally:
            shutil.rmtree(home)

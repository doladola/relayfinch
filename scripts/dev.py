"""Local development bootstrap. No plugin imports, network or credential access."""
import argparse
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]
TOOLS = ("git", "gh", "go", "codex")


def git(root, *args):
    result = subprocess.run(
        ["git", "-C", str(root), *args], capture_output=True, text=True, encoding="utf-8"
    )
    if result.returncode:
        raise ValueError(f"git {args[0]} failed in {root}")
    return result.stdout.rstrip("\n")


def layout(root):
    common = Path(git(root, "rev-parse", "--path-format=absolute", "--git-common-dir"))
    if common.name != ".git" or git(common.parent, "rev-parse", "--is-bare-repository") != "false":
        raise ValueError("Expected an ordinary clone with a .git directory")
    main = common.parent.resolve()
    prefix = "" if main.name == "main" else main.name + "-"
    return main, main.parent / (prefix + "worktrees"), main.parent / (prefix + "local")


def directories(trees, local):
    yield trees
    yield local
    for name in ("state", "state/iterations", "cache", "downloads", "logs",
                 "recovery", "recovery/tools", "recovery/manifests", "recovery/packages", "tools"):
        yield local / name


def inspect_layout(root, create=False):
    main, trees, local = layout(root)
    paths = list(directories(trees, local))
    # Validate every existing component before creating the first missing one.
    for path in paths:
        if path.is_symlink() or path.is_junction() or (path.exists() and not path.is_dir()):
            raise ValueError(f"Unsafe or conflicting path: {path}")
    if create:
        for path in paths:
            path.mkdir(exist_ok=True)
    return dict(main=str(main), worktrees=str(trees), local=str(local),
                initialized=all(path.is_dir() for path in paths))


def known_tools():
    if sys.platform != "win32":
        return {}
    return {
        "gh": Path(os.environ.get("ProgramFiles", "C:/Program Files")) / "GitHub CLI/gh.exe",
        "go": Path.home() / ".relayfinch-dev/go/bin/go.exe",
    }


def doctor():
    missing = [name for name in TOOLS if not shutil.which(name)]
    outside_path = {name: str(path) for name, path in known_tools().items()
                    if name in missing and path.is_file()}
    return dict(python=sys.version.split()[0], outside_path=outside_path,
                missing=[name for name in missing if name not in outside_path])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=("setup", "status", "doctor"))
    action = parser.parse_args().action
    try:
        if sys.version_info < (3, 12):
            raise ValueError("Python 3.12+ required")
        if action == "doctor":
            report = doctor()
        else:
            report = inspect_layout(ROOT, create=action == "setup")
            report.update(branch=git(ROOT, "branch", "--show-current") or None,
                          commit=git(ROOT, "rev-parse", "--short", "HEAD"))
        print(json.dumps(report))
        return 1 if report.get("missing") or report.get("outside_path") else 0
    except (ValueError, OSError) as error:
        print(json.dumps({"error": str(error)}), file=sys.stderr)
        return 2


if __name__ == "__main__":
    sys.exit(main())

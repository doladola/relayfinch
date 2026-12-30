"""Plan a release from Git history or bump the sole version in the manifest."""
import argparse
import json
import os
from pathlib import Path
import re
import subprocess


MANIFEST = Path("plugin/plugin.json")
NUMBER = r"(?:0|[1-9][0-9]*)"
VERSION = re.compile(rf"{NUMBER}\.{NUMBER}\.{NUMBER}")
PARTS = ("major", "minor", "patch")


def parts(value):
    if not VERSION.fullmatch(value):
        raise ValueError(f"Expected canonical major.minor.patch, got {value!r}")
    return tuple(map(int, value.split(".")))


def git(*args):
    return subprocess.check_output(["git", *args], encoding="utf8").strip()


def version(ref):
    value = json.loads(git("show", f"{ref}:{MANIFEST.as_posix()}"))["version"]
    parts(value)
    return value


def bump(part):
    data = json.loads(MANIFEST.read_text(encoding="utf8"))
    numbers = list(parts(data["version"]))
    index = PARTS.index(part)
    numbers[index] += 1
    numbers[index + 1:] = [0] * (2 - index)
    data["version"] = ".".join(map(str, numbers))
    MANIFEST.write_text(json.dumps(data, ensure_ascii=False, indent=2) + "\n", encoding="utf8")
    return data["version"]


def plan(base, head):
    previous, target = version(base), version(head)
    fork = version(git("merge-base", base, head))
    if fork != previous and target != fork:
        raise ValueError("Concurrent version change. Update from main and recalculate the target.")
    if target == fork:
        return f"v{previous} - no release"
    if parts(target) <= parts(previous):
        raise ValueError("Version must increase")
    for tag in git("tag", "--list", "v*").splitlines():
        if VERSION.fullmatch(tag[1:]) and parts(tag[1:]) >= parts(target):
            raise ValueError(f"Target conflicts with {tag}")
    return f"v{previous} -> v{target} - Windows/Linux amd64 binary + Windows Codex ZIP + SHA256SUMS (manual)"


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--bump", choices=PARTS)
    parser.add_argument("--base", default="origin/main")
    parser.add_argument("--head", default="HEAD")
    args = parser.parse_args()
    if args.bump:
        print(bump(args.bump))
    else:
        summary = plan(args.base, args.head)
        print(summary)
        if "GITHUB_OUTPUT" in os.environ:
            with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf8") as out:
                print("plan=" + summary, file=out)

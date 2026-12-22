"""Promote an offline.yml run. No build, extraction to disk, or local installation."""
import argparse
import hashlib
import io
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tarfile
import urllib.request
import zipfile

sys.path.insert(0, str(Path(__file__).resolve().parent))
from version import git, parts, version, VERSION


PLATFORMS = {"windows-2025": ("windows", "zip"), "ubuntu-22.04": ("linux", "tar.gz")}


def require(condition, message):
    if not condition:
        raise ValueError(message)


def sha(data):
    return hashlib.sha256(data).hexdigest()


def metadata(data, system):
    if system == "windows":
        with zipfile.ZipFile(io.BytesIO(data)) as archive:
            require(archive.namelist().count("BUILD.json") == 1, "Missing or duplicate BUILD.json")
            return json.loads(archive.read("BUILD.json"))
    with tarfile.open(fileobj=io.BytesIO(data), mode="r:gz") as archive:
        files = [m for m in archive if m.name in ("BUILD.json", "./BUILD.json")]
        require(len(files) == 1 and files[0].isfile(), "Missing or duplicate BUILD.json")
        return json.loads(archive.extractfile(files[0]).read())


def verify_bundle(data, runner, commit, target):
    system, extension = PLATFORMS[runner]
    platform = system + "-amd64"
    names = {f"relayfinch-{target}-{platform}-{kind}.{extension}": kind for kind in ("cli", "plugin")}
    assets = {}
    with zipfile.ZipFile(io.BytesIO(data)) as bundle:
        require(sorted(bundle.namelist()) == sorted([*names, "SHA256SUMS"]), "Wrong artifact contents")
        for name, kind in names.items():
            assets[name] = bundle.read(name)
            info = metadata(assets[name], system)
            expected = dict(commit=commit, version=target, platform=platform, kind=kind)
            require(expected.items() <= info.items(), f"Wrong build metadata: {name}")
        require(bundle.read("SHA256SUMS") == checksums(assets), "Invalid SHA256SUMS")
    return assets


def checksums(assets):
    return "".join(f"{sha(data)}  {name}\n" for name, data in sorted(assets.items())).encode()


class GitHub:
    def __init__(self, repo):
        self.path = f"repos/{repo}"

    def api(self, path, *args, body=None):
        return subprocess.check_output(["gh", "api", self.path + "/" + path, *args], input=body)

    def get(self, path):
        return json.loads(self.api(path))

    def pages(self, path, key=None):
        pages = json.loads(self.api(path, "--paginate", "--slurp"))
        return [item for page in pages for item in (page[key] if key else page)]

    def write(self, method, path, **fields):
        return json.loads(self.api(path, "--method", method, "--input", "-", body=json.dumps(fields).encode()))

    def upload(self, release_id, name, data):
        url = f"https://uploads.github.com/{self.path}/releases/{release_id}/assets?name={name}"
        request = urllib.request.Request(url, data=data, headers={
            "Authorization": "Bearer " + os.environ["GH_TOKEN"], "Content-Type": "application/octet-stream"})
        with urllib.request.urlopen(request, timeout=180) as response:
            require(response.status == 201, "Upload not confirmed")


def candidates(api, run_id, commit, target):
    path = f"actions/runs/{run_id}"
    run = api.get(path)
    require(run["path"] == ".github/workflows/offline.yml" and run["event"] == "push"
            and run["head_branch"] == "main" and run["head_sha"] == commit
            and run["status"] == "completed" and run["conclusion"] == "success",
            "Expected successful main push offline CI for the selected commit")
    artifacts = api.pages(path + "/artifacts", "artifacts")
    assets = {}
    for runner in PLATFORMS:
        name = f"relayfinch-{runner}-{commit}-{run['run_attempt']}"
        matches = [item for item in artifacts if item["name"] == name]
        require(len(matches) == 1 and not matches[0]["expired"], f"Missing, expired or duplicate {name}")
        item = matches[0]
        data = api.api(f"actions/artifacts/{item['id']}/zip")
        require("sha256:" + sha(data) == item["digest"], "Artifact digest mismatch")
        assets.update(verify_bundle(data, runner, commit, target))
    assets["SHA256SUMS"] = checksums(assets)
    return assets


def check_tag(api, tag, commit):
    refs = api.pages("git/matching-refs/tags/v")
    found = False
    for ref in refs:
        name = ref["ref"].removeprefix("refs/tags/v")
        if VERSION.fullmatch(name):
            require(parts(name) <= parts(tag[1:]), "A newer tag already exists")
        if ref["ref"] == "refs/tags/" + tag:
            require(ref["object"]["type"] == "commit" and ref["object"]["sha"] == commit,
                    "Tag belongs to a different commit or is annotated")
            found = True
    return found


def publish(api, tag, commit, run_id, assets, apply=False):
    tagged = check_tag(api, tag, commit)
    body = f"Commit {commit}\nOffline CI {run_id}\nSHA256SUMS {sha(assets['SHA256SUMS'])}"
    matched = [r for r in api.pages("releases") if r["tag_name"] == tag]
    require(len(matched) <= 1, "Duplicate releases")
    release = matched[0] if matched else None
    if release:
        require(tagged, "Release without matching tag")
    elif apply:
        if not tagged:
            api.write("POST", "git/refs", ref="refs/tags/" + tag, sha=commit)
        require(check_tag(api, tag, commit), "Missing tag")
        release = api.write("POST", "releases", tag_name=tag, target_commitish=commit,
                            name=tag, body=body, draft=True)
    if not release:
        return "Dry run: create draft, upload and publish"

    path = f"releases/{release['id']}"

    def inspect():
        current = api.get(path)
        require(current["tag_name"] == tag and current["target_commitish"] == commit
                and current["body"].replace("\r\n", "\n") == body and not current["prerelease"],
                "Unrelated release or different CI bytes")
        missing = set(assets)
        for item in api.pages(path + "/assets"):
            name = item["name"]
            require(name in missing and item["state"] == "uploaded"
                    and item["size"] == len(assets[name]) and item["digest"] == "sha256:" + sha(assets[name]),
                    f"Unexpected or conflicting asset: {name}")
            missing.remove(name)
        require(current["draft"] or not missing, "Incomplete published release")
        return current["draft"], missing

    draft, missing = inspect()
    if not draft:
        return "Already published and verified"
    if not apply:
        return f"Dry run: resume draft, {len(missing)} missing assets"
    for name in sorted(missing):
        api.upload(release["id"], name, assets[name])
    require(inspect() == (True, set()) and check_tag(api, tag, commit), "Draft or tag changed")
    api.write("PATCH", path, draft=False)
    require(inspect() == (False, set()) and check_tag(api, tag, commit), "Publication not confirmed")
    return "Published and verified"


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--run", required=True)
    parser.add_argument("--commit", required=True)
    parser.add_argument("--tag", required=True)
    parser.add_argument("--publish", metavar="VERIFIED_SHA256")
    args = parser.parse_args()
    require(re.fullmatch("[1-9][0-9]*", args.run) and re.fullmatch("[0-9a-f]{40}", args.commit),
            "Expected run ID and full SHA")
    require(os.environ["GITHUB_REF"] == "refs/heads/main" and os.environ["GITHUB_EVENT_NAME"] == "workflow_dispatch"
            and git("rev-parse", "HEAD") == os.environ["GITHUB_SHA"], "Manual main workflow only")
    require(args.commit in git("rev-list", "--first-parent", "HEAD").splitlines(), "Not main history")
    target = version(args.commit)
    require(args.tag == "v" + target and parts(target) > parts(version(args.commit + "^1")),
            "Expected the exact version bump commit and tag")
    github = GitHub(os.environ["GITHUB_REPOSITORY"])
    assets = candidates(github, args.run, args.commit, target)
    digest = sha(assets["SHA256SUMS"])
    print(checksums(assets).decode())
    if args.publish is not None:
        require(args.publish == digest, "CI contents changed after verification")
    print(publish(github, args.tag, args.commit, args.run, assets, args.publish is not None))
    if "GITHUB_OUTPUT" in os.environ:
        with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf8") as output:
            print("digest=" + digest, file=output)

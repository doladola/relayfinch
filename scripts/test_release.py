"""Offline Git, native archive and GitHub fixtures for promotion and recovery."""
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile
import unittest
from unittest.mock import patch
import zipfile

import package_release
import release as rf
import version


SHA = "a" * 40
TARGET = "1.2.4"
TAG = "v" + TARGET


def bundle(runner, **changes):
    system, ext = rf.PLATFORMS[runner]
    files = {}
    for kind in ("cli", "plugin"):
        meta = dict(commit=SHA, version=TARGET, platform=system + "-amd64", kind=kind)
        content = json.dumps(meta | changes).encode()
        stream = io.BytesIO()
        if ext == "zip":
            with zipfile.ZipFile(stream, "w") as archive:
                archive.writestr("BUILD.json", content)
        else:
            with tarfile.open(fileobj=stream, mode="w:gz") as archive:
                entry = tarfile.TarInfo("./BUILD.json")
                entry.size = len(content)
                archive.addfile(entry, io.BytesIO(content))
        files[f"relayfinch-{TARGET}-{system}-amd64-{kind}.{ext}"] = stream.getvalue()
    output = io.BytesIO()
    with zipfile.ZipFile(output, "w") as artifact:
        for name, data in files.items():
            artifact.writestr(name, data)
        artifact.writestr("SHA256SUMS", rf.checksums(files))
    return output.getvalue()


class FakeGitHub:
    def __init__(self):
        self.run = dict(path=".github/workflows/offline.yml", event="push", head_branch="main",
                        head_sha=SHA, status="completed", conclusion="success", run_attempt=1)
        self.files = {}
        self.refs, self.releases, self.assets, self.writes, self.artifacts = [], [], [], [], []
        for index, runner in enumerate(rf.PLATFORMS):
            data = bundle(runner)
            self.files[f"actions/artifacts/{index}/zip"] = data
            self.artifacts.append(dict(name=f"relayfinch-{runner}-{SHA}-1", id=index,
                                       expired=False, digest="sha256:" + rf.sha(data)))

    def api(self, path):
        return self.files[path]

    def get(self, path):
        if path == "actions/runs/42":
            return self.run
        assert path == "releases/3"
        return self.releases[0]

    def pages(self, path, key=None):
        return {"git/matching-refs/tags/v": self.refs, "releases": self.releases,
                "releases/3/assets": self.assets, "actions/runs/42/artifacts": self.artifacts}[path]

    def write(self, method, path, **fields):
        self.writes.append((method, path))
        if path == "git/refs":
            self.refs.append(dict(ref=fields["ref"], object=dict(type="commit", sha=fields["sha"])))
        elif path == "releases":
            self.releases.append(dict(id=3, prerelease=False, **fields))
            return self.releases[0]
        else:
            assert path == "releases/3" and method == "PATCH"
            self.releases[0].update(fields)

    def upload(self, release_id, name, data):
        assert release_id == 3
        self.writes.append(name)
        self.assets.append(dict(name=name, state="uploaded", size=len(data), digest="sha256:" + rf.sha(data)))


class UpgradeGateTests(unittest.TestCase):
    def test_failed_upgrade_prevents_export(self):
        with tempfile.TemporaryDirectory() as directory:
            base = Path(directory)
            verified = base / "verified"
            verified.mkdir()
            output = base / "export"
            with patch.object(package_release, "PY", [sys.executable, "-I", "-c", "raise SystemExit(17)"]):
                with self.assertRaises(subprocess.CalledProcessError) as failure:
                    package_release.export_verified(base / "market", verified, [], output)
                self.assertEqual(failure.exception.returncode, 17)
            self.assertFalse((verified / "SHA256SUMS").exists())
            self.assertFalse(output.exists())


class PromotionTests(unittest.TestCase):
    def setUp(self):
        self.api = FakeGitHub()
        self.assets = rf.candidates(self.api, "42", SHA, TARGET)
        self.assertEqual(len(self.assets), 5)

    def promote(self, apply=True):
        return rf.publish(self.api, TAG, SHA, "42", self.assets, apply)

    def test_dry_run_and_retry_after_lost_response(self):
        self.promote(False)
        self.assertFalse(self.api.writes)
        self.promote()
        self.assertEqual(len(self.api.writes), 8)
        self.assertIn("Already", self.promote())
        self.assertEqual(len(self.api.writes), 8)
        self.api.assets.pop()
        with self.assertRaisesRegex(ValueError, "Incomplete"):
            self.promote()
        self.assertEqual(len(self.api.writes), 8)

    def test_interrupted_upload(self):
        with patch.object(self.api, "upload", side_effect=self.lost_ack):
            with self.assertRaises(ConnectionError):
                self.promote()
        self.assertTrue(self.api.releases[0]["draft"])
        self.assertEqual(len(self.api.assets), 1)
        self.promote()
        self.assertEqual(len(self.api.writes), 8)

    def lost_ack(self, *args):
        FakeGitHub.upload(self.api, *args)
        raise ConnectionError

    def test_conflict_never_overwrites(self):
        with patch.object(self.api, "upload", side_effect=self.lost_ack):
            with self.assertRaises(ConnectionError):
                self.promote()
        self.api.assets[0]["digest"] = "wrong"
        with self.assertRaisesRegex(ValueError, "conflicting"):
            self.promote()
        self.api.refs[0]["object"]["sha"] = "b" * 40
        with self.assertRaisesRegex(ValueError, "Tag"):
            self.promote()
        self.assertEqual(len(self.api.writes), 3)

    def test_check_again_before_visibility(self):
        def corrupt(*args):
            FakeGitHub.upload(self.api, *args)
            self.api.assets[-1]["state"] = "starter"

        with patch.object(self.api, "upload", side_effect=corrupt):
            with self.assertRaisesRegex(ValueError, "conflicting"):
                self.promote()
        self.assertTrue(self.api.releases[0]["draft"])

    def test_untrusted_or_incomplete_run(self):
        for key, value in dict(event="pull_request", conclusion="failure", head_branch="other",
                               head_sha="other", path="other", run_attempt=2).items():
            with patch.dict(self.api.run, {key: value}), self.assertRaises(ValueError):
                rf.candidates(self.api, "42", SHA, TARGET)
        for change in (dict(expired=True), dict(digest="stale")):
            with patch.dict(self.api.artifacts[0], change), self.assertRaises(ValueError):
                rf.candidates(self.api, "42", SHA, TARGET)
        self.api.artifacts.pop()
        with self.assertRaises(ValueError):
            rf.candidates(self.api, "42", SHA, TARGET)
        self.assertFalse(self.api.writes)

    def test_swapped_build_and_bad_sums(self):
        for runner in rf.PLATFORMS:
            for field in ("version", "platform", "kind", "commit"):
                with self.assertRaisesRegex(ValueError, "metadata"):
                    rf.verify_bundle(bundle(runner, **{field: "other"}), runner, SHA, TARGET)
            with patch.object(rf, "checksums", return_value=b"bad"):
                data = bundle(runner)
            with self.assertRaisesRegex(ValueError, "SHA256SUMS"):
                rf.verify_bundle(data, runner, SHA, TARGET)


class VersionTests(unittest.TestCase):
    def test_concurrent_bumps(self):
        with tempfile.TemporaryDirectory() as root, patch.dict(os.environ, HOME=root, USERPROFILE=root, GIT_CONFIG_COUNT="0", GIT_CONFIG_GLOBAL=os.devnull):
            previous = os.getcwd()
            os.chdir(root)
            try:
                version.git("init", "-q", "-b", "main")
                version.MANIFEST.parent.mkdir()
                version.MANIFEST.write_text('{"version":"1.2.3"}', encoding="utf8")
                self.commit()
                version.git("switch", "-qc", "candidate")
                self.assertIn("no release", version.plan("main", "HEAD"))
                self.assertEqual(version.bump("patch"), TARGET)
                self.commit()
                self.assertIn(TAG, version.plan("main", "HEAD"))
                version.git("switch", "-q", "main")
                version.bump("patch")
                self.commit("concurrent")
                with self.assertRaisesRegex(ValueError, "Concurrent"):
                    version.plan("main", "candidate")
                self.assertEqual(version.bump("minor"), "1.3.0")
                self.assertEqual(version.bump("major"), "2.0.0")
            finally:
                os.chdir(previous)

    def commit(self, message="test"):
        version.git("add", "plugin/plugin.json")
        version.git("-c", "user.name=test", "-c", "user.email=test@example.invalid",
                    "-c", "commit.gpgsign=false", "commit", "-qm", message)

    def test_tag_and_downgrade(self):
        for target, tags in [("1.0.0", ""), (TARGET, TAG), (TARGET, "v1.10.0"), ("01.2.4", "")]:
            with patch.object(version, "version", side_effect=["1.2.3", target, "1.2.3"]), \
                    patch.object(version, "git", side_effect=["fork", tags]), self.assertRaises(ValueError):
                version.plan("main", "candidate")

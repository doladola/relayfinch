"""Offline evidence tests with disposable Git and synthetic Home."""
from concurrent.futures import ThreadPoolExecutor
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

import dev
import resume


class LocalTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.base = Path(temp.name).resolve()
        self.home = self.base / "home"
        self.enterContext(patch.dict(os.environ, CODEX_HOME=str(self.home),
                                     GIT_CONFIG_COUNT="0", GIT_CONFIG_GLOBAL=os.devnull,
                                     CODEX_THREAD_ID="synthetic-secret"))
        self.main = self.base / "main"
        self.tree = self.base / "gui"
        dev.git(self.base, "init", "-b", "main", str(self.main))
        dev.git(self.main, "-c", "user.name=test", "-c", "user.email=test@example.invalid",
                "-c", "commit.gpgSign=false", "commit", "--allow-empty", "-m", "base")
        dev.git(self.main, "remote", "add", "origin", "git@github.com:example/test.git")
        dev.git(self.main, "worktree", "add", "-b", "feat/9-topic", str(self.tree))
        self.directory = self.base / "local/state/iterations"

    def report(self, *args, code=0):
        result = subprocess.run([sys.executable, "-I", dev.__file__, "resume", *args],
                                cwd=self.tree, capture_output=True, text=True)
        self.assertEqual(result.returncode, code, result.stderr + result.stdout)
        self.assertNotIn("synthetic-secret", result.stdout)
        return json.loads(result.stdout)

    def test_offline_and_ambiguous(self):
        (self.tree / "file").write_text("one")
        dev.git(self.tree, "add", "file")
        (self.tree / "file").write_text("two")
        (self.tree / "untracked").touch()
        index = Path(dev.git(self.tree, "rev-parse", "--absolute-git-dir")) / "index"
        before = index.read_bytes()
        report = self.report()
        self.assertTrue(report["worktree"]["issue_match"])
        self.assertEqual(report["repository"], "example/test")
        self.assertTrue(all(report["git"][key] for key in ("modified", "staged", "untracked")))
        self.assertEqual(index.read_bytes(), before)
        self.assertFalse(self.directory.exists())
        self.assertFalse(self.home.exists())
        self.assertFalse(self.report("10", code=1)["worktree"]["issue_match"])
        dev.git(self.tree, "branch", "fix/9-other")
        self.assertEqual(self.report(code=1)["result"], "conflict")
        dev.git(self.tree, "switch", "--detach")
        self.assertTrue(self.report()["git"]["detached"])

    def test_receipt_and_legacy(self):
        result = dev.preflight(self.tree, 9, event="checkpoint", reason="review",
                               details=dict(phase="design"))
        event = json.loads(Path(result["record"]).read_text())
        self.assertNotIn("synthetic-secret", str(event))
        self.assertNotIn(str(self.tree), str(event))
        legacy = dict(issue=9, worktree=str(self.tree), branch=event["branch"],
                      commit=event["commit"], event="approved", private="synthetic-secret")
        (self.directory / "9-old.json").write_text(json.dumps(legacy))
        (self.directory / "9-bad.json").write_text("{" * 17000)
        info = dict(operation="push", operation_id="a" * 32, result="unknown")
        dev.preflight(self.tree, 9, event="operation", reason="git", details=info)
        report = self.report(code=1)
        self.assertEqual(report["mode"], "independent")
        local = report["local_state"]
        self.assertEqual(local["phases"], ["design"])
        self.assertEqual(local["events"]["approved"], 1)
        self.assertEqual(local["skipped"], 1)
        self.assertEqual(local["unresolved"], 1)
        dev.git(self.tree, "-c", "user.name=test", "-c", "user.email=test@example.invalid",
                "-c", "commit.gpgSign=false", "commit", "--allow-empty", "-m", "next")
        changed = self.report(code=1)["local_state"]
        self.assertEqual(changed["phases"], [])
        self.assertEqual(changed["unresolved"], 1)
        dev.preflight(self.tree, 9, event="reconciliation", reason="git",
                      details=info | dict(result="confirmed"))
        self.assertEqual(self.report()["local_state"]["unresolved"], 0)

    def test_denied_and_concurrent(self):
        with patch("os.link", side_effect=PermissionError):
            self.assertFalse(dev.preflight(self.tree, 9, event="start", reason="git")["recorded"])
        self.assertFalse(list(self.directory.iterdir()))
        paths = [self.directory / f"9-{n}.json" for n in range(12)]
        with ThreadPoolExecutor(4) as pool:
            list(pool.map(lambda p: resume.publish(p, {"name": p.name}), paths))
        for path in paths:
            self.assertEqual(resume.read(path)["name"], path.name)
        with self.assertRaises(FileExistsError):
            resume.publish(paths[0], {})

    def test_pending_without_runtime(self):
        recovery = self.home / "relayfinch-recovery"
        recovery.mkdir(parents=True)
        (recovery / "state.json").write_text(json.dumps(dict(
            stable=None, pending=dict(version="1.0.0", ready=False, original="synthetic-secret"))))
        cache = self.home / "plugins/cache/relayfinch-local/relayfinch/1.0.0/.codex-plugin"
        cache.mkdir(parents=True)
        (cache / "plugin.json").write_text('{"name":"relayfinch","version":"1.0.0"}')
        report = self.report(code=1)
        self.assertEqual(report["version"]["cached"], ["1.0.0"])
        self.assertIsNone(report["version"]["runtime"])
        self.assertIn("installation_pending", report["workflow"]["blockers"])


class RemoteTests(unittest.TestCase):
    def query(self, pulls, checks, state="open"):
        self.warnings, self.blockers = [], []
        replies = [{"sha": "a"*40}, {"state": state}, pulls,
                   [{"ref": "refs/heads/feat/9-topic", "object": {"sha": "b"*40}}],
                   {"check_runs": checks, "total_count": len(checks)},
                   {"tag_name": "v1.0.0"}, {"sha": "c"*40}]
        with patch("resume.api", side_effect=replies) as api:
            result = resume.remote("example/test", 9, "feat/9-topic", "b"*40,
                                   self.warnings, self.blockers)
            self.calls = api.call_args_list
        return result

    def test_pr_and_ci(self):
        pr = dict(number=30, state="open", body="Closes #9", merged_at=None,
                  head=dict(ref="feat/9-topic", sha="b"*40, repo=dict(full_name="example/test")),
                  base=dict(ref="main"))
        check = dict(head_sha="b"*40, conclusion="success")
        data = self.query([pr], [check])
        self.assertFalse(self.blockers)
        self.assertEqual(data["ci"], "success")
        self.assertEqual(data["remote_head"], "b"*40)
        self.assertEqual(data["release_commit"], "c"*40)
        self.assertIn("b"*40, self.calls[4].args[1])
        data = self.query([pr | dict(merged_at="now", state="closed")],
                          [check | dict(head_sha="a"*40)], "closed")
        self.assertEqual(data["ci"], "unknown")
        self.assertEqual(data["pull_request"]["state"], "merged")
        self.query([pr, pr], [])
        self.assertIn("ambiguous_pr", self.blockers)
        self.query([pr]*100, [])
        self.assertIn("github_incomplete", self.blockers)

    def test_detached_remote_candidate(self):
        replies = [{"sha": "a"*40}, {"state": "open"}, [],
                   [{"name": "feat/90-other"}, {"name": "fix/9-existing"}],
                   {"check_runs": [], "total_count": 0}, ValueError()]
        blockers = []
        with patch("resume.api", side_effect=replies):
            data = resume.remote("example/test", 9, None, "a"*40, [], blockers)
        self.assertEqual(data["remote_candidates"], ["fix/9-existing"])
        self.assertIn("verify_remote_branch", blockers)

    def test_timeout_get_only(self):
        blockers = []
        with patch("subprocess.run", side_effect=subprocess.TimeoutExpired("private", 1)) as run:
            result = resume.remote("example/test", 9, None, "a"*40, [], blockers)
        self.assertNotIn("private", str(result))
        self.assertIn("github_incomplete", blockers)
        self.assertEqual(run.call_count, 2)
        for call in run.call_args_list:
            self.assertEqual(call.args[0][:6], ["gh", "api", "--hostname", "github.com", "--method", "GET"])

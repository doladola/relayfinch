import io
import subprocess
import unittest
from contextlib import redirect_stdout
from unittest.mock import patch

import wait_ci as ci

SHA = "a" * 40
OTHER_SHA = "b" * 40
LINK = f"https://github.com/{ci.REPO}/actions/runs/11"
RUN = dict(id=11, path=".github/workflows/offline.yml", head_sha=SHA, event="pull_request",
           head_branch="feat/10-dev", status="completed", conclusion="success", run_attempt=2)
RUN.update(repository=dict(full_name=ci.REPO), head_repository=dict(full_name=ci.REPO))
MAIN_RUN = dict(RUN, id=12, event="push", head_branch="main", run_attempt=1)
JOBS = [dict(name=f"Native tests ({os})", conclusion="success", head_sha=SHA,
             run_id=11, run_attempt=2, status="completed")
        for os in ("windows-2025", "ubuntu-22.04")]
MAIN_JOBS = [job | dict(run_id=12, run_attempt=1) for job in JOBS]
PR = dict(number=19, state="open", base=dict(ref="main"),
          head=dict(ref="feat/10-dev", sha=SHA, repo=dict(full_name=ci.REPO)))


class WaitTests(unittest.TestCase):
    def test_api_command(self):
        result = subprocess.CompletedProcess([], 0, stdout=b'{"id":11}', stderr=b"")
        with patch.object(subprocess, "run", return_value=result) as run:
            self.assertEqual(ci.api("actions/runs/11"), {"id": 11})
        run.assert_called_once_with(
            ["gh", "api", f"repos/{ci.REPO}/actions/runs/11"],
            timeout=30, capture_output=True, check=True)

    def test_pr_then_main(self):
        with patch.object(ci, "api", side_effect=[
                RUN | dict(status="queued", conclusion=None), RUN, dict(jobs=JOBS), PR,
                MAIN_RUN, dict(jobs=MAIN_JOBS)]) as api, patch.object(
                    subprocess, "run") as watch:
            self.assertEqual(ci.wait(11, SHA, 19), "success")
            watch.assert_called_once()
            self.assertEqual(
                watch.call_args.args[0],
                ["gh", "run", "watch", "11", "--repo", ci.REPO, "--interval", "20"])
            self.assertEqual(watch.call_args.kwargs["timeout"], 2400)
            self.assertTrue(watch.call_args.kwargs["check"])
            self.assertEqual(ci.wait(12, SHA, None), "success")
            watch.assert_called_once()
        self.assertEqual([call.args[0] for call in api.call_args_list], [
            "actions/runs/11", "actions/runs/11",
            "actions/runs/11/attempts/2/jobs?per_page=100", "pulls/19",
            "actions/runs/12", "actions/runs/12/attempts/1/jobs?per_page=100",
        ])

    def test_refuse(self):
        cases = [
            ([RUN | dict(id=12)], "wrong-run", 19),
            ([RUN | dict(head_repository=dict(full_name="fork/test"))], "wrong-run", 19),
            ([RUN | dict(pull_requests=[dict(number=20)])], "wrong-run", 19),
            ([RUN, dict(jobs=JOBS + JOBS)], "incomplete", 19),
            ([RUN, dict(jobs=[dict(JOBS[0], status="queued"), JOBS[1]])], "incomplete", 19),
            ([RUN | dict(head_sha=OTHER_SHA)], "wrong-run", 19),
            ([RUN | dict(path=".github/workflows/other.yml")], "wrong-run", 19),
            ([RUN | dict(event="push")], "wrong-run", 19),
            ([MAIN_RUN | dict(head_branch="feat/10-dev")], "wrong-run", None),
            ([MAIN_RUN | dict(event="pull_request")], "wrong-run", None),
            ([RUN | dict(conclusion="failure")], "failed", 19),
            ([RUN, dict(jobs=JOBS[:1])], "incomplete", 19),
            ([RUN, dict(jobs=[JOBS[0] | dict(head_sha=OTHER_SHA), JOBS[1]])], "incomplete", 19),
            ([RUN, dict(jobs=[JOBS[0] | dict(run_id=12), JOBS[1]])], "incomplete", 19),
            ([RUN, dict(jobs=[JOBS[0] | dict(run_attempt=1), JOBS[1]])], "incomplete", 19),
            ([RUN, dict(jobs=[JOBS[0] | dict(conclusion="failure"), JOBS[1]])], "incomplete", 19),
            ([RUN, dict(jobs=JOBS), PR | dict(number=20)], "stale-pr", 19),
            ([RUN, dict(jobs=JOBS), PR | dict(state="closed")], "stale-pr", 19),
            ([RUN, dict(jobs=JOBS), dict(PR, head=dict(PR["head"], sha=OTHER_SHA))],
             "stale-pr", 19),
            ([RUN, dict(jobs=JOBS), dict(PR, head=dict(PR["head"], ref="feat/other"))],
             "stale-pr", 19),
            ([RUN, dict(jobs=JOBS), dict(PR, head=dict(PR["head"], repo=dict(full_name="fork/test")))],
             "stale-pr", 19),
            ([RUN, dict(jobs=JOBS), dict(PR, base=dict(ref="release"))], "stale-pr", 19),
        ]
        for replies, expected, pr in cases:
            with self.subTest(expected=expected, replies=replies):
                run_id = 11 if pr else 12
                with patch.object(ci, "api", side_effect=replies), patch.object(
                        subprocess, "run") as watch:
                    self.assertEqual(ci.wait(run_id, SHA, pr), expected)
                    watch.assert_not_called()

    def test_watch_reverifies(self):
        for updated in [
            RUN | dict(id=12),
            RUN | dict(head_sha=OTHER_SHA),
            RUN | dict(path=".github/workflows/other.yml"),
            RUN | dict(event="push"),
            RUN | dict(head_branch="feat/other"),
            RUN | dict(head_branch=""),
        ]:
            with self.subTest(updated=updated):
                with patch.object(ci, "api", side_effect=[
                        RUN | dict(status="queued", conclusion=None), updated]) as api, \
                        patch.object(subprocess, "run") as watch:
                    self.assertEqual(ci.wait(11, SHA, 19), "wrong-run")
                    watch.assert_called_once()
                    self.assertEqual(api.call_count, 2)
        with patch.object(ci, "api", side_effect=[
                RUN | dict(status="queued", conclusion=None), RUN,
                dict(jobs=JOBS), dict(PR, head=dict(PR["head"], sha=OTHER_SHA))]) as api, \
                patch.object(subprocess, "run") as watch:
            self.assertEqual(ci.wait(11, SHA, 19), "stale-pr")
            watch.assert_called_once()
        with patch.object(ci, "api", side_effect=[
                RUN | dict(status="queued", conclusion=None),
                RUN | dict(status="in_progress", conclusion=None)]) as api, \
                patch.object(subprocess, "run") as watch:
            self.assertEqual(ci.wait(11, SHA, 19), "unknown")
            watch.assert_called_once()

    def test_timeout(self):
        out = io.StringIO()
        with patch.object(ci.sys, "argv", ["wait_ci", "11", SHA, "--pr", "19"]), patch.object(
                ci, "api", return_value=RUN | dict(status="queued", conclusion=None)), patch.object(
                subprocess, "run", side_effect=subprocess.TimeoutExpired("gh", 2400)) as watch, \
                redirect_stdout(out):
            self.assertEqual(ci.main(), 1)
        watch.assert_called_once()
        text = out.getvalue()
        self.assertIn("CI timeout |", text)
        self.assertIn(LINK, text)
        self.assertIn("timed out", text)
        out = io.StringIO()
        with patch.object(ci.sys, "argv", ["wait_ci", "11", SHA, "--main"]), patch.object(
                subprocess, "run", side_effect=subprocess.TimeoutExpired("gh", 30)), \
                redirect_stdout(out):
            self.assertEqual(ci.main(), 1)
        self.assertIn("CI timeout |", out.getvalue())
        self.assertIn(LINK, out.getvalue())

    def test_auth_failure(self):
        for error in [
            subprocess.CalledProcessError(
                4, ["gh", "api"], stderr=b"gh auth login needed for ghp_SECRET"),
            subprocess.CalledProcessError(
                1, ["gh", "api"], stderr=b"HTTP 401: Bad credentials (ghp_SECRET)"),
        ]:
            with self.subTest(error=error):
                out = io.StringIO()
                with patch.object(ci.sys, "argv", ["wait_ci", "11", SHA, "--main"]), \
                        patch.object(subprocess, "run", side_effect=error), redirect_stdout(out):
                    self.assertEqual(ci.main(), 1)
                text = out.getvalue()
                self.assertIn("CI auth-failed |", text)
                self.assertIn("reason: gh authentication required", text)
                self.assertIn(LINK, text)
                self.assertNotIn("ghp_SECRET", text)
        out = io.StringIO()
        with patch.object(ci.sys, "argv", ["wait_ci", "11", SHA, "--pr", "19"]), patch.object(
                ci, "api", return_value=RUN | dict(status="queued", conclusion=None)), patch.object(
                subprocess, "run", side_effect=subprocess.CalledProcessError(
                    1, ["gh", "run", "watch"], stderr=b"HTTP 401 Bad credentials")), \
                redirect_stdout(out):
            self.assertEqual(ci.main(), 1)
        self.assertIn("CI auth-failed |", out.getvalue())

    def test_command_failure(self):
        for error, reason in [
            (subprocess.CalledProcessError(1, ["gh", "api"], stderr=b"HTTP 502 ghp_SECRET"),
             "gh exited with code 1"),
            (OSError("gh missing ghp_SECRET"), "gh command unavailable"),
        ]:
            with self.subTest(error=error):
                out = io.StringIO()
                with patch.object(ci.sys, "argv", ["wait_ci", "11", SHA, "--pr", "19"]), \
                        patch.object(subprocess, "run", side_effect=error), redirect_stdout(out):
                    self.assertEqual(ci.main(), 1)
                text = out.getvalue()
                self.assertIn("CI command-failed |", text)
                self.assertIn(f"reason: {reason}", text)
                self.assertIn(LINK, text)
                self.assertNotIn("ghp_SECRET", text)
        out = io.StringIO()
        with patch.object(ci.sys, "argv", ["wait_ci", "11", SHA, "--pr", "19"]), patch.object(
                ci, "api", return_value=RUN | dict(status="queued", conclusion=None)), patch.object(
                subprocess, "run", side_effect=subprocess.CalledProcessError(
                    1, ["gh", "run", "watch"], stderr=b"network down")), redirect_stdout(out):
            self.assertEqual(ci.main(), 1)
        text = out.getvalue()
        self.assertIn("CI command-failed |", text)
        self.assertIn("reason: gh exited with code 1", text)
        self.assertIn(LINK, text)

    def test_invalid_response(self):
        html = subprocess.CompletedProcess([], 0, stdout=b"<html>ghp_SECRET</html>", stderr=b"")
        out = io.StringIO()
        with patch.object(ci.sys, "argv", ["wait_ci", "11", SHA, "--main"]), \
                patch.object(subprocess, "run", return_value=html), redirect_stdout(out):
            self.assertEqual(ci.main(), 1)
        text = out.getvalue()
        self.assertIn("CI invalid-response |", text)
        self.assertIn("reason: invalid JSON response", text)
        self.assertIn(LINK, text)
        self.assertNotIn("ghp_SECRET", text)
        for reply in [[], RUN | dict(head_sha=None), RUN | dict(status="?"), None]:
            out = io.StringIO()
            with patch.object(ci.sys, "argv", ["wait_ci", "11", SHA, "--main"]), \
                    patch.object(ci, "api", return_value=reply), redirect_stdout(out):
                self.assertEqual(ci.main(), 1)
            self.assertIn("CI invalid-response |", out.getvalue())
            self.assertIn(LINK, out.getvalue())
        out = io.StringIO()
        with patch.object(ci.sys, "argv", ["wait_ci", "11", SHA, "--pr", "19"]), \
                patch.object(ci, "api", side_effect=[RUN, dict(jobs="bad")]), redirect_stdout(out):
            self.assertEqual(ci.main(), 1)
        self.assertIn("CI invalid-response |", out.getvalue())

    def test_unknown_redacted(self):
        out = io.StringIO()
        with patch.object(ci.sys, "argv", ["wait_ci", "11", SHA, "--main"]), patch.object(
                ci, "api", side_effect=RuntimeError("token ghp_SECRET")), redirect_stdout(out):
            self.assertEqual(ci.main(), 1)
        text = out.getvalue()
        self.assertIn("CI unknown |", text)
        self.assertIn("reason: unexpected RuntimeError", text)
        self.assertIn(LINK, text)
        self.assertNotIn("ghp_SECRET", text)
        out = io.StringIO()
        with patch.object(ci.sys, "argv", ["wait_ci", "11", SHA, "--pr", "19"]), patch.object(
                ci, "api", side_effect=[
                    RUN | dict(status="in_progress", conclusion=None),
                    RUN | dict(status="queued", conclusion=None)]), patch.object(
                    subprocess, "run"), redirect_stdout(out):
            self.assertEqual(ci.main(), 1)
        text = out.getvalue()
        self.assertIn("CI unknown |", text)
        self.assertIn("reason: run not completed after watch", text)
        self.assertIn(LINK, text)

    def test_standalone_entry(self):
        result = subprocess.run(
            [ci.sys.executable, "-I", ci.__file__, "--help"], capture_output=True, check=True)
        self.assertIn(b"usage:", result.stdout.lower())

import subprocess
import unittest
from unittest.mock import patch

import wait_ci as ci

SHA = "a" * 40
RUN = dict(path=".github/workflows/offline.yml", head_sha=SHA, event="pull_request",
           head_branch="feat/10-dev", status="completed", conclusion="success", run_attempt=2)
JOBS = [dict(name=f"Native tests ({os})", conclusion="success", head_sha=SHA)
        for os in ("windows-2025", "ubuntu-22.04")]
PR = dict(state="open", base=dict(ref="main"),
          head=dict(ref="feat/10-dev", sha=SHA, repo=dict(full_name=ci.REPO)))


class WaitTests(unittest.TestCase):
    def test_pr_then_main(self):
        with patch.object(ci, "api", side_effect=[
                RUN | dict(status="queued"), RUN, dict(jobs=JOBS), PR,
                RUN | dict(event="push", head_branch="main"), dict(jobs=JOBS)]) as api, patch.object(
                    subprocess, "run") as watch:
            self.assertEqual(ci.wait(11, SHA, 19), "success")
            watch.assert_called_once()
            self.assertEqual(watch.call_args.args[0][:4], ["gh", "run", "watch", "11"])
            self.assertIn("/attempts/2/jobs", api.call_args_list[2].args[0])
            self.assertEqual(ci.wait(12, SHA, None), "success")
            watch.assert_called_once()

    def test_refuse(self):
        for replies, expected in [
            ([RUN | dict(head_sha="b"*40)], "wrong-run"),
            ([RUN | dict(event="push")], "wrong-run"),
            ([RUN | dict(conclusion="failure")], "failed"),
            ([RUN, dict(jobs=JOBS[:1])], "incomplete"),
            ([RUN, dict(jobs=JOBS), PR | dict(head=dict(sha="b"*40))], "stale-pr"),
        ]:
            with patch.object(ci, "api", side_effect=replies), patch.object(subprocess, "run") as watch:
                self.assertEqual(ci.wait(11, SHA, 19), expected)
                watch.assert_not_called()

    def test_timeout(self):
        with patch.object(ci.sys, "argv", ["wait_ci", "11", SHA, "--pr", "19"]), patch.object(
                ci, "api", return_value=RUN | dict(status="queued")), patch.object(
                subprocess, "run", side_effect=subprocess.TimeoutExpired("gh", 2400)) as watch:
            self.assertEqual(ci.main(), 1)
            watch.assert_called_once()

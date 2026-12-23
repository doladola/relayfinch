"""Wait for a single offline workflow and report its verified result."""
import argparse
import json
import re
import subprocess
import sys

REPO = "doladola/relayfinch"
WORKFLOW = ".github/workflows/offline.yml"
NATIVE = {"Native tests (windows-2025)", "Native tests (ubuntu-22.04)"}
API_TIMEOUT = 30
WATCH_TIMEOUT = 2400
AUTH_HINTS = (
    "auth login",
    "authentication",
    "bad credentials",
    "http 401",
    "invalid token",
    "not logged in",
    "token expired",
)
STATUS_REASONS = {
    "wrong-run": "run does not match requested PR/main, SHA, workflow or branch",
    "failed": "run concluded without success",
    "incomplete": "both native test jobs did not succeed for this SHA",
    "stale-pr": "PR no longer matches the tested commit and branch",
    "unknown": "run not completed after watch",
}


class CiError(Exception):
    status = "unknown"
    reason = "unexpected error"

    def __init__(self, reason=None):
        self.reason = reason or type(self).reason
        super().__init__(self.reason)


class AuthError(CiError):
    status = "auth-failed"
    reason = "gh authentication required"


class CommandError(CiError):
    status = "command-failed"
    reason = "gh command failed"


class ResponseError(CiError):
    status = "invalid-response"
    reason = "unexpected API response"


def _text(value):
    if value is None:
        return ""
    if isinstance(value, bytes):
        return value.decode("utf-8", "replace")
    return str(value)


def is_auth_failure(error):
    if error.returncode == 4:
        return True
    output = f"{_text(error.stderr)}\n{_text(error.stdout)}".lower()
    return any(hint in output for hint in AUTH_HINTS)


def run_gh(args, timeout, **options):
    try:
        return subprocess.run(["gh", *args], timeout=timeout, check=True, **options)
    except subprocess.CalledProcessError as error:
        if is_auth_failure(error):
            raise AuthError() from error
        raise CommandError(f"gh exited with code {error.returncode}") from error
    except OSError as error:
        raise CommandError("gh command unavailable") from error


def api(path):
    result = run_gh(["api", f"repos/{REPO}/{path}"], API_TIMEOUT, capture_output=True)
    try:
        return json.loads(result.stdout)
    except (json.JSONDecodeError, UnicodeDecodeError, TypeError) as error:
        raise ResponseError("invalid JSON response") from error


def watch(run_id):
    run_gh(["run", "watch", str(run_id), "--repo", REPO, "--interval", "20"],
           WATCH_TIMEOUT, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)


def field(data, key, expected, label):
    if not isinstance(data, dict) or key not in data:
        raise ResponseError(f"missing {key} in {label} response")
    value = data[key]
    if expected is int:
        valid = isinstance(value, int) and not isinstance(value, bool)
    else:
        valid = isinstance(value, expected)
    if not valid:
        raise ResponseError(f"invalid {key} in {label} response")
    return value


def run_matches(run, run_id, sha, pr):
    if field(run, "id", int, "run") != run_id:
        return False
    for key in ("repository", "head_repository"):
        if field(field(run, key, dict, "run"), "full_name", str, key) != REPO:
            return False
    if pr and run.get("pull_requests"):
        linked = field(run, "pull_requests", list, "run")
        if not any(field(item, "number", int, "linked PR") == pr for item in linked):
            return False
    if field(run, "status", str, "run") not in {
            "queued", "in_progress", "waiting", "pending", "requested", "completed"}:
        raise ResponseError("invalid run status")
    if field(run, "path", str, "run") != WORKFLOW:
        return False
    if field(run, "head_sha", str, "run") != sha:
        return False
    if field(run, "event", str, "run") != ("pull_request" if pr else "push"):
        return False
    branch = field(run, "head_branch", str, "run")
    return branch != "" and (pr is not None or branch == "main")


def jobs_ok(payload, run_id, attempt, sha):
    if not isinstance(payload, dict):
        raise ResponseError("unexpected jobs response")
    jobs = field(payload, "jobs", list, "jobs")
    passed = []
    for job in jobs:
        if not isinstance(job, dict):
            raise ResponseError("invalid job in jobs response")
        name = field(job, "name", str, "job")
        job_run = field(job, "run_id", int, "job")
        job_attempt = field(job, "run_attempt", int, "job")
        job_sha = field(job, "head_sha", str, "job")
        conclusion = field(job, "conclusion", (str, type(None)), "job")
        if name in NATIVE:
            if (job_run != run_id or job_attempt != attempt or job_sha != sha
                    or conclusion != "success" or field(job, "status", str, "job") != "completed"):
                return False
            passed.append(name)
    return sorted(passed) == sorted(NATIVE)


def pr_ok(current, pr, sha, branch):
    if not isinstance(current, dict):
        raise ResponseError("unexpected pull request response")
    number = field(current, "number", int, "pull request")
    state = field(current, "state", str, "pull request")
    head = field(current, "head", dict, "pull request")
    base = field(current, "base", dict, "pull request")
    head_sha = field(head, "sha", str, "pull request head")
    head_ref = field(head, "ref", str, "pull request head")
    base_ref = field(base, "ref", str, "pull request base")
    if "repo" not in head:
        raise ResponseError("missing repo in pull request head response")
    repo = head["repo"]
    if repo is None:
        repo_name = None
    elif isinstance(repo, dict):
        repo_name = field(repo, "full_name", str, "pull request head repo")
    else:
        raise ResponseError("invalid repo in pull request head response")
    return (number == pr and state == "open" and head_sha == sha
            and repo_name == REPO and base_ref == "main" and head_ref == branch)


def wait(run_id, sha, pr):
    path = f"actions/runs/{run_id}"
    run = api(path)
    if not run_matches(run, run_id, sha, pr):
        return "wrong-run"
    status = field(run, "status", str, "run")
    if status != "completed":
        branch = field(run, "head_branch", str, "run")
        watch(run_id)
        run = api(path)
        if not run_matches(run, run_id, sha, pr):
            return "wrong-run"
        if field(run, "head_branch", str, "run") != branch:
            return "wrong-run"
        status = field(run, "status", str, "run")
    if status != "completed":
        return "unknown"
    if field(run, "conclusion", str, "run") != "success":
        return "failed"
    attempt = field(run, "run_attempt", int, "run")
    if attempt <= 0:
        raise ResponseError("invalid run_attempt in run response")
    jobs = api(f"{path}/attempts/{attempt}/jobs?per_page=100")
    if not jobs_ok(jobs, run_id, attempt, sha):
        return "incomplete"
    if pr:
        current = api(f"pulls/{pr}")
        if not pr_ok(current, pr, sha, run["head_branch"]):
            return "stale-pr"
    return "success"


def redact_error(error):
    if isinstance(error, subprocess.TimeoutExpired):
        return "timeout", "gh command timed out"
    if isinstance(error, CiError):
        return error.status, error.reason
    if isinstance(error, subprocess.CalledProcessError):
        if is_auth_failure(error):
            return AuthError.status, AuthError.reason
        return CommandError.status, f"gh exited with code {error.returncode}"
    if isinstance(error, OSError):
        return CommandError.status, "gh command unavailable"
    if isinstance(error, subprocess.SubprocessError):
        return CommandError.status, "gh command failed"
    if isinstance(error, (json.JSONDecodeError, UnicodeDecodeError)):
        return ResponseError.status, "invalid JSON response"
    if isinstance(error, (KeyError, TypeError, ValueError)):
        return ResponseError.status, "unexpected API response"
    return "unknown", f"unexpected {type(error).__name__}"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("run", type=int)
    parser.add_argument("sha")
    target = parser.add_mutually_exclusive_group(required=True)
    target.add_argument("--pr", type=int)
    target.add_argument("--main", action="store_true")
    args = parser.parse_args()
    if (args.run <= 0 or (args.pr is not None and args.pr <= 0)
            or not re.fullmatch("[0-9a-f]{40}", args.sha)):
        parser.error("expected positive IDs and full lowercase commit SHA")
    link = f"https://github.com/{REPO}/actions/runs/{args.run}"
    reason = None
    try:
        status = wait(args.run, args.sha, args.pr)
        if status != "success":
            reason = STATUS_REASONS.get(status, "run could not be verified")
    except Exception as error:
        status, reason = redact_error(error)
    line = f"CI {status} | {args.sha[:12]} | {link}"
    if reason:
        line += f" | reason: {reason}"
    print(line)
    return int(status != "success")


if __name__ == "__main__":
    sys.exit(main())

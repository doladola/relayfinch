"""Wait for a single offline workflow and report its verified result."""
import argparse
import json
import re
import subprocess
import sys

REPO = "doladola/relayfinch"
NATIVE = {"Native tests (windows-2025)", "Native tests (ubuntu-22.04)"}


def api(path):
    result = subprocess.run(["gh", "api", f"repos/{REPO}/{path}"], timeout=30,
                            capture_output=True, check=True)
    return json.loads(result.stdout)


def wait(run_id, sha, pr):
    path = f"actions/runs/{run_id}"
    run = api(path)
    if (run["path"] != ".github/workflows/offline.yml" or run["head_sha"] != sha
            or run["event"] != ("pull_request" if pr else "push")
            or (not pr and run["head_branch"] != "main")):
        return "wrong-run"
    if run["status"] != "completed":
        subprocess.run(["gh", "run", "watch", str(run_id), "--repo", REPO, "--interval", "20"],
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                       timeout=2400, check=True)
        run = api(path)
    if run["status"] != "completed" or run["head_sha"] != sha:
        return "unknown"
    if run["conclusion"] != "success":
        return "failed"
    jobs = api(f"{path}/attempts/{run['run_attempt']}/jobs?per_page=100")
    passed = [j["name"] for j in jobs["jobs"] if j["name"] in NATIVE
              and j["conclusion"] == "success" and j["head_sha"] == sha]
    if sorted(passed) != sorted(NATIVE):
        return "incomplete"
    if pr:
        current = api(f"pulls/{pr}")
        if (current["state"] != "open" or current["head"]["sha"] != sha
                or current["head"]["repo"]["full_name"] != REPO
                or current["base"]["ref"] != "main"
                or current["head"]["ref"] != run["head_branch"]):
            return "stale-pr"
    return "success"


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
    try:
        status = wait(args.run, args.sha, args.pr)
    except subprocess.TimeoutExpired:
        status = "timeout"
    except (OSError, subprocess.SubprocessError, ValueError, KeyError, TypeError):
        status = "unknown"
    print(f"CI {status} | {args.sha[:12]} | https://github.com/{REPO}/actions/runs/{args.run}")
    return int(status != "success")


if __name__ == "__main__":
    sys.exit(main())

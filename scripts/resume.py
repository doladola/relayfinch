"""Read-only project evidence. No workflow actions or plugin startup."""
from collections import Counter
import hashlib
import itertools
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
from urllib.parse import quote

BRANCH = r"(?:feat|fix|refactor)/([1-9][0-9]*)-[a-z0-9]+(?:-[a-z0-9]+)*"
VERSION = r"[0-9]+\.[0-9]+\.[0-9]+"
EVENTS = ("start", "requested", "approved", "denied", "blocked", "resolved",
          "checkpoint", "operation", "reconciliation", "finish", "usage")
PHASES = ("design", "implementation", "verification", "review", "handoff")
OPERATIONS = ("push", "pr", "install", "dispatch", "release")
RESULTS = ("unknown", "confirmed", "failed", "conflict")
INVALID = (ValueError, TypeError, KeyError, OSError, RecursionError, AttributeError)


def repository(root, git):
    if "origin" not in git(root, "remote").splitlines():
        return None
    url = git(root, "remote", "get-url", "origin")
    match = re.fullmatch(r"(?:git@github\.com:|https://github\.com/)"
                         r"([\w-]+/[\w.-]+?)(?:\.git)?/?", url, re.ASCII)
    if not match or match[1].split("/")[1] in (".", ".."):
        raise ValueError("Unsupported origin")
    return match[1].lower()


def tree_id(root):
    return hashlib.sha256(os.fsencode(os.path.normcase(str(root)))).hexdigest()


def read(path, limit=65536):
    for part in (path, *path.parents):
        if part.is_symlink() or part.is_junction():
            raise ValueError("Unsafe path")
    if not path.is_file():
        path.stat()
        raise ValueError("Not a regular file")
    with path.open("rb") as stream:
        data = stream.read(limit + 1)
    if len(data) > limit:
        raise ValueError("Oversize")
    return json.loads(data)


def publish(path, event):
    # Create the final name exclusively after closing the complete payload.
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as stream:
        tmp = Path(stream.name)
    try:
        tmp.write_text(json.dumps(event), encoding="utf-8")
        os.link(tmp, path)
    finally:
        tmp.unlink(missing_ok=True)


def history(directory, repo, issue, root, branch, head):
    counts, checkpoints, operations = Counter(), set(), {}
    skipped = stale = 0
    for index, path in enumerate(directory.glob(f"{issue}-*.json")):
        if index == 256:
            skipped += 1
            break
        try:
            item = read(path, 16384)
            if "schema_version" in item:
                if (item["schema_version"] != 1 or item["repository"] != repo
                        or item["worktree_id"] != tree_id(root)):
                    raise ValueError
            elif Path(item["worktree"]) != root or item["event"] not in EVENTS[:6]:
                raise ValueError
            if (item["issue"], item["branch"]) != (issue, branch):
                raise ValueError
            event = item["event"]
            current = item["commit"] == head
            if not current:
                stale += 1
                if event not in ("operation", "reconciliation"):
                    continue
            if event not in EVENTS:
                raise ValueError
            if event == "checkpoint":
                if item["phase"] not in PHASES:
                    raise ValueError
                checkpoints.add(item["phase"])
            if event in ("operation", "reconciliation"):
                key = item["operation_id"]
                if (not re.fullmatch("[a-f0-9]{32}", key) or item["operation"] not in OPERATIONS
                        or item["result"] not in RESULTS):
                    raise ValueError
                operations.setdefault(key, set()).add((item["operation"], item["result"], event))
            if current:
                counts[event] += 1
        except INVALID:
            skipped += 1
    unresolved = 0
    for records in operations.values():
        results = {result for _, result, _ in records}
        if any(event == "reconciliation" and result in ("confirmed", "failed")
               for _, result, event in records):
            results.discard("unknown")
        if (len({op for op, _, _ in records}) != 1 or len(results) != 1
                or results & {"unknown", "conflict"}):
            unresolved += 1
    return dict(events=counts, phases=sorted(checkpoints), stale=stale, skipped=skipped,
                unresolved=unresolved, coverage="partial")


def version(value):
    if not re.fullmatch(VERSION, value):
        raise ValueError
    return value


def installation(root, runtime, warnings):
    data = dict(source=None, cached=[], stable=None, pending=None, runtime=None)
    home = Path(os.environ.get("CODEX_HOME") or Path.home() / ".codex")
    try:
        data["source"] = version(read(root / "plugin/plugin.json")["version"])
    except INVALID:
        warnings.append("source_unverified")
    if runtime:
        try:
            data["runtime"] = version(runtime)
        except INVALID:
            pass
    if not data["runtime"]:
        warnings.append("runtime_unverified")
    if not home.is_absolute():
        warnings.append("home_unverified")
        return data
    try:
        state = read(home / "relayfinch-recovery/state.json")
        for name in ("stable", "pending"):
            if state[name] is not None:
                data[name] = version(state[name]["version"])
        if data["pending"]:
            data["ready"] = state["pending"]["ready"] is True
    except FileNotFoundError:
        pass
    except INVALID:
        warnings.append("recovery_unverified")
    if not data["stable"]:
        warnings.append("no_confirmed_backup")
    cache = home / "plugins/cache/relayfinch-local/relayfinch"
    try:
        if any(p.is_symlink() or p.is_junction() for p in (cache, *cache.parents)):
            raise ValueError
        for folder in itertools.islice(cache.iterdir(), 32):
            if re.fullmatch(VERSION, folder.name):
                try:
                    manifest = read(folder / ".codex-plugin/plugin.json")
                except INVALID:
                    warnings.append("cache_entry_unverified")
                    continue
                if (not isinstance(manifest, dict) or manifest.get("name") != "relayfinch"
                        or manifest.get("version") != folder.name):
                    warnings.append("cache_entry_unverified")
                    continue
                data["cached"].append(folder.name)
    except INVALID:
        warnings.append("cache_unverified")
    return data


def api(repo, endpoint):
    result = subprocess.run(["gh", "api", "--hostname", "github.com", "--method", "GET",
                             f"repos/{repo}/{endpoint}"], capture_output=True, timeout=12,
                            env=dict(os.environ, GH_PROMPT_DISABLED="1"))
    if result.returncode:
        raise ValueError
    return json.loads(result.stdout)


def sha(value):
    if not re.fullmatch("[0-9a-f]{40}", value):
        raise ValueError
    return value


def remote(repo, issue, branch, head, warnings, blockers):
    data = dict(availability="partial", pull_request=None, ci="unknown")
    try:
        data["main"] = sha(api(repo, "commits/main")["sha"])
        if issue:
            ticket = api(repo, f"issues/{issue}")
            if "pull_request" in ticket or ticket["state"] not in ("open", "closed"):
                raise ValueError
            data["issue"] = ticket["state"]
            query = "pulls?state=all&base=main&per_page=100"
            if branch:
                query += "&head=" + quote(repo.split("/")[0] + ":" + branch, safe="")
            pulls = api(repo, query)
            if len(pulls) >= 100:
                raise ValueError
            matches = []
            for pr in pulls:
                source = pr["head"]
                match = re.fullmatch(BRANCH, source["ref"])
                if (match and int(match[1]) == issue and pr["base"]["ref"] == "main"
                        and (source["repo"] or {}).get("full_name", "").lower() == repo):
                    matches.append(pr)
            if len(matches) > 1:
                blockers.append("ambiguous_pr")
                return data
            if matches:
                pr = matches[0]
                if pr["state"] not in ("open", "closed"):
                    raise ValueError
                if not re.search(rf"(?im)^closes #0*{issue}\s*$", pr.get("body") or ""):
                    warnings.append("pr_link_unverified")
                target = sha(pr["head"]["sha"])
                data["pull_request"] = dict(number=int(pr["number"]), head=target,
                                            state="merged" if pr["merged_at"] else pr["state"])
                if target != head:
                    warnings.append("pr_head_differs")
                if pr["merged_at"] and ticket["state"] == "open":
                    blockers.append("merged_issue_open")
            if not branch:
                # Detached GUI trees may have no local branch yet.
                refs = api(repo, "branches?per_page=100")
                if len(refs) >= 100:
                    raise ValueError
                data["remote_candidates"] = [
                    r["name"] for r in refs if (m := re.fullmatch(BRANCH, r["name"]))
                    and int(m[1]) == issue]
                if data["remote_candidates"]:
                    blockers.append("verify_remote_branch")
            else:
                refs = api(repo, "git/matching-refs/heads/" + branch)
                data["remote_head"] = next((sha(r["object"]["sha"]) for r in refs
                                            if r["ref"] == "refs/heads/" + branch), None)
                if data["remote_head"] != head:
                    warnings.append("remote_head_differs")
        target = (data["pull_request"] or {}).get("head", data["main"])
        checks = api(repo, f"commits/{target}/check-runs?per_page=100")
        runs = checks["check_runs"]
        data["ci_sha"] = target
        if runs and len(runs) == checks["total_count"] and all(r["head_sha"] == target for r in runs):
            results = {r["conclusion"] for r in runs}
            if None in results:
                data["ci"] = "pending"
            elif "success" in results and results <= {"success", "skipped", "neutral"}:
                data["ci"] = "success"
            else:
                data["ci"] = "not_successful"
        data["availability"] = "available"
    except (*INVALID, subprocess.TimeoutExpired):
        blockers.append("github_incomplete")
    try:
        tag = api(repo, "releases/latest")["tag_name"]
        if not tag.startswith("v"):
            raise ValueError
        data["release"] = version(tag[1:])
        data["release_commit"] = sha(api(repo, "commits/" + tag)["sha"])
    except (*INVALID, subprocess.TimeoutExpired):
        warnings.append("release_unverified")
    return data

def resume(root, args, git, inspect_layout, delegation, thread):
    root = root.resolve()
    warnings, blockers = [], []
    try:
        repo = repository(root, git)
    except ValueError:
        repo = None
    if not repo:
        warnings.append("origin_unverified")
    if Path(git(root, "rev-parse", "--show-toplevel")) != root:
        raise ValueError
    head = git(root, "rev-parse", "HEAD")
    branch = git(root, "branch", "--show-current") or None
    match = re.fullmatch(BRANCH, branch or "")
    inferred = int(match[1]) if match else None
    issue = args.issue if args.issue is not None else inferred
    if issue is not None and not 0 < issue <= 2147483647:
        raise ValueError
    status = git(root, "--no-optional-locks", "-c", "core.fsmonitor=false", "status",
                 "--porcelain=v1", "--ignore-submodules=none", "-z")
    rows = iter(status.split("\0"))
    staged = untracked = modified = False
    for row in rows:
        if not row:
            continue
        staged |= row[0] not in " ?"
        modified |= row[1] not in " ?"
        untracked |= row.startswith("??")
        if row[0] in "RC":
            next(rows, None)
    local = dict(head=head, branch=branch if match or branch == "main" else None,
                 detached=branch is None, dirty=bool(status), staged=staged,
                 modified=modified, untracked=untracked, origin_main=None)
    try:
        local["origin_main"] = git(root, "rev-parse", "--verify", "refs/remotes/origin/main")
    except ValueError:
        warnings.append("origin_main_unknown")
    refs = git(root, "for-each-ref", "--format=%(refname:short)", "refs/heads").splitlines()
    candidates = [b for b in refs if (m := re.fullmatch(BRANCH, b)) and int(m[1]) == issue]
    entries = git(root, "worktree", "list", "--porcelain", "-z").split("\0\0")
    paths = [entry.split("\0")[0][9:] for entry in entries
             if any("branch refs/heads/" + b in entry.split("\0") for b in candidates)]
    common = Path(git(root, "rev-parse", "--path-format=absolute", "--git-common-dir"))
    linked = Path(git(root, "rev-parse", "--absolute-git-dir")).parent == common / "worktrees"
    selected = bool(issue and issue == inferred and linked and candidates == [branch]
                    and len(paths) == 1 and Path(paths[0]) == root)
    if len(candidates) > 1 or len(paths) > 1:
        blockers.append("ambiguous_worktree")
    elif issue and not selected:
        blockers.append("issue_worktree_not_selected")
    if not issue:
        warnings.append("issue_unknown")
    history_data = dict(persistence="not_attempted", coverage="unknown")
    try:
        directory = Path(inspect_layout(root)["local"]) / "state/iterations"
        if selected and directory.is_dir():
            history_data.update(history(directory, repo, issue, root, branch, head))
            if history_data["skipped"]:
                warnings.append("history_incomplete")
            if history_data["unresolved"]:
                blockers.append("verify_receipts")
    except (*INVALID, subprocess.TimeoutExpired):
        warnings.append("layout_unverified")
    runtime = {}
    if args.probe:
        delegation(args.probe, thread, root, runtime)
    versions = installation(root, runtime.get("version"), warnings)
    if versions["pending"]:
        blockers.append("installation_pending")
    github = dict(availability="not_requested")
    if args.remote and not repo:
        blockers.append("origin_unknown")
    elif args.remote:
        github = remote(repo, issue, candidates[0] if len(candidates) == 1 else None,
                        head, warnings, blockers)
        if github.get("main") and github["main"] != local["origin_main"]:
            warnings.append("origin_main_differs")
        if "release_commit" in github:
            versions["source_matches_release_commit"] = github["release_commit"] == head
    if (git(root, "rev-parse", "HEAD") != head
            or git(root, "branch", "--show-current") != (branch or "")):
        blockers.append("worktree_changed")
    pr = github.get("pull_request")
    phase = "pr_" + pr["state"] if pr else "issue_" + github.get("issue", "unknown")
    conflict = any(b in ("ambiguous_worktree", "ambiguous_pr", "merged_issue_open",
                         "worktree_changed") for b in blockers)
    return dict(schema_version=1, mode="independent", repository=repo,
                result="conflict" if conflict else "partial" if blockers or warnings else "ok",
                issue=dict(number=issue, state=github.get("issue")),
                git=local, github=github, version=versions, local_state=history_data,
                worktree=dict(linked=linked, issue_match=selected, candidates=candidates[:8],
                              paths=paths[:8]),
                workflow=dict(phase=phase, warnings=warnings, blockers=blockers))

"""Read-only aggregation of recorded iteration events."""
from collections import Counter
from datetime import datetime
import json
from pathlib import Path
import re
import runpy

RESUME = runpy.run_path(str(Path(__file__).resolve().with_name("resume.py")))
COUNTED_EVENTS = ("requested", "approved", "denied", "blocked", "resolved")
BLOCK_REASONS = frozenset(("workspace", "dependency", "git", "network", "delegation", "ci",
                           "state", "installation", "review", "release"))
USAGE_SOURCES = ("relayfinch", "codex")
HEX_ID = re.compile(r"[0-9a-f]{32}")
INVALID = (ValueError, TypeError, KeyError, OSError, RecursionError, AttributeError)


def valid_hex_id(value):
    return type(value) is str and HEX_ID.fullmatch(value) is not None


def canonical(record):
    return json.dumps(record, sort_keys=True, ensure_ascii=False, separators=(",", ":"))


def parse_time(value):
    if type(value) is not str:
        return None
    try:
        stamp = datetime.fromisoformat(value)
    except ValueError:
        return None
    if stamp.tzinfo is None or stamp.utcoffset() is None:
        return None
    return stamp


def in_scope(record, repo, issue, worktree_id, branch, iteration_id):
    return ("repository" in record and record["repository"] == repo
            and type(record.get("issue")) is int and record["issue"] == issue
            and type(record.get("worktree_id")) is str and record["worktree_id"] == worktree_id
            and type(record.get("branch")) is str and record["branch"] == branch
            and type(record.get("iteration_id")) is str and record["iteration_id"] == iteration_id)


def summarize(directory, repo, issue, root, branch, iteration_id):
    directory = Path(directory)
    root = Path(root)
    if type(issue) is not int or issue < 1:
        raise ValueError("Invalid issue")
    if not valid_hex_id(iteration_id):
        raise ValueError("Invalid iteration_id")

    worktree_id = RESUME["tree_id"](root)
    accepted = {}
    conflicts = set()
    for path in directory.glob(f"{issue}-*.json"):
        try:
            record = RESUME["read"](path, 16384)
        except INVALID:
            continue
        if (not isinstance(record, dict)
                or type(record.get("schema_version")) is not int
                or record.get("schema_version") != 1
                or not valid_hex_id(record.get("event_id"))
                or not in_scope(record, repo, issue, worktree_id, branch, iteration_id)):
            continue
        event_identifier = record["event_id"]
        if event_identifier in conflicts:
            continue
        try:
            encoded = canonical(record)
        except (RecursionError, ValueError):
            continue
        prior = accepted.get(event_identifier)
        if prior is None:
            accepted[event_identifier] = (encoded, record)
        elif prior[0] != encoded:
            accepted.pop(event_identifier)
            conflicts.add(event_identifier)

    counts = {name: 0 for name in COUNTED_EVENTS}
    blocked_reasons = Counter()
    starts = []
    finishes = []
    usage = {source: None for source in USAGE_SOURCES}
    for _, record in accepted.values():
        event = record.get("event")
        if type(event) is not str:
            continue
        if event in ("start", "finish"):
            stamp = parse_time(record.get("time"))
            if stamp is not None:
                (starts if event == "start" else finishes).append(stamp)
        elif event in counts:
            if event == "blocked":
                reason = record.get("reason")
                if type(reason) is not str or reason not in BLOCK_REASONS:
                    continue
                blocked_reasons[reason] += 1
            counts[event] += 1
        elif event == "usage":
            source = record.get("source")
            tokens = record.get("tokens")
            if type(source) is not str or source not in USAGE_SOURCES:
                continue
            if type(tokens) is not int or tokens < 0:
                continue
            current = usage[source]
            usage[source] = tokens if current is None else current + tokens

    wall_seconds = None
    if len(starts) == 1 and len(finishes) == 1:
        elapsed = (finishes[0] - starts[0]).total_seconds()
        if elapsed >= 0:
            wall_seconds = elapsed
    return {
        "issue": issue,
        "worktree_id": worktree_id,
        "iteration_id": iteration_id,
        "conflicting_ids": len(conflicts),
        "events": counts,
        "blocked_reasons": dict(sorted(blocked_reasons.items())),
        "wall_seconds": wall_seconds,
        "usage": usage,
        "usage_coverage": "recorded_events_only",
    }

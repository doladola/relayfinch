"""Check private Desktop observations offline, without opening the user's Home."""
import argparse
import json
from pathlib import Path
import sys

sys.path.insert(0, str(Path(__file__).resolve().parent))
from recover import probe_matches, require
from version import parts


def verify(folder, old, new):
    require(parts(old) < parts(new), "Expected an upgrade")
    threads = set()
    identity = None
    for phase, version in (("baseline", old), ("candidate", new), ("restored", old)):
        state = json.loads((folder / f"{phase}-status.json").read_bytes())
        probe = json.loads((folder / f"{phase}-probe.json").read_bytes())
        thread = (folder / f"{phase}-thread.txt").read_text(encoding="utf-8-sig").strip()
        require(thread and thread not in threads, "Expected three distinct sessions")
        threads.add(thread)
        if phase == "baseline":
            stable = state["stable"]
            require(stable["version"] == old and stable["dispatch"] is False
                    and stable["ready"] is True and stable["slot"], "Invalid baseline")
        require(state["stable"] == stable, "Baseline changed")
        record = stable
        if phase == "candidate":
            record = state["pending"]
            require(record["ready"] is True and record["version"] == version
                    and record["dispatch"] is False and record["slot"] != stable["slot"],
                    "Invalid pending installation")
        else:
            require(state["pending"] is None, "Unexpected pending installation")
        current = (probe["host"], probe["uid"], probe["workspace"])
        require(all(isinstance(s, str) and s for s in current)
                and (identity is None or identity == current), "Identity changed")
        identity = current
        probe_matches(probe, record, thread)
        require(probe["dispatch_enabled"] is False and probe["key_present"] is False
                and "project_permission" not in probe, "Unexpected authorization")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("folder", type=Path)
    parser.add_argument("baseline")
    parser.add_argument("candidate")
    args = parser.parse_args()
    try:
        verify(args.folder, args.baseline, args.candidate)
    except (OSError, ValueError, KeyError, TypeError, RecursionError):
        sys.exit("Invalid Desktop evidence. Check files, sessions, versions and permissions.")
    print("Desktop observations consistent. Verify isolation and cleanup separately.")

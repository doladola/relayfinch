import json
import runpy
import tempfile
import unittest
from pathlib import Path

RESUME = runpy.run_path(str(Path(__file__).resolve().with_name("resume.py")))
METRICS = runpy.run_path(str(Path(__file__).resolve().with_name("metrics.py")))


def hex_id(number):
    return f"{number:032x}"


class MetricsTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory(prefix="metrics-test-")
        self.addCleanup(temporary.cleanup)
        self.base = Path(temporary.name).resolve()
        self.directory = self.base / "iterations"
        self.directory.mkdir()
        self.root = self.base / "worktree"
        self.root.mkdir()
        self.repo = "synthetic/repo"
        self.issue = 23
        self.branch = "feat/23-iteration-metrics"
        self.iteration = hex_id(0xabc)
        self.worktree_id = RESUME["tree_id"](self.root)

    def make_event(self, event, **fields):
        record = {
            "schema_version": 1,
            "event_id": hex_id(1),
            "repository": self.repo,
            "issue": self.issue,
            "worktree_id": self.worktree_id,
            "branch": self.branch,
            "iteration_id": self.iteration,
            "commit": "synthetic-commit",
            "session": "synthetic-session",
            "event": event,
            "reason": "workspace",
            "time": "2026-01-01T00:00:00+00:00",
        }
        record.update(fields)
        return record

    def write_raw(self, name, text, directory=None):
        target = (directory or self.directory) / name
        target.write_text(text, encoding="utf-8")
        return target

    def write_event(self, record, name=None, directory=None):
        filename = name or f"{self.issue}-{record['event_id']}.json"
        return self.write_raw(filename, json.dumps(record), directory)

    def summarize(self, directory=None, **overrides):
        parameters = {
            "directory": directory or self.directory,
            "repo": self.repo,
            "issue": self.issue,
            "root": self.root,
            "branch": self.branch,
            "iteration_id": self.iteration,
        }
        parameters.update(overrides)
        return METRICS["summarize"](**parameters)

    def snapshot(self, directory):
        entries = {}
        for entry in sorted(directory.iterdir(), key=lambda item: item.name):
            info = entry.stat()
            content = entry.read_bytes() if entry.is_file() else None
            entries[entry.name] = (entry.is_dir(), info.st_size, info.st_mtime_ns, content)
        return entries

    def test_normal_summary(self):
        records = [
            self.make_event("start", event_id=hex_id(1),
                            time="2026-01-01T10:00:00+00:00", private_note="do not expose"),
            self.make_event("requested", event_id=hex_id(2)),
            self.make_event("approved", event_id=hex_id(3)),
            self.make_event("blocked", event_id=hex_id(4), reason="network"),
            self.make_event("blocked", event_id=hex_id(5), reason="review"),
            self.make_event("resolved", event_id=hex_id(6)),
            self.make_event("finish", event_id=hex_id(7),
                            time="2026-01-01T19:00:05.500000+08:00"),
            self.make_event("usage", event_id=hex_id(8), source="relayfinch", tokens=0),
            self.make_event("usage", event_id=hex_id(9), source="codex", tokens=120),
            self.make_event("usage", event_id=hex_id(10), source="codex", tokens=30),
        ]
        for record in records:
            self.write_event(record)
        result = METRICS["summarize"](self.directory, self.repo, self.issue, self.root,
                                      self.branch, self.iteration)
        self.assertEqual(json.loads(json.dumps(result)), result)
        self.assertEqual(result["iteration_id"], self.iteration)
        self.assertEqual(result["events"], {
            "requested": 1,
            "approved": 1,
            "denied": 0,
            "blocked": 2,
            "resolved": 1,
        })
        self.assertEqual(result["blocked_reasons"], {"network": 1, "review": 1})
        self.assertEqual(result["wall_seconds"], 3605.5)
        self.assertEqual(result["usage"], {"relayfinch": 0, "codex": 150})
        self.assertEqual(result["usage_coverage"], "recorded_events_only")
        serialized = json.dumps(result)
        self.assertNotIn("do not expose", serialized)
        self.assertNotIn("synthetic-session", serialized)
        self.assertNotIn("synthetic-commit", serialized)

    def test_aggregates_across_commits_and_sessions(self):
        records = [
            self.make_event("start", event_id=hex_id(20), commit="commit-one",
                            session="session-one", time="2026-01-02T00:00:00+00:00"),
            self.make_event("requested", event_id=hex_id(21), commit="commit-one",
                            session="session-one"),
            self.make_event("usage", event_id=hex_id(22), commit="commit-one",
                            session="session-one", source="codex", tokens=4),
            self.make_event("approved", event_id=hex_id(23), commit="commit-two",
                            session="session-two"),
            self.make_event("usage", event_id=hex_id(24), commit="commit-three",
                            session="session-three", source="codex", tokens=6),
            self.make_event("resolved", event_id=hex_id(25), commit="commit-three",
                            session="session-three"),
            self.make_event("finish", event_id=hex_id(26), commit="commit-three",
                            session="session-three", time="2026-01-02T00:01:30+00:00"),
        ]
        for record in records:
            self.write_event(record)
        result = self.summarize()
        self.assertEqual(result["events"]["requested"], 1)
        self.assertEqual(result["events"]["approved"], 1)
        self.assertEqual(result["events"]["resolved"], 1)
        self.assertEqual(result["wall_seconds"], 90.0)
        self.assertEqual(result["usage"], {"relayfinch": None, "codex": 10})

    def test_duplicates_deduplicate_and_conflicts_are_rejected(self):
        approved = self.make_event("approved", event_id=hex_id(30))
        self.write_event(approved, f"{self.issue}-{hex_id(30)}-one.json")
        self.write_event(json.loads(json.dumps(approved)),
                         f"{self.issue}-{hex_id(30)}-two.json")
        start = self.make_event("start", event_id=hex_id(31),
                                time="2026-01-03T00:00:00+00:00")
        self.write_event(start, f"{self.issue}-{hex_id(31)}-one.json")
        self.write_event(json.loads(json.dumps(start)),
                         f"{self.issue}-{hex_id(31)}-two.json")
        self.write_event(self.make_event("finish", event_id=hex_id(32),
                                         time="2026-01-03T00:00:10+00:00"))
        conflict = hex_id(33)
        requested = self.make_event("requested", event_id=conflict)
        denied = self.make_event("denied", event_id=conflict)
        self.write_event(requested, f"{self.issue}-{conflict}-one.json")
        self.write_event(denied, f"{self.issue}-{conflict}-two.json")
        self.write_event(requested, f"{self.issue}-{conflict}-three.json")
        usage_conflict = hex_id(34)
        self.write_event(
            self.make_event("usage", event_id=usage_conflict, source="codex", tokens=5),
            f"{self.issue}-{usage_conflict}-one.json",
        )
        self.write_event(
            self.make_event("usage", event_id=usage_conflict, source="codex", tokens=9),
            f"{self.issue}-{usage_conflict}-two.json",
        )
        self.write_event(self.make_event("usage", event_id=hex_id(35),
                                         source="codex", tokens=7))
        result = self.summarize()
        self.assertEqual(result["events"]["approved"], 1)
        self.assertEqual(result["events"]["requested"], 0)
        self.assertEqual(result["events"]["denied"], 0)
        self.assertEqual(result["wall_seconds"], 10.0)
        self.assertEqual(result["usage"]["codex"], 7)
        self.assertEqual(result["conflicting_ids"], 2)

    def test_missing_or_ambiguous_timing_is_none(self):
        cases = {
            "missing": [],
            "start_only": [
                self.make_event("start", event_id=hex_id(40)),
            ],
            "finish_only": [
                self.make_event("finish", event_id=hex_id(41)),
            ],
            "two_starts": [
                self.make_event("start", event_id=hex_id(42),
                                time="2026-01-04T00:00:00+00:00"),
                self.make_event("start", event_id=hex_id(43),
                                time="2026-01-04T00:00:05+00:00"),
                self.make_event("finish", event_id=hex_id(44),
                                time="2026-01-04T00:00:10+00:00"),
            ],
            "two_finishes": [
                self.make_event("start", event_id=hex_id(45),
                                time="2026-01-04T00:00:00+00:00"),
                self.make_event("finish", event_id=hex_id(46),
                                time="2026-01-04T00:00:10+00:00"),
                self.make_event("finish", event_id=hex_id(47),
                                time="2026-01-04T00:00:11+00:00"),
            ],
            "naive_time": [
                self.make_event("start", event_id=hex_id(48), time="2026-01-04T00:00:00"),
                self.make_event("finish", event_id=hex_id(49),
                                time="2026-01-04T00:00:10+00:00"),
            ],
            "inverted": [
                self.make_event("start", event_id=hex_id(50),
                                time="2026-01-04T00:00:10+00:00"),
                self.make_event("finish", event_id=hex_id(51),
                                time="2026-01-04T00:00:00+00:00"),
            ],
        }
        for name, records in cases.items():
            with self.subTest(name=name):
                directory = self.base / name
                directory.mkdir()
                for record in records:
                    self.write_event(record, directory=directory)
                self.assertIsNone(self.summarize(directory=directory)["wall_seconds"])

    def test_scope_isolation(self):
        other_root = self.base / "other-worktree"
        other_root.mkdir()
        self.write_event(self.make_event("requested", event_id=hex_id(60)))
        outside = [
            dict(repository="other/repo"),
            dict(issue=self.issue + 1),
            dict(worktree_id=RESUME["tree_id"](other_root)),
            dict(branch="feat/24-other"),
            dict(iteration_id=hex_id(0xdef)),
        ]
        for index, fields in enumerate(outside, start=61):
            self.write_event(self.make_event("blocked", event_id=hex_id(index),
                                             reason="network", **fields))
            self.write_event(self.make_event("usage", event_id=hex_id(index + 100),
                                             source="codex", tokens=99, **fields))
            self.write_event(self.make_event("start", event_id=hex_id(index + 200),
                                             time="2026-01-05T00:00:00+00:00", **fields))
            self.write_event(self.make_event("finish", event_id=hex_id(index + 300),
                                             time="2026-01-05T00:01:00+00:00", **fields))
        self.write_event(self.make_event("approved", event_id=hex_id(70)),
                         name=f"{self.issue + 1}-{hex_id(70)}.json")
        result = self.summarize()
        self.assertEqual(result["events"], {
            "requested": 1,
            "approved": 0,
            "denied": 0,
            "blocked": 0,
            "resolved": 0,
        })
        self.assertEqual(result["blocked_reasons"], {})
        self.assertIsNone(result["wall_seconds"])
        self.assertEqual(result["usage"], {"relayfinch": None, "codex": None})

    def test_usage_requires_explicit_source_and_nonnegative_int_tokens(self):
        self.write_event(self.make_event("usage", event_id=hex_id(80),
                                         source="codex", tokens=0))
        self.write_event(self.make_event("usage", event_id=hex_id(81),
                                         source="relayfinch", tokens=11))
        invalid = [
            self.make_event("usage", event_id=hex_id(82), tokens=10),
            self.make_event("usage", event_id=hex_id(83), source=None, tokens=10),
            self.make_event("usage", event_id=hex_id(84), source="other", tokens=10),
            self.make_event("usage", event_id=hex_id(85), source="codex", tokens=-1),
            self.make_event("usage", event_id=hex_id(86), source="codex", tokens=True),
            self.make_event("usage", event_id=hex_id(87), source="codex", tokens=2.5),
            self.make_event("usage", event_id=hex_id(88), source="codex", tokens="4"),
            self.make_event("usage", event_id=hex_id(89), source="relayfinch"),
        ]
        for record in invalid:
            self.write_event(record)
        result = self.summarize()
        self.assertEqual(result["usage"], {"relayfinch": 11, "codex": 0})
        self.assertEqual(result["usage_coverage"], "recorded_events_only")

        empty = self.base / "empty"
        empty.mkdir()
        self.assertEqual(self.summarize(directory=empty)["usage"],
                         {"relayfinch": None, "codex": None})

        unmeasured = self.base / "unmeasured"
        unmeasured.mkdir()
        self.write_event(self.make_event("usage", event_id=hex_id(90), source="relayfinch"),
                         directory=unmeasured)
        self.write_event(self.make_event("usage", event_id=hex_id(91),
                                         source="unknown", tokens=9),
                         directory=unmeasured)
        self.assertEqual(self.summarize(directory=unmeasured)["usage"],
                         {"relayfinch": None, "codex": None})

    def test_invalid_records_and_blocked_reasons_are_ignored(self):
        self.write_event(self.make_event("blocked", event_id=hex_id(100), reason="network"))
        self.write_event(self.make_event("blocked", event_id=hex_id(101),
                                         reason="private raw text"))
        self.write_event(self.make_event("blocked", event_id=hex_id(102), reason=None))
        invalid_schema = self.make_event("requested", event_id=hex_id(103))
        invalid_schema["schema_version"] = True
        self.write_event(invalid_schema)
        oversized = self.make_event("requested", event_id=hex_id(104))
        oversized["padding"] = "x" * 17000
        self.write_event(oversized)
        self.write_raw(f"{self.issue}-{hex_id(105)}.json", "{")
        self.write_raw(f"{self.issue}-{hex_id(106)}.json", json.dumps(["not", "an", "object"]))
        result = self.summarize()
        self.assertEqual(result["events"]["blocked"], 1)
        self.assertEqual(result["blocked_reasons"], {"network": 1})
        self.assertEqual(result["events"]["requested"], 0)
        self.assertNotIn("private raw text", json.dumps(result))

    def test_summarize_is_read_only(self):
        self.write_event(self.make_event("requested", event_id=hex_id(110)))
        before_directory = self.snapshot(self.directory)
        before_root = self.snapshot(self.root)
        first = self.summarize()
        second = self.summarize()
        self.assertEqual(first, second)
        self.assertEqual(self.snapshot(self.directory), before_directory)
        self.assertEqual(self.snapshot(self.root), before_root)
        missing = self.base / "missing"
        self.assertEqual(self.summarize(directory=missing)["events"]["requested"], 0)
        self.assertFalse(missing.exists())


if __name__ == "__main__":
    unittest.main()

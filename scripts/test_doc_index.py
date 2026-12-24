import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

from doc_index import CASES, Index, ROOT, blind_batch, evaluate


class DocumentSearch(unittest.TestCase):
    def test_local_search(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory).resolve()
            docs = root / "docs/user"
            docs.mkdir(parents=True)
            path = docs / "a.md"
            path.write_text("# A\n授权\n~~~sh\n# hidden\n~~~\n## 项目授权 CLI\n", encoding="utf-8")
            index = Index(root)
            self.assertEqual(index.search("授权")[0]["ref"], "docs/user/a.md:6")
            self.assertEqual(index.search("cli")[0]["score"], 4)
            self.assertEqual(index.search("hidden"), [])
            self.assertEqual(list(docs.iterdir()), [path])
            self.assertEqual(Index(root).digest, index.digest)

    def setUp(self):
        self.index = Index(ROOT)
        self.base = evaluate(self.index)
        self.replay = dict(batch=self.base["batch"], results=[
            dict(query=r["query"], refs=r["baseline"], tokens=12) for r in self.base["rows"]
        ])

    def test_blind_inputs_and_ranks(self):
        blind = blind_batch(self.index)
        self.assertEqual(set(blind), {"rows", "batch"})
        self.assertEqual(blind["batch"], self.base["batch"])
        self.assertEqual(len({row["query"] for row in blind["rows"]}), 25)
        missing = ranking = 0
        for item, row in zip(blind["rows"], self.base["rows"], strict=True):
            self.assertEqual(item, {k: row[k] for k in ("query", "candidates")})
            for candidate in item["candidates"]:
                self.assertEqual(set(candidate), {"ref", "score", "title"})
            refs = [c["ref"] for c in item["candidates"]]
            if row["expected"] not in refs:
                missing += 1
                self.assertIsNone(row["target_rank"])
            else:
                self.assertEqual(refs[row["target_rank"] - 1], row["expected"])
                ranking += row["expected"] not in refs[:3]
        self.assertEqual(self.base["candidate_misses"], missing)
        self.assertEqual(self.base["ranking_misses_at_3"], ranking)
        self.assertGreaterEqual(self.base["retrieval_ms"], 0)
        self.index.digest = "different corpus"
        self.assertNotEqual(blind_batch(self.index)["batch"], blind["batch"])

    def test_repeat_median(self):
        ticks = iter([
            0, 30_000_000,
            30_000_000, 40_000_000,
            40_000_000, 60_000_000,
            60_000_000, 100_000_000,
        ])
        with patch("doc_index.perf_counter_ns", side_effect=ticks), \
                patch("doc_index.blind_batch", wraps=blind_batch) as batch:
            report = evaluate(self.index, repeat=4)
        self.assertEqual(batch.call_count, 4)
        self.assertEqual(report["repeat"], 4)
        self.assertEqual(report["retrieval_ms"], 25.0)

    def test_repeat_bounds(self):
        self.assertEqual(self.base["repeat"], 1)
        original = dict(batch=self.base["batch"], rows=[
            {key: row[key] for key in ("query", "candidates")} for row in self.base["rows"]
        ])
        ticks = 0

        def clock():
            nonlocal ticks
            ticks += 1_000_000
            return ticks

        for repeat in (1, 100):
            with self.subTest(repeat=repeat), \
                    patch("doc_index.blind_batch", side_effect=lambda _: {
                        "batch": original["batch"],
                        "rows": [dict(row) for row in original["rows"]],
                    }), \
                    patch("doc_index.perf_counter_ns", side_effect=clock):
                report = evaluate(self.index, repeat=repeat)
            self.assertEqual(report["repeat"], repeat)
            self.assertEqual(report["retrieval_ms"], 1.0)
        with patch("doc_index.blind_batch") as batch:
            for repeat in (-1, 0, 101, True, 1.5):
                with self.subTest(repeat=repeat), self.assertRaises(ValueError):
                    evaluate(self.index, repeat=repeat)
            batch.assert_not_called()

    def test_repeat_rejects_changed_batch(self):
        batches = iter([
            {"batch": "first", "rows": []},
            {"batch": "second", "rows": []},
        ])
        with patch("doc_index.blind_batch", side_effect=batches), \
                self.assertRaisesRegex(ValueError, "batch"):
            evaluate(self.index, repeat=2)

    def test_report_groups(self):
        by_label = {}
        targets = []
        for number, (_, path, title) in enumerate(CASES, 1):
            label = ("docs/" + path, title)
            if label not in by_label:
                by_label[label] = f"docs/{path}:{number}"
            targets.append(by_label[label])
        labels = {ref: label for label, ref in by_label.items()}

        class SyntheticIndex:
            def __init__(self):
                self.labels = labels

            def search(self, query, *, weighted=True):
                return []

        ranks = [1] * 6 + [2] * 2 + [3] + [4] + [None]
        ranks += [1] * 4 + [2] * 3 + [3] * 2 + [4] * 2 + [None] * 3
        rows = []
        for (query, _, _), target, rank in zip(CASES, targets, ranks, strict=True):
            candidates = []
            for position in range(1, 11):
                ref = target if position == rank else f"{target}:miss:{position}"
                candidates.append({"ref": ref, "title": "", "score": 10 - position})
            rows.append({"query": query, "candidates": candidates})

        with patch("doc_index.blind_batch", return_value={"batch": "synthetic", "rows": rows}):
            report = evaluate(SyntheticIndex())
        self.assertEqual(report["groups"], {
            "original": {
                "count": 11,
                "accuracy_at_1": 6 / 11,
                "recall_at_3": 9 / 11,
                "candidate_recall": 1 - 1 / 11,
            },
            "added": {
                "count": 14,
                "accuracy_at_1": 4 / 14,
                "recall_at_3": 9 / 14,
                "candidate_recall": 1 - 3 / 14,
            },
        })

    def test_measurement(self):
        measured = dict(model="synthetic-v1", elapsed_ms=34.5, cost_usd=0)
        self.assertEqual(evaluate(self.index, self.replay | measured)["measurement"], measured)
        unknown = evaluate(self.index, self.replay)["measurement"]
        self.assertEqual(unknown, dict.fromkeys(measured))
        for change in [dict(model=" "), dict(elapsed_ms=-1), dict(cost_usd=True),
                       dict(elapsed_ms=float("nan")), dict(cost_usd=float("inf"))]:
            with self.subTest(change=change), self.assertRaises(ValueError):
                evaluate(self.index, self.replay | change)

    def test_synthetic_replay(self):
        self.assertNotIn("screened", self.base)
        self.assertEqual(self.base["baseline"]["tokens"], 0)
        report = evaluate(self.index, self.replay)
        self.assertEqual(report["screened"], dict(report["baseline"], tokens=12 * len(report["rows"])))
        for result in self.replay["results"]:
            result["refs"] = []
        screened = evaluate(self.index, self.replay)["screened"]
        self.assertEqual(screened["accuracy_at_1"], 0)
        self.assertEqual(screened["recall_at_3"], 0)

    def test_reject_invalid_replay(self):
        first = self.replay["results"][0]
        for change in [dict(tokens=-1), dict(tokens=True), dict(query="other"),
                       dict(refs=["unknown"]), dict(refs=first["refs"][:1] * 2)]:
            with self.subTest(change=change), self.assertRaises(ValueError):
                evaluate(self.index, dict(self.replay, results=[first | change, *self.replay["results"][1:]]))
        for change in [dict(batch="stale"), dict(results=[])]:
            with self.assertRaises(ValueError):
                evaluate(self.index, self.replay | change)

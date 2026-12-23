import tempfile
import unittest
from pathlib import Path

from doc_index import Index, ROOT, blind_batch, evaluate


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

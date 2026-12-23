"""Local Markdown section search and offline screening evaluation."""
import argparse
import hashlib
import json
import re
import sys
from collections import defaultdict
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
CASES = [
    ("怎么让助手重做一遍", "user/CLI.md", "修改与返工"),
    ("网络掉了还能接着看进度吗", "user/CLI.md", "断线恢复"),
    ("插件更新失败怎么退回旧版", "user/PLUGIN.md", "独立安装和回滚"),
    ("怎样给插件项目授权", "user/PLUGIN.md", "项目授权"),
    ("如何回滚本地安装", "user/PLUGIN.md", "独立安装和回滚"),
    ("断线后怎样恢复任务", "user/CLI.md", "断线恢复"),
    ("在哪里查用量和预算", "user/CLI.md", "用量和预算"),
    ("怎么停止后台任务", "user/CLI.md", "查看进度与停止任务"),
    ("如何清理已合并的工作树", "development/WORKFLOW.md", "合并后清理"),
    ("怎样执行离线 CI 回归", "development/TESTING.md", "自动化离线回归"),
    ("如何验证跨版本升级", "development/TESTING.md", "跨版本升级与回滚"),
]


def terms(text):
    result = set()
    for word in re.findall(r"[一-鿿]+|[a-z0-9_]+", text.casefold()):
        if word.isascii() or len(word) == 1:
            result.add(word)
        else:
            result.update(word[i:i + 2] for i in range(len(word) - 1))
    return result


def sections(source):
    fence = None
    title = None
    body = []
    for line, value in enumerate(source.splitlines(), 1):
        marker = re.match(r"^ {0,3}(`{3,}|~{3,})", value)
        if fence:
            if value.strip().rstrip(fence[0]) == "" and len(value.strip()) >= len(fence):
                fence = None
            continue
        if marker:
            fence = marker[1]
            continue
        heading = re.match(r"^#{1,6}\s+(.+)", value)
        if heading:
            if title:
                yield start, title, "\n".join(body)
            start, title, body = line, heading[1].strip(), []
        else:
            body.append(value)
    if title:
        yield start, title, "\n".join(body)


class Index:
    def __init__(self, root):
        self.postings = defaultdict(dict)
        self.labels = {}
        digest = hashlib.sha256()
        for path in sorted((root / "docs").glob("*/*.md"), key=lambda p: p.as_posix()):
            if not path.is_file() or path.resolve() != path.absolute():
                continue
            name = path.relative_to(root).as_posix()
            source = path.read_text(encoding="utf-8")
            digest.update(json.dumps([name, source]).encode())
            for line, title, body in sections(source):
                ref = f"{name}:{line}"
                self.labels[ref] = (name, title)
                for term in terms(body):
                    self.postings[term][ref] = 1
                for term in terms(title):
                    self.postings[term][ref] = 4
        if not self.labels:
            raise ValueError("no indexed sections")
        self.digest = digest.hexdigest()

    def search(self, query, *, weighted=True):
        scores = defaultdict(int)
        for term in terms(query):
            for ref, weight in self.postings.get(term, {}).items():
                scores[ref] += weight if weighted else 1
        return [{"ref": ref, "title": self.labels[ref][1], "score": scores[ref]}
                for ref in sorted(scores, key=lambda r: (-scores[r], r))[:10]]


def metrics(rows, field, tokens):
    return {
        "tokens": tokens,
        "accuracy_at_1": sum(r["expected"] in r[field][:1] for r in rows) / len(rows),
        "recall_at_3": sum(r["expected"] in r[field][:3] for r in rows) / len(rows),
    }


def evaluate(index, replay=None):
    rows = []
    for query, path, title in CASES:
        matches = [ref for ref, label in index.labels.items() if label == ("docs/" + path, title)]
        if len(matches) != 1:
            raise ValueError(f"ambiguous or missing target: {title}")
        rows.append(dict(query=query, expected=matches[0], candidates=index.search(query)))
    inputs = [(r["query"], r["candidates"]) for r in rows]
    key = hashlib.sha256(json.dumps([index.digest, inputs]).encode()).hexdigest()
    report = dict(batch=key, rows=rows)
    for row in rows:
        row["baseline"] = [item["ref"] for item in row["candidates"][:3]]
        control = index.search(row["query"], weighted=False)
        row["control"] = [item["ref"] for item in control[:3]]
    report["control"] = metrics(rows, "control", 0)
    report["candidate_recall"] = sum(
        any(item["ref"] == row["expected"] for item in row["candidates"]) for row in rows
    ) / len(rows)
    report["baseline"] = metrics(rows, "baseline", 0)
    if replay is None:
        return report
    if not isinstance(replay, dict) or replay.get("batch") != key:
        raise ValueError("wrong screening batch")
    results = replay.get("results")
    if not isinstance(results, list) or len(results) != len(rows):
        raise ValueError("incomplete screening results")
    total = 0
    for row, result in zip(rows, results):
        if not isinstance(result, dict) or result.get("query") != row["query"]:
            raise ValueError("wrong query")
        tokens, refs = result.get("tokens"), result.get("refs")
        if type(tokens) is not int or tokens < 0:
            raise ValueError("invalid token count")
        allowed = [item["ref"] for item in row["candidates"]]
        if (not isinstance(refs, list) or len(refs) > 3
                or any(ref not in allowed for ref in refs) or len(set(refs)) != len(refs)):
            raise ValueError("invalid screening selection")
        row.update(screened=refs, tokens=tokens)
        total += tokens
    report["screened"] = metrics(rows, "screened", total)
    return report


def main():
    sys.stdout.reconfigure(encoding="utf-8")
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--query")
    mode.add_argument("--evaluate", action="store_true")
    parser.add_argument("--replay", type=Path)
    args = parser.parse_args()
    if args.replay and not args.evaluate:
        parser.error("--replay requires --evaluate")
    try:
        index = Index(ROOT)
        if args.evaluate:
            replay = json.loads(args.replay.read_text(encoding="utf-8")) if args.replay else None
            if args.replay and replay is None:
                raise ValueError("empty replay")
            report = evaluate(index, replay)
        else:
            report = dict(query=args.query, candidates=index.search(args.query))
        print(json.dumps(dict(corpus=index.digest, **report), ensure_ascii=False, indent=2))
    except (ValueError, OSError) as error:
        parser.error(str(error))


if __name__ == "__main__":
    main()

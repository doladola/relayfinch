"""Validate the repository structure guide against the working tree."""
from __future__ import annotations

import fnmatch
import os
import re
import runpy
import secrets
import shutil
import tempfile
import unittest
from pathlib import Path
from urllib.parse import unquote

ROOT = Path(__file__).resolve().parents[1]
GUIDE = Path("docs/development/REPOSITORY.md")
ENTRY_DOCS = (Path("docs/development/README.md"), Path("AGENTS.md"))
SCRIPT_SUFFIXES = {".py", ".ps1", ".cmd", ".bat", ".sh"}
EXECUTABLE_LANGS = {"sh", "bash", "powershell", "pwsh"}
MARKER = re.compile(r"<!--\s*repository-guide:([a-z-]+)\s*-->")
LINK = re.compile(r"!?\[[^\]]*\]\(([^)\s]+)(?:\s+[^)]*)?\)")
TOP_LEVEL_DIRS = {"scripts", "cmd", "plugins", "plugin", "resources", "docs", ".github", ".agents"}
LOCAL_NAMES = {
    ".git", ".DS_Store", "Thumbs.db", ".vscode", ".idea", ".claude", ".cursor",
    ".fleet", ".zed", ".history", ".cache", ".pytest_cache", ".mypy_cache",
    ".ruff_cache", ".uv-cache",
}
CATEGORIES = {
    "top-level": "top-level directory",
    "key-files": "key root file",
    "root-scripts": "root script",
    "scripts": "script",
    "skills": "Skill directory",
    "workflows": "workflow",
    "resources": "resource",
}


def ignore_patterns(root):
    path = root / ".gitignore"
    lines = path.read_text(encoding="utf-8").splitlines() if path.is_file() else []
    return [
        (line.startswith("/"), line.endswith("/"), line.strip("/"))
        for line in map(str.strip, lines)
        if line and not line.startswith(("#", "!"))
    ]


def is_ignored(name, is_dir, patterns, root=False):
    if name in LOCAL_NAMES or name.startswith(".relayfinch-tmp-"):
        return True
    return any(
        not (anchored and not root) and not (dir_only and not is_dir)
        and fnmatch.fnmatchcase(name, pattern)
        for anchored, dir_only, pattern in patterns
    )


def walk_files(root, base, patterns):
    base_path = root / base
    found = set()
    if not base_path.is_dir():
        return found
    for current, dirs, files in os.walk(base_path):
        dirs[:] = [name for name in dirs if not is_ignored(name, True, patterns)]
        found.update(
            Path(current, name).relative_to(root).as_posix()
            for name in files if not is_ignored(name, False, patterns)
        )
    return found


def scan_critical(root):
    patterns = ignore_patterns(root)
    found = {category: set() for category in CATEGORIES}
    for path in root.iterdir():
        if is_ignored(path.name, path.is_dir(), patterns, root=True):
            continue
        if path.is_dir():
            found["top-level"].add(path.name + "/")
        elif path.is_file() and path.suffix.lower() in SCRIPT_SUFFIXES:
            found["root-scripts"].add(path.name)
    scripts = root / "scripts"
    if scripts.is_dir():
        found["scripts"] = {
            f"scripts/{path.name}" for path in scripts.iterdir()
            if path.is_file() and path.suffix.lower() in SCRIPT_SUFFIXES
            and not is_ignored(path.name, False, patterns)
        }
    for base in (".agents/skills", "plugin/skills", "plugins/codex/skills"):
        directory = root / base
        if directory.is_dir():
            found["skills"].update(
                f"{base}/{path.name}/" for path in directory.iterdir()
                if path.is_dir() and not is_ignored(path.name, True, patterns)
            )
    found["workflows"] = walk_files(root, ".github/workflows", patterns)
    found["resources"] = walk_files(root, "resources", patterns)
    return found


def parse_guide(text):
    declared = {category: [] for category in CATEGORIES}
    errors, seen, lines = [], set(), text.splitlines()
    i = 0
    while i < len(lines):
        match = MARKER.search(lines[i])
        if match:
            category = match.group(1)
            if category in declared:
                seen.add(category)
                i += 1
                while i < len(lines) and not lines[i].strip():
                    i += 1
                if i + 1 >= len(lines) or not lines[i].lstrip().startswith("|") or "---" not in lines[i + 1]:
                    errors.append(f"guide table missing or malformed after marker: {category}")
                else:
                    i += 2
                    rows = 0
                    while i < len(lines) and lines[i].lstrip().startswith("|"):
                        first = lines[i].strip().strip("|").split("|", 1)[0]
                        paths = re.findall(r"`([^`]+)`", first)
                        if not paths:
                            errors.append(f"guide table row has no path: {lines[i].strip()}")
                        declared[category].extend(path.strip() for path in paths)
                        rows += 1
                        i += 1
                    if not rows:
                        errors.append(f"guide table is empty: {category}")
                    continue
        i += 1
    errors.extend(
        f"guide missing section marker: {category}"
        for category in CATEGORIES if category not in seen
    )
    return declared, errors


def declared_sets(declared):
    result = {category: set() for category in CATEGORIES}
    errors = []
    for category, raws in declared.items():
        label = CATEGORIES[category]
        for raw in raws:
            raw = raw.strip()
            rel = raw.rstrip("/")
            parts = rel.split("/")
            dir_hint = raw.endswith("/")
            suffix = Path(rel).suffix.lower()
            ok = (
                bool(raw) and not raw.startswith("/") and "\\" not in raw
                and all(part not in ("", ".", "..") for part in parts)
            )
            if ok and category == "top-level":
                ok = dir_hint and len(parts) == 1
            elif ok and category == "key-files":
                ok = not dir_hint and len(parts) == 1
            elif ok and category == "root-scripts":
                ok = not dir_hint and len(parts) == 1 and suffix in SCRIPT_SUFFIXES
            elif ok and category == "scripts":
                ok = not dir_hint and len(parts) == 2 and parts[0] == "scripts" and suffix in SCRIPT_SUFFIXES
            elif ok and category == "skills":
                ok = dir_hint and "/".join(parts[:-1]) in {".agents/skills", "plugin/skills", "plugins/codex/skills"}
            elif ok and category == "workflows":
                ok = not dir_hint and len(parts) >= 3 and tuple(parts[:2]) == (".github", "workflows")
            elif ok and category == "resources":
                ok = not dir_hint and len(parts) >= 2 and parts[0] == "resources"
            if not ok:
                errors.append(f"invalid declared {label}: {raw}")
                continue
            result[category].add(rel + "/" if category in {"top-level", "skills"} else rel)
    return result, errors


def strip_fences(text):
    fence = None
    for line in text.splitlines():
        stripped = line.strip()
        if stripped.startswith(("```", "~~~")):
            marker = stripped[:3]
            fence = None if fence and stripped.startswith(fence) else (fence or marker)
            continue
        if fence is None:
            yield line


def check_links(doc, root):
    resolved, problems = set(), []
    rel_doc = doc.relative_to(root).as_posix()
    text = "\n".join(strip_fences(doc.read_text(encoding="utf-8")))
    for match in LINK.finditer(text):
        target = match.group(1)
        if target.startswith(("#", "/")) or re.match(r"^[A-Za-z][A-Za-z0-9+.-]*:", target):
            continue
        path = unquote(target.split("#", 1)[0])
        if not path:
            continue
        dest = (doc.parent / path).resolve()
        try:
            dest.relative_to(root)
        except ValueError:
            problems.append(f"relative link escapes repository in {rel_doc}: {target}")
            continue
        resolved.add(dest)
        if not dest.exists():
            problems.append(f"broken relative link in {rel_doc}: {target}")
    return resolved, problems


def fenced_blocks(text):
    fence, language, block = None, "", []
    for line in text.splitlines():
        stripped = line.strip()
        if stripped.startswith(("```", "~~~")):
            marker = stripped[:3]
            if fence is None:
                fence, language, block = marker, stripped[3:].strip().lower(), []
            elif stripped.startswith(fence):
                yield language, block
                fence = None
            continue
        if fence is not None:
            block.append(line)


def example_command_problems(root, text):
    problems = []
    scripts = root / "scripts"
    names = [p.name for p in scripts.iterdir() if p.is_file()] if scripts.is_dir() else []
    for language, block in fenced_blocks(text):
        if language not in EXECUTABLE_LANGS:
            continue
        for line in block:
            stripped = line.strip()
            if not stripped or stripped.startswith(("#", "REM ", "rem ")):
                continue
            tokens = [token.strip("\"'") for token in stripped.split()]
            for index, token in enumerate(tokens):
                if index and tokens[index - 1] in {"-p", "-P"}:
                    if (any(ch in token for ch in "*?") or token.endswith(".py")) and not any(
                        fnmatch.fnmatchcase(name, token) for name in names
                    ):
                        problems.append(f"example command pattern matches no script: {token}")
                    continue
                token = token.rstrip(",;")
                if token.startswith("./"):
                    path = token[2:]
                elif token in TOP_LEVEL_DIRS or token.startswith(tuple(name + "/" for name in TOP_LEVEL_DIRS)):
                    path = token
                else:
                    continue
                if not (root / path).exists():
                    problems.append(f"example command path missing: {token}")
    return problems


def validate_repository(root):
    root = Path(root).resolve()
    guide = root / GUIDE
    if not guide.is_file():
        return [f"guide missing: {GUIDE.as_posix()}"]
    text = guide.read_text(encoding="utf-8")
    declared_raw, problems = parse_guide(text)
    declared, shape_errors = declared_sets(declared_raw)
    problems.extend(shape_errors)
    actual = scan_critical(root)
    for category, label in CATEGORIES.items():
        if category == "key-files":
            for item in sorted(declared[category]):
                if not (root / item).is_file():
                    problems.append(f"missing declared {label}: {item}")
            continue
        problems.extend(
            f"missing declared {label}: {item}" for item in sorted(declared[category] - actual[category])
        )
        problems.extend(
            f"undeclared {label}: {item}" for item in sorted(actual[category] - declared[category])
        )
    for skill in sorted(declared["skills"]):
        path = root / skill.rstrip("/")
        if path.is_dir() and not (path / "SKILL.md").is_file():
            problems.append(f"Skill directory missing SKILL.md: {skill}")
    resolved_by_doc = {}
    for doc_rel in (GUIDE, *ENTRY_DOCS):
        doc = root / doc_rel
        if not doc.is_file():
            problems.append(f"document missing: {doc_rel.as_posix()}")
            continue
        resolved_by_doc[doc_rel.as_posix()], link_errors = check_links(doc, root)
        problems.extend(link_errors)
    guide_resolved = guide.resolve()
    for doc_rel in ENTRY_DOCS:
        resolved = resolved_by_doc.get(doc_rel.as_posix())
        if resolved is not None and guide_resolved not in resolved:
            problems.append(
                f"entry document does not link to {GUIDE.as_posix()}: {doc_rel.as_posix()}"
            )
    problems.extend(example_command_problems(root, text))
    return list(dict.fromkeys(problems))


FIXTURE_GITIGNORE = ".venv/\n/dist/\n/market/\n.env\n*.log\n__pycache__/\n*.pyc\n/relayfinch\n/relayfinch.exe\n"
FIXTURE = {
    "top-level": [".github/", "cmd/", "docs/", "plugin/", "resources/", "scripts/"],
    "key-files": [".gitignore", "AGENTS.md"],
    "root-scripts": ["build.ps1"],
    "scripts": ["scripts/dev.py", "scripts/worker-test.ps1"],
    "skills": ["plugin/skills/task/"],
    "workflows": [".github/workflows/offline.yml"],
    "resources": ["resources/settings.yaml", "resources/tasks/explore.yaml"],
}


def fixture_guide():
    tables = "\n\n".join(
        f"<!-- repository-guide:{name} -->\n| Path | Purpose |\n| --- | --- |\n"
        + "\n".join(f"| `{path}` | fixture |" for path in paths)
        for name, paths in FIXTURE.items()
    )
    entries = (
        "Entries: [main](../../cmd/relayfinch/main.go), [mcp](../../cmd/relayfinch/mcp.go), "
        "[config](../../cmd/relayfinch/config.go), [plugin](../../plugin/plugin.json).\n\n"
    )
    return (
        f"# Fixture\n\n{tables}\n\n{entries}"
        "See [readme](README.md).\n\n"
        "```powershell\n./scripts/worker-test.ps1\n```\n"
    )


def write_fixture(root):
    files = {
        ".gitignore": FIXTURE_GITIGNORE,
        "AGENTS.md": "[structure](docs/development/REPOSITORY.md)\n",
        "build.ps1": "",
        "docs/development/README.md": "[structure](REPOSITORY.md)\n",
        "docs/development/REPOSITORY.md": fixture_guide(),
        "cmd/relayfinch/main.go": "package main\n",
        "cmd/relayfinch/mcp.go": "package main\n",
        "cmd/relayfinch/config.go": "package main\n",
        "plugin/plugin.json": "{}\n",
        "scripts/dev.py": "",
        "scripts/worker-test.ps1": "",
        "plugin/skills/task/SKILL.md": "# Task\n",
        ".github/workflows/offline.yml": "name: Fixture\n",
        "resources/settings.yaml": "max_active: 5\n",
        "resources/tasks/explore.yaml": "model: fixture\n",
    }
    for rel, content in files.items():
        path = root / rel
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content, encoding="utf-8")


def make_temp_root():
    if os.name == "nt":
        root = Path(tempfile.gettempdir()) / f"relayfinch-repo-{os.getpid()}-{secrets.token_hex(6)}"
        root.mkdir()
        return root.resolve()
    return Path(tempfile.mkdtemp(prefix="relayfinch-repo-")).resolve()


class RepositoryGuideTests(unittest.TestCase):
    def test_permission_probe_documentation(self):
        guide = (ROOT / GUIDE).read_text(encoding="utf8")
        doc = (ROOT / "docs/development/CODEX_PERMISSIONS.md").read_text(encoding="utf8")
        self.assertIn("--deferred", doc)
        self.assertIn("approval_timeout_seconds", doc)
        for name in ("probe_codex_permissions.py", "test_probe_codex_permissions.py"):
            self.assertIn(f"scripts/{name}", guide)
            self.assertIn(name, doc)
            self.assertTrue((ROOT / "scripts" / name).is_file())

    def test_portable_adapter_pair(self):
        self.assertIn("适配器摘要", (ROOT / GUIDE).read_text(encoding="utf8"))
        for name in ("portable.py", "test_portable.py"):
            self.assertIn("main.adapterSHA256=", (ROOT / "scripts" / name).read_text(encoding="utf8"))

    def test_portable_console_roles(self):
        guide = (ROOT / GUIDE).read_text(encoding="utf8")
        self.assertIn("前台 CLI 控制台", guide)
        self.assertIn("Windows PE 子系统", guide)
        self.assertIn("-H=windowsgui", (ROOT / "scripts/portable.py").read_text(encoding="utf8"))

    def test_scheduler_acceptance_is_opt_in(self):
        native = ROOT / "cmd/relayfinch/server_task_windows_test.go"
        guide = (ROOT / "docs/development/PORTABLE.md").read_text(encoding="utf8")
        for key in ("RF_TEST_SCHEDULER_EXE", "TestServerNativeScheduler"):
            self.assertIn(key, guide)
            self.assertIn(key, native.read_text(encoding="utf8"))
            self.assertNotIn(key, (ROOT / "scripts/test_portable.py").read_text(encoding="utf8"))

    def test_zip_mcp_fixture_is_separate(self):
        fixture = "scripts/testdata/mcp-probe/main.go"
        self.assertIn(fixture, (ROOT / GUIDE).read_text(encoding="utf8"))
        self.assertTrue((ROOT / fixture).is_file())
        self.assertIn("--mcp", (ROOT / "scripts/probe_plugin_zip.py").read_text(encoding="utf8"))

    def test_zip_probe_has_only_manifest_and_skill(self):
        import json
        from zipfile import ZipFile

        probe = runpy.run_path(str(ROOT / "scripts/probe_plugin_zip.py"))
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "probe.zip"
            probe["build"](path)
            with ZipFile(path) as archive:
                self.assertCountEqual(archive.namelist(), ["plugin.json", "skills/zip-check/SKILL.md"])
                manifest = json.loads(archive.read("plugin.json"))
                self.assertEqual(manifest["name"], "rf-zip-probe")
                self.assertIn("$schema", manifest)
                self.assertIn(b"RF_ZIP_OK", archive.read("skills/zip-check/SKILL.md"))

    def test_build_identity_handoff(self):
        guide = (ROOT / GUIDE).read_text(encoding="utf8")
        for marker, files in [
            ("verify_core_archive", ("scripts/package_release.py",)),
            ("--archive-commit", ("build_plugin.py", "scripts/package_release.py")),
            ("BUILD.json", ("test_plugin.py", "scripts/package_release.py")),
        ]:
            self.assertIn(marker, guide)
            for file in files:
                self.assertIn(marker, (ROOT / file).read_text(encoding="utf8"))
        flags = runpy.run_path(str(ROOT / "build_plugin.py"))["revision_flags"]
        revision = "ab" * 20
        self.assertIn("main.sourceRevision=" + revision, " ".join(flags(revision)))
        for invalid in ("", "ab627da", revision + " -s", "z" * 40):
            with self.assertRaises(ValueError):
                flags(invalid)

    def test_repository_matches_guide(self):
        self.assertEqual(validate_repository(ROOT), [])


class RepositoryConsistencyTests(unittest.TestCase):
    def setUp(self):
        self.root = make_temp_root()
        self.addCleanup(shutil.rmtree, self.root, ignore_errors=True)
        write_fixture(self.root)
        self.assertEqual(validate_repository(self.root), [])

    def reset(self):
        shutil.rmtree(self.root, ignore_errors=True)
        self.root.mkdir()
        write_fixture(self.root)

    def guide(self):
        return (self.root / GUIDE).read_text(encoding="utf-8")

    def write_guide(self, text):
        (self.root / GUIDE).write_text(text, encoding="utf-8")

    def problems(self):
        return validate_repository(self.root)

    def test_ignores_local_and_ignored_changes(self):
        for rel, content in {
            ".venv/bin/python": "",
            ".relayfinch-tmp-42/tmp": "",
            ".vscode/settings.json": "{}\n",
            ".idea/workspace.xml": "<project/>\n",
            ".cursor/rules.md": "note\n",
            "dist/out.txt": "",
            "market/out.txt": "",
            ".env": "SYNTHETIC=1\n",
            "debug.log": "log\n",
            "relayfinch.exe": "",
            ".DS_Store": "",
            "NOTES.md": "note\n",
            "__pycache__/x.pyc": "",
            "docs/user/extra.md": "note\n",
            "plugin/README.md": "note\n",
            "scripts/README.md": "note\n",
            "scripts/__pycache__/x.pyc": "",
            "resources/__pycache__/x.pyc": "",
            ".github/workflows/Thumbs.db": "",
        }.items():
            path = self.root / rel
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(content, encoding="utf-8")
        self.write_guide(self.guide() + "\nUnrelated prose.\n")
        self.assertEqual(self.problems(), [])

    def test_detects_undeclared_critical_items(self):
        def skill(root):
            path = root / "plugin/skills/extra"
            path.mkdir()
            (path / "SKILL.md").write_text("# Extra\n", encoding="utf-8")

        cases = [
            ("top-level", lambda r: (r / "tools").mkdir(), "undeclared top-level directory: tools/"),
            ("root script", lambda r: (r / "new.py").write_text("", encoding="utf-8"), "undeclared root script: new.py"),
            ("script", lambda r: (r / "scripts/extra.py").write_text("", encoding="utf-8"), "undeclared script: scripts/extra.py"),
            ("skill", skill, "undeclared Skill directory: plugin/skills/extra/"),
            ("workflow", lambda r: (r / ".github/workflows/extra.yml").write_text("", encoding="utf-8"), "undeclared workflow: .github/workflows/extra.yml"),
            ("resource", lambda r: (r / "resources/extra.yaml").write_text("", encoding="utf-8"), "undeclared resource: resources/extra.yaml"),
        ]
        for name, mutate, expected in cases:
            with self.subTest(name):
                self.reset()
                mutate(self.root)
                self.assertIn(expected, self.problems())

    def test_detects_broken_entry_links(self):
        links = [
            ("cmd/relayfinch/main.go", "../../cmd/relayfinch/main.go"),
            ("cmd/relayfinch/mcp.go", "../../cmd/relayfinch/mcp.go"),
            ("cmd/relayfinch/config.go", "../../cmd/relayfinch/config.go"),
            ("plugin/plugin.json", "../../plugin/plugin.json"),
        ]
        for rel, target in links:
            with self.subTest(target):
                self.reset()
                (self.root / rel).unlink()
                self.assertIn(
                    f"broken relative link in docs/development/REPOSITORY.md: {target}",
                    self.problems(),
                )

    def test_detects_missing_declared_items(self):
        cases = [
            ("top-level", lambda r: shutil.rmtree(r / "resources"), "missing declared top-level directory: resources/"),
            ("key root file", lambda r: (r / ".gitignore").unlink(), "missing declared key root file: .gitignore"),
            ("root script", lambda r: (r / "build.ps1").unlink(), "missing declared root script: build.ps1"),
            ("script", lambda r: (r / "scripts/dev.py").unlink(), "missing declared script: scripts/dev.py"),
            ("skill", lambda r: shutil.rmtree(r / "plugin/skills/task"), "missing declared Skill directory: plugin/skills/task/"),
            ("workflow", lambda r: (r / ".github/workflows/offline.yml").unlink(), "missing declared workflow: .github/workflows/offline.yml"),
            ("resource", lambda r: (r / "resources/settings.yaml").unlink(), "missing declared resource: resources/settings.yaml"),
        ]
        for name, mutate, expected in cases:
            with self.subTest(name):
                self.reset()
                mutate(self.root)
                self.assertIn(expected, self.problems())

    def test_detects_document_drift(self):
        def stale_row():
            lines = [line for line in self.guide().splitlines()
                     if not line.startswith("| `resources/settings.yaml` |")]
            self.write_guide("\n".join(lines) + "\n")

        def extra_row():
            lines = self.guide().splitlines()
            for index, line in enumerate(lines):
                if line.startswith("| `scripts/dev.py` |"):
                    lines.insert(index + 1, "| `scripts/missing.py` | fixture |")
                    break
            self.write_guide("\n".join(lines) + "\n")

        cases = [
            ("section", lambda: self.write_guide(
                self.guide().replace("<!-- repository-guide:workflows -->", "<!-- removed -->")
            ), "guide missing section marker: workflows"),
            ("guide", lambda: (self.root / GUIDE).unlink(), f"guide missing: {GUIDE.as_posix()}"),
            ("relative link", lambda: self.write_guide(self.guide() + "\n[missing](missing.md)\n"),
             "broken relative link in docs/development/REPOSITORY.md: missing.md"),
            ("entry link", lambda: (self.root / "AGENTS.md").write_text("# No link\n", encoding="utf-8"),
             "entry document does not link to docs/development/REPOSITORY.md: AGENTS.md"),
            ("command", lambda: self.write_guide(self.guide() + "\n```powershell\n./scripts/not_here.ps1\n```\n"),
             "example command path missing: ./scripts/not_here.ps1"),
            ("skill manifest", lambda: (self.root / "plugin/skills/task/SKILL.md").unlink(),
             "Skill directory missing SKILL.md: plugin/skills/task/"),
            ("stale row", stale_row, "undeclared resource: resources/settings.yaml"),
            ("extra row", extra_row, "missing declared script: scripts/missing.py"),
        ]
        for label, mutate, expected in cases:
            with self.subTest(label):
                self.reset()
                mutate()
                self.assertIn(expected, self.problems())


if __name__ == "__main__":
    unittest.main()

"""Offline model for #32. No client integration or access to real authorizations."""
from concurrent.futures import ThreadPoolExecutor
from contextlib import closing
from dataclasses import asdict, dataclass, replace
from http.client import HTTPConnection
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
from pathlib import Path
import sqlite3
import tempfile
import threading
import unittest

import dev


@dataclass(frozen=True)
class Request:
    workspace: str
    host: str = "test-host"
    user: str = "test-user"
    session: str = "session-a"
    head: str = "a" * 40
    binary: str = "test-build"
    cli: str = "test-cli"
    config: str = "test-config"
    provider: str = "loopback"
    endpoint: str = "fixture"
    model: str = "mock"
    data_scope: str = "synthetic only"
    permission: str = "workspace-write"
    template: str = "develop"
    prompt: str = "write one test marker"
    request_id: str = "request-a"

    def snapshot(self):
        return json.dumps(asdict(self), sort_keys=True)


class Trial:
    """One synthetic request. Only the simulated host can record a decision."""

    def __init__(self, home, proposed, channel):
        self.db = home / "trial.sqlite"
        self.channel = channel
        self.now = 100
        with closing(sqlite3.connect(self.db)) as db, db:
            db.execute("CREATE TABLE approval (snapshot TEXT, expires INTEGER, state TEXT)")
            db.execute("INSERT INTO approval VALUES (?, 160, 'pending')", (proposed.snapshot(),))
            db.execute("CREATE TABLE tasks (id INTEGER PRIMARY KEY, snapshot TEXT UNIQUE)")

    def decide(self, source, request, decision):
        # Object identity simulates a trusted host callback, not an authentication protocol.
        if self.channel is None or source is not self.channel:
            return False
        if decision not in ("approved", "denied", "revoked"):
            return False
        with closing(sqlite3.connect(self.db)) as db, db:
            return db.execute("""
                UPDATE approval SET state=? WHERE snapshot=? AND expires>?
                AND (state='pending' OR (state='approved' AND ?='revoked'))
            """, (decision, request.snapshot(), self.now, decision)).rowcount == 1

    def reserve(self, current, *, checked=True):
        # Model the host re-reading the effective scope at reservation time.
        snapshot = current.snapshot()
        with closing(sqlite3.connect(self.db)) as db, db:
            db.execute("BEGIN IMMEDIATE")
            prior = db.execute("SELECT id FROM tasks WHERE snapshot=?", (snapshot,)).fetchone()
            if prior:
                return prior[0], False
            if self.channel is None or checked is not True:
                raise PermissionError
            changed = db.execute("""
                UPDATE approval SET state='used'
                WHERE snapshot=? AND state='approved' AND expires>?
            """, (snapshot, self.now))
            if changed.rowcount != 1:
                raise PermissionError
            task = db.execute("INSERT INTO tasks(snapshot) VALUES (?)", (snapshot,))
            return task.lastrowid, True


class MobileApprovalTests(unittest.TestCase):
    def setUp(self):
        home = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        self.work = home / "project"
        self.work.mkdir()
        self.request = Request(str(self.work))
        self.channel = object()
        self.trial = Trial(home, self.request, self.channel)
        self.posts = []
        posts = self.posts

        class Sink(BaseHTTPRequestHandler):
            def do_POST(self):
                posts.append(self.path)
                self.send_response_only(204)
                self.end_headers()

        self.server = self.enterContext(HTTPServer(("127.0.0.1", 0), Sink))
        thread = threading.Thread(target=self.server.serve_forever, args=(0.01,))
        thread.start()
        self.addCleanup(thread.join)
        self.addCleanup(self.server.shutdown)

    def dispatch(self, request, **kwargs):
        task, fresh = self.trial.reserve(request, **kwargs)
        if fresh:
            with closing(HTTPConnection(*self.server.server_address, timeout=5)) as client:
                client.request("POST", "/mock")
                self.assertEqual(client.getresponse().status, 204)
            with (self.work / "marker").open("ab") as out:
                out.write(b"x")
        return task

    def effects(self, expected):
        with closing(sqlite3.connect(self.trial.db)) as db:
            self.assertEqual(db.execute("SELECT count(*) FROM tasks").fetchone()[0], expected)
        self.assertEqual(self.posts, ["/mock"] * expected)
        files = {p.name: p.read_bytes() for p in self.work.iterdir()}
        self.assertEqual(files, {"marker": b"x"} if expected else {})

    def approve(self):
        self.assertTrue(self.trial.decide(self.channel, self.request, "approved"))

    def test_pending_forgery_and_denial(self):
        for source in (None, "approved", {"approved": True}, object()):
            self.assertFalse(self.trial.decide(source, self.request, "approved"))
            self.assertRaises(PermissionError, self.dispatch, self.request)
        self.assertTrue(self.trial.decide(self.channel, self.request, "denied"))
        self.assertFalse(self.trial.decide(self.channel, self.request, "approved"))
        self.assertRaises(PermissionError, self.dispatch, self.request)
        self.effects(0)

    def test_missing_channel_allows_independent_development_only(self):
        self.trial.channel = None
        self.assertFalse(self.trial.decide(None, self.request, "approved"))
        self.assertRaises(PermissionError, self.dispatch, self.request)
        self.assertEqual(dev.delegation(None, self.request.session, self.work), "no_probe")
        self.effects(0)

    def test_failed_check_and_revoke(self):
        self.approve()
        self.assertRaises(PermissionError, self.dispatch, self.request, checked=False)
        self.assertTrue(self.trial.decide(self.channel, self.request, "revoked"))
        self.assertFalse(self.trial.decide(self.channel, self.request, "approved"))
        self.assertRaises(PermissionError, self.dispatch, self.request)
        self.effects(0)

    def test_expiry_at_reservation(self):
        self.approve()
        self.trial.now = 160
        self.assertRaises(PermissionError, self.dispatch, self.request)
        self.effects(0)

    def test_changed_scope_or_payload(self):
        self.approve()
        for key, value in asdict(self.request).items():
            with self.subTest(key=key):
                changed = replace(self.request, **{key: value + "-other"})
                self.assertRaises(PermissionError, self.dispatch, changed)
        self.effects(0)

    def test_permission_upgrade(self):
        read = replace(self.request, template="explore", permission="read-only")
        home = self.work.parent / "read-only"
        home.mkdir()
        trial = Trial(home, read, self.channel)
        self.assertTrue(trial.decide(self.channel, read, "approved"))
        self.trial = trial
        self.assertRaises(PermissionError, self.dispatch, replace(read, permission="workspace-write"))
        self.effects(0)

    def test_concurrent_duplicates_and_lost_receipt(self):
        self.approve()
        self.assertFalse(self.trial.decide(self.channel, self.request, "approved"))
        start = threading.Barrier(6, timeout=10)

        def submit(_):
            start.wait()
            return self.dispatch(self.request)

        with ThreadPoolExecutor(max_workers=6) as pool:
            tasks = list(pool.map(submit, range(6)))
        self.assertEqual(len(set(tasks)), 1)
        self.trial.now = 200
        self.assertEqual(self.dispatch(self.request), tasks[0])
        self.assertRaises(PermissionError, self.dispatch, replace(self.request, request_id="new"))
        self.assertRaises(PermissionError, self.dispatch, replace(self.request, prompt="different"))
        self.effects(1)

    def test_failed_insert_does_not_consume_approval(self):
        self.approve()
        with closing(sqlite3.connect(self.trial.db)) as db:
            db.execute("""CREATE TRIGGER fail BEFORE INSERT ON tasks
                          BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END""")
            self.assertRaises(sqlite3.IntegrityError, self.dispatch, self.request)
            self.effects(0)
            db.execute("DROP TRIGGER fail")
        self.dispatch(self.request)
        self.effects(1)

    def test_disconnect_between_reservation_and_execution(self):
        self.approve()
        task, fresh = self.trial.reserve(self.request)
        self.assertTrue(fresh)
        self.assertEqual(self.dispatch(self.request), task)
        self.assertEqual(self.posts, [])
        self.assertEqual(list(self.work.iterdir()), [])

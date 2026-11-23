import base64
import hashlib
import hmac
import json
import sqlite3
import zlib
import threading
from contextlib import contextmanager
from datetime import datetime, timezone
from pathlib import Path

from ..core.events import canonical, digest, identity, timestamp
from ..core.engine import decorate, detect, rule_version, telemetry_state, window_for
from ..core.rules.telemetry_rules import _command


class Store:
    def __init__(self, path, cursor_secret):
        if len(cursor_secret) < 32:
            raise ValueError("cursor secret must contain at least 32 characters")
        Path(path).parent.mkdir(parents=True, exist_ok=True)
        self.key = cursor_secret.encode()
        self.path = str(path)
        # Serializes writers. Readers never take it: each read opens its own read-only snapshot, so a long
        # ingest batch cannot stall /v1/sources or /v1/alerts.
        self.lock = threading.RLock()
        self.db = sqlite3.connect(path, check_same_thread=False, timeout=30)
        self.db.row_factory = sqlite3.Row
        self.db.execute("PRAGMA journal_mode=WAL")
        self.db.execute("PRAGMA synchronous=FULL")
        self.db.executescript("""
            CREATE TABLE IF NOT EXISTS metadata(key TEXT PRIMARY KEY,value TEXT NOT NULL);
            CREATE TABLE IF NOT EXISTS sources(scope TEXT PRIMARY KEY,cursor TEXT,updated TEXT,error TEXT,state TEXT,
                cursor_resets INTEGER NOT NULL DEFAULT 0,last_cursor_reset TEXT);
            CREATE TABLE IF NOT EXISTS events(scope TEXT,event_id TEXT,window TEXT,payload TEXT NOT NULL,
                PRIMARY KEY(scope,event_id));
            CREATE INDEX IF NOT EXISTS events_window ON events(scope,window);
            CREATE TABLE IF NOT EXISTS scopes(id INTEGER PRIMARY KEY,scope TEXT NOT NULL UNIQUE);
            CREATE TABLE IF NOT EXISTS executions(scope_id INTEGER,container TEXT,exec_id TEXT,event_id TEXT,
                PRIMARY KEY(scope_id,container,exec_id)) WITHOUT ROWID;
            CREATE TABLE IF NOT EXISTS window_state(scope_id INTEGER,window TEXT,state BLOB NOT NULL,
                PRIMARY KEY(scope_id,window)) WITHOUT ROWID;
            CREATE TABLE IF NOT EXISTS seen(scope_id INTEGER,event BLOB,content BLOB NOT NULL,
                PRIMARY KEY(scope_id,event)) WITHOUT ROWID;
            CREATE TABLE IF NOT EXISTS alerts(id TEXT PRIMARY KEY,scope TEXT,window TEXT,payload TEXT);
            CREATE TABLE IF NOT EXISTS changes(revision INTEGER PRIMARY KEY AUTOINCREMENT,
                id TEXT,scope TEXT,payload TEXT,operation TEXT);
            CREATE INDEX IF NOT EXISTS changes_alert ON changes(id,revision);
        """)
        # A state directory written by an older version gets the columns it lacks, in place.
        present = {row[1] for row in self.db.execute("PRAGMA table_info(sources)")}
        with self.db:
            for column, definition in (("state", "TEXT"), ("cursor_resets", "INTEGER NOT NULL DEFAULT 0"),
                                       ("last_cursor_reset", "TEXT")):
                if column not in present:
                    self.db.execute(f"ALTER TABLE sources ADD COLUMN {column} {definition}")
        self.version = rule_version()
        prior = self.db.execute("SELECT value FROM metadata WHERE key='rules'").fetchone()
        if prior and prior[0] != self.version:
            self.db.close()
            raise ValueError("rule version changed; replay into a new state directory")
        with self.db:
            self.db.execute("INSERT OR IGNORE INTO metadata VALUES('rules',?)", (self.version,))

    def close(self):
        with self.lock:
            self.db.close()

    @contextmanager
    def _snapshot(self):
        """A read-only connection holding one consistent committed snapshot (WAL readers never block the writer)."""
        reader = sqlite3.connect(f"file:{self.path}?mode=ro", uri=True, timeout=30)
        reader.row_factory = sqlite3.Row
        try:
            reader.execute("BEGIN")
            yield reader
        finally:
            reader.close()

    def checkpoint(self, scope, source="observation"):
        with self._snapshot() as db:
            row = db.execute("SELECT cursor FROM sources WHERE scope=?", (canonical({**identity(scope), "source": source}),)).fetchone()
            return row[0] if row else None

    def _scope_id(self, key):
        row = self.db.execute("SELECT id FROM scopes WHERE scope=?", (key,)).fetchone()
        if row:
            return row[0]
        return self.db.execute("INSERT INTO scopes(scope) VALUES(?)", (key,)).lastrowid

    @staticmethod
    def _short(value):
        return hashlib.blake2b(value.encode(), digest_size=8).digest()

    def consume(self, scope, events, cursor, source="observation", caught_up=True, state="active"):
        """Apply one batch and advance the checkpoint in one transaction.

        Telemetry is folded into a per-window aggregate (``window_state``) and the raw events are not
        kept; the canonical archive stays the record of them. Business and honeypot events are still kept
        and their window recomputed.
        """
        scope = identity(scope)
        key = canonical(scope)
        with self.lock, self.db:
            sid = self._scope_id(key)
            touched, aggregates = set(), {}
            for event in events:
                event = {name: value for name, value in event.items() if name != "_command_duplicate"}
                if not isinstance(event.get("event_id"), str) or not event["event_id"]:
                    raise ValueError("missing event identity")
                for name, value in scope.items():
                    if name in event and event[name] != value:
                        raise ValueError("event environment mismatch")
                window = window_for(event)
                if window is None:
                    continue
                payload = canonical(event)
                if window.startswith("telemetry:"):
                    self._fold(sid, window, event, payload, aggregates)
                    continue
                old = self.db.execute("SELECT payload FROM events WHERE scope=? AND event_id=?", (key, event["event_id"])).fetchone()
                if old:
                    if old[0] != payload:
                        raise ValueError("event identity changed content")
                    continue
                self.db.execute("INSERT INTO events VALUES(?,?,?,?)", (key, event["event_id"], window, payload))
                touched.add(window)
            for window, aggregate in sorted(aggregates.items()):
                self.db.execute("INSERT OR REPLACE INTO window_state VALUES(?,?,?)",
                                (sid, window, zlib.compress(canonical(aggregate.to_json()).encode(), 3)))
                self._publish(key, window, decorate(scope, self.version, aggregate.alerts()))
            for window in sorted(touched):
                records = [json.loads(row[0]) for row in self.db.execute(
                    "SELECT payload FROM events WHERE scope=? AND window=? ORDER BY event_id", (key, window))]
                self._publish(key, window, {alert["id"]: alert for alert in detect(scope, window, records, self.version)})
            self.db.execute("INSERT INTO sources(scope,cursor,updated,error,state) VALUES(?,?,?,?,?) ON CONFLICT(scope) DO UPDATE SET "
                            "cursor=excluded.cursor,updated=excluded.updated,error=excluded.error,state=excluded.state",
                            (canonical({**scope, "source": source}), cursor, datetime.now(timezone.utc).isoformat(),
                             None if caught_up else "catching_up", state))

    def _fold(self, sid, window, event, payload, aggregates):
        """Count one telemetry event into its window exactly once."""
        event_id = event["event_id"]
        name, content = self._short(event_id), self._short(payload)
        seen = self.db.execute("SELECT content FROM seen WHERE scope_id=? AND event=?", (sid, name)).fetchone()
        if seen:
            if seen[0] != content:
                raise ValueError("event identity changed content")
            return
        self.db.execute("INSERT INTO seen VALUES(?,?,?)", (sid, name, content))
        command = _command(event)
        if command and command[0].get("exec_id"):
            process = command[0]
            self.db.execute("INSERT OR IGNORE INTO executions VALUES(?,?,?,?)",
                            (sid, process["docker"], process["exec_id"], event_id))
            owner = self.db.execute("SELECT event_id FROM executions WHERE scope_id=? AND container=? AND exec_id=?",
                                    (sid, process["docker"], process["exec_id"])).fetchone()
            if owner and owner[0] != event_id:
                # The same process seen by another hook is counted once, by the hook seen first.
                event = {**event, "_command_duplicate": True}
        aggregate = aggregates.get(window)
        if aggregate is None:
            row = self.db.execute("SELECT state FROM window_state WHERE scope_id=? AND window=?", (sid, window)).fetchone()
            aggregate = aggregates[window] = telemetry_state(window, json.loads(zlib.decompress(row[0])) if row else None)
        aggregate.add(event_id, event)

    def _publish(self, key, window, found):
        """Make the stored alerts of a window equal ``found`` and log each change."""
        previous = {row["id"]: row["payload"] for row in self.db.execute(
            "SELECT id,payload FROM alerts WHERE scope=? AND window=?", (key, window))}
        if isinstance(found, list):
            found = {alert["id"]: alert for alert in found}
        for alert_id, alert in found.items():
            payload = canonical(alert)
            if previous.get(alert_id) == payload:
                continue
            self.db.execute("INSERT OR REPLACE INTO alerts VALUES(?,?,?,?)", (alert_id, key, window, payload))
            self.db.execute("INSERT INTO changes(id,scope,payload,operation) VALUES(?,?,?,'upsert')", (alert_id, key, payload))
        for alert_id in previous.keys() - found.keys():
            self.db.execute("DELETE FROM alerts WHERE id=?", (alert_id,))
            self.db.execute("INSERT INTO changes(id,scope,payload,operation) VALUES(?,?,?,'delete')", (alert_id, key, previous[alert_id]))

    def failed(self, scope, code, source="observation"):
        with self.lock, self.db:
            self.db.execute("INSERT INTO sources(scope,error) VALUES(?,?) ON CONFLICT(scope) DO UPDATE SET error=excluded.error",
                            (canonical({**identity(scope), "source": source}), code))

    def reset_cursor(self, scope, source="observation"):
        """Forget a source's checkpoint so it is read again from the beginning.

        For a cursor the gateway can no longer verify. Only the checkpoint goes: the lifecycle state, the
        stored events, the window state and the alerts stay, and re-reading is idempotent (events are
        deduplicated by identity and content, windows merge), so nothing is counted twice. The reset is
        counted and timestamped so /v1/sources shows it without calling it an error.
        """
        with self.lock, self.db:
            self.db.execute("UPDATE sources SET cursor=NULL,error=NULL,cursor_resets=cursor_resets+1,last_cursor_reset=? WHERE scope=?",
                            (datetime.now(timezone.utc).isoformat(), canonical({**identity(scope), "source": source})))

    def mark_pending(self, scope, source="observation"):
        """Record an environment generation that has not been deployed yet.

        Not an error and never overwrites a source that already has a checkpoint.
        """
        with self.lock, self.db:
            self.db.execute("INSERT INTO sources(scope,state) VALUES(?,'pending') ON CONFLICT(scope) DO UPDATE SET "
                            "state='pending',error=NULL WHERE sources.cursor IS NULL",
                            (canonical({**identity(scope), "source": source}),))

    def state(self, scope, source="observation"):
        with self._snapshot() as db:
            row = db.execute("SELECT state FROM sources WHERE scope=?",
                             (canonical({**identity(scope), "source": source}),)).fetchone()
            return row[0] if row else None

    @staticmethod
    def _sources(db):
        # A row written before lifecycle state existed has a checkpoint but no state: it was polled, so it is active.
        return [{**json.loads(row['scope']), 'updated_at': row['updated'], 'error': row['error'],
                 'state': row['state'] or ('active' if row['cursor'] else 'unknown'),
                 'cursor_resets': row['cursor_resets'], 'last_cursor_reset': row['last_cursor_reset']}
                for row in db.execute("SELECT scope,cursor,updated,error,state,cursor_resets,last_cursor_reset FROM sources ORDER BY scope")]

    def sources(self):
        with self._snapshot() as db:
            return self._sources(db)

    def _encode(self, value):
        raw = base64.urlsafe_b64encode(canonical(value).encode()).decode()
        return raw + "." + hmac.new(self.key, raw.encode(), hashlib.sha256).hexdigest()

    def _decode(self, token):
        try:
            raw, signature = token.split(".")
            if len(token) > 4096 or not hmac.compare_digest(signature, hmac.new(self.key, raw.encode(), hashlib.sha256).hexdigest()):
                raise ValueError("invalid cursor")
            return json.loads(base64.urlsafe_b64decode(raw))
        except (ValueError, KeyError, TypeError) as exc:
            raise ValueError("invalid cursor") from exc

    def query(self, filters, after=None, limit=100):
        if not 1 <= limit <= 1000 or set(filters) - {"campaign_id", "assignment_id", "generation", "from", "to"}:
            raise ValueError("invalid query")
        for name in ("from", "to"):
            if name in filters:
                timestamp(filters[name])
        if "generation" in filters and (type(filters["generation"]) is not int or filters["generation"] < 0):
            raise ValueError("invalid generation")
        if "from" in filters and "to" in filters and timestamp(filters["from"]) >= timestamp(filters["to"]):
            raise ValueError("invalid time range")
        binding = digest(filters)
        with self._snapshot() as db:
            high = db.execute("SELECT coalesce(max(revision),0) FROM changes").fetchone()[0]
            cursor = self._decode(after) if after else dict(binding=binding, mode="snapshot", position=0, high=high)
            if cursor["binding"] != binding:
                raise ValueError("cursor filter mismatch")
            if cursor["mode"] == "follow":
                cursor = {**cursor, "mode": "changes", "high": high}
            clause = ""
            if cursor["mode"] == "snapshot":
                clause = "AND revision IN (SELECT max(revision) FROM changes WHERE revision<=? GROUP BY id)"
            args = [cursor["position"], cursor["high"]]
            if clause:
                args.append(cursor["high"])
            rows = db.execute(f"SELECT * FROM changes WHERE revision>? AND revision<=? {clause} ORDER BY revision", args)
            selected = []
            for row in rows:
                alert = json.loads(row["payload"])
                if any(alert.get(name) != value for name, value in filters.items() if name not in ("from", "to")):
                    continue
                if "from" in filters and timestamp(alert["end_at"]) <= timestamp(filters["from"]):
                    continue
                if "to" in filters and timestamp(alert["start_at"]) >= timestamp(filters["to"]):
                    continue
                if cursor["mode"] == "snapshot" and row["operation"] == "delete":
                    continue
                selected.append({**alert, "revision": row["revision"], "operation": row["operation"]})
                if len(selected) > limit:
                    break
            more = len(selected) > limit
            selected = selected[:limit]
            following = {**cursor, "position": selected[-1]["revision"] if more else cursor["high"]}
            if not more:
                following["mode"] = "follow"
            sources = [source for source in self._sources(db) if all(source.get(name) == value
                       for name, value in filters.items() if name not in ("from", "to"))]
            return {"alerts": selected, "sources": sources, "has_more": more, "snapshot_revision": cursor["high"],
                    "next_cursor": self._encode(following)}

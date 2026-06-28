"""The apply engine: FK resolution, change detection, DML, history.

Realizes ``format.md`` §5–§11. The executor runs entries against a PEP 249
``cursor`` (the caller owns the connection and its transaction boundary, §10 — the
api layer commits/rolls back around ``execute_entries``).

Every placeholder and identifier is routed through the dialect seam: identifiers
via ``dialect.quote`` (always-quote, §14), bind tokens via ``dialect.placeholder``
(§9/§14). The params container is chosen from ``dialect.paramstyle()`` — a sequence
for qmark/format/numeric, a mapping for named/pyformat — so the same engine code
runs against ``sqlite3`` (qmark) and a future ``psycopg`` (pyformat).
"""

from __future__ import annotations

from typing import Any, Protocol, Sequence

from .dialect import Dialect
from .errors import SeedApplyError
from .loader import Action, SeedEntry, SeedFile
from .records import record_key
from .results import EntryResult, Outcome
from .values import values_equal


class Cursor(Protocol):
    """The PEP 249 cursor surface the engine uses."""

    def execute(self, sql: str, params: Sequence[Any] | dict[str, Any] = ..., /) -> Any: ...
    def fetchone(self) -> Any: ...
    def fetchall(self) -> list[Any]: ...
    @property
    def description(self) -> Any: ...
    def close(self) -> None: ...


class _EntryFailed(Exception):
    """Internal signal: an entry hit a per-entry hard failure (-> Outcome.FAILED).

    Carries the human-readable reason. Never escapes ``execute_entry``; it is the
    control-flow mechanism for §5.2 ("any error in any branch -> FAILED").
    """

    def __init__(self, message: str):
        super().__init__(message)
        self.message = message


class Executor:
    """Carries the dialect and history flag shared across a run."""

    def __init__(self, dialect: Dialect, record_history: bool) -> None:
        self.dialect = dialect
        self.record_history = record_history

    # ---- file / entry orchestration ----

    def execute_entries(self, cur: Cursor, sf: SeedFile) -> tuple[list[EntryResult], bool]:
        """Run a file's entries in document order against ``cur``.

        Writes a history row for each non-SKIPPED outcome when history is on.
        Returns ``(results, success)``; ``success`` is ``False`` on the first FAILED
        entry, at which point processing stops (``format.md`` §10). Does NOT manage
        the transaction boundary — the caller commits/rolls back around this.
        """
        results: list[EntryResult] = []
        for entry in sf.entries:
            res = self.execute_entry(cur, entry)
            results.append(res)
            if res.outcome == Outcome.FAILED:
                return results, False
            if self.record_history and res.outcome != Outcome.SKIPPED:
                self._write_history(cur, sf.name, entry, res)
        return results, True

    def execute_entry(self, cur: Cursor, entry: SeedEntry) -> EntryResult:
        """Run one entry's state machine. Any per-entry failure -> Outcome.FAILED."""
        try:
            if entry.action == Action.UPSERT:
                return self._execute_upsert(cur, entry)
            if entry.action == Action.CREATE:
                return self._execute_create(cur, entry)
            return self._execute_delete(cur, entry)
        except _EntryFailed as exc:
            return EntryResult(
                table=entry.table,
                key=self._safe_identity(entry),
                outcome=Outcome.FAILED,
                error=exc.message,
            )

    # ---- action state machines (format.md §5.2) ----

    def _execute_upsert(self, cur: Cursor, entry: SeedEntry) -> EntryResult:
        identity = self._lookup_values(entry)
        resolved = self._resolve_references(cur, entry.data)
        existing = self._find_record(cur, entry.table, identity)
        if existing is not None:
            changes = _detect_changes(existing, resolved)
            if not changes:
                return self._outcome(entry, identity, Outcome.SKIPPED)
            self._update_record(cur, entry.table, identity, changes)
            return self._outcome(entry, identity, Outcome.UPDATED)
        self._insert_record(cur, entry.table, resolved)
        return self._outcome(entry, identity, Outcome.INSERTED)

    def _execute_create(self, cur: Cursor, entry: SeedEntry) -> EntryResult:
        identity = self._lookup_values(entry)
        # CREATE checks existence BEFORE resolving FK directives (format.md §5.2).
        existing = self._find_record(cur, entry.table, identity)
        if existing is not None:
            return self._outcome(entry, identity, Outcome.SKIPPED)
        resolved = self._resolve_references(cur, entry.data)
        self._insert_record(cur, entry.table, resolved)
        return self._outcome(entry, identity, Outcome.INSERTED)

    def _execute_delete(self, cur: Cursor, entry: SeedEntry) -> EntryResult:
        # DELETE identity is the match map; key is ignored (format.md §5.2).
        identity = _lowercase_keys(entry.match)
        if not identity:
            # Empty/absent match -> SKIPPED; never delete all rows (format.md §5.2).
            return self._outcome(entry, identity, Outcome.SKIPPED)
        existing = self._find_record(cur, entry.table, identity)
        if existing is None:
            return self._outcome(entry, identity, Outcome.SKIPPED)
        self._delete_record(cur, entry.table, identity)
        return self._outcome(entry, identity, Outcome.DELETED)

    # ---- identity / FK resolution ----

    def _lookup_values(self, entry: SeedEntry) -> dict[str, Any]:
        """Build the identity (key->value) map for an upsert/create entry.

        Reads key fields from ``data`` with their names case-folded to lowercase
        (``format.md`` §7). A missing key field is an entry-level hard failure
        (§4.1.2).
        """
        identity: dict[str, Any] = {}
        for k in entry.key_fields:
            if k not in entry.data:
                raise _EntryFailed(
                    f"missing key field {k!r} in data for table {entry.table!r}"
                )
            identity[k.lower()] = entry.data[k]
        return identity

    def _resolve_references(self, cur: Cursor, data: dict[str, Any]) -> dict[str, Any]:
        """Apply FK resolution (``format.md`` §8) and case-fold every key (§7).

        A field whose value is a ``dict`` is an FK directive: look up the referenced
        row's ``id`` and emit ``<field>_id``; otherwise pass the scalar through.
        """
        resolved: dict[str, Any] = {}
        for field_name, value in data.items():
            if isinstance(value, dict):
                ref_id = self._resolve_fk(cur, field_name, value)
                resolved[(field_name + "_id").lower()] = ref_id
            else:
                resolved[field_name.lower()] = value
        return resolved

    def _resolve_fk(self, cur: Cursor, field_name: str, criteria: dict[str, Any]) -> Any:
        """SELECT id FROM <field> WHERE <criteria AND-ed>; return the referenced id.

        Criteria values MUST be scalar; a non-scalar criterion or a missing row is
        an entry-level hard failure (``format.md`` §8).
        """
        crit: dict[str, Any] = {}
        for k, v in criteria.items():
            if isinstance(v, (dict, list)):
                raise _EntryFailed(
                    f"non-scalar FK criterion {k!r} for table {field_name!r}"
                )
            crit[k.lower()] = v
        row = self._find_column(cur, field_name, crit, "id")
        if row is _ABSENT:
            raise _EntryFailed(
                f"FK row not found in {field_name!r} matching {criteria!r}"
            )
        return row

    # ---- DB access ----

    def _find_record(
        self, cur: Cursor, table: str, where: dict[str, Any]
    ) -> dict[str, Any] | None:
        """SELECT * matching the identity WHERE clause.

        Returns the row with lowercased column names (``format.md`` §7), or ``None``.
        """
        sql, args = self._select_sql(table, "*", where)
        self._exec(cur, sql, args)
        row = cur.fetchone()
        if row is None:
            return None
        cols = [d[0].lower() for d in cur.description]
        return dict(zip(cols, row))

    def _find_column(
        self, cur: Cursor, table: str, where: dict[str, Any], column: str
    ) -> Any:
        """SELECT a single column matching ``where``; return the first row's value.

        Returns the sentinel ``_ABSENT`` when no row matches (distinguishing a stored
        NULL id from an absent row).
        """
        sql, args = self._select_sql(table, self.dialect.quote(column.lower()), where)
        self._exec(cur, sql, args)
        row = cur.fetchone()
        if row is None:
            return _ABSENT
        return row[0]

    def _select_sql(
        self, table: str, cols: str, where: dict[str, Any]
    ) -> tuple[str, list[Any]]:
        parts = ["SELECT ", cols, " FROM ", self.dialect.quote(table.lower())]
        args: list[Any] = []
        if where:
            parts.append(" WHERE ")
            clauses = []
            for i, (col, val) in enumerate(where.items()):
                clauses.append(
                    f"{self.dialect.quote(col)} = {self.dialect.placeholder(i + 1)}"
                )
                args.append(val)
            parts.append(" AND ".join(clauses))
        return "".join(parts), args

    def _insert_record(self, cur: Cursor, table: str, data: dict[str, Any]) -> None:
        """INSERT INTO <table> (cols...) VALUES (?...) in declaration order (§9)."""
        cols = list(data.keys())
        quoted_cols = ", ".join(self.dialect.quote(c) for c in cols)
        placeholders = ", ".join(
            self.dialect.placeholder(i + 1) for i in range(len(cols))
        )
        sql = (
            f"INSERT INTO {self.dialect.quote(table.lower())} "
            f"({quoted_cols}) VALUES ({placeholders})"
        )
        self._exec(cur, sql, [data[c] for c in cols])

    def _update_record(
        self, cur: Cursor, table: str, where: dict[str, Any], changes: dict[str, Any]
    ) -> None:
        """UPDATE <table> SET <changed cols> WHERE <identity> (§9). Only changed fields."""
        args: list[Any] = []
        p = 0
        set_clauses = []
        for col, val in changes.items():
            p += 1
            set_clauses.append(f"{self.dialect.quote(col)} = {self.dialect.placeholder(p)}")
            args.append(val)
        where_clauses = []
        for col, val in where.items():
            p += 1
            where_clauses.append(
                f"{self.dialect.quote(col)} = {self.dialect.placeholder(p)}"
            )
            args.append(val)
        sql = (
            f"UPDATE {self.dialect.quote(table.lower())} "
            f"SET {', '.join(set_clauses)} WHERE {' AND '.join(where_clauses)}"
        )
        self._exec(cur, sql, args)

    def _delete_record(self, cur: Cursor, table: str, where: dict[str, Any]) -> None:
        """DELETE FROM <table> WHERE <identity>."""
        args: list[Any] = []
        clauses = []
        for i, (col, val) in enumerate(where.items()):
            clauses.append(f"{self.dialect.quote(col)} = {self.dialect.placeholder(i + 1)}")
            args.append(val)
        sql = (
            f"DELETE FROM {self.dialect.quote(table.lower())} "
            f"WHERE {' AND '.join(clauses)}"
        )
        self._exec(cur, sql, args)

    # ---- history & checksum (format.md §11, §12) ----

    def _write_history(
        self, cur: Cursor, file_name: str, entry: SeedEntry, res: EntryResult
    ) -> None:
        """INSERT one sprout_history row for a non-SKIPPED entry.

        ``record_key`` is canonical JSON in identity declaration order (§11). The
        identity dict in ``res.key`` already preserves declaration order.
        """
        rk = record_key(res.key)
        d = self.dialect
        sql = (
            "INSERT INTO sprout_history (file_name, table_name, record_key, action) "
            f"VALUES ({d.placeholder(1)}, {d.placeholder(2)}, {d.placeholder(3)}, {d.placeholder(4)})"
        )
        self._exec(
            cur, sql, [file_name, entry.table, rk, res.outcome.value.lower()]
        )

    def stored_checksum(self, cur: Cursor, file_name: str) -> str | None:
        """Read the committed checksum for ``file_name``, or ``None`` if absent."""
        d = self.dialect
        self._exec(
            cur,
            f"SELECT checksum FROM sprout_checksum WHERE file_name = {d.placeholder(1)}",
            [file_name],
        )
        row = cur.fetchone()
        return None if row is None else row[0]

    def upsert_checksum(self, cur: Cursor, file_name: str, sum_: str) -> None:
        """Write (or update) the sprout_checksum row for a fully-applied file (§12)."""
        d = self.dialect
        self._exec(
            cur,
            f"SELECT 1 FROM sprout_checksum WHERE file_name = {d.placeholder(1)}",
            [file_name],
        )
        exists = cur.fetchone() is not None
        if exists:
            self._exec(
                cur,
                f"UPDATE sprout_checksum SET checksum = {d.placeholder(1)}, "
                f"applied_at = CURRENT_TIMESTAMP WHERE file_name = {d.placeholder(2)}",
                [sum_, file_name],
            )
        else:
            self._exec(
                cur,
                f"INSERT INTO sprout_checksum (file_name, checksum) "
                f"VALUES ({d.placeholder(1)}, {d.placeholder(2)})",
                [file_name, sum_],
            )

    def ensure_metadata(self, cur: Cursor) -> None:
        """Run the dialect's idempotent metadata DDL (``format.md`` §11)."""
        for ddl in self.dialect.metadata_ddl():
            try:
                cur.execute(ddl)
            except Exception as exc:  # noqa: BLE001 - surface as SeedApplyError
                raise SeedApplyError(f"sprout: create metadata tables: {exc}") from exc

    # ---- low-level bind container selection ----

    def _exec(self, cur: Cursor, sql: str, args: list[Any]) -> None:
        """Execute ``sql`` binding ``args`` in the dialect's params container.

        The container is chosen from the dialect's PEP 249 paramstyle. The named
        ``:pN`` style takes a **mapping** keyed ``p0``, ``p1``, ... matching the
        tokens ``placeholder`` renders. Every positional style takes a **sequence**:
        ``qmark`` (``?`` — SQLite), ``numeric`` (``$N``), and the positional
        percent forms ``format`` / ``pyformat`` (``%s`` — PyMySQL / psycopg). The
        engine renders ``%s`` positionally for Postgres and MySQL, so both bind a
        tuple in declaration order.
        """
        style = self.dialect.paramstyle()
        if style == "named":
            params: Sequence[Any] | dict[str, Any] = {
                f"p{i}": v for i, v in enumerate(args)
            }
        else:
            params = tuple(args)
        cur.execute(sql, params)

    # ---- result helpers ----

    def _outcome(
        self, entry: SeedEntry, identity: dict[str, Any], outcome: Outcome
    ) -> EntryResult:
        return EntryResult(table=entry.table, key=dict(identity), outcome=outcome)

    def _safe_identity(self, entry: SeedEntry) -> dict[str, Any]:
        """Best-effort identity for a FAILED entry's reporting (never used in SQL).

        Tolerates a missing key field so a missing-key failure still reports the
        partial identity.
        """
        if entry.action == Action.DELETE:
            return _lowercase_keys(entry.match)
        identity: dict[str, Any] = {}
        for k in entry.key_fields:
            identity[k.lower()] = entry.data.get(k)
        return identity


# Sentinel distinguishing "no row" from a stored NULL id in _find_column.
_ABSENT: Any = object()


def _detect_changes(
    existing: dict[str, Any], resolved: dict[str, Any]
) -> dict[str, Any]:
    """Resolved fields whose value differs from the existing row, in declaration order.

    Both maps are keyed by lowercased column names (§7), so the lookup lines up.
    """
    changes: dict[str, Any] = {}
    for field_name, new_val in resolved.items():
        old_val = existing.get(field_name)
        if not values_equal(old_val, new_val):
            changes[field_name] = new_val
    return changes


def _lowercase_keys(m: dict[str, Any]) -> dict[str, Any]:
    """Return a copy of ``m`` with all keys lowercased (``format.md`` §7)."""
    return {k.lower(): v for k, v in m.items()}

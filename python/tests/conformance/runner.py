"""The Python conformance runner — implements ``/conformance/RUNNER.md``.

Per case: get a clean target schema, optionally preload rows (direct SQL,
bypassing the engine), apply the seeds via the engine with the case's dialect,
diff the four surfaces (outcomes / tables / sprout_checksum / sprout_history)
against ``expected.yaml``, then re-apply asserting idempotency per the case's
``second_apply`` mode.

The surface-diff and comparator logic is **dialect- and connection-agnostic**:
every DB read goes through a PEP 249 cursor and every identifier through the
injected dialect's ``quote``. ``run_case`` is the SQLite entry point (fresh
in-memory DB per case); ``run_case_on`` is the shared core the live Postgres /
MySQL harnesses drive against a real, externally-reset connection.

The comparator follows RUNNER.md §4 exactly: decimals compared by numeric value
(reusing the engine's §6 ``as_decimal`` normalization), nulls explicit, ``$auto`` /
``$present`` / ``$absent`` sentinels, ``applied_at`` / history ``id`` never asserted.
psycopg and PyMySQL both return DECIMAL as ``Decimal`` and BIGINT identity as
``int`` — exactly the scan types ``as_decimal`` (Decimal pass-through) and the
``$auto`` distinctness check already accept, so the same comparator certifies all
three backends.
"""

from __future__ import annotations

import sqlite3
from decimal import Decimal, InvalidOperation
from pathlib import Path
from typing import Any, Protocol

import yaml

import sprout
from sprout.dialect import Dialect
from sprout.values import as_decimal

# /conformance relative to this file: python/tests/conformance/ -> repo root.
CONFORMANCE = Path(__file__).resolve().parents[3] / "conformance"
CASES_ROOT = CONFORMANCE / "cases"
SCHEMA_SQL = CONFORMANCE / "schema.sql"

_SENTINELS = {"$auto", "$present", "$absent"}


class _Conn(Protocol):
    """The PEP 249 connection surface the runner uses (caller-owned)."""

    def cursor(self) -> Any: ...
    def commit(self) -> None: ...
    def rollback(self) -> None: ...


def discover_cases() -> list[Path]:
    """All case directories under ``/conformance/cases``, sorted by name."""
    return sorted(p for p in CASES_ROOT.iterdir() if p.is_dir())


# ---- per-case driver ----


def run_case(case_dir: Path) -> None:
    """Drive one conformance case against a fresh in-memory SQLite DB.

    The SQLite entry point: builds the per-case fresh DB and delegates to the
    shared ``run_case_on`` core. Raises AssertionError on failure.
    """
    conn = _fresh_db()
    try:
        run_case_on(case_dir, conn, sprout.SQLiteDialect())
    finally:
        conn.close()


def run_case_on(case_dir: Path, conn: _Conn, dialect: Dialect) -> None:
    """Shared, dialect-/connection-agnostic case driver (RUNNER.md §3).

    The caller owns the connection and is responsible for resetting the target
    schema to a clean slate (fresh in-memory DB for SQLite; DROP + reload for the
    live Postgres / MySQL harnesses) before calling this.
    """
    expected = yaml.safe_load((case_dir / "expected.yaml").read_text(encoding="utf-8"))

    _preload(conn, dialect, expected.get("preload"))

    # 3.3 First apply.
    first = _apply(case_dir, conn, dialect)

    # 3.4 Diff the four surfaces.
    _assert_outcomes(first, expected.get("outcomes") or [])
    _assert_sprout_tables_exist(conn)
    _assert_tables(conn, dialect, expected.get("tables") or {})
    _assert_checksum(conn, expected.get("checksum") or [])
    _assert_history(conn, expected.get("history") or [])

    # Snapshot post-first-apply state for the idempotency assertion.
    tables_after = _snapshot_tables(conn, dialect, expected.get("tables") or {})
    checksum_after = _snapshot_meta(conn, "sprout_checksum")
    history_after = _snapshot_meta(conn, "sprout_history")

    # 3.5 Second apply (idempotency).
    mode = expected.get("second_apply") or "checksum"
    _second_apply(case_dir, conn, dialect, mode)

    # 3.5 No state change.
    assert _snapshot_tables(conn, dialect, expected.get("tables") or {}) == tables_after, (
        f"target tables changed after second apply (mode={mode})"
    )
    assert _snapshot_meta(conn, "sprout_checksum") == checksum_after, (
        "sprout_checksum changed after second apply"
    )
    assert _snapshot_meta(conn, "sprout_history") == history_after, (
        "sprout_history changed after second apply (new history rows?)"
    )


def _fresh_db() -> sqlite3.Connection:
    conn = sqlite3.connect(":memory:")
    # Default isolation_level ("" = deferred) keeps the connection non-autocommit,
    # matching the engine's documented PEP 249 precondition.
    conn.executescript(SCHEMA_SQL.read_text(encoding="utf-8"))
    conn.commit()
    return conn


def _apply(case_dir: Path, conn: _Conn, dialect: Dialect) -> sprout.ApplyResult:
    file_names, content = _read_seed_source(case_dir)
    return sprout.Sprout(dialect=dialect).apply_content(conn, file_names, content)


def _second_apply(case_dir: Path, conn: _Conn, dialect: Dialect, mode: str) -> None:
    file_names, content = _read_seed_source(case_dir)
    engine = sprout.Sprout(dialect=dialect)
    if mode == "entries":
        # Entry-level idempotency: bypass the checksum file-skip (force path). Every
        # entry must converge to SKIPPED.
        res = engine.apply_content(conn, file_names, content, force=True)
        for fr in res.files:
            for e in fr.entries:
                assert e.outcome == sprout.Outcome.SKIPPED, (
                    f"second apply (entries): entry {e.table} {e.key} must be "
                    f"SKIPPED, got {e.outcome}"
                )
        return
    # Default checksum mode: a committed file must be checksum-skipped.
    res = engine.apply_content(conn, file_names, content)
    for fr in res.files:
        assert fr.skipped or not fr.success, (
            f"second apply (checksum): file {fr.name} re-ran and succeeded; it "
            "should have been checksum-skipped"
        )


def _read_seed_source(case_dir: Path) -> tuple[list[str], dict[str, bytes]]:
    """Read seeds.list + every named seed file as raw bytes (for in-memory apply)."""
    from sprout.loader import read_manifest

    file_names = read_manifest((case_dir / "seeds.list").read_bytes())
    content = {fn: (case_dir / fn).read_bytes() for fn in file_names}
    return file_names, content


# ---- Surface 1: outcomes ----


def _assert_outcomes(result: sprout.ApplyResult, expected: list[dict[str, Any]]) -> None:
    actual: list[dict[str, Any]] = []
    for fr in result.files:
        for e in fr.entries:
            actual.append(
                {
                    "file": fr.name,
                    "table": e.table,
                    "key": _lowercase_str_map(e.key),
                    "outcome": e.outcome.value,
                }
            )
    exp = [
        {
            "file": str(e["file"]),
            "table": str(e["table"]),
            "key": _lowercase_str_map(e.get("key") or {}),
            "outcome": str(e["outcome"]),
        }
        for e in expected
    ]
    assert len(actual) == len(exp), (
        f"surface=outcomes: expected {len(exp)} entries, got {len(actual)}\n"
        f"  expected: {exp}\n  actual:   {actual}"
    )
    for i, (a, b) in enumerate(zip(exp, actual)):
        assert a == b, (
            f"surface=outcomes: entry {i} mismatch\n  expected: {a}\n  actual:   {b}"
        )


def _lowercase_str_map(m: dict[str, Any]) -> dict[str, str]:
    return {str(k).lower(): _scalar_str(v) for k, v in m.items()}


# ---- Surface 2: tables ----


def _assert_tables(
    conn: _Conn, dialect: Dialect, expected_tables: dict[str, Any]
) -> None:
    for table, rows in expected_tables.items():
        expected_rows = list(rows or [])
        db_rows = _read_table(conn, dialect, table)
        _match_rows(f"table={table}", expected_rows, db_rows)


def _match_rows(
    surface: str, expected_rows: list[dict[str, Any]], db_rows: list[dict[str, Any]]
) -> None:
    assert len(expected_rows) == len(db_rows), (
        f"{surface}: expected {len(expected_rows)} rows, got {len(db_rows)}\n"
        f"  expected: {expected_rows}\n  actual:   {db_rows}"
    )
    # Sort by the asserted columns whose expected values are concrete (not
    # sentinels), so an auto-increment id never drives DB-side ordering.
    sort_cols = _concrete_cols(expected_rows)
    exp = _sort_rows(expected_rows, sort_cols)
    act = _sort_rows(db_rows, sort_cols)

    for i, (erow, arow) in enumerate(zip(exp, act)):
        for col, exp_val in erow.items():
            act_val = _lookup_col(arow, col)
            assert _value_matches(exp_val, act_val, col, act), (
                f"{surface}: row {i} column {col!r} mismatch\n"
                f"  expected: {exp_val!r}\n  actual:   {act_val!r}\n"
                f"  exp row: {erow}\n  act row: {arow}"
            )


def _concrete_cols(rows: list[dict[str, Any]]) -> list[str]:
    cols: list[str] = []
    seen: set[str] = set()
    for r in rows:
        for k, v in r.items():
            if not _is_sentinel(v) and k not in seen:
                seen.add(k)
                cols.append(k)
    return sorted(cols)


def _sort_rows(rows: list[dict[str, Any]], cols: list[str]) -> list[dict[str, Any]]:
    def keyfn(row: dict[str, Any]) -> tuple[str, ...]:
        return tuple(_sort_string(_lookup_col(row, c)) for c in cols)

    return sorted(rows, key=keyfn)


def _sort_string(v: Any) -> str:
    if v is None:
        return " "
    if _is_sentinel(v):
        return "￿"
    d = _as_compare_decimal(v)
    if d is not None:
        return format(d.normalize(), "f")
    return _scalar_str(v)


# ---- Surface 3: checksum ----


def _assert_checksum(conn: _Conn, expected: list[dict[str, Any]]) -> None:
    rows = _query(conn, "SELECT file_name, checksum FROM sprout_checksum")
    by_name = {str(r["file_name"]): str(r["checksum"]) for r in rows}
    for e in expected:
        file_name = str(e["file_name"])
        want = str(e["checksum"])
        if want == "$absent":
            assert file_name not in by_name, (
                f"checksum surface: expected $absent for {file_name}, but a row "
                f"exists ({by_name.get(file_name)})"
            )
        elif want == "$present":
            assert file_name in by_name, (
                f"checksum surface: expected $present for {file_name}, but no row exists"
            )
            assert _is_lower_hex32(by_name[file_name]), (
                f"checksum surface: {file_name} checksum {by_name[file_name]!r} is "
                "not 32-char lowercase hex"
            )
        else:
            assert by_name.get(file_name) == want, (
                f"checksum surface: {file_name} expected {want!r}, got "
                f"{by_name.get(file_name)!r}"
            )


def _is_lower_hex32(s: str) -> bool:
    return len(s) == 32 and all(c in "0123456789abcdef" for c in s)


# ---- Surface 4: history ----


def _assert_history(conn: _Conn, expected: list[dict[str, Any]]) -> None:
    db_rows = _query(
        conn, "SELECT file_name, table_name, record_key, action FROM sprout_history"
    )
    exp = sorted(_hist_tuple(r) for r in expected)
    act = sorted(_hist_tuple(r) for r in db_rows)
    assert len(exp) == len(act), (
        f"surface=history: expected {len(exp)} rows, got {len(act)}\n"
        f"  expected: {exp}\n  actual:   {act}"
    )
    for i, (a, b) in enumerate(zip(exp, act)):
        assert a == b, (
            f"surface=history: row {i} mismatch\n  expected: {a}\n  actual:   {b}"
        )


def _hist_tuple(r: dict[str, Any]) -> tuple[str, str, str, str]:
    return (
        str(r["file_name"]),
        str(r["table_name"]),
        str(r["record_key"]),
        str(r["action"]),
    )


# ---- value comparison (RUNNER.md §4.2) ----


def _value_matches(
    expected: Any, actual: Any, col: str, act_rows: list[dict[str, Any]]
) -> bool:
    if expected == "$auto":
        return actual is not None and _auto_column_distinct(col, act_rows)
    if expected is None:
        return actual is None
    if actual is None:
        return False
    exp_num = _as_compare_decimal(expected)
    act_num = _as_compare_decimal(actual)
    if exp_num is not None and act_num is not None:
        return exp_num == act_num
    return _scalar_str(expected) == _scalar_str(actual)


def _auto_column_distinct(col: str, act_rows: list[dict[str, Any]]) -> bool:
    seen: set[str] = set()
    for r in act_rows:
        v = _lookup_col(r, col)
        if v is None:
            return False
        k = _scalar_str(v)
        if k in seen:
            return False
        seen.add(k)
    return True


def _as_compare_decimal(v: Any) -> Decimal | None:
    """Numeric comparison normal form for the comparator.

    Reuses the engine's §6 ``as_decimal`` for native numbers (psycopg/PyMySQL both
    return DECIMAL as ``Decimal``, which passes straight through); additionally
    parses numeric **strings** (the manifest writes decimals as quoted
    scale-preserving strings like ``"1300.00"`` to defeat YAML coercion, RUNNER.md
    §4.2).
    """
    if _is_sentinel(v):
        return None
    if isinstance(v, str):
        try:
            return Decimal(v.strip())
        except (InvalidOperation, ValueError):
            return None
    return as_decimal(v)


# ---- preload (RUNNER.md §3.2) ----


def _preload(conn: _Conn, dialect: Dialect, preload: Any) -> None:
    if not preload:
        return
    cur = conn.cursor()
    for table, rows in preload.items():
        for row in rows or []:
            cols = sorted(row.keys())
            col_sql = ", ".join(dialect.quote(c.lower()) for c in cols)
            ph_sql = ", ".join(
                dialect.placeholder(i + 1) for i in range(len(cols))
            )
            args: list[Any] = []
            for c in cols:
                v = row[c]
                # A decimal preload value is a quoted scale-preserving string; bind
                # the string verbatim so the column parses it into an exact number,
                # never a storage-accident float (RUNNER.md §3.2). A numeric string
                # gets NUMERIC affinity on sqlite3 and parses into DECIMAL exactly on
                # psycopg and PyMySQL — verified identical across all three. (sqlite3
                # cannot bind a Decimal directly, so the string is the portable form.)
                args.append(v)
            sql = (
                f"INSERT INTO {dialect.quote(table.lower())} ({col_sql}) "
                f"VALUES ({ph_sql})"
            )
            cur.execute(sql, tuple(args))
    conn.commit()


# ---- DB reads ----


def _read_table(conn: _Conn, dialect: Dialect, table: str) -> list[dict[str, Any]]:
    return _query(
        conn, f"SELECT * FROM {dialect.quote(table.lower())}", lower_cols=False
    )


def _query(conn: _Conn, sql: str, lower_cols: bool = True) -> list[dict[str, Any]]:
    cur = conn.cursor()
    cur.execute(sql)
    cols = [d[0].lower() if lower_cols else d[0] for d in cur.description]
    out = [dict(zip(cols, row)) for row in cur.fetchall()]
    cur.close()
    return out


def _assert_sprout_tables_exist(conn: _Conn) -> None:
    for tbl in ("sprout_checksum", "sprout_history"):
        cur = conn.cursor()
        try:
            cur.execute(f"SELECT 1 FROM {tbl}")
            cur.fetchall()
        except Exception as exc:  # noqa: BLE001 - any read failure => table absent
            raise AssertionError(
                f"metadata table {tbl} does not exist after apply: {exc}"
            ) from exc
        finally:
            cur.close()


# ---- idempotency snapshots ----


def _snapshot_tables(
    conn: _Conn, dialect: Dialect, expected_tables: dict[str, Any]
) -> dict[str, list[str]]:
    snap: dict[str, list[str]] = {}
    for table in expected_tables:
        rows: list[str] = []
        for r in _read_table(conn, dialect, table):
            parts = [
                f"{k.lower()}={_snapshot_value(r[k])}" for k in sorted(r.keys())
            ]
            rows.append("|".join(parts))
        snap[table] = sorted(rows)
    return snap


def _snapshot_meta(conn: _Conn, table: str) -> list[str]:
    cols = "checksum" if table == "sprout_checksum" else "table_name, record_key, action"
    rows: list[str] = []
    for r in _query(conn, f"SELECT file_name, {cols} FROM {table}"):
        parts = [f"{k}={_snapshot_value(r[k])}" for k in sorted(r.keys())]
        rows.append("|".join(parts))
    return sorted(rows)


def _snapshot_value(v: Any) -> str:
    if v is None:
        return " NULL"
    d = _as_compare_decimal(v)
    if d is not None:
        return format(d.normalize(), "f")
    return _scalar_str(v)


# ---- helpers ----


def _lookup_col(row: dict[str, Any], col: str) -> Any:
    if col in row:
        return row[col]
    for k, v in row.items():
        if k.lower() == col.lower():
            return v
    return None


def _is_sentinel(v: Any) -> bool:
    return isinstance(v, str) and v in _SENTINELS


def _scalar_str(v: Any) -> str:
    if v is None:
        return ""
    if isinstance(v, bool):
        return "true" if v else "false"
    return str(v)

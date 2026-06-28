"""Integration tests for apply() against an in-memory sqlite3 connection.

These exercise the caller-owns-the-connection contract directly, independent of
the conformance corpus: a missing manifest is a no-op, a FAILED entry rolls back
the file, and the dialect quoting is correct.
"""

from __future__ import annotations

import sqlite3

import pytest

import sprout
from sprout import SQLiteDialect


def _conn() -> sqlite3.Connection:
    conn = sqlite3.connect(":memory:")
    conn.executescript(
        """
        CREATE TABLE category (
            id INTEGER PRIMARY KEY AUTOINCREMENT,
            code TEXT UNIQUE NOT NULL,
            name TEXT NOT NULL,
            sort_order INTEGER DEFAULT 0
        );
        """
    )
    conn.commit()
    return conn


def test_dialect_quote_always_quotes_and_escapes() -> None:
    d = SQLiteDialect()
    assert d.quote("order") == '"order"'
    assert d.quote("category_id") == '"category_id"'
    assert d.quote('weird"name') == '"weird""name"'
    assert d.placeholder(3) == "?"
    assert d.paramstyle() == "qmark"
    assert d.name() == "sqlite"


def test_apply_missing_manifest_is_noop(tmp_path) -> None:
    conn = _conn()
    result = sprout.apply(conn, base_path=str(tmp_path))
    assert result.files == []


def test_apply_insert_then_idempotent_skip(tmp_path) -> None:
    (tmp_path / "seeds.list").write_text("V01.yaml\n")
    (tmp_path / "V01.yaml").write_text(
        "seed:\n  category:\n    - {key: code, data: {code: a, name: A}}\n"
    )
    conn = _conn()
    first = sprout.apply(conn, base_path=str(tmp_path))
    assert [e.outcome for fr in first.files for e in fr.entries] == [
        sprout.Outcome.INSERTED
    ]
    # Second apply: file checksum-skipped, no entries.
    second = sprout.apply(conn, base_path=str(tmp_path))
    assert second.files[0].skipped is True
    assert second.files[0].entries == []

    cur = conn.cursor()
    cur.execute("SELECT count(*) FROM category")
    assert cur.fetchone()[0] == 1


def test_failed_entry_rolls_back_file(tmp_path) -> None:
    # Second entry references a missing FK -> FAILED -> the whole file rolls back,
    # discarding the first entry's insert and writing no checksum.
    (tmp_path / "seeds.list").write_text("V01.yaml\n")
    (tmp_path / "V01.yaml").write_text(
        "seed:\n"
        "  category:\n"
        "    - {key: code, data: {code: a, name: A}}\n"
        "  product:\n"
        "    - key: code\n"
        "      data:\n"
        "        code: p1\n"
        "        name: P\n"
        "        category: {code: nope}\n"
    )
    conn = _conn()
    conn.executescript(
        "CREATE TABLE product (id INTEGER PRIMARY KEY AUTOINCREMENT, "
        "code TEXT, name TEXT, category_id INTEGER);"
    )
    conn.commit()
    result = sprout.apply(conn, base_path=str(tmp_path))
    fr = result.files[0]
    assert fr.success is False
    assert fr.entries[-1].outcome == sprout.Outcome.FAILED

    cur = conn.cursor()
    cur.execute("SELECT count(*) FROM category")
    assert cur.fetchone()[0] == 0  # first insert rolled back
    cur.execute("SELECT count(*) FROM sprout_checksum")
    assert cur.fetchone()[0] == 0  # checksum not written


def test_caller_owns_connection_not_closed(tmp_path) -> None:
    (tmp_path / "seeds.list").write_text("V01.yaml\n")
    (tmp_path / "V01.yaml").write_text(
        "seed:\n  category:\n    - {key: code, data: {code: a, name: A}}\n"
    )
    conn = _conn()
    sprout.apply(conn, base_path=str(tmp_path))
    # The connection is still usable — the engine never closed it.
    cur = conn.cursor()
    cur.execute("SELECT 1")
    assert cur.fetchone()[0] == 1
    conn.close()


def test_record_history_false_writes_no_history(tmp_path) -> None:
    (tmp_path / "seeds.list").write_text("V01.yaml\n")
    (tmp_path / "V01.yaml").write_text(
        "seed:\n  category:\n    - {key: code, data: {code: a, name: A}}\n"
    )
    conn = _conn()
    sprout.apply(conn, base_path=str(tmp_path), record_history=False)
    cur = conn.cursor()
    cur.execute("SELECT count(*) FROM sprout_history")
    assert cur.fetchone()[0] == 0


def test_dry_run_persists_nothing(tmp_path) -> None:
    (tmp_path / "seeds.list").write_text("V01.yaml\n")
    (tmp_path / "V01.yaml").write_text(
        "seed:\n  category:\n    - {key: code, data: {code: a, name: A}}\n"
    )
    conn = _conn()
    result = sprout.apply(conn, base_path=str(tmp_path), dry_run=True)
    assert [e.outcome for fr in result.files for e in fr.entries] == [
        sprout.Outcome.INSERTED
    ]
    cur = conn.cursor()
    cur.execute("SELECT count(*) FROM category")
    assert cur.fetchone()[0] == 0  # rolled back


@pytest.mark.parametrize("style", ["named", "pyformat"])
def test_paramstyle_container_selection(style: str, tmp_path) -> None:
    # A custom dialect using a named paramstyle drives the engine to pass a mapping.
    # sqlite3 supports the named (":pN") paramstyle, so this round-trips end to end.
    class NamedDialect:
        def name(self) -> str:
            return "named-sqlite"

        def quote(self, identifier: str) -> str:
            return '"' + identifier.replace('"', '""') + '"'

        def placeholder(self, index: int) -> str:
            return f":p{index - 1}"

        def paramstyle(self) -> str:
            return "named"

        def metadata_ddl(self) -> list[str]:
            return SQLiteDialect().metadata_ddl()

    (tmp_path / "seeds.list").write_text("V01.yaml\n")
    (tmp_path / "V01.yaml").write_text(
        "seed:\n  category:\n    - {key: code, data: {code: a, name: A}}\n"
    )
    conn = _conn()
    result = sprout.apply(conn, base_path=str(tmp_path), dialect=NamedDialect())
    assert result.files[0].success is True
    cur = conn.cursor()
    cur.execute("SELECT name FROM category WHERE code = 'a'")
    assert cur.fetchone()[0] == "A"

"""The dialect seam (``spec/dialect-seam.md``).

The seam isolates the small set of SQL fragments that vary by database engine so
the portable engine never spells dialect-specific SQL. The Python port adds one
member beyond the Java/Go four-operation surface — ``paramstyle()`` — because
unlike JDBC's uniform ``?``, PEP 249 drivers disagree on the placeholder token
*and* on the params container (sequence vs mapping). ``SQLiteDialect`` ships qmark.

NOTE (cross-spec coordination): the additive ``paramstyle()`` member is flagged to
``dialect-seam``'s owner so the seam stays consistent across the Go/Rust ports
(they hit the same wire-protocol fork via pgx/sqlx). It is an explicit, declared
addition, not a silent local divergence.
"""

from __future__ import annotations

from typing import Protocol, runtime_checkable

# The exact SQLite reference DDL from spec/dialect-seam.md §6.4. The
# sprout_history.id column MUST be INTEGER (not BIGINT) for AUTOINCREMENT to attach
# in SQLite — a port that "modernizes" this to BIGINT silently disables
# auto-increment and is non-conforming.
_SQLITE_CHECKSUM_DDL = """CREATE TABLE IF NOT EXISTS sprout_checksum (
    file_name TEXT PRIMARY KEY,
    checksum TEXT NOT NULL,
    applied_at TEXT DEFAULT CURRENT_TIMESTAMP
)"""

_SQLITE_HISTORY_DDL = """CREATE TABLE IF NOT EXISTS sprout_history (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    file_name TEXT NOT NULL,
    table_name TEXT NOT NULL,
    record_key TEXT NOT NULL,
    action TEXT NOT NULL,
    applied_at TEXT DEFAULT CURRENT_TIMESTAMP
)"""


@runtime_checkable
class Dialect(Protocol):
    """Database-engine-specific SQL behavior supplied to the engine.

    Five operations, matching ``spec/dialect-seam.md`` §4 plus the Python-specific
    additive ``paramstyle()`` member (§4.4 / port design note).
    """

    def name(self) -> str:
        """A stable, lowercase dialect identifier (e.g. ``"sqlite"``)."""
        ...

    def quote(self, identifier: str) -> str:
        """Always-quote one identifier with the dialect quote char + escaping."""
        ...

    def placeholder(self, index: int) -> str:
        """Render the bind token for the 1-based ``index``-th parameter."""
        ...

    def paramstyle(self) -> str:
        """The PEP 249 paramstyle (``"qmark" | "format" | "pyformat" | ...``).

        Governs the params *container*: qmark/format/numeric take a sequence;
        named/pyformat take a mapping. The engine reads this to decide whether to
        pass a tuple or a dict to ``cursor.execute``.
        """
        ...

    def metadata_ddl(self) -> list[str]:
        """Ordered, idempotent CREATE statements: sprout_checksum then sprout_history."""
        ...


class SQLiteDialect:
    """The conformance reference dialect. Emits SQL exactly per dialect-seam §6."""

    def name(self) -> str:
        return "sqlite"

    def quote(self, identifier: str) -> str:
        # ANSI double-quote, doubling any embedded quote (dialect-seam §6.2).
        return '"' + identifier.replace('"', '""') + '"'

    def placeholder(self, index: int) -> str:
        # SQLite uses positional-anonymous "?"; the index is ignored.
        return "?"

    def paramstyle(self) -> str:
        return "qmark"

    def metadata_ddl(self) -> list[str]:
        return [_SQLITE_CHECKSUM_DDL, _SQLITE_HISTORY_DDL]


# Postgres metadata DDL (dialect-seam §7.1 + go/dialect_pg_mysql.go). The same two
# logical tables as SQLite, Postgres-spelled: BIGINT GENERATED ALWAYS AS IDENTITY
# for sprout_history.id (the standard-SQL counterpart of SQLite's INTEGER PRIMARY
# KEY AUTOINCREMENT), TIMESTAMPTZ DEFAULT now() for applied_at, VARCHAR(1024) for
# record_key.
_POSTGRES_CHECKSUM_DDL = """CREATE TABLE IF NOT EXISTS sprout_checksum (
    file_name VARCHAR(255) PRIMARY KEY,
    checksum VARCHAR(32) NOT NULL,
    applied_at TIMESTAMPTZ DEFAULT now()
)"""

_POSTGRES_HISTORY_DDL = """CREATE TABLE IF NOT EXISTS sprout_history (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    file_name VARCHAR(255) NOT NULL,
    table_name VARCHAR(255) NOT NULL,
    record_key VARCHAR(1024) NOT NULL,
    action VARCHAR(32) NOT NULL,
    applied_at TIMESTAMPTZ DEFAULT now()
)"""

# MySQL metadata DDL (dialect-seam §7.2 + go/dialect_pg_mysql.go). BIGINT
# AUTO_INCREMENT for sprout_history.id, DATETIME DEFAULT CURRENT_TIMESTAMP for
# applied_at (DATETIME avoids the bare-TIMESTAMP implicit ON UPDATE trap),
# VARCHAR(1024) for record_key (opaque canonical-JSON text, NOT a JSON column).
_MYSQL_CHECKSUM_DDL = """CREATE TABLE IF NOT EXISTS sprout_checksum (
    file_name VARCHAR(255) PRIMARY KEY,
    checksum VARCHAR(32) NOT NULL,
    applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
)"""

_MYSQL_HISTORY_DDL = """CREATE TABLE IF NOT EXISTS sprout_history (
    id BIGINT AUTO_INCREMENT PRIMARY KEY,
    file_name VARCHAR(255) NOT NULL,
    table_name VARCHAR(255) NOT NULL,
    record_key VARCHAR(1024) NOT NULL,
    action VARCHAR(32) NOT NULL,
    applied_at DATETIME DEFAULT CURRENT_TIMESTAMP
)"""


class PostgresDialect:
    """The PostgreSQL realization of the seam (dialect-seam §7.1).

    Additive implementation of the same five-operation surface SQLiteDialect
    satisfies — no interface change. Quoting is ANSI double-quote with ``""``
    doubling, identical to SQLite. Binds render as ``%s`` and ``paramstyle()``
    reports ``pyformat``: psycopg accepts ``%s`` positionally and binds a sequence
    in declaration order (the engine never switches on the style — it walks its
    params and calls ``placeholder(i)``).
    """

    def name(self) -> str:
        return "postgres"

    def quote(self, identifier: str) -> str:
        return '"' + identifier.replace('"', '""') + '"'

    def placeholder(self, index: int) -> str:
        # psycopg uses the percent form; the index is implicit in arg order.
        return "%s"

    def paramstyle(self) -> str:
        return "pyformat"

    def metadata_ddl(self) -> list[str]:
        return [_POSTGRES_CHECKSUM_DDL, _POSTGRES_HISTORY_DDL]


class MySqlDialect:
    """The MySQL realization of the seam (dialect-seam §7.2).

    The only target dialect needing a non-``"`` quote character — backtick with
    backtick-doubling — exactly the divergence ``quote(id)`` isolates. Binds render
    as ``%s`` and ``paramstyle()`` reports ``format``: PyMySQL accepts ``%s``
    positionally and binds a sequence in declaration order.
    """

    def name(self) -> str:
        return "mysql"

    def quote(self, identifier: str) -> str:
        return "`" + identifier.replace("`", "``") + "`"

    def placeholder(self, index: int) -> str:
        return "%s"

    def paramstyle(self) -> str:
        return "format"

    def metadata_ddl(self) -> list[str]:
        return [_MYSQL_CHECKSUM_DDL, _MYSQL_HISTORY_DDL]

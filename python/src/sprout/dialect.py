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

"""Sprout — a YAML database-seeding engine over a caller-owned PEP 249 connection.

Call ``sprout.apply(connection)`` at application startup to apply discovered seed
files against the application's own DB-API 2.0 connection. The engine implements
the corrected ``format.md`` semantics — value-based numeric equality (§6),
lowercase-both-sides case-folding (§7), canonical-JSON ``record_key`` (§11),
LF-normalized checksum (§12), and always-quote identifiers (§14) — and is certified
against the shared ``/conformance`` corpus.
"""

from __future__ import annotations

from .api import Sprout, apply
from .dialect import Dialect, MySqlDialect, PostgresDialect, SQLiteDialect
from .errors import SeedApplyError, SeedLoadError, SproutError
from .results import ApplyResult, EntryResult, FileResult, Outcome

__all__ = [
    "apply",
    "Sprout",
    "ApplyResult",
    "FileResult",
    "EntryResult",
    "Outcome",
    "Dialect",
    "SQLiteDialect",
    "PostgresDialect",
    "MySqlDialect",
    "SproutError",
    "SeedLoadError",
    "SeedApplyError",
]

__version__ = "0.1.0"

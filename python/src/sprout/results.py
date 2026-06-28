"""Result types returned by ``apply`` — mirror Java's FileResult/EntryResult."""

from __future__ import annotations

import enum
from dataclasses import dataclass, field
from typing import Any


class Outcome(enum.Enum):
    """The result of executing one entry (``format.md`` §5.1)."""

    INSERTED = "INSERTED"
    UPDATED = "UPDATED"
    DELETED = "DELETED"
    SKIPPED = "SKIPPED"
    FAILED = "FAILED"


@dataclass(frozen=True)
class EntryResult:
    """One entry's outcome.

    ``key`` is the identity map with case-folded keys in declaration order
    (CPython dicts preserve insertion order, so ``key`` doubles as the record_key
    source — no separate key-order field is needed, unlike Go/Java).
    """

    table: str
    key: dict[str, Any]
    outcome: Outcome
    error: str | None = None


@dataclass(frozen=True)
class FileResult:
    """One seed file's apply report."""

    name: str
    success: bool
    skipped: bool = False  # True when the whole file was checksum-skipped (§12)
    entries: list[EntryResult] = field(default_factory=list)


@dataclass(frozen=True)
class ApplyResult:
    """The per-file apply report, in apply order."""

    files: list[FileResult] = field(default_factory=list)

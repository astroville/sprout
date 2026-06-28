"""Exception hierarchy for the Sprout engine.

Mirrors the Java/Go reference split between *load-time* hard errors (raised before
any DB write aborts the whole load) and *apply-time* errors. Per-entry failures
are **not** exceptions: they become ``Outcome.FAILED`` and trigger a file
rollback (``format.md`` §5/§10).
"""

from __future__ import annotations


class SproutError(Exception):
    """Base class for every error Sprout raises."""


class SeedLoadError(SproutError):
    """A load-time hard error that aborts the entire load before execution.

    Raised for: an unknown ``action`` string, a bad ``key`` type, a ``dependsOn``
    cycle, a missing ``dependsOn`` target, or a structurally invalid seed file
    (``format.md`` §3, §4, §13).
    """


class SeedApplyError(SproutError):
    """An infrastructure error surfaced out of ``apply`` after rollback.

    Used only where a driver error escapes the per-entry handling (e.g. a failure
    writing the checksum or history row, or creating the metadata tables). Ordinary
    per-entry failures do **not** raise this — they become ``Outcome.FAILED``.
    """

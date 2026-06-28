"""Live Postgres conformance harness — the SAME 18 cases under
``/conformance/cases`` against a REAL local Postgres, reusing the dialect-agnostic
runner core (``run_case_on``) and the SQLite harness's comparator.

Guarded: if ``SPROUT_PG_DSN`` (or the default local ``_python`` DSN) is not
reachable the suite SKIPS with a clear message. In an environment with a live
Postgres it runs and MUST pass 18/18 on first and second apply, identical to the
SQLite result.

Per case: get a clean schema in the shared DB (DROP the case tables +
sprout_checksum + sprout_history, then load ``schema.postgres.sql``), apply the
seeds via the engine with ``PostgresDialect`` over a psycopg connection, diff the
four surfaces against the SAME dialect-agnostic ``expected.yaml``, then assert
second-apply idempotency.

Scan types: psycopg returns ``NUMERIC(10,2)`` as ``decimal.Decimal`` and the
``BIGINT GENERATED ALWAYS AS IDENTITY`` id as ``int``. The runner's §6 comparator
(``as_decimal`` pass-through for Decimal, ``$auto`` distinctness for the int id)
already accepts both, so the shared comparator certifies Postgres unchanged. The
driver-probe test below pins those scan types so a future psycopg change that
breaks case 13 or the ``$auto`` id check fails loudly.

The connection is opened **non-autocommit** (psycopg's default) so the engine owns
each file's transaction boundary (``format.md`` §10). The per-case schema reset is
done on a separate autocommit connection and committed before the engine runs, so
a later per-file rollback cannot drop the freshly-loaded schema.
"""

from __future__ import annotations

import os
from pathlib import Path

import pytest

import sprout

from .runner import CONFORMANCE, discover_cases, run_case_on

psycopg = pytest.importorskip("psycopg", reason="psycopg not installed")

DEFAULT_PG_DSN = "postgresql://bwheeler@localhost:5432/sprout_conformance_python"
SCHEMA_POSTGRES = CONFORMANCE / "schema.postgres.sql"

# User (target) tables from schema.postgres.sql plus the two engine-created
# metadata tables. Dropped before each case for a clean per-case slate (Postgres
# cannot use SQLite's :memory: fresh-DB trick). Children before parents so the FK
# from product -> category drops cleanly even without CASCADE.
_PG_DROP_ORDER = [
    "sprout_history",
    "sprout_checksum",
    '"order"',
    "membership",
    "account",
    "product",
    "category",
]


def _pg_dsn() -> str:
    return os.environ.get("SPROUT_PG_DSN", DEFAULT_PG_DSN)


def _reachable() -> bool:
    try:
        with psycopg.connect(_pg_dsn(), connect_timeout=3) as conn:
            conn.execute("SELECT 1")
        return True
    except Exception:  # noqa: BLE001 - any connection failure => skip cleanly
        return False


pytestmark = pytest.mark.skipif(
    not _reachable(),
    reason=f"Postgres not reachable at {_pg_dsn()} (set SPROUT_PG_DSN); skipping live conformance",
)

_CASES = discover_cases()


def _reset_schema() -> None:
    """DROP the case + metadata tables and reload schema.postgres.sql, committed.

    Runs on a short-lived autocommit connection so the clean schema is durable
    before the engine (on its own non-autocommit connection) begins applying.
    """
    schema_sql = SCHEMA_POSTGRES.read_text(encoding="utf-8")
    with psycopg.connect(_pg_dsn(), autocommit=True) as conn:
        with conn.cursor() as cur:
            for tbl in _PG_DROP_ORDER:
                cur.execute(f"DROP TABLE IF EXISTS {tbl} CASCADE")
            cur.execute(schema_sql)


@pytest.mark.parametrize("case_dir", _CASES, ids=[p.name for p in _CASES])
def test_conformance_postgres(case_dir: Path) -> None:
    _reset_schema()
    # Non-autocommit connection: the engine owns each file's transaction (§10).
    conn = psycopg.connect(_pg_dsn(), autocommit=False)
    try:
        run_case_on(case_dir, conn, sprout.PostgresDialect())
    finally:
        conn.close()


def test_postgres_driver_probe() -> None:
    """Pin the psycopg scan types the §6 comparator depends on (RUNNER.md validation).

    DECIMAL(10,2) -> Decimal, BIGINT -> int. A future psycopg change that returns
    either as an unexpected type would silently break case 13 or the ``$auto`` id
    presence path; this probe makes it fail loudly.
    """
    from decimal import Decimal

    from .runner import _as_compare_decimal, _value_matches

    with psycopg.connect(_pg_dsn(), autocommit=True) as conn:
        with conn.cursor() as cur:
            cur.execute("SELECT CAST('1300.00' AS DECIMAL(10,2)), CAST(42 AS BIGINT)")
            num, ident = cur.fetchone()

    assert isinstance(num, Decimal), f"psycopg NUMERIC scanned as {type(num)!r}, want Decimal"
    assert isinstance(ident, int), f"psycopg BIGINT scanned as {type(ident)!r}, want int"
    # §6 value-equality with the manifest forms.
    for form in ("1300.00", "1300", "1.3e3"):
        assert _value_matches(form, num, "price", []), (
            f"§6 numeric equality broken: valueMatches({form!r}, {num!r}) is False"
        )
    assert _as_compare_decimal(num) == Decimal("1300")

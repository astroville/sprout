"""Live MySQL conformance harness — the SAME 18 cases under
``/conformance/cases`` against a REAL local MySQL, reusing the dialect-agnostic
runner core (``run_case_on``) and the SQLite harness's comparator.

Guarded: if the local MySQL (or ``SPROUT_MYSQL_DSN``) is not reachable the suite
SKIPS with a clear message. In an environment with a live MySQL it runs and MUST
pass 18/18 on first and second apply, identical to the SQLite result.

Per case: get a clean schema in the shared DB (DROP the case tables +
sprout_checksum + sprout_history with FK checks disabled during the drop, then
load ``schema.mysql.sql`` statement-by-statement), apply the seeds via the engine
with ``MySqlDialect`` over a PyMySQL connection, diff the four surfaces against the
SAME dialect-agnostic ``expected.yaml``, then assert second-apply idempotency.

Scan types: PyMySQL returns ``DECIMAL(10,2)`` as ``decimal.Decimal`` and the
``BIGINT AUTO_INCREMENT`` id as ``int`` — the exact types the runner's §6
comparator already accepts, so the shared comparator certifies MySQL unchanged.
The driver-probe test below pins those scan types.

The connection is opened **non-autocommit** so the engine owns each file's
transaction boundary (``format.md`` §10). The per-case schema reset is committed
on a separate connection before the engine runs.
"""

from __future__ import annotations

import os
from pathlib import Path

import pytest

import sprout

from .runner import CONFORMANCE, discover_cases, run_case_on

pymysql = pytest.importorskip("pymysql", reason="PyMySQL not installed")

SCHEMA_MYSQL = CONFORMANCE / "schema.mysql.sql"

# Connection params. SPROUT_MYSQL_DSN overrides the default local _python DB; it is
# parsed as a URL (mysql://user[:pass]@host[:port]/db) when present.
_DEFAULT = {
    "host": "127.0.0.1",
    "port": 3306,
    "user": "root",
    "password": "",
    "database": "sprout_conformance_python",
}

# User (target) tables from schema.mysql.sql plus the two engine-created metadata
# tables. Dropped before each case (FK checks disabled during the drop so order is
# irrelevant). The reserved-word table `order` is backtick-quoted.
_MYSQL_DROP = [
    "sprout_history",
    "sprout_checksum",
    "`order`",
    "membership",
    "account",
    "product",
    "category",
]


def _conn_params() -> dict[str, object]:
    dsn = os.environ.get("SPROUT_MYSQL_DSN")
    if not dsn:
        return dict(_DEFAULT)
    from urllib.parse import urlparse

    u = urlparse(dsn)
    return {
        "host": u.hostname or _DEFAULT["host"],
        "port": u.port or _DEFAULT["port"],
        "user": u.username or _DEFAULT["user"],
        "password": u.password or "",
        "database": (u.path or "/").lstrip("/") or _DEFAULT["database"],
    }


def _connect(*, autocommit: bool) -> object:
    return pymysql.connect(connect_timeout=3, autocommit=autocommit, **_conn_params())


def _reachable() -> bool:
    try:
        conn = _connect(autocommit=True)
        with conn.cursor() as cur:
            cur.execute("SELECT 1")
            cur.fetchall()
        conn.close()
        return True
    except Exception:  # noqa: BLE001 - any connection failure => skip cleanly
        return False


pytestmark = pytest.mark.skipif(
    not _reachable(),
    reason="MySQL not reachable (set SPROUT_MYSQL_DSN); skipping live conformance",
)

_CASES = discover_cases()


def _split_statements(sql: str) -> list[str]:
    """Split the DDL script into individual CREATE statements for PyMySQL.

    PyMySQL executes one statement per ``execute``. Strip ``--`` line comments
    first (the schema variant's prose contains ``;`` and would otherwise split
    mid-comment), then split on the statement terminator. No statement body in the
    schema variant contains a ``;``, so a split on ``;`` of the comment-stripped
    text yields exactly the CREATE statements.
    """
    lines = [
        line for line in sql.splitlines() if not line.lstrip().startswith("--")
    ]
    body = "\n".join(lines)
    return [s.strip() for s in body.split(";") if s.strip()]


def _reset_schema() -> None:
    """DROP the case + metadata tables (FK checks off) and reload schema.mysql.sql.

    Committed (autocommit connection) before the engine begins so a later per-file
    rollback cannot drop the freshly-loaded schema.
    """
    statements = _split_statements(SCHEMA_MYSQL.read_text(encoding="utf-8"))
    conn = _connect(autocommit=True)
    try:
        with conn.cursor() as cur:
            cur.execute("SET FOREIGN_KEY_CHECKS = 0")
            for tbl in _MYSQL_DROP:
                cur.execute(f"DROP TABLE IF EXISTS {tbl}")
            cur.execute("SET FOREIGN_KEY_CHECKS = 1")
            for stmt in statements:
                cur.execute(stmt)
    finally:
        conn.close()


@pytest.mark.parametrize("case_dir", _CASES, ids=[p.name for p in _CASES])
def test_conformance_mysql(case_dir: Path) -> None:
    _reset_schema()
    # Non-autocommit: the engine owns each file's transaction (§10). InnoDB gives
    # the transactional DML the engine's per-file commit/rollback relies on.
    conn = _connect(autocommit=False)
    try:
        run_case_on(case_dir, conn, sprout.MySqlDialect())
    finally:
        conn.close()


def test_mysql_driver_probe() -> None:
    """Pin the PyMySQL scan types the §6 comparator depends on (RUNNER.md validation).

    DECIMAL(10,2) -> Decimal, BIGINT -> int. A future PyMySQL change returning
    either as an unexpected type would silently break case 13 or the ``$auto`` id
    presence path; this probe makes it fail loudly.
    """
    from decimal import Decimal

    from .runner import _as_compare_decimal, _value_matches

    conn = _connect(autocommit=True)
    try:
        with conn.cursor() as cur:
            cur.execute("SELECT CAST('1300.00' AS DECIMAL(10,2)), CAST(42 AS SIGNED)")
            num, ident = cur.fetchone()
    finally:
        conn.close()

    assert isinstance(num, Decimal), f"PyMySQL DECIMAL scanned as {type(num)!r}, want Decimal"
    assert isinstance(ident, int), f"PyMySQL SIGNED scanned as {type(ident)!r}, want int"
    for form in ("1300.00", "1300", "1.3e3"):
        assert _value_matches(form, num, "price", []), (
            f"§6 numeric equality broken: valueMatches({form!r}, {num!r}) is False"
        )
    assert _as_compare_decimal(num) == Decimal("1300")

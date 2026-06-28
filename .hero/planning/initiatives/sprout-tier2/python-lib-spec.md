---
title: "Python port — design-only spec"
slug: python-lib-spec
type: feature
status: done
size: medium
parent: sprout-tier2
depends-on: [spec-format-doc, seed-json-schema, conformance-suite]
tags: [python, design-only, port-spec]
---
# Python port — design-only spec

> **DESIGN-ONLY — delivery deferred (Tier 2).** This document is a *spec for a
> future Python port of Sprout*, not an implementation. The deliverable of *this*
> spec is the spec itself: a design concrete enough that a later `/design` →
> `/deliver` pass can build the Python library without re-deciding any design
> question. No Python package is produced here. Its purpose in the `sprout-tier2`
> initiative is to prove the porting harness is portable to a third language
> family (Python, after Java/Go/Rust establish the pattern) **before** committing
> implementation budget.

## Summary

Sprout is a YAML database-seeding engine whose **behavior** — not its Java code —
is the product (`spec-format-doc` authored `/spec/format.md`, the single
normative spec every engine implements). This spec designs the **Python port**:
an in-process library, distributed on PyPI, that an application calls **at
startup** to apply its seed files against the application's **own database
connection**.

The Python port mirrors Java's caller-owns-the-connection contract: it exposes an
`apply(connection)` entry point that accepts the application's existing **DB-API
2.0 (PEP 249)** connection and runs inside the app's process, joining the app's
transaction lifecycle. It never opens its own connection, never imports a
specific driver, and works against any PEP 249-conforming driver — stdlib
`sqlite3`, `psycopg` (Postgres), `mysqlclient`/`PyMySQL`. The one place driver
variance leaks into SQL — the bind **paramstyle** (qmark `?` vs pyformat
`%(name)s`) — is absorbed by the existing **dialect seam** (`dialect-seam`),
extended with the paramstyle the engine already needs.

Python is *unusually well-positioned* for the corrected semantics: `format.md`
§6's value-based numeric equality maps directly onto `decimal.Decimal` (`1300` ==
`1300.00` == `1.3e3`), `hashlib.md5` over LF-normalized bytes realizes §12's
checksum, and `json.dumps` with insertion-ordered dicts realizes §11's canonical
`record_key`. The single biggest port hazard is **not** numeric equality — it is
the **paramstyle mismatch**, because unlike Java's uniform JDBC `?`, Python
drivers disagree on the placeholder token, and a port that hardcodes `?` will
silently break on `psycopg`.

## Goals

- **Mirror Java's API contract.** A single `apply(connection)` entry point over a
  caller-owned PEP 249 connection, run in-process at app startup, joining the
  caller's transaction — never opening its own connection.
- **Implement the corrected `format.md` semantics**, not Java's bugs: value-based
  numeric equality (§6), lowercase-both-sides case-folding (§7), canonical-JSON
  `record_key` (§11), LF-normalized checksum (§12), always-quote identifiers
  (§14). Realize each idiomatically in Python types.
- **Abstract paramstyle** so the same engine code runs against qmark drivers
  (`sqlite3`, `mysqlclient`) and pyformat/native drivers (`psycopg`), routed
  through the dialect seam's `placeholder()` operation.
- **Pin the YAML and validation libraries** with rationale (PyYAML vs ruamel;
  optional `jsonschema` pre-validation against `/spec/seed-file.schema.json`).
- **Specify PyPI packaging**: distribution name, `pyproject.toml`, supported
  Python versions, type hints + mypy, and a minimal dependency surface.
- **Define the Python conformance runner** that consumes `/conformance` (load
  `schema.sql` into in-memory `sqlite3`, apply, four-surface diff, second-apply
  idempotency) — the proof of correctness.
- **Be deliverable cold.** A later `/deliver python-lib-spec` (after promoting this
  flat stub to a folder spec) can implement the library from this document alone.

## Non-goals

See **Boundaries**. In brief: not writing Python code now; not implementing
Postgres/MySQL dialects (SQLite only, mirroring `conformance-suite`); not an
async API; not a CLI; not re-deriving any `format.md` behavior.

## Approach

### Layering — mirror the Java module shape

The Java engine separates **loading** (`SeedLoader`: discovery, checksum, parse,
topo-sort) from **execution** (`SeedExecutor`: FK resolution, change detection,
DML, transaction) behind a thin **entry point** (`Sprout`). The Python port keeps
the same three seams so the port maps 1:1 onto `format.md` sections and onto the
Java reference during review:

```
sprout/
  __init__.py        # public surface: apply(), Sprout, Outcome, exceptions
  api.py             # apply(connection, ...) entry point + Sprout class
  loader.py          # discovery (seeds.list), checksum, YAML parse, topo-sort   (§3, §12, §13)
  executor.py        # FK resolution, change detection, DML, per-file transaction (§5–§10)
  values.py          # value-equality + normalization (Decimal/int/float/str/None) (§6, §7)
  records.py         # canonical-JSON record_key serialization                    (§11)
  dialect.py         # Dialect protocol + SQLiteDialect (quote/placeholder/DDL/name)
  schema.py          # optional jsonschema pre-validation gate
  errors.py          # SproutError hierarchy
```

This is the recommended internal shape, not a hard requirement of delivery; the
acceptance criteria are behavioral. A `src/` layout (`src/sprout/…`) is the
packaging recommendation (see Packaging).

### Caller owns the connection and the transaction

The defining contract: **the engine receives a live connection and must not open
its own.** This mirrors Java's `Sprout.apply(Connection)`. Consequences for
Python:

- The signature is `apply(connection, *, base_path=..., record_history=True,
  validate=False, force=False)`. `connection` is any PEP 249 `Connection`.
- The engine derives a `cursor()` from the passed connection for every statement;
  it never calls `sqlite3.connect()` / `psycopg.connect()` itself.
- **Transaction handling mirrors `format.md` §10 exactly.** Each seed *file* runs
  as one transaction. The engine must restore the caller's original transaction
  mode afterward. PEP 249's transaction model is the seam here (see "Transaction
  & autocommit" below) — Java toggles `setAutoCommit`; Python has no single
  uniform autocommit API across drivers, so the engine commits/rolls back via the
  `connection.commit()` / `connection.rollback()` methods PEP 249 guarantees, and
  documents the autocommit precondition.

### Corrected semantics, realized in Python types

Every one of the five `format.md` corrections is *easier* in Python than the
Java backport, because Python's stdlib types match the corrected rule:

| `format.md` correction | Python realization |
|---|---|
| §6 value-based numeric equality | `decimal.Decimal` for the comparison normal form; `Decimal("1300") == Decimal("1300.00")` is `True` (unlike `BigDecimal.equals`, **like** `BigDecimal.compareTo`) |
| §7 lowercase-both-sides case-folding | `str.lower()` on existing-column keys **and** resolved-data keys (incl. synthesized `<field>_id`) |
| §11 canonical-JSON `record_key` | `json.dumps(identity, separators=(",", ":"), ensure_ascii=False)` over an insertion-ordered `dict` |
| §12 LF-normalized checksum | `hashlib.md5(lf_normalized_bytes).hexdigest()` |
| §14 always-quote identifiers | `dialect.quote(id)` — double-quote + doubling escape, no reserved-word list |

The detailed rules are in the sections below.

## API design — the `apply` entry point

### Public surface

```python
# sprout/__init__.py  (sketch — design intent, not delivered code)
from .api import apply, Sprout, ApplyResult, FileResult, Outcome
from .dialect import Dialect, SQLiteDialect
from .errors import SproutError, SeedLoadError, SeedApplyError

__all__ = [
    "apply", "Sprout",
    "ApplyResult", "FileResult", "Outcome",
    "Dialect", "SQLiteDialect",
    "SproutError", "SeedLoadError", "SeedApplyError",
]
```

### `apply()` signature sketch

```python
def apply(
    connection: Connection,            # PEP 249 — caller-owned, NOT opened by Sprout
    *,
    base_path: str | Path = "db/seed",
    dialect: Dialect | None = None,    # default: SQLiteDialect()
    record_history: bool = True,
    validate: bool = False,            # JSON-Schema pre-validation gate (off by default)
    force: bool = False,               # bypass checksum skip (re-run all entries)
) -> ApplyResult:
    """Apply all discovered seed files against the caller's connection.

    Mirrors Java's Sprout.apply(Connection). The connection is owned by the
    caller: Sprout runs each seed file in one transaction (commit on success,
    rollback on first FAILED entry, format.md §10) and restores the caller's
    original transaction mode on return. Sprout never opens its own connection.
    """
```

`Connection` is typed via a structural `Protocol` (PEP 544) capturing the PEP 249
surface the engine uses (`cursor()`, `commit()`, `rollback()`), so mypy checks the
boundary without importing any concrete driver:

```python
# sprout/api.py
from typing import Protocol, Any, Sequence

class Cursor(Protocol):
    def execute(self, sql: str, params: Sequence[Any] | dict[str, Any] = ..., /) -> Any: ...
    def fetchone(self) -> Any: ...
    def fetchall(self) -> list[Any]: ...
    @property
    def description(self) -> Any: ...
    def close(self) -> None: ...

class Connection(Protocol):
    def cursor(self) -> Cursor: ...
    def commit(self) -> None: ...
    def rollback(self) -> None: ...
```

### Result types

Mirror Java's `FileResult` / `EntryResult` so the conformance runner can read
outcomes directly:

```python
class Outcome(enum.Enum):
    INSERTED = "INSERTED"
    UPDATED  = "UPDATED"
    DELETED  = "DELETED"
    SKIPPED  = "SKIPPED"
    FAILED   = "FAILED"

@dataclass(frozen=True)
class EntryResult:
    file_name: str
    table: str
    key: dict[str, Any]      # identity, declaration order preserved
    outcome: Outcome
    error: str | None = None

@dataclass(frozen=True)
class FileResult:
    name: str
    entries: list[EntryResult]
    success: bool

@dataclass(frozen=True)
class ApplyResult:
    files: list[FileResult]   # a checksum-skipped file yields no FileResult (or success=True, entries=[])
```

The exact "skipped-file representation" must match what the conformance runner
expects (`RUNNER.md`: a checksum-skipped file "returns no entry results for it").
Delivery MUST reconcile these: **a checksum-skipped file contributes no
`EntryResult`s**; whether it appears as an empty `FileResult` or is omitted is a
delivery decision the conformance runner's "no entry results" assertion permits
either way — pick omission for symmetry with Java's empty-results return and state
it in code docs.

### `Sprout` class vs free function

Expose **both**: `apply()` is the one-call convenience (constructs a `Sprout` with
defaults and calls it); `Sprout(dialect=..., record_history=...)` is the
configurable object for callers who want to hold construction-time config and call
`.apply(connection)` repeatedly. This mirrors Java's `new Sprout(...)` +
`apply(conn)` while keeping the 90%-case one-liner. Construction-time config
(dialect, record_history) lives on `Sprout`; per-call config (force, validate)
stays on `apply`.

### Errors

A small hierarchy in `errors.py`:

- `SproutError(Exception)` — base.
- `SeedLoadError(SproutError)` — load-time hard errors that abort the whole load
  *before* execution: unknown `action` string, bad `key` type, `dependsOn` cycle,
  missing `dependsOn` target (`format.md` §4, §13). Mirrors Java throwing in the
  loader.
- `SeedApplyError(SproutError)` — only used where Java rethrows a driver
  `SQLException` after rollback; per-entry failures do **not** raise, they become
  `Outcome.FAILED` (§5/§10).

Per-entry failures are caught and recorded as `FAILED` (triggering file rollback),
exactly as Java's `executeEntry` catch does — they are *not* exceptions out of
`apply()`.

## Paramstyle / dialect handling

### The problem: PEP 249 paramstyles differ

Unlike Java/JDBC, where every driver uses positional `?`, PEP 249 defines **five**
paramstyles and drivers pick different ones:

| Driver | `paramname` | paramstyle | placeholder | params arg |
|---|---|---|---|---|
| stdlib `sqlite3` | `qmark` | `qmark` | `?` | sequence |
| `mysqlclient` / `PyMySQL` | `format` | `format` | `%s` | sequence |
| `psycopg` (3) / `psycopg2` | `pyformat` | `pyformat` | `%(name)s` (or `%s`) | dict (or sequence) |

A port that hardcodes `?` (the natural Java carry-over) produces invalid SQL on
`psycopg` and on the MySQL drivers. This is the **#1 Python-specific hazard**.

### Resolution: route placeholders through the dialect seam

`dialect-seam` already defines `placeholder(index: int) -> str` precisely for this
("the SQLite and MySQL dialects return `"?"`, the future Postgres dialect returns
`"$" + index`"). The Python port **uses that seam operation for every bind
placeholder** and never writes a literal `?`. The engine's DML builders walk
parameters in order and call `dialect.placeholder(i)`:

- `SQLiteDialect.placeholder(i)` → `"?"` (matches `sqlite3` qmark; the index is
  ignored). This is the **only** dialect this spec ships, mirroring
  `conformance-suite`'s SQLite-only scope.
- The seam makes Postgres/MySQL **purely additive** later: a `format`-paramstyle
  MySQL dialect returns `"%s"`; a `pyformat` Postgres dialect returns
  `"%(p0)s"`, `"%(p1)s"`, … with the engine passing a `dict` instead of a
  sequence.

**Design note — paramstyle drives the params *container*, not just the token.**
qmark/format/numeric/`$N` take a **sequence**; named/pyformat take a **mapping**.
So `placeholder()` alone is insufficient for the *future* pyformat case: the
engine must also know whether to pass `params` as a `tuple` or a `dict`. The
Python port therefore adds a **paramstyle property** to the dialect surface (a
purely additive extension consistent with the seam's design intent):

```python
class Dialect(Protocol):
    def name(self) -> str: ...
    def quote(self, identifier: str) -> str: ...
    def placeholder(self, index: int) -> str: ...
    def metadata_ddl(self) -> list[str]: ...
    # Python-specific additive member (paramstyle reality):
    def paramstyle(self) -> str: ...   # "qmark" | "format" | "pyformat" | ...

class SQLiteDialect:
    def name(self) -> str: return "sqlite"
    def quote(self, identifier: str) -> str:
        return '"' + identifier.replace('"', '""') + '"'
    def placeholder(self, index: int) -> str: return "?"
    def paramstyle(self) -> str: return "qmark"
    def metadata_ddl(self) -> list[str]: return [_SQLITE_CHECKSUM_DDL, _SQLITE_HISTORY_DDL]
```

The engine assembles `(sql, params)` from `dialect.placeholder()` + `paramstyle()`:
qmark/format → ordered `tuple`; pyformat/named → `dict`. For SQLite (`qmark`,
sequence) this is exactly Java's behavior. **Delivery MUST raise this addition
back to `dialect-seam`'s owner** so the seam stays consistent across the Go/Rust
ports (they hit the same wire-protocol fork via `pgx`/`sqlx`); if the seam owner
prefers, `paramstyle()` can be folded into `name()`-based dispatch, but an
explicit property is cleaner. This is a **flagged cross-spec coordination item**,
not a silent local divergence.

### Metadata-table DDL via the seam

`SQLiteDialect.metadata_ddl()` returns the two `CREATE TABLE IF NOT EXISTS`
statements verbatim from `dialect-seam`'s SQLite implementation:

```sql
CREATE TABLE IF NOT EXISTS sprout_checksum (
    file_name TEXT PRIMARY KEY,
    checksum TEXT NOT NULL,
    applied_at TEXT DEFAULT CURRENT_TIMESTAMP
)
```
```sql
CREATE TABLE IF NOT EXISTS sprout_history (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    file_name TEXT NOT NULL,
    table_name TEXT NOT NULL,
    record_key TEXT NOT NULL,
    action TEXT NOT NULL,
    applied_at TEXT DEFAULT CURRENT_TIMESTAMP
)
```

(The `AUTOINCREMENT` trap from `dialect-seam` carries over: the column MUST be
`INTEGER PRIMARY KEY AUTOINCREMENT` — not `BIGINT`. Carry the comment.)

## Value-equality and the corrected behaviors in Python types

### §6 — value-based numeric equality (the corrected rule)

Change detection compares each resolved field's new value (from YAML) against the
existing stored value (from the DB cursor). `format.md` §6 mandates **value-based**
numeric equality. Python realizes this with a single normalization to
`decimal.Decimal` for the numeric case, then `==`:

```python
def values_equal(old: Any, new: Any) -> bool:
    # 1. both null -> equal
    if old is None and new is None:
        return True
    # 2. exactly one null -> change
    if old is None or new is None:
        return False
    old_num, new_num = _as_decimal(old), _as_decimal(new)
    # 3. both numeric -> compare BY VALUE (Decimal __eq__ is value-based)
    if old_num is not None and new_num is not None:
        return old_num == new_num          # Decimal("1300") == Decimal("1300.00") -> True
    # 4. one numeric, one not -> never equal (no cross-type coercion)
    if (old_num is None) != (new_num is None):
        return False
    # 5/6. neither numeric -> exact value equality (str==str, bool==bool, ...)
    return old == new

def _as_decimal(v: Any) -> Decimal | None:
    if isinstance(v, bool):          # bool is a subclass of int — exclude FIRST
        return None
    if isinstance(v, int):
        return Decimal(v)
    if isinstance(v, float):
        return Decimal(str(v))       # str() to avoid binary float artifacts (Decimal(0.1) is noisy)
    if isinstance(v, Decimal):
        return v
    return None                      # str and everything else -> not numeric
```

Type-handling spelled out (each maps to a §6 clause):

- **`int` (YAML `1300`) vs DB `Decimal("1300.00")`** → both `Decimal`, value-equal
  → **no change** → SKIPPED. (This is the §6 worked example and bug-catcher #2.)
- **`float` (YAML `1299.99`) vs DB `Decimal("1299.99")`** → `Decimal(str(1299.99))`
  == `Decimal("1299.99")` → equal. **Critical:** use `Decimal(str(f))`, NOT
  `Decimal(f)` — `Decimal(1299.99)` carries the binary-float tail and would never
  compare equal. (See Risks: Decimal/float precision.)
- **`int` vs `float` of equal value** (`1300` vs `1300.0`) → `Decimal(1300)` ==
  `Decimal("1300.0")` → **equal** (value-based; this is the corrected rule —
  Java's old scale-sensitive `equals` treated them as different, but §6 says
  equal).
- **`Decimal` vs `Decimal`** → direct `==` (value-based).
- **numeric vs `str`** (e.g. DB returns `"1300"` text vs YAML `1300`) → `_as_decimal`
  on the string returns `None` → clause 4 → **not equal** (never coerce across the
  type boundary, §6.4).
- **`str` vs `str`** → exact equality (§6.5).
- **`bool`** → handled by clause 5/6 as a non-numeric scalar; `_as_decimal`
  excludes `bool` *before* the `int` check (Python's `bool ⊂ int`), so `True` is
  never coerced to `Decimal(1)`. `True == True`, `True != 1` per value equality.
- **`None`** → clauses 1–2 (both-null equal, one-null change).

`sqlite3` note: SQLite has NUMERIC affinity, not a true DECIMAL type, so a
`DECIMAL(10,2)` column may return a Python `float` or `int`, not a `Decimal`,
depending on the stored literal (`conformance-suite` Risks flag this). The
`_as_decimal` normalization absorbs that: whether the cursor yields `1300`,
`1300.0`, or `Decimal("1300.00")`, all fold to the same `Decimal` value. The
conformance manifest comparator follows the same §6 rule, so the engine and the
runner agree.

### §7 — lowercase-both-sides case-folding (corrected)

The Java bug: existing-row keys are lowercased, resolved-data keys keep YAML case
→ `userName` misses `username` → spurious UPDATE. The Python rule lowercases
**both** sides:

- When building the existing-row map from the cursor, key each column by
  `description[i][0].lower()` (PEP 249 `cursor.description` is the column-name
  source).
- When resolving `data` (and synthesizing `<field>_id` FK keys, §8),
  `str.lower()` every key **before** lookup against the existing map and before
  emitting into change detection.

So YAML `userName` → `username` matches DB column `userName`/`username`. The SQL
identifier emitted is the lowercased name, quoted per §14. (Bug-catcher #1.)

### §11 — canonical-JSON `record_key` (corrected)

`record_key` MUST be canonical JSON in **key-declaration order** (which is also
the WHERE-clause order, §9), no insignificant whitespace:

```python
def record_key(identity: dict[str, Any]) -> str:
    # identity is built in key-declaration order; Python dict preserves insertion order
    return json.dumps(identity, separators=(",", ":"), ensure_ascii=False)
```

- Single key `{code: electronics}` → `{"code":"electronics"}`.
- Composite `key: [tenant_id, code]` → `{"tenant_id":"acme","code":"electronics"}`
  (declaration order, **not** sorted — so `sort_keys=False`, the default).

**Dict-ordering dependency, stated explicitly (Risk).** This is correct **only
because** CPython dicts preserve insertion order (guaranteed since Python 3.7) and
the identity dict is built by iterating the key fields in declaration order. The
port MUST construct the identity dict in declaration order and MUST NOT pass it
through any reordering (no `sorted()`, no set round-trip). `json.dumps` with the
default `sort_keys=False` then emits declaration order. Numeric identity values
serialize in JSON numeric form; string values double-quoted with JSON escaping —
`json.dumps` handles both. (Bug-catcher #3.)

### §8 — FK resolution

Mirror `format.md` §8 / catalog §4: within top-level `data` only, a field whose
**value is a `dict`** is an FK directive — lookup table = field name, criteria =
the inner dict (AND-ed, scalar values only; a non-scalar criterion is a hard
failure → entry FAILED), output column = `<field>_id` holding the referenced
row's `id` (read after case-folding, §7). Missing referenced row → hard failure →
entry FAILED → file rollback. Non-dict values pass through unchanged. PK name
defaults to `id` (configurable later, not now).

### §9 — partial-update vs insert payload

- INSERT writes the **full** resolved set (key + scalar + `<field>_id`) in
  declaration order; absent columns rely on DB defaults (do not fabricate).
- UPDATE sets **only** changed fields (from `values_equal`); never nulls an
  omitted column, never includes unchanged fields.
- WHERE uses identity columns in declaration order.
- Use insertion-ordered `dict` throughout so emitted SQL column/value order is
  deterministic and diff-able (CPython dict ordering carries this for free).

### §10 — per-file transaction & rollback

One transaction per seed file:

1. Process entries in document order; record each outcome.
2. On **first FAILED** entry → `connection.rollback()`, stop, `FileResult(...,
   success=False)`, **do not** update the checksum (file re-runs next time).
3. Otherwise, if `record_history` and outcome ≠ SKIPPED → INSERT one
   `sprout_history` row **inside** the same transaction.
4. After all entries succeed → upsert `sprout_checksum` **inside** the transaction
   → `connection.commit()`.

**Transaction & autocommit (PEP 249 reality).** Java captures
`getAutoCommit()`, sets it false, restores it in `finally`. PEP 249 has no uniform
autocommit getter/setter — drivers differ (`sqlite3` has `isolation_level` and,
in 3.12+, `autocommit`; `psycopg` has `connection.autocommit`). The port's rule:

- The engine uses only the PEP 249-guaranteed `commit()` / `rollback()` to
  bound each file's transaction; it does **not** poke driver-specific autocommit
  flags.
- **Precondition (documented):** the caller passes a connection in its default
  (non-autocommit) transactional mode — the PEP 249 default. If a caller has
  enabled driver autocommit, per-file atomicity cannot be guaranteed by Sprout;
  the docstring states this precondition explicitly (mirroring how Java's contract
  assumes it can control autocommit).
- The engine MUST NOT leave a dangling open transaction on return: every file
  ends in either `commit()` or `rollback()`.

This is the one place Python's driver landscape is *less* uniform than Java; the
spec resolves it by leaning on the PEP 249 commit/rollback guarantee and stating
the autocommit precondition rather than reaching into driver internals.

### §12 — checksum on LF-normalized bytes

```python
def checksum(raw: bytes) -> str:
    normalized = raw.replace(b"\r\n", b"\n").replace(b"\r", b"\n")
    return hashlib.md5(normalized).hexdigest()   # lowercase hex, 32 chars
```

Computed on the **normalized raw bytes before YAML parsing** (read the file as
`bytes`, e.g. `Path(p).read_bytes()`, not as text — reading as text under a
platform that rewrites newlines would defeat the normalization). `hexdigest()` is
already lowercase. Applied-state keyed on file name (extension stripped via
`re.sub(r"\.ya?ml$", "", name)`); string-equality compare against
`sprout_checksum.checksum`; equal → skip the whole file, different/absent → run
all entries. Carry the §12 one-time-rehash note (a file previously hashed under a
raw-byte rule re-runs once; idempotent actions make this safe).

### §13 — discovery & ordering

- Base path default `db/seed/`. Manifest `seeds.list` parsed UTF-8 line-by-line:
  `str.strip()` each line; skip blank lines and lines starting with `#`; every
  other line is a filename. **Missing manifest → empty result (no-op)**, not an
  error.
- Name = filename minus trailing `.yaml`/`.yml` (`re.sub(r"\.ya?ml$", "", fn)`).
- Within-file order = document order (table-map order, then entry-list order).
- Across-file order = DFS topological sort over `dependsOn`, **manifest order as
  the deterministic tie-breaker**. Cycle → `SeedLoadError`; missing `dependsOn`
  target → `SeedLoadError`.

## YAML parsing + JSON-Schema validation

### YAML library: **PyYAML** (recommended), with the checksum caveat

**Recommendation: PyYAML** (`yaml.safe_load`), not ruamel.yaml.

Rationale:

- **The checksum is computed on raw bytes, independent of the parser** (§12). The
  `spec-format-doc` reference and this spec's `loader.py` both hash the
  LF-normalized **file bytes**, *never* re-serialized YAML. So the
  round-trip-fidelity advantage of ruamel (preserving comments/quoting on
  re-emit) is **irrelevant** — Sprout never re-emits YAML. This neutralizes the
  one reason a port would reach for ruamel.
- PyYAML's `safe_load` preserves **mapping insertion order** (it builds standard
  `dict`s, ordered since 3.7), which §9/§11/§13 require. ✓
- PyYAML is smaller, faster, and ubiquitous; `safe_load` (never `load`) avoids
  arbitrary-object construction (security).
- Scalar typing: PyYAML types `1300` → `int`, `1300.00` → `float`,
  `"1300"`/quoted → `str`. The `values.py` `_as_decimal` normalization (§6) is
  written precisely to absorb this `int`/`float`/`Decimal`/`str` variance, so the
  parser's typing choices do not leak into equality. **This is the `[LIB-YAML]`
  seam pulled to the engine boundary** that `format.md` mandates — the port must
  not depend on PyYAML's exact scalar types, only normalize them.

**Hard rule (Risk):** the checksum MUST be computed from the file bytes, **not**
from `yaml.dump(parsed)`. It is tempting in Python to parse-then-rehash; that
would diverge from every other engine. State this in `loader.py`'s checksum path
and assert it via a conformance case (case 10/the LF criterion).

ruamel.yaml is acceptable only if a future need to *preserve and re-emit* seed
files arises (not in scope); for the engine, PyYAML is the call.

### JSON-Schema pre-validation (optional gate)

`seed-json-schema` produces `/spec/seed-file.schema.json`. The Python port offers
**optional** structural pre-validation, off by default:

- `apply(connection, validate=True)` validates each parsed seed document against
  the schema using the **`jsonschema`** library *before* execution; a violation
  raises `SeedLoadError` (load-time, aborts before any DB write).
- Default `validate=False`: the engine relies on `format.md`'s own hard-error
  rules (bad `key` type, unknown action, etc.) rather than the schema. This keeps
  `jsonschema` an **optional dependency** (a `validate` extra, see Packaging) so
  the base install stays lean.
- Rationale for optional: the schema is a *convenience and CI gate*, not a
  conformance requirement — the engine's behavioral rules are the source of truth.
  Making it mandatory would add a dependency and a second validation path that can
  drift from the engine's own checks.

## Packaging

- **Distribution name:** `sprout-seed` on PyPI (the bare name `sprout` is taken;
  `sprout-seed` is descriptive and available-shaped — **delivery MUST verify
  availability on PyPI at publish time** and fall back to `sprout-db` /
  `pysprout` if taken). **Import package:** `sprout` (`import sprout;
  sprout.apply(conn)`).
- **Build:** `pyproject.toml` only (PEP 621 metadata + PEP 517 build), no
  `setup.py`/`setup.cfg`. Recommended backend: `hatchling` (or `setuptools` —
  delivery's call; hatchling is lighter). **`src/` layout**
  (`src/sprout/__init__.py`) so tests run against the installed package, not the
  source tree.
- **Supported Python versions:** **3.10–3.13** (`requires-python = ">=3.10"`).
  3.10 is the floor for `X | Y` union syntax in annotations (used throughout) and
  `match` if desired. (3.9 would force `Optional[...]`/`from __future__ import
  annotations` and is past the useful-floor line; 3.10+ is the clean choice.)
- **Runtime dependencies (minimal):**
  - `PyYAML` (required).
  - **No DB driver dependency** — the caller brings its own connection (`sqlite3`
    is stdlib; `psycopg`/`mysqlclient` are the caller's concern). This is a direct
    consequence of the caller-owns-the-connection contract and keeps the dep
    surface to a single package.
  - `jsonschema` is an **optional extra**: `pip install sprout-seed[validate]`.
- **Type hints:** fully annotated (PEP 484/604, `X | None` not `Optional[X]`),
  ship `py.typed` (PEP 561) so downstream mypy sees the types. CI runs `mypy
  --strict`.
- **Tooling:** `ruff` (lint + format), `pytest` (tests), `mypy --strict`. Lock
  dev deps; runtime deps use ranges (library, not app — per python-stack).
- **`pyproject.toml` shape (sketch):**

```toml
[project]
name = "sprout-seed"
requires-python = ">=3.10"
dependencies = ["PyYAML>=6,<7"]

[project.optional-dependencies]
validate = ["jsonschema>=4,<5"]
dev = ["pytest", "mypy", "ruff", "jsonschema>=4,<5"]

[build-system]
requires = ["hatchling"]
build-backend = "hatchling.build"
```

## Conformance-runner plan

The Python port proves correctness by running the shared `/conformance` corpus
(`conformance-suite`) through a **thin Python runner** that implements the
`RUNNER.md` contract. The runner is **test code in the Python repo**, not part of
`/conformance` (the corpus is data + contract; each engine ships its own runner).

### Runner shape

`tests/conformance/runner.py` + a `pytest` parametrization over case directories:

```python
@pytest.mark.parametrize("case_dir", discover_cases("conformance/cases"))
def test_conformance_case(case_dir: Path) -> None:
    expected = yaml.safe_load((case_dir / "expected.yaml").read_text(encoding="utf-8"))

    conn = sqlite3.connect(":memory:")               # fresh in-memory DB per case
    conn.executescript((CONFORMANCE / "schema.sql").read_text(encoding="utf-8"))
    _preload(conn, expected.get("preload"))          # direct SQL, bypassing the engine

    result = sprout.apply(conn, base_path=case_dir)   # FIRST apply
    _assert_outcomes(result, expected["outcomes"])    # (a) per-entry outcomes, in order
    _assert_tables(conn, expected["tables"])          # (b) target rows, order-independent, $auto/omitted
    _assert_checksum(conn, expected["checksum"])      # (c) sprout_checksum, $present/$absent
    _assert_history(conn, expected["history"])        # (d) sprout_history, canonical-JSON record_key, lowercased action

    snapshot = _snapshot(conn)
    result2 = sprout.apply(conn, base_path=case_dir)  # SECOND apply (idempotency)
    _assert_second_apply(result2, expected, snapshot) # file checksum-skip OR entry-level SKIPPED; no state change
```

### Contract points the runner MUST honor (from `RUNNER.md`)

1. **Fresh in-memory SQLite per case** via `sqlite3.connect(":memory:")`; execute
   `schema.sql` verbatim; do **not** create the metadata tables — assert the
   engine created them.
2. **Preload** (if `expected.yaml` has a `preload:` block) via direct cursor SQL,
   bypassing the engine.
3. **First apply**, then diff the **four surfaces**: outcomes (exact ordered
   sequence incl. FAILED), target rows (order-independent; `$auto` =
   presence+uniqueness only; omitted column = don't-assert), `sprout_checksum`
   (`$present`/`$absent`/exact), `sprout_history` (order-independent, canonical-JSON
   `record_key`, lowercased `action`).
4. **Second apply** without modifying the DB: default expectation is **file-level
   checksum skip** (no entry results, no new history, no row churn); a case with
   `second_apply: entries` expects every **entry** SKIPPED instead.
5. **Comparison algorithm** per `RUNNER.md`: sort both sides by identity columns
   before diffing; **decimals compared by numeric value** (reuse the same §6
   `_as_decimal` normalization the engine uses, so manifest and engine agree);
   **nulls explicit** (YAML `null` ⇒ column IS NULL; omitted key ⇒ unasserted);
   never assert `id`/`applied_at`.

### Bug-catcher cases

Cases **12 (case-folding `userName`)**, **13 (decimal `1300` vs `1300.00`)**, and
**14 (canonical-JSON `record_key`)** are the proof the port implements the
*corrected* semantics. Because the Python port implements §6/§7/§11 correctly from
the start (it has no Java legacy to backport), these MUST pass on first
green — if any fails, the corresponding Python realization (`values_equal`,
case-folding, `record_key`) is wrong. The reserved-word case **15** proves
always-quote works on SQLite.

### Reporting

Emit a per-case PASS/FAIL and, on failure, which of the four surfaces diverged
(pytest assertion messages carry this). The Python runner "passes the corpus" iff
every case passes both applies. Optionally emit the machine-readable
`{case, pass, failed_surface}` list `RUNNER.md` suggests for cross-engine
comparison.

## Acceptance Criteria

- THE SYSTEM SHALL produce a design spec, not a Python implementation; the build
  artifact of this spec is the spec document itself.
- THE SYSTEM SHALL specify an `apply(connection)` entry point that accepts a
  caller-owned PEP 249 connection, runs in-process at startup, and never opens its
  own connection.
- WHEN the engine applies a seed file THE SYSTEM SHALL run that file as a single
  transaction using the connection's PEP 249 `commit()`/`rollback()`, and SHALL
  restore the caller's transaction mode on return, per `format.md` §10.
- THE SYSTEM SHALL abstract DB-API paramstyle through the dialect seam's
  `placeholder()` operation (plus an additive `paramstyle()` member governing the
  params container), with `SQLiteDialect` returning `?`/qmark, and SHALL NOT
  hardcode a literal placeholder in engine code.
- THE SYSTEM SHALL flag the `paramstyle()` seam addition as a cross-spec
  coordination item to `dialect-seam`'s owner rather than diverging silently.
- THE SYSTEM SHALL define value-based numeric equality (`format.md` §6) realized
  via `decimal.Decimal`, such that YAML `1300` equals DB `1300.00`, with explicit
  int/float/Decimal/str/bool/None handling and the `Decimal(str(float))` rule for
  float inputs.
- THE SYSTEM SHALL define case-folding (§7) as `str.lower()` on both existing
  cursor-column keys and resolved-data keys (including synthesized `<field>_id`
  keys).
- THE SYSTEM SHALL define `record_key` serialization (§11) as canonical JSON via
  `json.dumps(..., separators=(",", ":"))` over an insertion-ordered dict in
  key-declaration order, and SHALL state the CPython dict-ordering dependency
  explicitly.
- THE SYSTEM SHALL define the checksum (§12) as `hashlib.md5` over LF-normalized
  file **bytes** read before YAML parsing, rendered lowercase hex, and SHALL state
  that the checksum is computed from raw file bytes and never from re-serialized
  YAML.
- THE SYSTEM SHALL specify FK resolution (§8), partial-update vs insert payload
  (§9), and discovery + topo-sort with manifest-order tie-break (§13), mirroring
  the corrected `format.md` rules.
- THE SYSTEM SHALL select PyYAML (`safe_load`) as the YAML library with rationale
  tied to the raw-bytes checksum and insertion-ordered dicts, and SHALL treat the
  parser's scalar typing as a normalized-at-the-boundary concern.
- THE SYSTEM SHALL specify optional JSON-Schema pre-validation against
  `/spec/seed-file.schema.json` via the `jsonschema` library, gated behind a
  `validate=False` default and an optional install extra.
- THE SYSTEM SHALL specify PyPI packaging: a distribution name (with an
  availability-verification step), `pyproject.toml` (PEP 621, src layout),
  supported Python `>=3.10`, full type hints + `py.typed` + `mypy --strict`, and a
  minimal dependency surface (PyYAML required; no DB driver dependency;
  `jsonschema` optional).
- THE SYSTEM SHALL specify a Python conformance runner that, per case, loads
  `schema.sql` into a fresh in-memory `sqlite3` DB, optionally preloads, applies,
  diffs the four `expected.yaml` surfaces, and re-applies to assert idempotency,
  reusing the engine's §6 numeric comparator for decimal diffing.
- WHEN a later `/deliver` pass reads this spec THE SYSTEM SHALL give it enough to
  build the Python library without re-deciding the API shape, paramstyle handling,
  value-equality realization, YAML/validation choice, packaging, or runner
  contract.

## Boundaries

- **Not** implementing the Python library — this is design-only; delivery is
  deferred (Tier 2). No `.py` code is produced (the code blocks here are
  design-intent sketches, not deliverables).
- **Not** authoring `/spec/format.md`, `/spec/seed-file.schema.json`, or the
  `/conformance` corpus — those are `spec-format-doc`, `seed-json-schema`, and
  `conformance-suite`. This spec *consumes* them.
- **Not** implementing Postgres or MySQL dialects — SQLite only, mirroring
  `conformance-suite`'s scope. The paramstyle/`placeholder()` design makes
  them additive later.
- **Not** redefining any `format.md` behavior — every rule here traces to a
  `format.md` § or catalog §; the Python realization is a *transcription into
  Python types*, not a new decision.
- **Not** an async API, a CLI, a migration generator, or a configurable PK name
  (the `id` default is mandated; configurability is a later spec).
- **Not** promoting this flat stub to a folder spec — that is a delivery-time
  prerequisite (`spec-format` steers deliverable specs to a folder so companion
  artifacts co-locate); flag it but do not do it as part of this design.

## Risks

- **Paramstyle mismatch (the #1 hazard).** A naive port carries Java's hardcoded
  `?` and breaks on `psycopg` (pyformat) and the MySQL drivers (format). Mitigated
  by routing every placeholder through `dialect.placeholder()` + `paramstyle()`
  and shipping SQLite (qmark) only now; but the *container* fork
  (sequence vs dict) means the seam needs the additive `paramstyle()` member —
  this is a flagged cross-spec coordination item with `dialect-seam`, not a local
  hack. If the seam owner rejects the addition, delivery stalls until the params
  container is resolved.
- **Decimal/float precision.** `Decimal(1299.99)` (from a binary float) carries a
  long binary tail and never compares equal to `Decimal("1299.99")`. The port MUST
  use `Decimal(str(f))` for float inputs. A delivery that writes `Decimal(f)`
  reintroduces a spurious-update bug subtly worse than the one §6 fixes. Guarded by
  the rule in `values.py` and by conformance case 13.
- **`bool ⊂ int` in Python.** `isinstance(True, int)` is `True`; a normalization
  that checks `int` before `bool` would coerce `True`→`Decimal(1)` and mis-compare
  booleans against numerics. `_as_decimal` MUST exclude `bool` first. Easy to get
  wrong; called out in the §6 sketch.
- **Dict ordering assumption.** Canonical `record_key`, WHERE-clause order, and
  INSERT column order all rely on CPython insertion-ordered dicts and on the
  identity dict being *built* in declaration order. A `sorted()` or set round-trip
  anywhere in that path silently reorders keys and diverges every engine's history
  rows. Guarded by composite-key conformance cases 14/18 and the explicit §11
  note.
- **Checksum from parsed YAML.** The Python temptation is parse-then-`yaml.dump`-
  then-hash. That diverges from every other engine. The checksum MUST hash the
  LF-normalized **file bytes**; reading the file as text (which may rewrite
  newlines on some platforms) also defeats it — read `bytes`. Guarded by the LF
  conformance criterion.
- **PEP 249 autocommit non-uniformity.** Unlike Java's `setAutoCommit`, Python has
  no portable autocommit toggle. The port leans on the guaranteed
  `commit()`/`rollback()` and documents the "caller passes a non-autocommit
  connection" precondition. If a caller runs the connection in driver-autocommit
  mode, per-file atomicity is not guaranteed — a documented limitation, not a bug.
- **SQLite NUMERIC affinity.** A `DECIMAL` column in SQLite may return `int`,
  `float`, or `str` depending on the stored literal. The `_as_decimal`
  normalization absorbs this, and the conformance comparator uses the same rule —
  but a port that compares raw cursor values without normalizing would pass/fail by
  storage accident (flagged in `conformance-suite` Risks too).
- **Distribution-name availability.** `sprout` is likely taken on PyPI; the
  proposed `sprout-seed` must be verified at publish time. Under-specifying this
  would block the first release. The import package stays `sprout` regardless.
- **Under-specification (the meta-risk for any design-only spec).** The point of
  this spec is to be deliverable cold. Every design fork above (API surface,
  paramstyle, YAML lib, packaging, runner) is decided, not deferred, so a later
  `/deliver` doesn't re-open them. Hold review to that bar.

## Validation

(Validation of *this design spec*, since delivery is deferred.)

- **Contract-coverage check.** Confirm every `format.md` § that an engine must
  implement (§3–§14) has a corresponding Python realization decided here, and that
  all five corrections (§6/§7/§11/§12/§14) are realized in idiomatic Python types.
- **Mirror check.** Confirm the `apply(connection)` contract matches Java's
  caller-owned-connection semantics (no self-opened connection; per-file
  transaction; restored transaction mode).
- **Paramstyle decidedness.** Confirm the paramstyle handling names the
  qmark/format/pyformat reality, ties it to `placeholder()`, and flags the
  `paramstyle()` seam addition as a cross-spec item — not left as "TBD".
- **Hazard coverage.** Confirm each top Python-specific hazard (paramstyle,
  Decimal/float, dict ordering) has both a rule in the design and a conformance
  case that would catch a regression.
- **Deliverability review.** A reviewer who has read `format.md`,
  `conformance-suite`, and `dialect-seam` confirms this spec could be handed to a
  `/deliver` pass with no open design questions. Any "decide at delivery" gap
  (other than the explicitly-flagged PyPI-name verification and seam coordination)
  is a defect.
- **EARS/lint.** Run `hero spec lint python-lib-spec` to confirm acceptance
  criteria classify cleanly.

## Kickoff

Design-only spec for a future **Python port** of Sprout — a PyPI library exposing
`apply(connection)` over a caller-owned PEP 249 connection, implementing the
corrected `format.md` semantics in Python types. Delivery is deferred (Tier 2).

**Status:** done — delivered. The Python `sprout` package is implemented under
`/python` (src layout, `pyproject.toml`, dist name `sprout-seed`, import package
`sprout`). All 18 shared `/conformance` cases pass against in-memory `sqlite3`
(both applies), plus 43 unit tests; the package's test suite is green (61 passed)
and `mypy --strict` is clean. Depends on `spec-format-doc`, `seed-json-schema`,
`conformance-suite` (the normative inputs it transcribes).

**Delivered:** `/python/src/sprout/` (`api.py`, `loader.py`, `executor.py`,
`values.py`, `records.py`, `dialect.py`, `schema.py`, `errors.py`, `results.py`,
`__init__.py`, `py.typed`) + `/python/tests/conformance/` (runner over
`/conformance`) + unit tests. Paramstyle routes through the dialect seam's
`placeholder()` plus the additive `paramstyle()` member (qmark for SQLite; the
member governs the sequence-vs-mapping params container). §6 value-equality is
realized via `decimal.Decimal` with the `Decimal(str(float))` rule and bool
excluded first. **Open cross-spec coordination item carried forward:** the
additive `paramstyle()` seam member must be raised to `dialect-seam`'s owner so
the Go/Rust ports stay consistent.

→ `.hero/planning/initiatives/sprout-tier2/python-lib-spec.md`

**Files:** `.hero/planning/initiatives/sprout-foundation/spec-format-doc.md`
(the §-by-§ rules), `.hero/planning/initiatives/sprout-foundation/conformance-suite.md`
(the runner contract), `.hero/planning/initiatives/sprout-foundation/dialect-seam.md`
(the seam the port re-implements), `.hero/knowledge/java-behavior-catalog.md`
**Skip:** Postgres/MySQL dialects (SQLite only now); ruamel.yaml (PyYAML — the
checksum hashes raw bytes, so round-trip fidelity is moot); an async API / CLI /
configurable PK (all out of scope).

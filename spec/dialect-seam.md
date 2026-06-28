# Sprout Dialect Seam — Normative Interface Contract

> This is the normative contract for the **dialect seam**: the small interface
> through which database-engine-specific SQL behavior is supplied to a Sprout
> engine. It is the companion to [`format.md`](./format.md), which delegates a
> fixed set of dialect concerns to this seam (`format.md` §11, §14) without
> specifying any concrete dialect.
>
> This document defines the **contract** — the operations, their signatures, and
> their required behavior — in **language-neutral** terms. It does **not** define
> any one language's code. Each engine realizes the contract idiomatically (a
> Java `interface`, a Go `interface`, a Rust `trait`); the concrete per-language
> implementations are delivered by later specs. Where this document and an
> implementation disagree, this document is authoritative and the implementation
> is non-conforming.

**Version:** 1.0
**Status:** Normative

---

## 1. Scope & conformance language

### 1.1 Scope

This specification defines:

- the **purpose and boundary** of the dialect seam — what it isolates and what it
  deliberately leaves in the portable engine (§2);
- the **five operations** of the seam, with precise per-operation contracts (§4);
- the **ParamStyle model** that describes how a dialect renders bind tokens (§5);
- the **SQLite reference implementation**, specified concretely and exactly (§6);
- the **additive-extension** rules that keep adding new dialects and paramstyles
  a no-signature-change operation (§7).

This document states only the **dialect contract**. It does **not** define the
seed-file format, apply semantics, change detection, FK resolution, or the
metadata tables' *logical* schema — those are fixed by `format.md` and are
portable engine concerns, not seam concerns (§3). The seam realizes the *dialect
variance* that `format.md` §11 (metadata tables) and §14 (identifier quoting)
explicitly delegate.

### 1.2 Conformance language

The key words **MUST**, **MUST NOT**, **REQUIRED**, **SHALL**, **SHALL NOT**,
**SHOULD**, **SHOULD NOT**, **MAY**, and **OPTIONAL** in this document are to be
interpreted as described in RFC 2119 and RFC 8174 when, and only when, they
appear in all capitals.

- A **conforming dialect** is an implementation of this interface that satisfies
  every MUST / MUST NOT / SHALL / SHALL NOT requirement for its operations.
- A **conforming engine** routes **all** dialect-specific SQL through a dialect
  implementing this contract; it MUST NOT bake metadata DDL, identifier quote
  characters, or bind placeholders into the apply path (§3).
- This document is **authoritative**. The reference dialect is **SQLite** (§6),
  specified here exactly; a SQLite implementation in any language MUST match it
  byte-for-byte on emitted SQL.

---

## 2. Purpose & boundary

A Sprout engine is overwhelmingly **portable**: the seed-file parser, the three
action state machines, change detection, foreign-key resolution, payload
construction, per-file transaction/rollback, checksum, and discovery are all
fixed by `format.md` and spell **identical** SQL across database engines. Only a
small, enumerable set of SQL fragments differs by database engine. The dialect
seam **isolates exactly that set** behind one narrow interface so the rest of the
engine never spells dialect-specific SQL.

The seam covers exactly the variance that `format.md` delegates:

- **Metadata-table DDL** — the *logical* schema of `sprout_checksum` and
  `sprout_history` is fixed by `format.md` §11 (column names, semantics,
  `record_key` width 1024). The *spelling* of the identity/auto-increment clause,
  the timestamp column type and default, the string column type, and the
  idempotent `CREATE TABLE IF NOT EXISTS` form varies by engine (§4.1).
- **Identifier quoting** — `format.md` §14 mandates always-quote with escaping;
  the *quote character* varies by engine (§4.2).
- **Parameter binding** — the find/insert/update/delete DML is portable
  parameterized SQL, but the *bind token* varies by paramstyle: positional-
  anonymous `?`, positional-numbered `$N`, or named `@pN` / `:pN` (§4.3, §4.4).

The seam is implemented **per language**. The contract below is the single source
of truth all of them target, so the Java, Go, and Rust engines cannot drift on
what "the dialect" means.

The seam is **deliberately five operations and no more**. Anything that does not
genuinely vary across target database engines stays in the portable engine. In
particular, value type-coercion, boolean mapping, and NULL binding are **driver-
layer** concerns governed by `format.md` §6 — they are **NOT** seam operations
(§3).

---

## 3. What is NOT in the seam

The seam isolates dialect SQL; it does **not** absorb apply logic or driver
behavior. The following are explicitly out of the seam and MUST NOT be added to
it:

- **The DML itself.** The find / insert / update / delete SQL, change detection
  (`format.md` §6, §7), FK resolution (§8), payload construction (§9), and
  per-file transaction/rollback (§10) are **engine logic**. They are portable
  parameterized SQL. The seam touches DML only at the bind-token render point
  (§4.3).
- **The metadata tables' logical schema.** Column names, semantics, and the
  `record_key` width of 1024 are fixed by `format.md` §11 and are identical across
  dialects. The seam owns only how the creation of those tables is **spelled**
  (§4.1), not which tables or columns exist.
- **Value type-coercion and NULL binding.** Whether a YAML integer binds as
  `INTEGER` vs `NUMERIC`, how booleans map (SQLite stores 0/1; Postgres has a
  native `boolean`), and how NULL is bound are **driver/lib concerns**, governed
  by `format.md` §6's value semantics and the lib's prepared-statement binding
  code. The seam MUST NOT expose a `coerce()` or `bindValue()` operation. Coercion
  is not a small fixed set of dialect SQL spellings; it is per-driver behavior.
  Putting it in the seam would widen the seam into apply logic — the exact failure
  mode this seam guards against.
- **A reserved-word list.** `format.md` §14 mandates *unconditional* quoting. The
  seam supplies the quote character; it MUST NOT consult or expose a reserved-word
  set. Quoting is always applied (§4.2).

---

## 4. The seam surface — five operations

The seam is an interface/trait with **exactly five** operations. Language-neutral
signatures (pseudocode; each library renders these as a Java `interface`, a Go
`interface`, or a Rust `trait`):

```text
interface Dialect:

    # (1) Metadata-table DDL — ordered, idempotent CREATE statements for the two
    #     sprout_* tables, in execution order.
    metadataDdl() -> List<String>

    # (2) Identifier quoting — always-quote one identifier (table or column),
    #     escaping an embedded quote character by doubling.
    quote(identifier: String) -> String

    # (3) Placeholder — render the bind token for the Nth (1-based) parameter,
    #     in this dialect's paramstyle. The single SQL-render point for binds.
    placeholder(index: Int) -> String

    # (4) Param style — a declarative descriptor of the paramstyle. Describes;
    #     never renders. Not SQL-bearing on its own.
    paramStyle() -> ParamStyle

    # (5) Name — a stable dialect identifier, for diagnostics and conformance
    #     fixture selection. Not SQL-bearing.
    name() -> String
```

Each operation's contract follows.

### 4.1 `metadataDdl() -> List<String>`

**Returns.** The **ordered** list of idempotent `CREATE TABLE IF NOT EXISTS`
statements that create `sprout_checksum` **then** `sprout_history`. The engine
runs them in the returned order, before any checksum or history access, as
`format.md` §11 requires ("created idempotently and before any checksum or
history access").

**Requirements.**

- The list MUST contain the statement for `sprout_checksum` first and the
  statement for `sprout_history` second, in that order.
- Every statement MUST be `CREATE TABLE IF NOT EXISTS` so repeated runs are
  no-ops. The engine calls `metadataDdl()` defensively on every apply; a second
  run MUST be a clean no-op.
- The **logical schema** each statement creates is **fixed** by `format.md` §11
  and is identical across all dialects: `sprout_checksum(file_name PK, checksum,
  applied_at)` and `sprout_history(id auto-identity PK, file_name, table_name,
  record_key [width 1024], action, applied_at)`. A dialect MUST NOT add, remove,
  or rename a logical column.
- What a dialect **varies** is the **spelling**, on exactly these axes:
  - the **identity / auto-increment clause** for `sprout_history.id`;
  - the **timestamp type and default** for `applied_at`;
  - the **string column type** carrying `record_key` and the other text columns
    (e.g. `TEXT` vs `VARCHAR(1024)`); the logical width-1024 cap on `record_key`
    is a `format.md` §11 constraint the engine respects when serializing, not
    necessarily an enforced column constraint.

**Whole statements, not per-axis fragments.** `metadataDdl()` returns **complete
CREATE statements**, not a separate identity-clause getter and timestamp-clause
getter for the engine to assemble. Returning fragments would leak DDL assembly —
column ordering and constraint syntax, both dialect-shaped — back into the engine.
Returning whole statements keeps **all** DDL spelling on the dialect side: the
engine knows *which logical tables exist*; the dialect knows *how to spell their
creation*. This is the correct seam boundary.

**Idempotency and operational cost.** Because every statement is `CREATE TABLE IF
NOT EXISTS`, on a database that already has the tables the call is a cheap
metadata read with no locking concern and nothing to roll back. On first creation
it is two trivial DDL statements with no data and no backfill. This operation MUST
NOT alter an existing `sprout_*` table; it only creates absent ones. There is
therefore no in-place column-type migration to sequence — switching a project
between dialects means a fresh database, not an in-place schema migration.

### 4.2 `quote(identifier: String) -> String`

**Returns.** The given identifier (a table or column name, already case-folded to
lowercase per `format.md` §7) **always quoted** with the dialect's quote
character, with any embedded occurrence of that quote character **escaped by
doubling**. This realizes `format.md` §14's always-quote rule.

**Contract.**

```text
quote(id):
    q   = dialect quote char                   # the dialect's identifier quote
    esc = id with every occurrence of q replaced by q + q     # doubled
    return q + esc + q
```

**Requirements.**

- **Always quote — unconditionally.** The result MUST be wrapped in the quote
  character for **every** identifier, regardless of whether it is a SQL reserved
  word. A conforming dialect MUST NOT consult a reserved-word list, and the seam
  MUST NOT expose one.
- **Escape by doubling.** Any occurrence of the dialect's quote character inside
  the identifier MUST be doubled. This is the standard SQL escaping convention and
  is the only correct way to carry an identifier that contains the quote
  character.
- **Only the quote character varies.** The escaping *rule* (double the quote char)
  is identical across the target dialects; only the *character* differs (§7). The
  operation is modeled as `quote(id)` — owning the whole quoting+escaping behavior
  — rather than a bare `quoteChar()` getter, so a hypothetical future dialect with
  a non-doubling escape rule remains expressible **without** an engine change.
  Implementations MUST preserve the `quote(id)` shape and MUST NOT degrade it to a
  bare character getter.

The engine calls `quote(...)` at every point where it builds SQL involving an
identifier (the WHERE/SET/column lists of find, insert, update, and delete). It
MUST NOT assemble quote characters itself.

### 4.3 `placeholder(index: Int) -> String`

**Returns.** The rendered **bind token** for the *index*-th parameter, where
`index` is **1-based**, in this dialect's paramstyle.

**Contract by paramstyle (§5):**

- **`POSITIONAL_ANONYMOUS`** → returns the anonymous token (`"?"`) for every
  index; the index is ignored.
- **`POSITIONAL_NUMBERED`** → returns the numbered token for the index (e.g.
  `"$" + index`, so `placeholder(3)` → `"$3"`).
- **`NAMED`** → returns the named token for the index (e.g. `"@p" + index` or
  `":p" + index`, so `placeholder(3)` → `"@p3"` or `":p3"`).

**Requirements.**

- `placeholder(index)` is the **single SQL-render point for binds.** The engine
  walks its parameters in order and calls `placeholder(i++)` at each bind site; it
  receives the correct token already rendered. The engine MUST NOT switch on the
  paramstyle to build the token itself — a `switch (style) { ... }` in the engine
  re-leaks paramstyle spelling into the apply path, the exact failure mode the
  seam guards against (§4.4).
- The contract is **paramstyle-agnostic by construction**: "render the bind token
  for the 1-based i-th parameter." Adding a new paramstyle changes which token a
  dialect returns but **never** changes this signature or any call site (§7).
- The **count and order** of `placeholder(i)` calls — i.e. how many binds an
  insert or where-clause needs and in which order — is **engine logic**, fixed by
  `format.md` §9. The seam renders one token per call; it does not decide bind
  counts.

### 4.4 `paramStyle() -> ParamStyle`

**Returns.** A declarative `ParamStyle` descriptor (§5) naming which of the three
paramstyles this dialect uses.

**Requirements.**

- `paramStyle()` **describes; it never renders.** It returns an enum value and
  MUST NOT emit any SQL token. It exists for consumers that need to *know* the
  style without rendering one: driver wiring (e.g. a Python driver configured for
  `paramstyle = "named"`), conformance fixture selection, and diagnostics.
- The engine's bind-rendering path MUST go through `placeholder()` (§4.3), **not**
  through `paramStyle()`. Keeping a single render path (`placeholder`) plus a
  non-rendering descriptor (`paramStyle`) is what makes adding a paramstyle purely
  additive (§7).
- **JDBC-backed dialects MAY treat `paramStyle()` as informational.** A JDBC
  driver normalizes all binds to `?`, so a Java dialect renders `?` from
  `placeholder()` regardless of the underlying database; `paramStyle()` there is a
  descriptor only and need not drive any rendering. This is a Java realization
  detail; this document does not re-decide it and a JVM implementation MAY omit a
  meaningful `paramStyle()` where JDBC makes it moot. Non-JDBC ports (e.g. a
  Postgres-native or Python driver) DO use the descriptor to wire the driver.

### 4.5 `name() -> String`

**Returns.** A stable, lowercase dialect identifier string (e.g. `"sqlite"`,
later `"postgres"`, `"mysql"`).

**Requirements.**

- The value MUST be stable across runs and unique per dialect.
- It is **not SQL-bearing.** It is used by the conformance suite to select
  dialect-specific expected fixtures and by diagnostics/logging. It belongs on the
  interface so the conformance harness can ask a dialect what it is without a side
  channel.

### 4.6 Surface summary

| # | Operation | Returns | What varies | `format.md` anchor |
|---|---|---|---|---|
| 1 | `metadataDdl()` | ordered `CREATE TABLE IF NOT EXISTS` statements | identity clause, timestamp type/default, string column type | §11 |
| 2 | `quote(id)` | always-quoted, escaped identifier | quote character only | §14 |
| 3 | `placeholder(i)` | rendered bind token for the i-th (1-based) param | paramstyle: `?` / `$N` / `@pN`·`:pN` | §9, §14 |
| 4 | `paramStyle()` | `ParamStyle` enum descriptor (never renders) | which of the three styles | §14 |
| 5 | `name()` | dialect id string | the string | — |

Five operations. Everything that genuinely varies across the target dialects is
here; nothing that does not vary belongs in the seam.

---

## 5. The ParamStyle model

`ParamStyle` is a small closed enum describing how a dialect renders bind tokens.
It is **declarative**: it names a style, it does not render a token. Rendering is
`placeholder()`'s job (§4.3, §4.4).

```text
enum ParamStyle:
    POSITIONAL_ANONYMOUS   # ?  ?  ?         index ignored
    POSITIONAL_NUMBERED    # $1 $2 $3        1-based index
    NAMED                  # @p1 / :p1 ...   1-based index, named
```

| ParamStyle | Token form | Index used? | Example databases / drivers |
|---|---|---|---|
| `POSITIONAL_ANONYMOUS` | `?` | no | SQLite, MySQL (PEP 249 "qmark") |
| `POSITIONAL_NUMBERED` | `$N` | yes | PostgreSQL native protocol |
| `NAMED` | `@pN` or `:pN` | yes | some .NET drivers (`@pN`); some Python drivers (`:pN`, PEP 249 "named"/"pyformat") |

**The render/describe split is normative.** `placeholder()` is the single render
point: each dialect returns the correct token for its style. `paramStyle()` only
*describes* the style and never builds SQL. The engine MUST NOT switch on a
`ParamStyle` value to construct a bind token — doing so re-leaks paramstyle
spelling into the apply path. The descriptor exists purely so non-rendering
consumers (driver wiring, conformance, diagnostics) can read the style, and so
that generalizing from `?`-vs-`$N` to the full set of paramstyles is additive
(§7).

---

## 6. The SQLite reference implementation

SQLite is the **reference dialect**, specified here exactly. A SQLite dialect in
any language MUST match the emitted SQL below byte-for-byte.

### 6.1 `name()`

Returns `"sqlite"`.

### 6.2 `quote(identifier)`

Quote character: ANSI double-quote (`"`). Escape rule: double an embedded `"`.

```text
quote(id) = "\"" + id.replace("\"", "\"\"") + "\""
```

Examples (identifiers arrive already lowercased per `format.md` §7):

| Input | Output | Note |
|---|---|---|
| `order` | `"order"` | always quoted; no reserved-word check |
| `date` | `"date"` | always quoted |
| `category_id` | `"category_id"` | non-reserved word is still quoted |
| `weird"name` | `"weird""name"` | embedded quote doubled |

SQLite accepts ANSI double-quoted identifiers natively, so `"` is the correct
quote character for SQLite (shared with PostgreSQL; MySQL is the backtick
outlier, §7).

### 6.3 `placeholder(index)` and `paramStyle()`

- `placeholder(index)` returns `"?"` for **every** index. SQLite uses positional-
  anonymous `?` placeholders; the index is ignored.
- `paramStyle()` returns `POSITIONAL_ANONYMOUS` (PEP 249 "qmark").

This is exactly what a JDBC-backed SQLite build emits; routing it through the seam
makes the Postgres `$N`, MySQL `?`, and named `@pN` / `:pN` styles additive later
(§7). Nothing in the conformance corpus changes for SQLite — the rendered token is
still `?`.

### 6.4 `metadataDdl()`

Returns exactly these two statements, in this order:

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

DDL decisions and their rationale:

- **`sprout_history.id` → `INTEGER PRIMARY KEY AUTOINCREMENT`.** This is SQLite's
  auto-increment idiom and the direct counterpart to Postgres' `BIGINT GENERATED
  ALWAYS AS IDENTITY`. The column **MUST** be declared `INTEGER` (not `BIGINT`)
  for the `AUTOINCREMENT` keyword to apply: `INTEGER PRIMARY KEY` is the SQLite
  rowid alias, and `AUTOINCREMENT` only attaches to that exact spelling. Values
  are 64-bit internally, so capacity matches the Postgres `BIGINT` form. A port
  that "modernizes" this to `BIGINT` silently disables auto-increment and is
  non-conforming.
- **`applied_at TEXT DEFAULT CURRENT_TIMESTAMP`.** SQLite has no native date/time
  type; `CURRENT_TIMESTAMP` produces a UTC `YYYY-MM-DD HH:MM:SS` text value.
  Storing it as `TEXT` is the SQLite-idiomatic realization of the `format.md` §11
  logical "timestamp, defaults to now" semantics. Consumers MUST treat
  `applied_at` as an opaque applied-time string, not a typed timestamp (§6.5).
- **All string columns → `TEXT`.** SQLite's dynamic typing makes `VARCHAR(n)`
  length a no-op, so `TEXT` is the honest SQLite type for `file_name`, `checksum`,
  `table_name`, `action`, and `record_key`. The logical `record_key` width-1024
  cap from `format.md` §11 is a *format-level* constraint the engine respects when
  serializing; SQLite does not enforce it at the column, which is acceptable — the
  cap bounds history-row size, it is not a storage guarantee.
- **`record_key` holds canonical JSON as plain `TEXT`.** Per `format.md` §11.2,
  `record_key` is the canonical-JSON identity string (e.g.
  `{"code":"electronics"}`), stored as **opaque text** — **not** a SQLite JSON1
  value. No JSON functions, no validation: the engine produces the string and the
  column stores it verbatim.
- **`checksum TEXT`.** Lowercase-hex MD5, 32 characters, from `format.md` §12.
  `TEXT`, no length constraint needed.

### 6.5 Operational notes (SQLite)

- **Idempotent, no locking risk.** Both statements are `IF NOT EXISTS`. The first
  run creates two small, empty tables (no data, no backfill, sub-millisecond),
  taking only a brief write lock for the `CREATE`; there is no table rewrite and
  no index build of consequence. Subsequent runs are metadata no-ops. There is
  nothing to roll back beyond the implicit DDL transaction.
- **No migration of existing rows.** This DDL only *creates* the metadata tables
  when absent; it never alters an existing `sprout_*` table. There is no
  column-type migration to sequence. (A project that already has Postgres-shaped
  `sprout_*` tables and switches to SQLite is a fresh SQLite database, not an
  in-place dialect migration — out of scope and not a real workflow.)
- **Opaque timestamp on cross-dialect reads.** SQLite stores `applied_at` as text
  while Postgres/MySQL store a native timestamp. Any cross-dialect consumer of
  `sprout_history` MUST treat `applied_at` as an opaque applied-time value; the
  conformance suite MUST NOT assert a native timestamp type on it.

---

## 7. Extensibility — additive by construction

Adding the PostgreSQL and MySQL dialects, and the named paramstyles used by some
.NET/Python drivers, is **purely additive**: each is a new implementation of the
**unchanged** five-operation interface. No method is added, removed, or re-signed;
no engine call site changes. This additivity is a normative property of the
contract, not an aspiration.

### 7.1 PostgreSQL dialect sketch

- `name()` → `"postgres"`.
- `quote(id)` → ANSI `"` with `""` escaping — identical rule to SQLite, so the
  quoting behavior is effectively shared.
- `paramStyle()` → `POSITIONAL_NUMBERED`; `placeholder(i)` → `"$" + i`.
- `metadataDdl()` → the same two logical tables spelled with `BIGINT GENERATED
  ALWAYS AS IDENTITY` for `sprout_history.id`, `TIMESTAMP DEFAULT
  CURRENT_TIMESTAMP` (or `TIMESTAMPTZ`) for `applied_at`, and `VARCHAR(1024)` for
  `record_key`.

### 7.2 MySQL dialect sketch

- `name()` → `"mysql"`.
- `quote(id)` → backtick (`` ` ``) with `` ` `` doubled — the **only** target
  dialect needing a different quote character, and the seam already isolates
  exactly that via `quote(id)`.
- `paramStyle()` → `POSITIONAL_ANONYMOUS`; `placeholder(i)` → `"?"`.
- `metadataDdl()` → the same two logical tables spelled with `BIGINT
  AUTO_INCREMENT` for `sprout_history.id`, `DATETIME` / `TIMESTAMP` for
  `applied_at`, and `VARCHAR(1024)` for `record_key`.

### 7.3 Named paramstyles (Python / .NET ports)

A driver requiring named binds returns `paramStyle() = NAMED` and
`placeholder(i) = "@p" + i` (or `":p" + i`). Because `placeholder()` is already
the single bind-render point and its signature is paramstyle-agnostic, this is
additive **at the implementation level with zero interface change** — exactly what
the seam exists to guarantee.

### 7.4 The additivity guarantee and its tripwire

Every axis the seam exposes was chosen because a target dialect/driver differs
from SQLite on it; nothing any target needs is missing. Generalizing from the
original `?`-vs-`$N` axis to the full paramstyle set is the planned, deliberate
use of the seam's extension point: `placeholder()`'s contract was always
paramstyle-agnostic, plus one non-rendering descriptor (`paramStyle()`).

The tripwire for mis-scope is a **sixth** operation surfacing in a later port. If
a new dialect or driver cannot be expressed with these five operations without a
signature change, the seam is wrong and MUST be revisited rather than silently
widened. Two temptations to resist specifically:

- **A `coerce()` / `bindValue()` operation** to "centralize" type handling — this
  widens the seam into per-driver apply logic (§3). Keep coercion in the driver
  layer.
- **A bare `quoteChar()` getter** in place of `quote(id)` — this loses the ability
  to express a non-doubling escape rule and re-leaks quoting assembly into the
  engine (§4.2). Keep the `quote(id)` operation shape.

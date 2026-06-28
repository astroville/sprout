---
title: "Dialect seam + SQLite implementation"
slug: dialect-seam
type: feature
status: planning
size: large
parent: sprout-foundation
depends-on: [spec-format-doc]
tags: [dialect, abstraction, sqlite, seam]
---
# Dialect seam + SQLite implementation

## Summary

`format.md` (designed in `spec-format-doc`) declares that a small set of SQL
varies by database engine and delegates that variance to a **dialect seam**
without specifying any concrete dialect. This spec designs that seam: a tiny,
language-neutral abstraction that isolates exactly the SQL each engine spells
differently, plus the **one** concrete implementation it ships with — **SQLite**.

The seam is described in **language-neutral** terms (a Java `interface`, a Go
`interface`, a Rust `trait` — each lib realizes it idiomatically). It is the
contract every Sprout engine re-implements; this design fixes its surface so the
Java, Go, and Rust libs cannot drift on what "the dialect" means.

The seam covers exactly four points of variance that the current Java code bakes
in (`SeedExecutor.java`):

1. **Metadata-table DDL** — `sprout_checksum` / `sprout_history` creation. The
   logical schema is fixed by `format.md` §11; the *identity/auto-increment
   clause*, *timestamp type/default*, and the idempotent `CREATE TABLE IF NOT
   EXISTS` spelling vary. Java's `BIGINT GENERATED ALWAYS AS IDENTITY`
   (`SeedExecutor.java:134`) is Postgres/H2-only and must move behind the seam.
2. **Identifier quoting** — always-quote per `format.md` §14 (corrected fix #4).
   The seam supplies the quote character and escaping rule. Java's partial
   `RESERVED_WORDS` set (`SeedExecutor.java:376-390`) is **dropped entirely** —
   always quote, never consult a word list.
3. **Parameter binding / paramstyle** — the find/insert/update/delete DML is
   mostly portable parameterized SQL, but the *bind token* varies by both axis
   and naming: positional-anonymous `?` (SQLite, MySQL), positional-numbered
   `$N` (Postgres), and named `@p{N}` / `:p{N}` (some .NET and Python drivers).
   The seam renders the i-th bind token so the engine stays style-agnostic and
   every paramstyle slots in additively. Type-coercion of bound *values* stays in
   the lib's driver layer, not the seam — but this spec names where the line
   falls so engine logic and driver logic don't blur.
4. **Narrowness as a constraint** — the parameter-binding point above is split
   across two of the seam's operations (`placeholder()` renders the token,
   `paramStyle()` describes the style), bringing the seam to a deliberate **five
   operations, no more**. Anything that does not genuinely vary across the target
   dialects/drivers stays in the engine.

**Scope boundary:** this spec delivers the **seam interface + the SQLite
implementation only**. Postgres and MySQL are the separate Tier-1 spec
`dialect-pg-mysql` and are explicitly out of scope here. The interface is
designed so adding them later is **purely additive** — no signature change — and
that additivity is an acceptance criterion.

## Goals

- Define the seam's surface as the **smallest** set of operations that genuinely
  vary across SQLite / Postgres / MySQL, described language-neutrally so Java,
  Go, and Rust each implement the same contract.
- Deliver one concrete dialect — **SQLite** — with full, exact DDL and
  quoting/escaping rules, validating the seam against a real second dialect
  (SQLite's `AUTOINCREMENT` differs from the original Postgres-flavored
  `GENERATED ALWAYS AS IDENTITY`, so SQLite is the forcing function that proves
  the seam can express the variance cleanly).
- Move **all** dialect-specific SQL behind the seam, so no baked-in DDL or
  quoting remains in the apply path.
- Design for additive extension: `dialect-pg-mysql` adds two implementations of
  the *same* interface and changes no caller and no signature.

Non-goals are listed under **Boundaries**.

## The seam surface (operation-by-operation)

The seam is an interface/trait with **five** operations. Each entry states the
language-neutral signature, *what varies and why*, and what stays out.

Language-neutral signatures (pseudocode; the lib renders these as a Java
`interface`, Go `interface`, or Rust `trait`):

```text
interface Dialect:

    # (1) Metadata-table DDL — idempotent CREATE statements for the two
    #     sprout_* tables, in execution order.
    metadataDdl() -> List<String>

    # (2) Identifier quoting — always-quote one identifier (table or column).
    quote(identifier: String) -> String

    # (3) Placeholder — render the bind token for the Nth (1-based) parameter,
    #     in this dialect's paramstyle (anonymous `?`, numbered `$N`, or
    #     named `@p{N}` / `:p{N}`).
    placeholder(index: Int) -> String

    # (4) Param style — a declarative descriptor of the paramstyle, for ports /
    #     conformance / driver wiring that need to know the style without
    #     rendering a token. Not SQL-bearing on its own.
    paramStyle() -> ParamStyle

    # (5) Name — a stable dialect identifier, for diagnostics / fixture
    #     selection in the conformance suite. Not SQL-bearing.
    name() -> String

# Enum of paramstyles the seam must be able to express.
enum ParamStyle:
    POSITIONAL_ANONYMOUS   # ? ? ?        (SQLite, MySQL; PEP 249 "qmark")
    POSITIONAL_NUMBERED    # $1 $2 $3     (Postgres native protocol)
    NAMED                  # @p1 / :p1    (some .NET and Python drivers)
```

### (1) `metadataDdl() -> List<String>`

**What it returns.** The ordered list of `CREATE TABLE IF NOT EXISTS` statements
that create `sprout_checksum` then `sprout_history`, idempotently. The engine
runs them (in order) before any checksum/history access — replacing the inline
DDL in `ensureSproutTables` (`SeedExecutor.java:124-142`).

**What varies, and why it must be behind the seam.** The *logical* schema is
fixed by `format.md` §11 (column names, semantics, `record_key` width 1024). The
*spelling* varies on three axes:

- **Identity / auto-increment clause** for `sprout_history.id`. SQLite uses
  `INTEGER PRIMARY KEY AUTOINCREMENT`; Postgres/H2 use `BIGINT GENERATED ALWAYS
  AS IDENTITY`; MySQL uses `BIGINT AUTO_INCREMENT`. This is the most
  dialect-specific line in the whole engine (catalog §10) and the canonical
  proof the seam is needed.
- **Timestamp type and default** for `applied_at`. SQLite uses `TEXT DEFAULT
  CURRENT_TIMESTAMP` (SQLite stores no native timestamp; `CURRENT_TIMESTAMP`
  yields an ISO-8601-ish `YYYY-MM-DD HH:MM:SS` UTC string). Postgres uses
  `TIMESTAMP DEFAULT CURRENT_TIMESTAMP` (or `TIMESTAMPTZ`); MySQL uses
  `DATETIME`/`TIMESTAMP`.
- **`record_key` storage.** Width 1024 is fixed; the column type carrying the
  canonical-JSON string is `TEXT` on SQLite (which ignores the length anyway),
  `VARCHAR(1024)` on Postgres/MySQL. `record_key` holds the canonical-JSON
  identity string from `format.md` §11 — not a native JSON type; plain text.

**Why a list of full statements, not a per-axis getter.** An earlier shape would
have the seam return *just* the identity clause and *just* the timestamp clause
and have the engine assemble the DDL string. That leaks DDL-assembly (a
dialect-shaped concern) back into the engine and forces the engine to know each
dialect's column-ordering and constraint syntax. Returning whole statements
keeps **all** DDL spelling on the dialect side; the engine only executes. This
is the correct seam boundary: the engine knows *which logical tables exist*; the
dialect knows *how to spell their creation*.

**Idempotency.** Every statement MUST be `CREATE TABLE IF NOT EXISTS` so repeated
runs are no-ops — the engine calls this defensively (as Java does at
`isAlreadyApplied`, `SeedExecutor.java:109`). No locking concern: `CREATE TABLE
IF NOT EXISTS` on an existing table is a cheap metadata read on all three
engines; on first creation it is a trivial DDL with no backfill.

### (2) `quote(identifier: String) -> String`

**Contract.** Given an identifier (table or column name, already case-folded to
lowercase per `format.md` §7), return it **always quoted** with the dialect's
quote character, with any embedded quote character **escaped by doubling**. This
realizes `format.md` §14's corrected always-quote rule and replaces
`quoteIdentifier` (`SeedExecutor.java:376-379`).

Exact function contract:

```text
quote(id):
    q   = dialect quote char           # " for SQLite/Postgres, ` for MySQL
    esc = id with every occurrence of q replaced by q+q   # doubled
    return q + esc + q
```

- **Always quote.** No reserved-word check, no word list. The Java
  `RESERVED_WORDS` set is **deleted** — not ported. Quoting is unconditional.
- **Escape by doubling.** An embedded `"` becomes `""` (ANSI), an embedded `` ` ``
  becomes ` `` ` (MySQL). This is the only correct way to carry an identifier
  that contains the quote char.
- **What varies:** only the quote character. The escaping *rule* (double the
  quote char) is identical across all three dialects; only the *char* differs.
  So the seam needs to expose only the char — but the spec models the operation
  as `quote(id)` (not a `quoteChar()` getter) so the dialect owns the whole
  quoting+escaping behavior and a hypothetical future dialect with a non-doubling
  escape rule remains expressible without an engine change.

**Why this is a single operation, not "quote char + escape rule" getters.**
Same reasoning as `metadataDdl`: expose behavior, not fragments. The engine
calls `dialect.quote(col)` wherever it builds SQL (`findRecord`,
`insertRecord`, `updateRecord`, `deleteRecord` — `SeedExecutor.java:216-217,
238-239, 256-259, 271-272`); it never assembles quote characters itself.

### (3) `placeholder(index: Int) -> String` and (4) `paramStyle() -> ParamStyle`

These two operations together model **parameter binding**. They cover more than
the original `?` vs `$N` axis: four downstream language specs (`python-lib-spec`,
`csharp-lib-spec`, `go-lib`, `rust-lib`) independently found the seam must also
express parameter **style/naming**, not just positional-vs-numbered. The three
paramstyles the seam must render:

- **positional-anonymous** — `?` (SQLite, MySQL; PEP 249 "qmark"). Index ignored.
- **positional-numbered** — `$1, $2, …` (Postgres native protocol).
- **named** — `@p1, @p2, …` or `:p1, :p2, …` (some .NET drivers use `@pN`; some
  Python drivers use `:pN` / PEP 249 "named"/"pyformat").

**Design decision — `placeholder(index)` renders the token; `paramStyle()` only
describes it.** There are two candidate shapes:

1. Add a `paramStyle()` enum and have the **engine** switch on it to render
   binds, or
2. Keep `placeholder(index)` as the **single render point** and have each dialect
   return the correct token for its style, with `paramStyle()` as a *declarative
   descriptor* only.

**Chosen: option 2.** The engine MUST NOT switch on the style to build SQL — a
`switch (style) { qmark -> "?"; numbered -> "$"+i; named -> "@p"+i }` in the
engine re-leaks paramstyle spelling back into the apply path, the exact failure
mode this seam guards against. Instead the engine calls `placeholder(i++)` at
each bind site and gets back the right token already rendered (`?`, `$3`, `@p3`).
The dialect owns the whole rendering. `paramStyle()` exists as a **non-rendering**
descriptor for the cases where a consumer needs to *know* the style without
emitting a token — driver wiring (a Python driver configured for `paramstyle =
"named"`), conformance fixture selection, and diagnostics. It returns an enum;
it never builds SQL on its own. This keeps a single SQL-render path
(`placeholder`) and adds the descriptor purely additively.

**Why `placeholder` already covers all three styles without a signature change.**
The contract was always "render the bind token for the 1-based i-th parameter."
That contract is paramstyle-agnostic by construction: anonymous returns `"?"`
(index ignored), numbered returns `"$" + i`, named returns `"@p" + i` (or
`":p" + i`). The DML-assembly code in the engine already walks parameters in
order and calls `placeholder(i++)`; nothing about the call site changes when a
dialect's style changes. So generalizing from `?`-vs-`$N` to full paramstyle is
**additive to the existing operation**, plus one new descriptor operation — no
existing signature breaks.

**Scope note — keep this minimal.** The *heavy* DML (the find/insert/update/
delete SQL, change detection, FK resolution, transaction handling) is **engine
logic, not seam**. It is portable as parameterized SQL and stays in the engine.
The seam touches DML only at the placeholder token. The Java reference, on JDBC,
has every dialect return `"?"` (`paramStyle()` = `POSITIONAL_ANONYMOUS`); the
operations exist so the *contract* is fixed now and the Postgres `$N`, MySQL `?`,
and per-driver named styles in the Python/.NET ports are additive later.

**Type-coercion and NULL binding stay in the lib's driver layer, NOT the seam.**
Whether a YAML integer binds as `INTEGER` vs `NUMERIC`, how booleans map (SQLite
has no boolean type — it stores 0/1; Postgres has native `boolean`), and how NULL
is bound are **driver/lib concerns**, governed by `format.md` §6's value
semantics (the engine normalizes both sides of a comparison) and the lib's
binding code. The seam does **not** expose a `coerce()` or `bindValue()`
operation: coercion is not a small fixed set of dialect SQL spellings, it is
per-driver behavior best handled where the lib already owns the
prepared-statement binding. Putting it in the seam would widen the seam into
apply logic — exactly the failure mode this spec guards against. This spec
*names* the concern so the lib author handles it at the driver layer; it is not a
seam operation.

### (5) `name() -> String`

**Contract.** A stable lowercase dialect identifier (`"sqlite"`, later
`"postgres"`, `"mysql"`). Not SQL-bearing. Used by the conformance suite to
select dialect-specific expected fixtures and by diagnostics/logging. Trivial,
but belongs on the interface so the conformance harness can ask a dialect what it
is without a side channel.

### Surface summary

| Operation | Returns | What varies | Engine call sites it replaces |
|---|---|---|---|
| `metadataDdl()` | ordered `CREATE TABLE IF NOT EXISTS` statements | identity clause, timestamp type/default, record_key column type | `ensureSproutTables` (`SeedExecutor.java:124-142`) |
| `quote(id)` | always-quoted, escaped identifier | quote character only | `quoteIdentifier` + all four DML builders (`:216-217,238-239,256-259,271-272,376-379`) |
| `placeholder(i)` | rendered bind token for the i-th param | paramstyle: `?` / `$N` / `@p{N}`·`:p{N}` | the `"?"` literals in `insertRecord`/`findRecord`/`updateRecord`/`deleteRecord` |
| `paramStyle()` | `ParamStyle` enum descriptor | which of the three styles this dialect uses | (new — descriptor for ports/conformance/driver wiring) |
| `name()` | dialect id string | the string | (new — no Java equivalent) |

Five operations. Nothing else varies across the target dialects/drivers; nothing
else belongs in the seam. `placeholder` is the single SQL-render point for binds;
`paramStyle` only *describes* the style (it never renders), so the engine has one
bind-rendering path and the descriptor is purely additive.

## The SQLite concrete implementation

The single shipped dialect. Full, exact behavior below.

### `name()`

Returns `"sqlite"`.

### `quote(identifier)`

Quote character: ANSI double-quote `"`. Escape rule: double an embedded `"`.

```text
quote(id) = "\"" + id.replace("\"", "\"\"") + "\""
```

Examples (identifiers arrive already lowercased per `format.md` §7):

- `quote("order")` → `"order"` (always quoted, no reserved-word check)
- `quote("date")` → `"date"` (Java emitted this bare and broke; now quoted)
- `quote("category_id")` → `"category_id"`
- `quote("weird\"name")` → `"weird""name"` (embedded quote doubled)

SQLite accepts ANSI double-quoted identifiers natively, so this is the correct
quote char for SQLite (shared with Postgres; MySQL is the backtick outlier).

### `placeholder(index)` and `paramStyle()`

`placeholder(index)` returns `"?"` for every index (SQLite uses positional
anonymous `?` placeholders; the index is ignored). `paramStyle()` returns
`POSITIONAL_ANONYMOUS` (PEP 249 "qmark"). This is identical to what the engine
hardcoded before, now routed through the seam so Postgres `$N`, MySQL `?`, and the
named styles in the .NET/Python ports are additive. **Nothing in conformance
changes for SQLite** — the rendered token is still `?`.

### `metadataDdl()`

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
  ALWAYS AS IDENTITY` (catalog §10, the canonical dialect-lock-in line). Note:
  in SQLite the column **must** be declared `INTEGER` (not `BIGINT`) for the
  `AUTOINCREMENT` keyword to apply — `INTEGER PRIMARY KEY` is the rowid alias and
  `AUTOINCREMENT` only attaches to that exact spelling. Values are 64-bit
  internally, so capacity matches the Postgres `BIGINT` form.
- **`applied_at TEXT DEFAULT CURRENT_TIMESTAMP`.** SQLite has no native date/time
  type; `CURRENT_TIMESTAMP` produces a UTC `YYYY-MM-DD HH:MM:SS` text value.
  Storing it as `TEXT` is the SQLite-idiomatic choice and keeps the logical
  "timestamp, defaults to now" semantics of `format.md` §11. Engines reading
  these rows treat `applied_at` as an opaque applied-time string.
- **All string columns → `TEXT`.** SQLite's dynamic typing makes `VARCHAR(n)`
  length a no-op; `TEXT` is the honest SQLite type for `file_name`, `checksum`,
  `table_name`, `action`, and `record_key`. The logical `record_key` width-1024
  cap from `format.md` §11 is a *format-level* constraint the engine respects
  when serializing; SQLite does not enforce it at the column, which is fine — the
  cap exists to bound history-row size, not as a storage guarantee.
- **`record_key` holds canonical JSON as plain `TEXT`.** Per `format.md` §11/#3,
  `record_key` is the canonical-JSON identity string (e.g.
  `{"code":"electronics"}`), stored as opaque text — **not** a SQLite JSON1
  value. No JSON functions, no validation; the engine produces the string, the
  column stores it verbatim.
- **`checksum TEXT`.** Lowercase-hex MD5 (32 chars) from `format.md` §12. `TEXT`,
  no length constraint needed.

Operational notes:

- **Idempotent, no locking risk.** Both statements are `IF NOT EXISTS`. First run
  creates two small tables (no data, no backfill, sub-millisecond). Subsequent
  runs are metadata no-ops. SQLite takes a brief write lock for the `CREATE` on
  first run only; there is no table rewrite, no index build of consequence, and
  nothing to roll back beyond the implicit DDL transaction.
- **No migration of existing rows.** This DDL only *creates* the metadata tables
  when absent. It never alters an existing `sprout_*` table, so there is no
  column-type migration to sequence. (If a project already has Postgres-shaped
  `sprout_*` tables and switches to SQLite, that is a fresh SQLite database, not
  an in-place dialect migration — out of scope and not a real workflow.)

### Where the SQLite dialect plugs in

The engine holds a single `Dialect` reference (constructor-injected; default
SQLite for the SQLite build). Every place the Java code spells dialect SQL today
routes through it:

- `ensureSproutTables` runs `dialect.metadataDdl()` statements instead of the two
  inline heredocs (`SeedExecutor.java:124-142`).
- `quoteIdentifier` is **deleted**; call sites call `dialect.quote(...)`
  (`:216-217, 238-239, 256-259, 271-272`). `RESERVED_WORDS` is deleted.
- The `"?"` literals in the four DML builders become `dialect.placeholder(i)`.

This is the Java-side shape; Go and Rust re-implement the *same* five-operation
interface natively. (The Java backport of the quoting correction itself — dropping
the reserved-word list — is tracked by `java-conformance-wiring` per
`spec-format-doc`; this spec defines the seam those backports target.)

## Extensibility — how Postgres / MySQL and other paramstyles slot in additively

`dialect-pg-mysql` (Tier 1, separate spec) adds two more implementations of the
**unchanged** five-operation interface. No method is added, removed, or
re-signed; no engine call site changes. Concretely:

- **Postgres dialect:** `name() = "postgres"`; `quote` uses `"` with `""`
  escaping (identical rule to SQLite, so the quoting code is effectively shared);
  `paramStyle() = POSITIONAL_NUMBERED`, `placeholder(i) = "$" + i`;
  `metadataDdl()` returns the `BIGINT GENERATED ALWAYS AS IDENTITY` +
  `TIMESTAMP`/`VARCHAR(1024)` form.
- **MySQL dialect:** `name() = "mysql"`; `quote` uses backtick `` ` `` with
  ` `` ` escaping (the only dialect needing a different quote char — and the seam
  already isolates exactly that); `paramStyle() = POSITIONAL_ANONYMOUS`,
  `placeholder(i) = "?"`; `metadataDdl()` returns the `BIGINT AUTO_INCREMENT` +
  `DATETIME`/`VARCHAR(1024)` form.

**Named paramstyles (Python / .NET ports).** The Tier-2 port specs
(`python-lib-spec`, `csharp-lib-spec`) realize the `NAMED` style for drivers that
require it: a dialect returns `paramStyle() = NAMED` and `placeholder(i) =
"@p" + i` (or `":p" + i`). Because `placeholder` is already the single
bind-render point and its signature is style-agnostic, this is **additive at the
implementation level with zero interface change** — exactly what the foundation
seam exists to guarantee, so all downstream libs (`go-lib`, `rust-lib`,
`python-lib-spec`, `csharp-lib-spec`) implement one consistent interface from day
one.

Every axis the seam exposes was chosen precisely because a target dialect/driver
differs on it from SQLite; nothing any of them need is missing. That is the
additivity guarantee, and it is an acceptance criterion below. The paramstyle
generalization here is the planned, deliberate use of the seam's extension point
(the original draft flagged "a fifth operation surfacing later" as the tripwire;
this is that extension arriving as a clean additive change — `placeholder`'s
contract was always paramstyle-agnostic, plus one new non-rendering descriptor —
not a mis-scope). A *sixth* operation surfacing in a later port would be the new
tripwire.

## Acceptance Criteria

- THE SYSTEM SHALL define a dialect seam as an interface/trait with exactly five
  operations — `metadataDdl()`, `quote(identifier)`, `placeholder(index)`,
  `paramStyle()`, `name()` — covering every point where SQL varies across the
  target dialects/drivers and nothing that does not vary.
- THE SYSTEM SHALL render parameter binds through a single operation,
  `placeholder(index)`, that returns the correct token for the dialect's
  paramstyle — positional-anonymous `?`, positional-numbered `$N`, or named
  `@p{N}` / `:p{N}` — and SHALL expose `paramStyle()` only as a non-rendering
  descriptor, so the engine never switches on paramstyle to build SQL.
- THE SYSTEM SHALL deliver one concrete dialect implementation, **SQLite**, with
  full `metadataDdl()` statements, `quote`/escaping, `placeholder` (anonymous
  `?`), `paramStyle` (`POSITIONAL_ANONYMOUS`), and `name`.
- WHERE the SQLite dialect renders a bind THE SYSTEM SHALL return anonymous `?`
  so that nothing in the conformance corpus changes for SQLite.
- WHEN the SQLite dialect's `metadataDdl()` runs THE SYSTEM SHALL create
  `sprout_checksum` and `sprout_history` idempotently via `CREATE TABLE IF NOT
  EXISTS`, with `sprout_history.id` as `INTEGER PRIMARY KEY AUTOINCREMENT`,
  `applied_at` as `TEXT DEFAULT CURRENT_TIMESTAMP`, and `record_key` as `TEXT`
  holding canonical-JSON.
- THE SYSTEM SHALL quote **every** identifier unconditionally using the dialect's
  quote character with embedded-quote escaping by doubling, and SHALL NOT consult
  any reserved-word list (the Java `RESERVED_WORDS` set is removed, not ported).
- WHERE the SQLite dialect quotes an identifier THE SYSTEM SHALL use ANSI
  double-quote `"` with `""` escaping.
- THE SYSTEM SHALL move all dialect-specific SQL (metadata DDL, identifier
  quoting, bind placeholders) behind the seam so no baked-in dialect SQL remains
  in the apply path.
- THE SYSTEM SHALL keep value type-coercion and NULL binding in the lib's driver
  layer (governed by `format.md` §6), and SHALL NOT expose a coercion or
  value-binding operation on the seam.
- THE SYSTEM SHALL design the seam so that adding the Postgres and MySQL
  dialects (`dialect-pg-mysql`) and the named paramstyles used by the Python/.NET
  ports is **purely additive**: new implementations of the same five-operation
  interface, with no change to any method signature and no change to any engine
  call site.
- THE SYSTEM SHALL keep Postgres and MySQL implementations, and the full
  multi-paramstyle realization (`$N`, named `@p{N}`/`:p{N}`), out of scope for
  this spec — they are delivered by `dialect-pg-mysql` and the Tier-2 port specs;
  this spec ships only the additive seam surface plus the SQLite implementation.

## Boundaries

- **Not** implementing Postgres or MySQL dialects — that is `dialect-pg-mysql`
  (Tier 1). This spec ships SQLite only and designs the interface for additive
  extension.
- **Not** defining value type-coercion, boolean mapping, or NULL-binding behavior
  as seam operations — those are driver-layer concerns per `format.md` §6, named
  here but implemented in the lib's binding code.
- **Not** specifying the find/insert/update/delete DML, change detection, FK
  resolution, transaction/rollback, checksum, or discovery logic — that is engine
  logic fixed by `format.md`, portable as-is, and not part of the seam.
- **Not** authoring `/spec/format.md` (that is `spec-format-doc`) nor backporting
  the corrected quoting into the Java reference engine (that is
  `java-conformance-wiring`). This spec defines the seam those efforts target.
- **Not** adding a configurable PK name, alternate quote modes, or any speculative
  dialect feature beyond the five operations the three target dialects actually
  require.
- **Not** migrating existing Postgres-shaped `sprout_*` tables to SQLite in place
  — not a real workflow; a SQLite build is a fresh SQLite database.

## Risks

- **Seam scoped too wide or too narrow.** Too wide leaks apply logic into
  dialects; too narrow forces dialect-specific hacks back into the engine. The
  SQLite implementation is the forcing function — if SQLite needs something the
  five operations can't express cleanly, the seam is wrong. Mitigation: this spec
  designs PG/MySQL on paper alongside SQLite to triangulate the surface; a fifth
  operation surfacing in `dialect-pg-mysql` is the tripwire.
- **`AUTOINCREMENT` spelling trap.** SQLite's `AUTOINCREMENT` only applies to a
  column declared exactly `INTEGER PRIMARY KEY` — using `BIGINT` silently
  disables it. The DDL above is exact; a port that "modernizes" it to `BIGINT`
  breaks auto-increment. Called out in the DDL rationale.
- **Quote-char-only escaping assumption.** The seam models escaping as
  "double the quote char," which holds for ANSI `"` and MySQL backtick. A future
  dialect with a different escape rule is still expressible because `quote(id)`
  owns the whole behavior (not a bare `quoteChar()` getter) — but a lib author who
  shortcuts to "just expose the char" would lose that. The `quote(id)` operation
  shape (not a char getter) is the guard; preserve it.
- **Timestamp-type divergence in history reads.** SQLite stores `applied_at` as
  text, Postgres/MySQL as a native timestamp. Any cross-dialect consumer of
  `sprout_history` must treat `applied_at` as an opaque applied-time value, not a
  typed timestamp. The conformance suite should not assert a native timestamp
  type on `applied_at`.
- **Coercion leaking toward the seam.** The temptation to add `bindValue()` /
  `coerce()` to "centralize" type handling would widen the seam into apply logic
  and couple it to per-driver behavior. Resist; keep coercion in the driver layer
  per the acceptance criterion.

## Validation

- **Interface-shape review.** Confirm the seam has exactly the five operations and
  that each maps to a real SQLite/PG/MySQL divergence (no speculative ops).
- **SQLite DDL execution test.** Run `metadataDdl()` against an in-memory SQLite
  database twice; confirm both tables are created on the first run, the second run
  is a clean no-op (idempotent), and `sprout_history.id` auto-increments across
  inserts.
- **Quoting test.** Assert `quote` always wraps (including non-reserved words like
  `category_id`), uses `"`/`""` for SQLite, and doubles an embedded quote. Assert
  no reserved-word list exists in the SQLite dialect.
- **Additivity check (design-level).** Walk the Postgres and MySQL dialect sketches
  against the unchanged interface; confirm each is expressible with no new method
  and no engine call-site change. This is the primary guard for the additivity
  acceptance criterion and the entry condition for `dialect-pg-mysql`.
- **Apply-path sweep.** Grep the engine for any remaining inline DDL, bare quote
  characters, or hardcoded `"?"` placeholders outside the seam; confirm the apply
  path is dialect-clean.

## Kickoff

The dialect seam — a five-operation interface (`metadataDdl`, `quote`,
`placeholder`, `paramStyle`, `name`) that isolates the SQL that varies across
SQLite/Postgres/MySQL — plus the one concrete SQLite implementation. Postgres and
MySQL are a later additive spec.

**Status:** planning — design complete; the seam surface and full SQLite DDL/
quoting are specified here. No code yet.

**Pick up at:** `/deliver dialect-seam` — implement the five-operation `Dialect`
interface and the SQLite impl from this spec's "SQLite concrete implementation"
section (exact DDL + `"`/`""` always-quote). Then route `ensureSproutTables`,
the four DML builders, and the `"?"` literals in `SeedExecutor.java` through it,
and delete `quoteIdentifier` + `RESERVED_WORDS`.

→ `.hero/planning/initiatives/sprout-foundation/dialect-seam.md`

**Files:** `src/main/java/dev/sprout/SeedExecutor.java:124-142` (DDL to replace),
`:376-390` (quoting + reserved-word set to delete), `:216-272` (DML call sites),
`.hero/planning/initiatives/sprout-foundation/spec-format-doc.md` (§11, §14 — the
logical schema and always-quote rule this seam realizes)
**Skip:** Postgres/MySQL dialects (that's `dialect-pg-mysql`); a `coerce()`/
`bindValue()` seam op (coercion is driver-layer, not seam); a reserved-word list
(dropped — always quote).

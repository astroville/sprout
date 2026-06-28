---
title: "TS/Node port — design-only spec"
slug: ts-lib-spec
type: feature
status: done
size: large
parent: sprout-tier2
depends-on: [spec-format-doc, seed-json-schema, conformance-suite]
tags: [typescript, node, design-only, port-spec]
---
# TS/Node port — design-only spec

> **DELIVERED.** This spec designed the TypeScript/Node port; the design has now
> been implemented as a working `@sprout/seed` package under `/typescript`. All
> 18 conformance cases pass against in-memory `better-sqlite3` (plus 14 unit
> tests; 32/32 green) and the package builds dual ESM+CJS with `.d.ts` types. No
> design question was re-decided during delivery.

## Delivered files

- `typescript/package.json`, `tsconfig.json`, `tsup.config.ts`, `vitest.config.ts`,
  `.gitignore`, `README.md` — `@sprout/seed` package scaffold (dual ESM+CJS, Node
  ≥18, peer-dep drivers, deps `js-yaml`/`ajv`/`decimal.js`).
- `typescript/src/value-equality.ts` — §6 numeric value-equality via `decimal.js`
  (the headline numeric-precision rule).
- `typescript/src/sprout-number.ts` — exact raw-text carriage for numeric scalars
  (parser-boundary precision preservation).
- `typescript/src/yaml-schema.ts` — `js-yaml` schema reading numeric scalars as
  `SproutNumber`.
- `typescript/src/loader.ts` — manifest, LF-normalized MD5 checksum, parse,
  dependsOn topo-sort.
- `typescript/src/schema-validate.ts` + `src/generated/seed-file.schema.json` —
  ajv 2020-12 structural pre-validation (schema vendored from `/spec`).
- `typescript/src/executor.ts` — three actions + five outcomes, FK resolution,
  case-folding, change detection, partial-update, history.
- `typescript/src/dialect.ts` — dialect seam + SQLite impl.
- `typescript/src/adapter.ts`, `src/adapters/sqlite.ts` — async `DatabaseAdapter`
  + `better-sqlite3` adapter (sync wrapped).
- `typescript/src/apply.ts` — `apply()` entry point + per-file transaction driver.
- `typescript/src/ordered-map.ts`, `record-key.ts`, `errors.ts`, `types.ts`,
  `index.ts` — ordering carrier, canonical-JSON record_key, errors, public types.
- `typescript/test/conformance.test.ts` — Node conformance runner (18 cases).
- `typescript/test/value-equality.test.ts`, `test/record-key.test.ts` — unit tests.
- `typescript/scripts/sync-schema.mjs` — copies `/spec` schema into the package.

## Summary

Sprout is a YAML database-seeding engine that today exists only in Java
(`src/main/java/dev/sprout/`). The polyglot program turns the **behavior** —
codified in `/spec/format.md` (`spec-format-doc`) and the shared conformance
corpus (`conformance-suite`) — into the product. This spec designs the **TS/Node
engine**: an in-process library a Node application calls at startup, handing it
**its own** database connection, exactly as the Java engine takes a JDBC
`Connection`.

The TS port is the **hardest numeric match in the whole program**. Java's
corrected value-equality rule (`format.md` §6) compares DB `DECIMAL`/`BIGINT`
values against YAML numbers *by value*. JavaScript's only general number type is
the IEEE-754 double, which **cannot exactly represent** many decimals (`0.1`,
`1300.05`) or integers beyond 2^53. A port that compares via `number` will
mis-detect changes — spurious UPDATEs, or worse, *missed* UPDATEs where two
distinct DB values collapse to the same double. This spec makes the
decimal-as-string / `bigint` comparison rule **normative**; it is the standout
design decision and the reason this spec exists as its own artifact rather than
a thin port note.

Three design pillars:

1. **`apply()` over a caller-owned connection**, abstracted by a small **driver
   adapter** so the same engine drives `better-sqlite3` (sync), `pg` (async),
   and `mysql2` (async). Node has no single DB-API standard, so the adapter is
   the seam that the dialect seam's `placeholder()` (`?` vs `$1`) plugs into.
2. **A normative numeric-precision rule** built on canonical decimal *strings*
   and `bigint`, never on `number` for value-equality.
3. **The five corrected behaviors** (`format.md`) realized idiomatically in JS,
   plus **ajv** JSON-Schema pre-validation and **js-yaml** parsing tuned so the
   parser does not silently destroy precision before the engine ever sees a value.

Together with `python-lib-spec` it proves the harness ports to a second non-JVM,
non-systems language family before implementation budget is committed.

## Goals

- **Mirror the caller-owns-the-connection contract.** `apply()` accepts the
  application's own live DB connection/handle and runs in-process at startup —
  no connection management, no pooling, no DSN parsing inside the engine.
- **Define a driver adapter** that normalizes the three common Node drivers
  (sync `better-sqlite3`, async `pg`, async `mysql2`) over their differences in
  execution model and placeholder syntax, and wire it to the dialect seam.
- **Commit normatively to a numeric-equality mechanism** that reproduces
  `format.md` §6 value-equality (`1300` == `1300.00` == `1.3e3`) and handles
  large integers (`bigint`) **without precision loss** — the headline risk.
- **Realize the five corrected behaviors** (case-folding, value-equality,
  `record_key` canonical JSON, always-quote, LF-normalized checksum) in
  idiomatic TypeScript, plus the kept hard-failure behaviors.
- **Specify YAML parsing (js-yaml) and ajv pre-validation** precisely enough that
  the precision hazard is closed *at the parser boundary*, not patched later.
- **Pin packaging:** npm package name, ESM + CJS dual output, shipped TS types,
  supported Node versions, and a minimal dependency surface.
- **Specify the Node conformance runner** against the shared `/conformance` corpus
  using in-memory SQLite (`better-sqlite3`), including second-apply idempotency.

Non-goals are under **Boundaries**.

## Kickoff

The TypeScript/Node port of the Sprout seed engine — an in-process
`apply(connection)` library that takes the app's own DB handle, abstracts
`better-sqlite3`/`pg`/`mysql2` behind a driver adapter, and implements the
corrected `format.md` semantics. **Design-only; delivery deferred (Tier 2).**

**Status:** done — delivered as a working `@sprout/seed` package under
`/typescript`. All 18 conformance cases pass against in-memory `better-sqlite3`
plus 14 unit tests (32/32 green); package builds dual ESM+CJS with `.d.ts` types.
The headline numeric-precision rule is implemented via `decimal.js` over a
`SproutNumber` raw-text carriage + `bigint`, never `number` for value-equality.

**Picked up by:** `/deliver ts-lib-spec` — scaffolded the package, built the
value-equality module first (`src/value-equality.ts`) and unit-tested it against
the §6 table, then wired the async `apply()` over a `DatabaseAdapter` with a
`better-sqlite3` adapter and the conformance harness. See `typescript/README.md`.

→ `.hero/planning/initiatives/sprout-tier2/ts-lib-spec.md`

**Files:** `/spec/format.md` (§6 value semantics, §7 case-fold, §11 record_key,
§12 checksum, §14 quoting), `/spec/seed-file.schema.json` (ajv target),
`/conformance/RUNNER.md` + `/conformance/schema.sql` (runner contract),
`.hero/planning/initiatives/sprout-foundation/dialect-seam.md` (`placeholder()`)
**Skip:** comparing decimals/bigints via JS `number` (lossy — the core hazard);
managing the DB connection inside the engine (caller owns it); Postgres/MySQL
*conformance* targets (SQLite-only corpus).

## API design

### `apply()` signature and the caller-owns-the-connection contract

The engine's single public entry point mirrors Java's `Sprout.apply(connection)`:
the application opens, owns, and closes its own DB connection; Sprout borrows it,
runs the seed pass in-process at startup, and returns a structured result. The
engine **never** opens a connection, parses a DSN, or manages a pool.

The public surface (TypeScript signatures; final names fixed at delivery but the
shape is normative):

```ts
// The caller wraps its own driver handle in the matching adapter and passes it.
export interface SproutOptions {
  basePath?: string;          // default "db/seed/"
  force?: boolean;            // bypass checksum-skip, re-run all entries (§12)
  recordHistory?: boolean;    // default true
  dialect?: Dialect;          // defaults to the adapter's native dialect
}

export interface EntryResult {
  file: string;
  table: string;
  key: Record<string, unknown>;
  outcome: 'INSERTED' | 'UPDATED' | 'DELETED' | 'SKIPPED' | 'FAILED';
}

export interface FileResult {
  name: string;
  success: boolean;
  results: EntryResult[];
}

export interface ApplyResult {
  files: FileResult[];
}

// THE entry point. Async — see "Sync vs async decision" below.
export function apply(
  db: DatabaseAdapter,
  options?: SproutOptions,
): Promise<ApplyResult>;
```

The caller-facing call site reads like Java's, adapted to Node:

```ts
import { apply, sqliteAdapter } from '@sprout/seed';
import Database from 'better-sqlite3';

const db = new Database('app.db');          // app owns the handle
await apply(sqliteAdapter(db));             // Sprout borrows it
// app keeps using `db` afterward
```

Normative API rules:

- `apply()` MUST accept a `DatabaseAdapter` wrapping the caller's live handle and
  MUST NOT create or close the underlying connection.
- `apply()` MUST restore the connection's prior autocommit/transaction posture
  after each file (per `format.md` §10) — for drivers without an explicit
  autocommit flag, this means it MUST NOT leave a transaction open that it began.
- `apply()` MUST return an `ApplyResult` enumerating per-file, per-entry outcomes
  in apply order, so the conformance runner and application callers can inspect
  results without reading the DB. (The runner diffs `outcomes` against this.)
- Discovery/loading of `seeds.list` + seed files reads from `basePath` on the
  **filesystem** (Node `fs`), not the classpath — Node has no classpath. Default
  `db/seed/`. The discovery, topo-sort, and manifest rules are `format.md` §13
  verbatim.

### Sync vs async decision

**Decision: `apply()` is async and returns a `Promise<ApplyResult>`.** This is
the only signature that works across all three target drivers without forking the
public API.

The forcing constraint: the engine issues many sequential DB operations per entry
(existence `SELECT`, FK lookups, `INSERT`/`UPDATE`/`DELETE`, history insert,
checksum upsert, `BEGIN`/`COMMIT`). `pg` and `mysql2` are **async-only** (every
query returns a Promise); `better-sqlite3` is **sync-only** (every query returns
a value, by design — it has no async API). A sync `apply()` cannot drive `pg`/
`mysql2`; an async `apply()` can drive all three because **a sync driver is
trivially wrapped to satisfy an async interface** (`async exec()` that calls the
sync method and returns its already-resolved value), whereas the reverse is
impossible without blocking the event loop.

Therefore:

- The **engine core** is written against the **async** `DatabaseAdapter`
  interface (every adapter method returns a `Promise`).
- The **`better-sqlite3` adapter** wraps each synchronous call in an `async`
  method. There is no thread hop and no real I/O wait; the Promise resolves on
  the microtask queue. This is the "sync driver wrapped" approach.
- The **`pg` / `mysql2` adapters** pass their native Promises straight through.

Rejected alternative — a dual sync/async API (a `applySync()` for
`better-sqlite3` and `apply()` for the async drivers): doubles the engine surface,
forces every internal helper to exist in two colors ("red/blue function"
problem), and the conformance runner would need two code paths. The cost of one
`await` per op on the sync driver is negligible (microtask, no I/O); the cost of
maintaining two engines is not. **One async engine, sync drivers wrapped.**

### The driver adapter

Node has **no single DB-API standard** (unlike Python's PEP 249 / DB-API 2.0 or
Java's JDBC). `better-sqlite3`, `pg`, and `mysql2` differ on three axes the
engine cannot paper over implicitly:

| Axis | better-sqlite3 | pg | mysql2 |
|---|---|---|---|
| Execution model | **sync** (`stmt.all()`, `stmt.run()`) | **async** (`await client.query()`) | **async** (`await conn.execute()`) |
| Param placeholder | `?` (positional) | `$1, $2` (positional, 1-based) | `?` (positional) |
| Result row shape | plain object, keys = column names | `{ rows, fields }` | `[rows, fields]` |
| Returned-id / rowcount | `info.changes`, `info.lastInsertRowid` | `result.rowCount` | `result.affectedRows` |
| Native dialect | SQLite | Postgres | MySQL |

The **`DatabaseAdapter`** is the seam that normalizes all of this. It is a small
async interface the engine programs against; one concrete adapter ships per
driver. Language-neutral shape (TypeScript):

```ts
export interface QueryResult {
  rows: Array<Record<string, unknown>>;   // column-name → value, names AS RETURNED
  rowCount: number;                       // affected/returned row count
}

export interface DatabaseAdapter {
  // Execute a query with positional params already rendered against this
  // adapter's placeholder style by the engine via dialect.placeholder().
  query(sql: string, params: readonly unknown[]): Promise<QueryResult>;

  // Transaction control — restores caller posture per format.md §10.
  begin(): Promise<void>;
  commit(): Promise<void>;
  rollback(): Promise<void>;

  // The dialect this adapter binds to (drives quoting + placeholder + DDL).
  readonly dialect: Dialect;
}
```

Adapter responsibilities and rules:

- **Placeholder rendering is tied to the dialect seam.** The engine builds SQL by
  calling `dialect.placeholder(i)` for each bound parameter (`dialect-seam` §3:
  `?` for SQLite/MySQL, `$i` for Postgres). The adapter's `query()` then binds the
  params positionally. This is the single point where the `?`-vs-`$1` difference
  lives; the engine's DML builders never hardcode a placeholder token.
- **Row normalization.** Each adapter MUST return `QueryResult.rows` as an array
  of plain objects keyed by the column names **as the driver returns them**
  (the engine then lowercases per `format.md` §7 — the adapter does **not**
  case-fold). `pg` returns `result.rows` directly; `mysql2` returns
  `rows[0]` from its `[rows, fields]` tuple; `better-sqlite3` returns
  `stmt.all(...params)` for selects and an `info` object for writes (mapped to
  `rowCount = info.changes`).
- **Value typing is the precision boundary — adapters MUST preserve precision.**
  This is where the numeric hazard is fought (see next section). Each adapter
  MUST be configured so that DECIMAL/NUMERIC and BIGINT columns arrive **as
  strings or `bigint`, never as lossy `number`**:
  - `better-sqlite3`: enable BigInt support (`db.defaultSafeIntegers(true)` or
    per-statement `.safeIntegers()`) so 64-bit integers arrive as `bigint`; read
    NUMERIC-affinity columns as their stored text where the value was inserted as
    a decimal literal.
  - `pg`: register type parsers (`pg.types.setTypeParser`) for `NUMERIC` (OID
    1700) and `INT8`/`BIGINT` (OID 20) to return the **raw string** rather than
    `parseFloat`. `pg` already returns NUMERIC as a string by default and `int8`
    as a string by default — the adapter MUST NOT override that with a
    float parser.
  - `mysql2`: set `decimalNumbers: false` (the default — DECIMAL returns as a
    string) and `supportBigNumbers: true` + `bigNumberStrings: true` so BIGINT
    that exceeds the safe-integer range returns as a string. The adapter MUST NOT
    set `decimalNumbers: true`.
- **No coercion of bind values in the adapter.** Per `dialect-seam`, value
  coercion stays in the driver/binding layer, not the seam — but the engine
  produces JS-native bind values (string / number / bigint / null / boolean) and
  the adapter passes them to the driver's parameter binding unchanged. The
  adapter MUST bind `null` as SQL NULL and MUST NOT stringify it.

The engine holds one `DatabaseAdapter`. Adapters are thin and shipped in the
package (`sqliteAdapter(db)`, `pgAdapter(client)`, `mysqlAdapter(conn)`); an
application with an exotic driver can implement the interface itself.

## The numeric-precision rule (THE headline hazard)

This is the standout risk of the TS port and the section a delivery pass must
get exactly right. **`format.md` §6 mandates value-based equality.** JavaScript's
`number` is an IEEE-754 double and is the **wrong tool** for it:

- It cannot exactly represent most non-power-of-two decimals: `0.1 + 0.2 !==
  0.3`; `1300.05` and many `DECIMAL(n,2)` values are inexact.
- It loses integer precision beyond `Number.MAX_SAFE_INTEGER` (2^53 − 1):
  a `BIGINT` like `9007199254740993` becomes `9007199254740992`.
- Two **distinct** DB values can collapse to the **same** double, causing a
  *missed* change (the silent, dangerous failure), and one value can round-trip
  to a different string, causing a *spurious* change.

js-yaml compounds this: by default it parses **every** numeric scalar to
`number` (it has no decimal or bigint scalar type), so by the time the engine
sees a YAML `price: 1300.05`, precision may already be gone. The rule below
therefore governs **both** the parser boundary and the comparison.

### Normative rule

The engine MUST implement value-equality without ever routing a
precision-bearing value through `number`. The mechanism:

**Representation.** Every value that participates in change detection is
normalized to one of these JS forms before comparison:

- `null` → `null`.
- A numeric value → a **canonical decimal string** (see below) — never a
  `number` for comparison purposes.
- A boolean → `boolean`.
- A string → `string` (a YAML/DB *string*, distinct from a numeric).

**Canonical decimal string.** A numeric value (whether it arrived as a JS
`number`, a `bigint`, or a string from a NUMERIC/BIGINT column) is converted to a
canonical decimal string that is **scale- and representation-independent**:
sign, the full significant digits, no leading zeros (except a single `0` before a
decimal point), **no trailing zeros after the decimal point**, no trailing
decimal point, and exponents expanded (`1.3e3` → `"1300"`). Equality is then
**string equality of canonical forms**. So `1300`, `1300.00`, `1.3e3`, and a DB
`DECIMAL(10,2)` text `"1300.00"` all canonicalize to `"1300"` and compare equal.

**Decision — use `decimal.js` to perform the canonicalization.** The canonical
form is produced by constructing a `Decimal` from the value's **string source**
(not its `number` value) and emitting a normalized string:

- From a **string** source (DB NUMERIC text, or a YAML scalar read as a string):
  `new Decimal(str)` — exact, no precision loss.
- From a **`bigint`** source (a 64-bit integer from the driver): `new
  Decimal(bigintValue.toString())` — exact.
- From a JS **`number`** source: this path is **only** reachable for values that
  are *known* safe integers or that originated as `number` on both sides; the
  rule MUST prefer the string/`bigint` source whenever the driver or parser can
  supply one. Where a `number` is unavoidable, `new Decimal(numberValue)` is used
  but the §6 risk note (below) applies — the real fix is to *not* let a
  precision-bearing value become a `number` in the first place (parser + adapter
  config above).

`decimal.js` is chosen over hand-rolled string canonicalization because the
edge cases (exponent expansion, negative zero, very large/small magnitudes,
trailing-zero stripping) are precisely where a hand-rolled normalizer leaks bugs,
and `decimal.js` is small, dependency-free, and battle-tested. `Decimal.eq()`
gives value-equality directly, but the spec mandates emitting the **canonical
string** as the comparison key so the same form can also be diffed by the
conformance runner and logged in history without re-deriving it.

**Pairwise comparison (the §6 rule, made precise for JS):** for `(old, new)`:

1. Both `null` → **equal**.
2. Exactly one `null` → **change**.
3. Both numeric (each is `number` | `bigint` | a numeric-typed DB/string value
   the engine classifies as numeric) → canonicalize both via `decimal.js` from
   their **string/`bigint` source** and compare canonical strings → equal iff
   strings match. `1300` == `1300.00` == `1.3e3`.
4. One numeric, the other a **string that is not a numeric value** → **not
   equal** (never coerce across the type boundary, per §6 rule 4). The engine
   MUST distinguish "a YAML string `"1300"`" from "a numeric `1300`": a value's
   *origin type* (was it a YAML/DB string column, or a numeric column/scalar?)
   determines whether it is in the numeric class, **not** whether it looks
   parseable. A `VARCHAR` column holding `"1300"` compared against a YAML numeric
   `1300` is a **change** (mismatched classes).
5. Both strings → **exact** string equality.
6. Other scalars (boolean) → equality by value.

**`bigint` handling specifically.** 64-bit integer columns (`BIGINT`/`INT8`)
arrive as `bigint` (better-sqlite3 safe-integers, mysql2 big-number-strings, pg
int8 string). The engine MUST treat `bigint` as a member of the numeric class and
canonicalize it via its decimal string. A `bigint` `9007199254740993n` and a DB
`BIGINT` `9007199254740993` canonicalize to the **same** string and compare
equal — a result `number` cannot deliver.

**Parser-boundary requirement.** Because js-yaml types all numbers as `number`,
the engine MUST, for any seed value destined for a column whose value-equality
matters (it cannot know the column type a priori, so this applies generally),
**preserve the original scalar text** through parsing. Concretely (see "YAML
parsing" below): the engine reads numeric scalars as **strings** at the
js-yaml boundary (via a custom schema/type that captures the raw scalar), so a
`price: 1300.05` is carried as the string `"1300.05"` into `decimal.js`, never as
the lossy double `1300.0499999…`. This is the single most important
implementation rule in the port.

**Bind values, separately.** Change *detection* uses canonical strings. The value
actually **bound** into an INSERT/UPDATE is a separate concern: the engine binds
the value in a driver-acceptable form (for a decimal, bind the **string** so the
DB parses it at full precision; for a safe integer, a `number` is fine; for a
64-bit integer, bind a `bigint` or string per the driver). Binding MUST NOT round
a decimal through a `number`.

## Corrected behaviors in JS

The five `format.md` corrections, realized idiomatically. (Numeric value-equality
is fix #2, covered above.)

### Case-folding (§7, fix #1)

Lowercase **both** sides. The engine builds the existing-row map with
**lowercased** keys (the adapter returns driver-native column names; the engine
lowercases them via `name.toLowerCase()`), and lowercases each resolved-data key
— including synthesized `<field>_id` keys from FK resolution — before lookup and
before emitting into change detection. JS `String.prototype.toLowerCase()` is
used; the locale-independent `toLowerCase()` (not `toLocaleLowerCase()`) MUST be
used so folding is deterministic across runtimes. `userName` ↔ `username`,
converges to SKIPPED.

### Partial-update vs insert (§9)

INSERT writes the **full resolved set** in **declaration order**; UPDATE sets
**only changed fields** and MUST NOT null omitted columns. JS object key order is
**insertion order for string keys** (ES2015+ spec guarantee), so the engine
preserves declaration order naturally by building resolved data and change sets as
ordinary objects (or `Map`s) populated in document order. The engine MUST NOT use
any operation that reorders keys (no sorting, no spreading through a structure
that re-keys). The WHERE clause uses identity columns in declaration order.

### FK resolution (§8)

A top-level `data` field whose value is a **plain object** is an FK directive:
lookup table = field name, criteria = the inner object (AND-ed, scalar values
only — a non-scalar criterion is a hard failure → entry FAILED), output column =
`<field>_id` holding the referenced row's `id` (PK name defaults to `id`, after
case-folding). "Plain object" detection MUST distinguish a directive object from
other map-like values; the engine treats a value as an FK directive iff it is a
non-null, non-array object (after YAML parse, FK directives are plain objects).
Missing referenced row → entry FAILED → file rollback. Applies to top-level
`data` only (no recursion).

### `record_key` canonical JSON (§11, fix #3)

The history `record_key` MUST be canonical JSON with keys in **key-declaration
order** (the WHERE-clause order, §9), no insignificant whitespace, JSON-escaped
string values, JSON numeric form for numerics. **`JSON.stringify` is used, but
NOT with sorted keys** — the engine builds the identity object in declaration
order and calls `JSON.stringify(identityObj)`, relying on the ES2015 string-key
insertion-order guarantee so output is `{"code":"electronics"}` and, for a
composite key, `{"tenant_id":"acme","code":"electronics"}` in declaration order
— **not** sorted. The engine MUST NOT pass a replacer/sort that reorders keys.
(Note on key ordering: integer-like string keys would be reordered by JS object
semantics; identity column names are not integer-like, so declaration order
holds. If a port ever needs integer-named keys it MUST build the JSON manually;
called out so the assumption is explicit.)

### Checksum on LF-normalized bytes (§12, fix #5)

MD5 over the seed file's bytes **with line endings normalized to LF** before
hashing, lowercase hex. Implementation: read the file as a Node `Buffer`,
normalize `\r\n` and lone `\r` to `\n` **on the byte stream** (replace `0x0D 0x0A`
→ `0x0A` and remaining `0x0D` → `0x0A`), then `crypto.createHash('md5')` over the
normalized bytes, `.digest('hex')` (already lowercase). The hash is over the
normalized **raw bytes**, not the parsed structure — computed **before** js-yaml
parses the file. Node's `crypto` is built-in (no dependency). Applied-state is
keyed on the file name (extension stripped via `/\.ya?ml$/`), compared by string
equality; `force: true` bypasses the skip.

### Always-quote identifiers (§14, fix #4)

Delegated to the dialect seam's `quote(identifier)` — always quote with the
dialect's quote char, escape embedded quote by doubling, no reserved-word list.
The TS engine calls `dialect.quote(col)` at every SQL build site (the four DML
builders); it never assembles quote characters itself. The SQLite dialect uses
ANSI `"` with `""` escaping (per `dialect-seam`).

## YAML parsing and ajv validation

### YAML parsing (js-yaml)

**Library: `js-yaml`** — the de-facto Node YAML parser, actively maintained,
no native dependency. Two normative requirements:

1. **Numeric scalars MUST be read as strings where precision matters.** js-yaml's
   default schema types every numeric scalar as a JS `number`, destroying decimal
   and large-integer precision *before the engine sees it* — this directly defeats
   the §6 rule. The engine MUST parse with a **custom schema** that captures
   numeric scalars as their **raw source text** (a `js-yaml` custom `Type` for the
   `tag:yaml.org,2002:int` / `tag:yaml.org,2002:float` tags whose `construct`
   returns the original string, or equivalently parsing on a schema that does not
   coerce numbers). The engine then classifies these string-carried scalars as
   *numeric-origin* (so §6 rule 3 vs 4 can distinguish them from genuine YAML
   strings) and feeds them to `decimal.js` as exact strings. **This is the
   parser-boundary half of the numeric-precision rule; it is not optional.**
2. **Object key order is preserved.** js-yaml preserves mapping key order into JS
   object insertion order, which the engine relies on for §9 declaration order and
   §11 `record_key`. The engine MUST NOT post-process the parsed object in a way
   that reorders keys.

The checksum is computed on the **pre-parse** normalized bytes (§12), so YAML
parsing choices never affect the checksum.

### JSON-Schema pre-validation (ajv)

**Library: `ajv`** — validate every seed file's parsed structure against
`/spec/seed-file.schema.json` (authored by `seed-json-schema`) **before** the
engine processes it, so malformed files fail fast with a clear pointer rather than
deep in apply. ajv is **draft 2020-12 capable** (`ajv/dist/2020` entry point),
which matches the schema spec's dialect note — the schema declares
`"$schema": "https://json-schema.org/draft/2020-12/schema"` and the TS port MUST
instantiate ajv's 2020-12 build to honor it.

Normative validation rules:

- Validation runs on the **parsed** structure (post js-yaml), so it checks the
  shape (`dependsOn` is a string list; `seed` is a map of table → entry list;
  entry fields match §4). It does **not** re-validate numeric precision — that is
  the engine's §6 job; the schema treats numeric-origin scalars structurally.
- Because numeric scalars are carried as **strings** per the parser rule above,
  the schema for value positions MUST accept the numeric-as-string carriage (or
  validation runs against a representation that tolerates it). The delivery pass
  MUST reconcile the ajv schema's expected types with the string-carriage
  decision — **this is a known coupling between this port and
  `seed-json-schema`** and is called out in Risks. The recommended reconciliation:
  validate structure/required-ness/enums with ajv, and let the engine own value
  *type* classification, rather than asking ajv to police numeric precision.
- A schema-validation failure is a **load-time hard error** (aborts the load),
  consistent with `format.md`'s treatment of malformed input — surfaced with the
  ajv error path so the failing file/field is named.

## Packaging

- **Package name:** `@sprout/seed` (scoped; final scope confirmed at delivery).
- **Module format: dual ESM + CJS.** Build with a bundler/transpiler emitting both
  an ESM build (`./dist/esm/index.js`, `"type": "module"`) and a CJS build
  (`./dist/cjs/index.js`), wired through `package.json` `exports`:
  ```jsonc
  "exports": {
    ".": {
      "types": "./dist/types/index.d.ts",
      "import": "./dist/esm/index.js",
      "require": "./dist/cjs/index.js"
    }
  }
  ```
  Dual output because seeding runs at app startup and apps in the Node ecosystem
  are split between ESM and CJS; shipping both avoids forcing the consumer's hand.
- **TS types shipped:** emit `.d.ts` declarations (`./dist/types/`), referenced by
  the `types` export condition. The package is authored in TypeScript; consumers
  get full typing for `apply`, the adapters, `Dialect`, and the result types.
- **Supported Node versions:** Node **18 LTS and newer** (`"engines": { "node":
  ">=18" }`). Node 18 has stable `crypto` (MD5), native `fetch` (unused here),
  and full ES2020 `bigint`; it is the oldest line still in maintenance for the
  delivery window. ESM + CJS dual output covers both module systems on those
  versions.
- **Dependency surface (minimal):**
  - `js-yaml` — YAML parsing (runtime dep).
  - `ajv` — JSON-Schema 2020-12 validation (runtime dep).
  - `decimal.js` — numeric value-equality canonicalization (runtime dep).
  - **DB drivers are `peerDependencies`/`optionalPeerDependencies`, not
    dependencies** — the app already has `better-sqlite3` / `pg` / `mysql2`; the
    engine MUST NOT bundle a driver. Each adapter imports its driver lazily so an
    app using only SQLite never needs `pg` installed.
  - `crypto`, `fs`, `path` — Node built-ins, no dependency.
  - No framework, no ORM, no pooling library. Three small runtime deps total.

## Conformance-runner plan

The Node engine ships a thin runner implementing the `/conformance/RUNNER.md`
contract (`conformance-suite`) so the TS port is certified against the same corpus
as every other engine. The runner is **test-harness code in the package repo**
(e.g. `test/conformance/runner.ts`), not part of the published library.

Per-case behavior (from `RUNNER.md`), Node specifics:

1. **Fresh DB.** Open a brand-new **in-memory SQLite** via `better-sqlite3`
   (`new Database(':memory:')`), wrapped in `sqliteAdapter(db)`. Execute
   `/conformance/schema.sql` verbatim (`db.exec(schemaSql)`). Do **not** create
   the metadata tables — the engine does (asserted later).
2. **Preload.** If `expected.yaml` has a `preload:` block, INSERT those rows via
   direct SQL on the same handle, bypassing the engine.
3. **First apply.** `await apply(adapter, { basePath: <caseDir> })`, capturing the
   returned `ApplyResult` per-entry outcomes in order.
4. **Diff first apply** against `expected.yaml` on the four surfaces — returned
   `outcomes` (exact ordered sequence), target-table rows (order-independent,
   `$auto`/omitted-column rules), `sprout_checksum`, and `sprout_history`
   (order-independent, canonical-JSON `record_key`, lowercased `action`). The
   runner's comparator MUST implement the §6 numeric-value decimal compare for the
   `price`/decimal columns — reusing the **same `decimal.js` canonicalization the
   engine uses** so the manifest comparator and the engine never disagree — and
   compare nulls explicitly (literal `null` vs omitted-key semantics).
5. **Second apply (idempotency).** `await apply(...)` again without touching the
   DB; assert every file is **checksum-skipped** (no entry results, no new history,
   no row churn) — or, for a case flagged `second_apply: entries`, every entry
   reports SKIPPED. The bug-catcher cases (12 case-folding, 13 decimal-equality,
   14 record_key) are the proof the §6/§7/§11 rules are correctly ported — they
   MUST pass on the second apply (SKIPPED, not a spurious UPDATE).
6. **Report.** Emit per-case PASS/FAIL plus the machine-readable
   `{case, pass, failed_surface}` list `RUNNER.md` specifies, so the TS result is
   comparable across engines.

The runner uses `better-sqlite3` (sync) deliberately: it exercises the
"sync driver wrapped in the async adapter" path, so passing the corpus also
validates the async-wrap decision end to end. (The pg/mysql2 adapters are **not**
conformance-tested here — conformance is SQLite-only per `conformance-suite`; they
get their own integration tests against real Postgres/MySQL, out of scope for this
design.)

## Acceptance Criteria

- THE SYSTEM SHALL specify an `apply(db, options?)` entry point that accepts a
  `DatabaseAdapter` wrapping the caller's own live DB handle, runs in-process,
  and MUST NOT open, pool, or close the underlying connection.
- THE SYSTEM SHALL decide and justify the sync/async question, committing to an
  **async `apply()` returning a Promise**, with sync `better-sqlite3` wrapped to
  satisfy the async adapter and `pg`/`mysql2` Promises passed through.
- THE SYSTEM SHALL define a `DatabaseAdapter` abstraction over `better-sqlite3`,
  `pg`, and `mysql2` that normalizes execution model, result-row shape, and
  rowcount, and ties placeholder rendering (`?` vs `$i`) to the dialect seam's
  `placeholder()`.
- THE SYSTEM SHALL commit normatively to a numeric value-equality mechanism using
  **canonical decimal strings via `decimal.js` and `bigint`**, never `number`,
  such that `1300`, `1300.00`, and `1.3e3` compare equal and 64-bit integers
  beyond 2^53 compare without precision loss.
- THE SYSTEM SHALL state the precise §6 pairwise rule (both-null, one-null,
  numeric-vs-numeric by canonical string, numeric-vs-string never-equal by origin
  class, string-vs-string exact, other-scalar by value) adapted for JS types.
- WHEN a numeric scalar is read from YAML THE SYSTEM SHALL preserve its raw scalar
  text (read numeric scalars as strings via a js-yaml custom schema) so precision
  is not lost before `decimal.js` canonicalization.
- THE SYSTEM SHALL require each driver adapter to be configured so DECIMAL/NUMERIC
  and BIGINT columns arrive as strings or `bigint` (pg type parsers, mysql2
  `bigNumberStrings`/`decimalNumbers:false`, better-sqlite3 safe-integers), never
  as a lossy `number`.
- THE SYSTEM SHALL define case-folding as lowercase-both-sides via
  `toLowerCase()`, partial-update preserving declaration order via JS insertion-
  order object semantics, FK resolution on top-level plain-object data fields, and
  always-quote via `dialect.quote()`.
- THE SYSTEM SHALL define `record_key` serialization as canonical JSON in
  declaration order via `JSON.stringify` on a declaration-ordered object (no key
  sorting), with single- and composite-key examples.
- THE SYSTEM SHALL define the checksum as MD5 (Node `crypto`) over LF-normalized
  raw file bytes computed before YAML parse, rendered lowercase hex.
- THE SYSTEM SHALL specify YAML parsing with `js-yaml` (numeric-scalars-as-strings
  custom schema, key order preserved) and JSON-Schema pre-validation with `ajv`'s
  draft-2020-12 build against `/spec/seed-file.schema.json` as a load-time gate.
- THE SYSTEM SHALL pin packaging: `@sprout/seed`, dual ESM+CJS output via
  `package.json` exports, shipped `.d.ts` types, Node `>=18`, and a minimal
  runtime dependency surface (`js-yaml`, `ajv`, `decimal.js`) with DB drivers as
  peer dependencies.
- THE SYSTEM SHALL specify a Node conformance runner that, per case, opens fresh
  in-memory SQLite via `better-sqlite3`, loads `schema.sql`, preloads, applies,
  diffs the four surfaces (reusing the engine's `decimal.js` comparator), and
  re-applies asserting second-apply idempotency including the three bug-catcher
  cases.
- THE SYSTEM SHALL remain a design-only spec — producing no implementation — and
  SHALL be executable by a later `/deliver ts-lib-spec` pass without re-deciding
  any design question.

## Boundaries

- **Not** implementing the TS engine. This is design-only; delivery is deferred
  (Tier 2). The deliverable is this spec.
- **Not** authoring `/spec/format.md`, `/spec/seed-file.schema.json`, the dialect
  seam, or the `/conformance` corpus — those are upstream specs (`spec-format-doc`,
  `seed-json-schema`, `dialect-seam`, `conformance-suite`). This port consumes
  them; it does not redefine any rule.
- **Not** changing the Java reference engine or backporting the five fixes — that
  is `java-conformance-wiring`.
- **Not** conformance-testing the `pg`/`mysql2` adapters — the corpus is
  SQLite-only (`conformance-suite`); cross-dialect integration testing of those
  adapters is a later concern.
- **Not** adding a configurable FK PK name, a connection-pooling layer, a
  migration/versioning system, a CLI, or any feature beyond the `format.md`
  surface. `id` PK default and the kept hard-failures are replicated as-is.
- **Not** picking a specific bundler/test-runner brand as normative — packaging
  states the **outputs** (dual ESM+CJS, `.d.ts`, exports map); the toolchain to
  produce them is a delivery-time choice within those constraints.

## Risks

- **Number precision is risk #1.** The entire correctness of change-detection
  rests on never routing a decimal or 64-bit integer through a JS `number`. The
  failure is *silent* in the dangerous direction (two distinct DB values collapse
  to the same double → a real change is missed). Mitigations, all mandated above:
  read YAML numeric scalars as strings (parser boundary), configure each driver to
  return NUMERIC/BIGINT as string/`bigint` (adapter boundary), canonicalize via
  `decimal.js` from the string/`bigint` source. Delivery MUST unit-test the §6
  table *and* large-`bigint` and inexact-decimal cases before wiring the engine,
  and the conformance bug-catcher case 13 is the end-to-end guard.
- **Key-ordering assumptions.** Declaration order for §9 SQL, §11 `record_key`,
  and §13 entry order all rely on JS string-key insertion-order semantics. This
  holds for the identifiers Sprout uses (non-integer-like column names), but
  **integer-like keys would be reordered** by the JS object spec. Risk is low for
  real schemas; the spec calls it out and forbids any key-reordering operation, but
  delivery review MUST confirm no path sorts or re-keys identity objects, and the
  composite-key conformance case (18) is the guard.
- **Sync-vs-async driver divergence.** The async-engine + wrapped-sync-driver
  decision is sound, but a delivery that accidentally `await`s nothing or blocks
  the event loop on a sync driver (e.g. a tight sync loop without yielding) could
  regress. Low severity (better-sqlite3 is intentionally sync and fast), but the
  conformance runner running on the wrapped sync path is the validation that the
  async wrap is correct end to end.
- **ajv ↔ string-carriage coupling.** Reading numeric scalars as strings (for
  precision) means the parsed structure ajv validates carries numerics as strings.
  The `seed-json-schema` schema must tolerate that, or ajv validation rejects
  valid files. This is a real cross-spec coupling: delivery MUST reconcile the
  schema's value-position types with the string-carriage decision (recommended:
  ajv validates structure/required/enums; the engine owns value-type
  classification). Flagged so it is not discovered at implementation time.
- **Driver default drift.** `pg`/`mysql2` defaults for NUMERIC/BIGINT typing can
  change across major versions (and `pg` returns NUMERIC as string *by default*
  only as long as no global type parser overrides it). The adapters MUST pin the
  precision-preserving config explicitly rather than rely on defaults, and pin
  driver major versions in peer-dep ranges, so an upstream default change cannot
  silently reintroduce the precision hazard.
- **Design-only under-specification.** The standing risk of a design-only spec is
  that it blocks a later delivery. Mitigation: every design question (async,
  decimal lib, parser config, packaging, runner) is decided here, not deferred;
  the Kickoff names the first concrete deliverable (the value-equality module).

## Validation

Because this is design-only, "validation" is review of the **spec's**
completeness and self-containment, not test runs:

- **Decision-completeness check.** Confirm every design fork the prompt names is
  *decided*, not merely listed: async `apply()` (yes), `decimal.js` for
  value-equality (yes), js-yaml numeric-as-string (yes), ajv 2020-12 (yes), dual
  ESM+CJS + Node ≥18 (yes), driver-adapter precision config per driver (yes). Any
  "TBD" in a design fork is a defect.
- **§6 traceability.** Confirm the numeric-precision rule reproduces `format.md`
  §6 exactly (both-null / one-null / numeric-by-value / numeric-vs-string /
  string / other-scalar) and additionally closes the JS-specific `bigint` and
  inexact-decimal gaps `format.md` does not need to mention.
- **Corrected-behavior coverage.** Confirm all five corrections (case-folding,
  value-equality, `record_key`, always-quote, LF checksum) each have a JS-idiomatic
  realization with the precise API/library named.
- **Runner-contract conformance.** Confirm the conformance-runner plan satisfies
  every `RUNNER.md` requirement (fresh in-memory SQLite, preload, first-apply
  four-surface diff, second-apply idempotency) and that the bug-catcher cases
  (12/13/14) are explicitly expected to pass.
- **Self-containment.** A delivery engineer reading only this spec plus the four
  upstream specs it depends on can build `@sprout/seed` without re-deciding a
  design question. Any "see another spec to decide X" that should have been
  decided here is a defect.
- **EARS/lint.** Run `hero spec lint ts-lib-spec` to confirm the acceptance
  criteria classify cleanly.

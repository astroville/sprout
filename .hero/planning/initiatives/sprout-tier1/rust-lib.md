---
title: "Native Rust seeding engine"
slug: rust-lib
type: feature
status: done
size: x-large
parent: sprout-tier1
depends-on: [java-conformance-wiring]
tags: [rust, engine, port, conformance]
---
# Native Rust seeding engine

## Summary

A native Rust crate that implements the corrected Sprout apply-semantics from
`/spec/format.md` and certifies **18/18 green** against the shared `/conformance`
corpus on in-memory SQLite. It is a peer of the Java reference engine and the Go
port: same behavior, idiomatic Rust. Like Java, it **accepts the host
application's own connection / transaction** so seeding joins the app's
transaction lifecycle rather than opening its own.

The defining architectural call is the **DB abstraction**, and this spec
recommends **`sqlx`** — async, multi-backend (SQLite / Postgres / MySQL), the
natural fit for both "accept the app's connection/pool" and the dialect seam's
three target databases. Because `sqlx` is async and Sprout's intended use is
"run at startup, in-process," the spec defines an **async `apply()` plus a
blocking wrapper** over a caller-or-engine-owned Tokio runtime handle, so a
synchronous app can call Sprout without becoming async.

The work mirrors the Go port's component split — Loader, Executor, Dialect seam
(SQLite), value model — but the hard parts are Rust-specific: modeling Java's
`Object`/`Map` dynamism in a static type system (an internal `Value` enum),
value-based decimal equality (`rust_decimal`), canonical-JSON `record_key`
(order-preserving via `IndexMap`), and the async/sync seam.

This spec is **design only**. No code is written here; delivery (`/deliver
rust-lib`) builds the crate from this design.

## Context

Sprout is a YAML database-seeding engine that exists today as a Java reference
implementation (`src/main/java/dev/sprout/`). The **Sprout Foundation** initiative
turned the *behavior* — not the Java code — into the product: `/spec/format.md`
is the single normative spec (`spec-format-doc`), `/conformance` is the shared
executable corpus (`conformance-suite`), the dialect seam is a four-operation
contract (`dialect-seam`), and `java-conformance-wiring` backports five
corrections into Java and certifies it green as the trustworthy oracle. That gate
is this spec's dependency: until Java runs the corpus green through the seam with
corrected semantics, no port has a reference to certify against.

This spec ports that behavior to Rust. The reference for **every** rule is
`/spec/format.md` (§-numbered) backed by the Java Behavior Catalog
(`.hero/knowledge/java-behavior-catalog.md`). The five corrected behaviors —
case-folding, decimal value-equality, `record_key` canonical JSON, always-quote
identifiers, LF-normalized checksum — are asserted by the corpus's three
bug-catcher cases (12/13/14) plus the quoting (15) and checksum-skip (10) cases.
The Rust engine implements the **corrected** rules from day one; it never
replicates Java's bugs.

## Kickoff

The native Rust port of Sprout — a `sqlx`-based crate that implements
`/spec/format.md` and certifies 18/18 green against `/conformance` on in-memory
SQLite. Async `apply()` + a blocking wrapper so sync apps can seed at startup.
Accepts the app's own `sqlx` connection/transaction.

**Status:** done — delivered. The `sprout` crate under `/rust` certifies **18/18**
conformance green on in-memory SQLite; `cd rust && cargo test` is fully green
(16 unit + 14 backport + 18 conformance + 1 doc-test, 0 failures). See
**Delivered notes** below for the DB-backend deviation (`rusqlite` instead of
`sqlx` for the SQLite-only Tier-1 scope).

**Pick up at:** complete. Follow-on work is `dialect-pg-mysql` (concrete PG/MySQL
dialects + a possible `sqlx`/async backend behind the same `Dialect` seam).

→ `.hero/planning/initiatives/sprout-tier1/rust-lib.md`

**Files:** `/spec/format.md` (every rule), `.hero/knowledge/java-behavior-catalog.md`,
`.hero/planning/initiatives/sprout-foundation/dialect-seam.md` (the trait),
`.hero/planning/initiatives/sprout-foundation/conformance-suite.md` (RUNNER.md + cases)
**Skip:** `rusqlite` (sqlite-only, can't serve the 3-DB seam); `diesel` (compile-time
schema knowledge is wrong for dynamic seed data); `serde_yaml` (deprecated — use
`serde_norway`); making `apply()` sync-only (loses Postgres/MySQL native async drivers).

## Delivered notes

**DB-backend deviation from the design (`sqlx` → `rusqlite`).** The design
recommends `sqlx` (async, multi-DB) and an async `apply()` + blocking wrapper.
Delivery used the synchronous **`rusqlite`** driver instead, which the deliver
brief explicitly permits for the SQLite-only Tier-1 conformance gate. Rationale:

- The gating requirement is **18/18 conformance green on in-memory SQLite**;
  Postgres/MySQL is the separate `dialect-pg-mysql` spec. `rusqlite` reaches green
  reliably with no async runtime, no `sqlx`-offline/macro friction, and clean
  dynamic `ToSql` binding for runtime-discovered seed values.
- The **`Dialect` seam is kept abstract** and the executor is written against a
  narrow DB surface (find / insert / update / delete / read-existing / metadata
  writes). A future `sqlx`/async backend (for `dialect-pg-mysql`) slots in behind
  the same trait and the same apply semantics without re-deriving behavior.

Consequences for the design's API surface: the async `apply()` + blocking-wrapper
acceptance criteria (async entry point, `apply_blocking`/`apply_blocking_on`,
`BlockingInAsyncContext`, SAVEPOINT-on-caller-`Transaction`) are **deferred to the
`sqlx` backend** under `dialect-pg-mysql`, since they are `sqlx`-specific. The
delivered synchronous API (`Sprout::apply(&mut rusqlite::Connection)` +
`apply_files`/`force_apply_files`) accepts the caller's connection and joins its
transaction lifecycle (the caller owns the connection; each file runs in its own
`rusqlite` transaction). All five corrected behaviors and the full apply-semantics
surface are delivered and conformance-certified.

The `Cargo.toml` carries only the `sqlite` feature for now (with the
"at-least-one-DB-feature" `compile_error!` guard in place); `postgres`/`mysql`
feature flags are additive when the `sqlx` backend lands.

**Update (`dialect-pg-mysql` Rust slice delivered — 2026-06-28).** The Rust slice
of `dialect-pg-mysql` is delivered and certified against a real local **Postgres
17.10** and **MySQL 8.0.46** (the `_rust` conformance databases). Backend decision:
**a small synchronous `Backend`/`Conn` trait** (`src/db/`) over the mature sync
`postgres` and `mysql` crates — **not** the design's `sqlx`/async direction.
Rationale: the gating requirement was the same 18 cases green on real PG **and**
MySQL while the already-certified `rusqlite` SQLite path stays byte-for-byte
unchanged; the sync trait reaches that with no Tokio runtime, no
`sqlx`-offline/macro friction, and no churn to the SQLite engine. The async
`apply()` + blocking-wrapper surface (`apply_blocking*`, `BlockingInAsyncContext`,
SAVEPOINT-on-caller-`Transaction`) remains deferred — it is `sqlx`-specific and
not needed to certify multi-DB conformance synchronously. Landed:

- `src/db/{mod,sqlite,postgres,mysql}.rs` — the sync `Backend`/`Conn`/`TxOutcome`
  surface; the executor was lifted off `rusqlite` to run over it (the SQLite path
  is now `SqliteBackend` wrapping the same `rusqlite::Connection`, behaviorally
  identical). The previously-hardcoded `?` in `write_history`/`update_checksum`
  now renders via `dialect.placeholder(i)` so Postgres binds `$N`.
- `src/dialect/{postgres,mysql}.rs` — `PostgresDialect` (`$N`, ANSI `"` quote,
  `BIGINT GENERATED ALWAYS AS IDENTITY` + `TIMESTAMPTZ` + `record_key VARCHAR(1024)`)
  and `MySqlDialect` (`?`, backtick quote + doubling, `BIGINT AUTO_INCREMENT` +
  `DATETIME`/`TIMESTAMP` + `record_key VARCHAR(1024)`, never `JSON`), additive impls
  of the unchanged `Dialect` trait.
- Cargo features `postgres` / `mysql` (additive; default `sqlite`); decimals bind
  exactly (PG `NUMERIC` via `rust_decimal/db-postgres`; MySQL DECIMAL round-trips as
  text bytes parsed back to `rust_decimal`), so case 13 holds on both. Reads are
  **column-type-dispatched** so only true DECIMAL columns become `Decimal` (the hex
  `checksum` and canonical-JSON `record_key` stay `Str`).
- `tests/conformance_postgres.rs`, `tests/conformance_mysql.rs`,
  `tests/common/live_common.rs` — live harnesses (one `#[test]` per case, generated
  by `build.rs`) running all 18 cases over real PG + MySQL with per-case schema/db
  isolation, reusing one four-surface comparator; clean SKIP when a server is
  unreachable (`SPROUT_PG_DSN` / `SPROUT_MYSQL_DSN`).

**Result:** `cargo test --all-features` green — 22 unit + 14 backport + 18 SQLite +
**18 live Postgres** + **18 live MySQL** conformance + doc-test. `cargo fmt` +
`cargo clippy --all-features --all-targets` clean. The default `cargo test`
(SQLite only) is unchanged and remains the fast pre-merge loop.

## Changes

- `rust/Cargo.toml` — crate manifest (`sprout`), `sqlite` default feature, deps
  (`rusqlite` bundled, `serde_norway`, `serde_json`+`preserve_order`, `indexmap`,
  `rust_decimal`, `md-5`, `digest`, `thiserror`).
- `rust/src/lib.rs` — public API: `Sprout` builder, `apply`/`apply_files`/
  `force_apply_files`, `Outcome`, `EntryResult`, `FileResult`, `ApplyReport`;
  no-DB-feature `compile_error!` guard.
- `rust/src/value.rs` — the internal `Value` enum (scalars + `FkRef`) and the §6
  value-equality comparator (`rust_decimal`-based numeric equality).
- `rust/src/record_key.rs` — canonical-JSON `record_key` (§11), declaration order
  via `IndexMap` + `serde_json/preserve_order`.
- `rust/src/loader.rs` — discovery, manifest parse, LF-normalized MD5 checksum,
  YAML→`Value` parse, `dependsOn` DFS topo-sort with cycle/missing hard errors.
- `rust/src/executor.rs` — three actions, five outcomes, FK resolution (§8),
  case-folding (§7), change detection (§6), partial-update, per-file transaction
  + rollback, history + checksum writes.
- `rust/src/error.rs` — `thiserror` `Error` + `Result`.
- `rust/src/dialect/mod.rs`, `rust/src/dialect/sqlite.rs` — the `Dialect` trait and
  the SQLite reference impl (always-quote, `?` placeholder, exact metadata DDL).
- `rust/build.rs` — generates one `#[test]` per `../conformance/cases/` dir.
- `rust/tests/conformance.rs` — the `RUNNER.md` harness (four-surface diff,
  `$auto`/`$present`/`$absent` sentinels, decimal-by-value, second-apply modes).
- `rust/tests/backports.rs` — targeted tests for the five corrected behaviors plus
  FK/value-model/load-error paths.
- `rust/README.md` — crate README (usage, backend rationale, layout).

## Goals

- Implement the corrected `/spec/format.md` apply-semantics natively in Rust:
  Loader (parse + LF-normalized MD5 checksum + `dependsOn` topo-sort with
  cycle/missing detection), Executor (the three actions, five outcomes, FK
  nested-map resolution, partial-update, per-file transaction + rollback), and
  the SQLite **Dialect** trait implementation.
- **Accept the host application's own `sqlx` connection / transaction** so seeding
  joins the app transaction; the caller owns lifecycle.
- Expose an **async `apply()`** (idiomatic for `sqlx`) **and a blocking wrapper**
  so non-async apps can seed in-process at startup without adopting an async
  runtime themselves.
- Model the dynamic YAML value space (scalar vs FK-directive map) in an explicit
  internal **`Value` enum**, not `serde_yaml::Value` leakage through the engine.
- Reproduce numeric **value-equality** (§6) with `rust_decimal`, with precise
  null / numeric / string handling regardless of YAML parser typing or `sqlx`
  driver return type.
- Certify **18/18** conformance cases green on in-memory SQLite, including
  second-apply idempotency, with a thin Rust runner implementing `RUNNER.md`.
- Ship idiomatic error handling (`thiserror` + `Result`, **no panics across the
  public API boundary**) and publish to crates.io with `sqlite`/`postgres`/`mysql`
  feature flags, crate laid out under `/rust`.

Non-goals are under **Boundaries**.

## DB-abstraction decision — `sqlx` (the biggest architectural call)

This is the call that shapes the whole crate. The candidates:

| Crate | Sync/async | DBs | Verdict |
|---|---|---|---|
| **`sqlx`** | **async** | SQLite, Postgres, MySQL (+ MSSQL historically) | **Recommended** |
| `rusqlite` | sync | SQLite only | Rejected — single-DB |
| `diesel` | sync (async via `diesel-async`) | PG/MySQL/SQLite | Rejected — schema-typed |

### Why `sqlx`

1. **It is the only candidate that serves all three seam dialects.** The dialect
   seam (`dialect-seam`) targets SQLite / Postgres / MySQL. `rusqlite` is
   SQLite-only — choosing it would mean a second, entirely different driver stack
   for PG/MySQL later, defeating the point of a single engine behind the seam.
   `sqlx` speaks all three from one API.
2. **It matches "accept the app's connection."** Sprout's contract is that the
   host app hands in *its* connection/transaction so seeding joins the app
   transaction. `sqlx` models exactly this: the engine can accept a `&mut
   SqliteConnection` / `&mut PgConnection`, a `&mut Transaction<'_, DB>`, or a
   `&Pool<DB>` — all of which most `sqlx`-based apps already hold. (See "Accepting
   the app's executor" below.)
3. **It is `serde`-adjacent and runtime-typed, which fits dynamic seed data.**
   Sprout binds values discovered at runtime from YAML; it has no compile-time
   knowledge of the target schema. This is precisely why **`diesel` is wrong** —
   `diesel` derives query types from a compile-time schema (`table!` macros), and
   Sprout's tables are the *host app's*, unknown at Sprout compile time. `sqlx`'s
   runtime `query()` + dynamic `bind()` is the right shape; we deliberately do
   **not** use `sqlx::query!` (the compile-time-checked macro) because there is no
   fixed schema to check against.
4. **Backend-aware placeholders for free.** `sqlx` emits `$1..$N` for Postgres and
   `?` for SQLite/MySQL through its `QueryBuilder` / per-backend `Arguments`. This
   ties directly into the dialect seam's `placeholder(index)` operation (see
   "Dialect seam + placeholders").

### The async tension and the blocking wrapper

`sqlx` is async, but Sprout's intended use is **"run seeding in-process at
application startup"** — often from a synchronous `main()` or a sync framework
bootstrap. We resolve this explicitly rather than forcing every caller async:

- **Primary API is async.** `apply()` is `async fn` and is the idiomatic path for
  apps already on Tokio (Axum, Tonic, etc.). They `apply(...).await` with their
  own pool/connection. No runtime is created by Sprout.
- **A blocking wrapper for sync callers.** Provide `apply_blocking(...)` (behind a
  `blocking` feature, default-on) that drives the async `apply()` to completion on
  a Tokio runtime. Two sub-cases:
  - **Caller supplies a runtime handle.** `apply_blocking_on(handle, ...)` takes a
    `tokio::runtime::Handle` and uses `Handle::block_on` (or `tokio::task::block_in_place`
    when already inside a multi-threaded runtime). This is the correct path when
    the app *has* a runtime but its bootstrap code is sync.
  - **No runtime at all.** `apply_blocking(...)` lazily builds a small
    **current-thread** `tokio::runtime::Runtime` (single-threaded, owned by the
    call) and `block_on`s the async apply. The runtime lives only for the call.
- **Hard rule — never `block_on` inside an async context.** Calling
  `Runtime::block_on` / `Handle::block_on` from within a running async task panics
  or deadlocks. The blocking wrapper MUST detect this (`tokio::runtime::Handle::try_current()`)
  and return a typed `Error::BlockingInAsyncContext` rather than panic — async
  callers are directed to `apply().await`. This keeps "no panics across the API
  boundary" intact.

This gives async apps the zero-overhead native path and sync apps a one-call
blocking entry point, without Sprout secretly spawning threads or runtimes behind
an async caller's back.

### Accepting the app's executor (transaction joining)

`sqlx` abstracts "something you can run a query against" as the `Executor` trait,
implemented by `&Pool<DB>`, `&mut Connection`, and `&mut Transaction<'_, DB>`.
Sprout's `apply()` accepts the caller's executor so seeding runs on the app's own
connection and joins its transaction when one is passed. The design choice:

- **Per-file transaction is mandated by `format.md` §10** — each seed file runs as
  one transaction (begin, process entries, commit on success / rollback on first
  FAILED). With `sqlx`, the engine does this by **beginning a nested transaction /
  savepoint** on the passed executor:
  - If the caller passes a `&Pool<DB>` or a bare `&mut Connection`, Sprout opens a
    real transaction (`conn.begin()`) per file.
  - If the caller passes a `&mut Transaction<'_, DB>` (they want seeding inside
    *their* outer transaction), Sprout opens a **`SAVEPOINT`** per file (sqlx's
    `Transaction::begin()` nested on an existing transaction emits a savepoint), so
    a file rollback rolls back only that file's work, not the caller's outer
    transaction. The caller still owns the final commit/rollback of the outer
    transaction.
- This satisfies both §10's per-file atomicity and the "join the app transaction"
  contract: a file's rollback is scoped to the file (savepoint) while the overall
  unit of work remains the app's.
- The engine MUST **not** mutate the caller's connection state beyond the
  transaction/savepoint it opens (no autocommit toggling — `sqlx` has no
  JDBC-style autocommit flag; this is cleaner than Java's `setAutoCommit`
  save/restore dance).

**Generic over backend, not over `Executor` per call.** To keep the API simple
and object-safe-ish, `apply()` is generic over the `sqlx::Database` (selected by
feature flag / a `Connection` type) rather than taking an arbitrary `impl
Executor` everywhere — the engine threads a `&mut DB::Connection` (or a
transaction handle) through its internals. The public entry points provide
ergonomic overloads (`apply_pool`, `apply_conn`, `apply_in_txn`) so callers pass
whatever they hold.

## API design

Public surface (names indicative; finalize at delivery). Async-first, with the
blocking wrappers alongside.

```rust
// Engine configuration (base path, history on/off, dialect override).
pub struct Sprout { /* base_path, record_history, dialect selection */ }

impl Sprout {
    pub fn new() -> Self;                       // defaults: db/seed/, history on
    pub fn with_base_path(self, p: impl Into<PathBuf>) -> Self;
    pub fn with_dialect(self, d: Arc<dyn Dialect>) -> Self;  // default: auto by backend

    // --- async, primary ---
    pub async fn apply_pool<DB: Database>(&self, pool: &Pool<DB>) -> Result<ApplyReport>;
    pub async fn apply_conn<DB: Database>(&self, conn: &mut DB::Connection) -> Result<ApplyReport>;
    pub async fn apply_in_txn<'t, DB: Database>(
        &self, txn: &mut Transaction<'t, DB>,
    ) -> Result<ApplyReport>;     // per-file SAVEPOINT inside caller's txn

    // --- blocking wrappers (feature = "blocking") ---
    pub fn apply_pool_blocking<DB: Database>(&self, pool: &Pool<DB>) -> Result<ApplyReport>;
    pub fn apply_pool_blocking_on<DB: Database>(
        &self, handle: &tokio::runtime::Handle, pool: &Pool<DB>,
    ) -> Result<ApplyReport>;
}

pub struct ApplyReport { pub files: Vec<FileResult> }
pub struct FileResult { pub name: String, pub success: bool, pub entries: Vec<EntryResult> }
pub struct EntryResult { pub table: String, pub key: RecordKey, pub outcome: Outcome }
pub enum Outcome { Inserted, Updated, Deleted, Skipped, Failed }
```

Design notes:

- **`apply_*` returns `Result<ApplyReport>`**, never panics. Per-entry FAILED is a
  *value* (`Outcome::Failed` in the report + `FileResult.success == false`), not an
  `Err`. An `Err(Error)` is reserved for engine/load/DB-level failures (bad YAML,
  cycle, missing dependency, driver error, blocking-in-async misuse).
- **Outcome reporting mirrors the corpus's `outcomes` surface** so the conformance
  runner can diff the returned `Vec<EntryResult>` directly against `expected.yaml`.
- **Discovery default `db/seed/`** with a `seeds.list` manifest, per §13 — but the
  conformance runner points the engine at a case directory explicitly.
- **History on by default**, suppressible via config, matching Java.

## Value-equality + `rust_decimal` (§6)

Change detection compares each resolved field's new value (from YAML) against the
existing stored value (from `sqlx`). Per §6 the comparison is **value-based, not
representation-based**, and MUST hold regardless of how the YAML parser types a
scalar or how the `sqlx` driver returns a column. The Rust realization:

- **Decimal comparison uses `rust_decimal::Decimal`.** When both sides are numeric,
  normalize each into a `Decimal` and compare by value (`Decimal`'s `PartialEq`/`Ord`
  is value-based: `Decimal::from_str("1300") == Decimal::from_str("1300.00")` is
  **true** — unlike a naive string compare, and unlike `f64` which loses precision).
  This gives `1300` == `1300.00` == `1.3e3` exactly as §6 requires.
- **Per-type rules (explicit, mirrors §6):**
  1. both `Null` → equal (no change).
  2. exactly one `Null` → change.
  3. both numeric (`Int(i64)`, `Float(f64)`, or `Decimal`) → coerce both to
     `Decimal` and compare by value. `f64` is converted via
     `Decimal::from_f64_retain` (or string round-trip) to avoid binary-float
     drift; if a float cannot be represented exactly the comparison falls back to a
     documented tolerance-free `Decimal` round-trip — **never** raw `f64 ==`.
  4. numeric vs string → **not equal** (never coerce across the boundary).
  5. string vs string → exact `String` equality.
  6. other scalars (bool) → equality by value.
- **Driver-return variance is normalized at the read boundary.** `sqlx` returns
  SQLite NUMERIC-affinity columns variously (it may hand back an integer, a float,
  or a text value depending on stored representation). The engine reads each column
  into the internal `Value` enum (below) via a single normalization function, so by
  the time change-detection runs both sides are already `Value`s and the §6 rules
  apply uniformly. **This is the same comparator the conformance runner uses** for
  the `price` column, per `RUNNER.md`.

Dependency: `rust_decimal` (well-maintained, `serde`-friendly, exact base-10).
Add `rust_decimal_macros` only if a literal is needed in tests.

## The dynamic-`Value` representation (the #1 Rust porting hotspot)

Java leans on `Object`/`Map` dynamism: a `data` value is *either* a scalar *or* a
`Map` FK-directive, and change-detection compares heterogeneous `Object`s
(`SeedExecutor.java:289-313, 335-338`). Rust's static typing forces this into an
explicit model — and getting it wrong is the most error-prone part of the port
(catalog "Latent issues"; stub Key risks). The design:

```rust
/// The internal value space the engine operates on. Parsed FROM serde YAML,
/// but the engine never threads raw `serde_*::Value` through its logic.
pub(crate) enum Value {
    Null,
    Bool(bool),
    Int(i64),
    Float(f64),
    Decimal(rust_decimal::Decimal),
    Str(String),
    /// An FK directive: a map-valued data field. Table = the field name (held
    /// by the caller), criteria = these scalar pairs (AND-ed). Only valid at
    /// top-level `data`; criteria values MUST be scalar (a nested map here is a
    /// hard failure per §8).
    FkRef(IndexMap<String, Value>),
}
```

- **One enum, two roles.** Scalars (`Null`..`Str`) are bindable SQL params;
  `FkRef` is the map-directive that §8 resolves into a synthesized `<field>_id`
  scalar *before* binding. After `resolve_references`, the resolved data map
  contains **no `FkRef`** — the engine can assert this, turning "is this a scalar
  or a map?" into a type-system guarantee rather than a runtime `instanceof`.
- **Parsing.** YAML → `Value` happens once, in the Loader. A mapping under a
  top-level `data` key becomes `FkRef`; everything else becomes the matching
  scalar arm. Numeric scalars are typed conservatively: YAML integers → `Int`,
  YAML floats → `Float`, and the §6 comparator promotes to `Decimal` only when
  comparing — so we don't lose the original parsed shape (which the INSERT path
  may want) while still comparing by value.
- **FK nested-map handling (§8).** `resolve_references` walks **top-level `data`
  only**. For each `FkRef(criteria)`: table = the field name; run `SELECT` with the
  criteria AND-ed (all criteria values must be scalar — a non-scalar criterion is
  `Error::NonScalarFkCriteria`, an entry FAILED); read the referenced row's `id`
  (case-folded, §7); emit `<field>_id` = that scalar `Value`; drop the original
  field. A missing referenced row is `Error::ReferencedRowNotFound` → entry FAILED
  → file rollback. No recursion into the inner map (matches Java).
- **Change-detection over the dynamic type.** `detect_changes` compares
  `Value` vs `Value` using the §6 comparator above — a single `fn values_equal(&Value,
  &Value) -> bool`. Because `Value` is a closed enum, the comparator is exhaustive
  and the compiler enforces that every arm pairing is handled (no silent
  `Object.equals` surprise). This is the explicit value model the stub's acceptance
  sketch demands ("model the FK-ref-vs-scalar distinction explicitly rather than
  relying on runtime dynamic typing").
- **Binding to SQL params.** A resolved scalar `Value` binds to a `sqlx` query via
  a small `bind_value` shim: `Int → bind(i64)`, `Float → bind(f64)`, `Decimal →
  bind(Decimal)` (sqlx supports `rust_decimal` behind a feature), `Str → bind(&str)`,
  `Bool → bind(bool)`, `Null → bind(Option::<i64>::None)` (a typed NULL). `FkRef`
  is unreachable here by construction (it was resolved away) — the code path
  `unreachable!()`-documents this invariant, but since it can't occur it is not a
  panic-across-the-API concern.

## Corrected behaviors (Rust realizations)

The five corrected behaviors from `format.md`, each with its Rust mechanism:

- **Case-folding (§7) — lowercase both sides.** Build the existing-row map with
  **lowercased** column names (read from `sqlx` row metadata / column names).
  Lowercase each resolved-data key — *including* the synthesized `<field>_id` keys
  from FK resolution — before lookup and before change-detection. Pick **one
  normalization point**: lowercase keys as the engine consumes `lookup_values()`
  and `resolve_references()` output, so SQL emission and comparison share one
  normalized key space (the catalog's recommended single lowering point). `userName`
  then matches `username` → converges to SKIPPED.
- **Decimal value-equality (§6).** Covered above (`rust_decimal`, value compare).
- **`record_key` canonical JSON (§11) — order-preserving.** Serialize the identity
  map (key/match columns, in **declaration order**) as canonical JSON: a JSON
  object, no insignificant whitespace, keys in declaration order, JSON-escaped
  string values, JSON numeric form for numbers. **Use `serde_json`, but `serde_json`'s
  `Map` does not preserve insertion order by default** — its default map is a
  `BTreeMap`-like sorted structure unless the **`preserve_order` feature** is
  enabled, which backs it with `IndexMap`. So: enable `serde_json/preserve_order`
  **and** hold the identity map itself in an `IndexMap<String, Value>` so the
  declaration order (= WHERE-clause order, §9) is preserved end to end. Single key
  → `{"code":"electronics"}`; composite → `{"tenant_id":"acme","code":"electronics"}`
  in declaration order, **not** sorted.
- **Checksum MD5 on LF-normalized bytes (§12).** Read the seed file as raw bytes;
  normalize line endings to LF (convert `\r\n` and lone `\r` to `\n` — i.e. strip
  `\r`) **before** hashing; MD5 the normalized byte stream with the **`md-5`** crate
  (`md5::Md5` + `digest`); render lowercase hex (32 chars). Hash the normalized
  bytes, not the parsed structure — comments/whitespace/key-order still affect the
  digest, only line-ending style is neutralized. Conformance fixtures are LF
  (corpus `.gitattributes`), so this is stable cross-platform.
- **Always-quote identifiers (§14).** Handled by the dialect seam's `quote()` — no
  reserved-word list anywhere in the crate.

## Dialect seam (Rust trait) + placeholders

Realize the four-operation seam (`dialect-seam`) as a Rust trait; ship the SQLite
impl.

```rust
pub trait Dialect: Send + Sync {
    fn metadata_ddl(&self) -> Vec<String>;       // CREATE TABLE IF NOT EXISTS, in order
    fn quote(&self, identifier: &str) -> String;  // always-quote + doubling escape
    fn placeholder(&self, index: usize) -> String; // bind token for 1-based i-th param
    fn name(&self) -> &str;                        // "sqlite" | "postgres" | "mysql"
}

pub struct SqliteDialect;
impl Dialect for SqliteDialect {
    fn name(&self) -> &str { "sqlite" }
    fn quote(&self, id: &str) -> String { format!("\"{}\"", id.replace('"', "\"\"")) }
    fn placeholder(&self, _i: usize) -> String { "?".to_string() }
    fn metadata_ddl(&self) -> Vec<String> { /* the two exact CREATE statements */ }
}
```

- **SQLite `metadata_ddl()`** returns the two exact statements from `dialect-seam`:
  `sprout_checksum (file_name TEXT PRIMARY KEY, checksum TEXT NOT NULL, applied_at
  TEXT DEFAULT CURRENT_TIMESTAMP)` and `sprout_history (id INTEGER PRIMARY KEY
  AUTOINCREMENT, file_name TEXT NOT NULL, table_name TEXT NOT NULL, record_key TEXT
  NOT NULL, action TEXT NOT NULL, applied_at TEXT DEFAULT CURRENT_TIMESTAMP)`.
  Exact `INTEGER PRIMARY KEY AUTOINCREMENT` spelling — `BIGINT` silently disables
  AUTOINCREMENT, do not "modernize."
- **`quote()`** is always-quote with `"` + doubling escape; no reserved-word set.
- **Placeholders and the `sqlx` interaction — the cross-spec coordination item.**
  `sqlx` already renders backend-correct placeholders: `$1..$N` for Postgres, `?`
  for SQLite/MySQL, via its `QueryBuilder` and per-backend `Arguments`. The seam's
  `placeholder(index)` returns the same tokens. There is a **paramstyle overlap**
  here: if the engine builds SQL strings *and* lets `sqlx` manage binding, both
  must agree on the placeholder token. The design resolves it by building SQL via
  `sqlx::QueryBuilder` (which emits the correct token per backend) **and** routing
  any hand-assembled fragment through `dialect.placeholder(i)` so the two never
  diverge. **Flag for `dialect-seam`:** confirm the seam's `placeholder` contract
  is "1-based positional token" so it composes with `sqlx`'s 1-based `$N` and
  position-counted `?`; raise a cross-spec note if `dialect-seam` later assumes a
  different paramstyle (e.g. named `:name`). This is the param-naming/paramstyle
  coordination item the stub calls out.
- **Dialect selection.** Default by compiled backend (SQLite build → `SqliteDialect`).
  The conformance runner injects `SqliteDialect` explicitly so behavior never
  depends on detection. PG/MySQL dialects are additive later (`dialect-pg-mysql`),
  same trait, no signature change.

## YAML library choice — `serde_yaml` is deprecated

**`serde_yaml` is unmaintained / deprecated** (the author archived it in 2024).
Building a new crate on it is a liability. Recommendation: **`serde_norway`** — a
maintained fork of `serde_yaml` with a near-identical API, so the `serde`
derive-based parsing model carries over with minimal friction. Alternative:
**`yaml-rust2`** (a maintained fork of `yaml-rust`), but it is a lower-level
event/AST parser without `serde` integration, meaning more manual mapping code.

**Decision: `serde_norway`** for the drop-in `serde` ergonomics, parsing YAML into
the internal `Value` enum (a custom `Deserialize` impl or a two-step parse via the
crate's `Value` then into ours). **Flag at delivery:** re-confirm `serde_norway`'s
maintenance status and that it preserves mapping order (needed for §13 within-file
ordering and the `seed:` table order); if it has regressed, fall back to
`yaml-rust2` with manual mapping. Either way, mapping order MUST be preserved —
verify with a fixture.

> Note the two order-preservation needs are distinct: YAML **parse** order (table
> order in `seed:`, entry order, key order in `data`) comes from the YAML lib;
> JSON **emit** order for `record_key` comes from `serde_json/preserve_order` +
> `IndexMap`. Both must hold.

## Error handling

Idiomatic Rust, **no panics across the public API boundary**:

- A single `pub enum Error` with `thiserror::Error`, variants covering: YAML parse
  errors, `dependsOn` cycle, missing dependency, bad `key` type, unknown action
  (load-time hard errors), non-scalar FK criteria, referenced-row-not-found
  (entry-level, surfaced as FAILED in the report rather than `Err` where §5
  dictates), `sqlx`/DB errors (wrap `sqlx::Error`), and `BlockingInAsyncContext`.
- `pub type Result<T> = std::result::Result<T, Error>`.
- **Entry FAILED is a value, not an `Err`.** Per §5/§10, a FAILED entry rolls back
  the file and is reported as `Outcome::Failed`; it does not abort the whole
  `apply()`. Engine-level / load-level failures are `Err`.
- No `unwrap()`/`expect()`/`panic!()` on any path reachable from a public entry
  point with caller-controlled input. `unreachable!()` is permitted only where an
  invariant is type-system-guaranteed (e.g. `FkRef` after resolution) and
  documented.

## Conformance runner plan

A thin Rust test harness implementing `RUNNER.md`, certifying the engine against
`/conformance` on **in-memory SQLite**. It is a per-case test so each case reports
independently.

- **Driver:** `sqlx` SQLite, `sqlite::memory:` connection per case (fresh DB, no
  shared state). Run under `#[tokio::test]` (async) — the runner uses the async
  `apply_*` path directly; the blocking wrapper gets its own dedicated unit test.
- **Case discovery:** read case dirs from **`../conformance/cases/`** relative to
  the `/rust` crate root (sibling data, resolved from `CARGO_MANIFEST_DIR`, not a
  packaged resource). Sort by name. **Fail loudly** if the corpus dir is absent —
  never report "0 cases, all green."
- **Per case (RUNNER.md):**
  1. Fresh `sqlite::memory:`; execute `schema.sql` verbatim; do **not** create the
     metadata tables (assert the engine created them after apply).
  2. If `expected.yaml` has `preload:`, INSERT those rows directly (bypassing the
     engine).
  3. First apply: drive the engine over the case `seeds.list`; capture the returned
     ordered `EntryResult`s.
  4. Diff four surfaces against `expected.yaml`: outcomes (exact ordered sequence
     incl. FAILED), target rows (order-independent, `$auto`/omitted-column rules),
     `sprout_checksum` (`$present`/`$absent`/exact), `sprout_history`
     (order-independent, canonical-JSON `record_key`, lowercased `action`).
  5. Second apply (idempotency): re-apply unchanged; default expectation is
     **file-level checksum skip** (no entry results, no new history, no row churn);
     a case carrying `second_apply: entries` instead expects every entry SKIPPED.
  6. Report PASS/FAIL per case; corpus passes iff all 18 pass both applies.
- **Manifest comparator** (parsed with the same `serde_norway` the engine uses):
  rows order-independent (sort by identity columns); **decimals by numeric value**
  via the same `rust_decimal` §6 comparator the engine uses; nulls explicit
  (`null` = IS NULL, omitted key = don't assert); strings exact incl. `record_key`;
  sentinels `$auto` (id present+unique, value not asserted), `$present` (32-hex
  checksum row exists), `$absent` (no checksum row); never assert `id`/`applied_at`.
- **Bug-catchers (12/13/14)** must PASS against this engine (it implements the
  corrected rules) — they are the proof the port didn't replicate Java's bugs.

## Packaging / feature flags / crate layout

- **Crate name:** `sprout` on crates.io if available; else `sprout-seed` (decide at
  publish; reserve early). The published crate is the Rust engine; the repo root
  `/spec` and `/conformance` are shared, not crate-owned.
- **Layout under `/rust`** (a Cargo workspace member alongside `/java`, `/go`):
  ```
  /rust/
    Cargo.toml
    src/
      lib.rs            # public API: Sprout, apply_*, Error, Outcome, ApplyReport
      value.rs          # the Value enum + §6 comparator + bind_value
      loader.rs         # discovery, manifest parse, LF-normalized MD5, topo-sort
      executor.rs       # actions, outcomes, FK resolution, change detection, txn/rollback
      dialect/
        mod.rs          # the Dialect trait
        sqlite.rs       # SqliteDialect
      error.rs          # thiserror Error
    tests/
      conformance.rs    # the RUNNER.md harness over ../conformance/cases/
      backports.rs      # targeted unit tests for the 5 corrected behaviors
  ```
- **Feature flags** (mirror the seam's DB targets):
  - `sqlite` (default) — pulls `sqlx/sqlite`, builds `SqliteDialect`.
  - `postgres` — pulls `sqlx/postgres`; dialect additive (`dialect-pg-mysql` later).
  - `mysql` — pulls `sqlx/mysql`; additive later.
  - `blocking` (default) — compiles the `apply_*_blocking` wrappers + `tokio` rt.
  - `decimal` (default) — wires `sqlx`'s `rust_decimal` support for `Decimal` binds.
  - At least one DB feature MUST be enabled (compile-error guard if none).
- **Deps:** `sqlx` (no-default-features + selected backend + `rust_decimal`),
  `serde` + `serde_norway`, `serde_json` (with `preserve_order`), `indexmap`,
  `rust_decimal`, `md-5` + `digest`, `thiserror`, `tokio` (rt for `blocking`).
- **MSRV + edition** decided at delivery (target current stable, edition 2021).
  CI: `cargo test --all-features` runs unit + conformance.

## Acceptance Criteria

- THE SYSTEM SHALL expose an async `apply` entry point that accepts the caller's
  `sqlx` connection, pool, or transaction and runs seeding on it.
- THE SYSTEM SHALL provide a blocking wrapper over `apply` (caller-supplied
  runtime handle or an engine-owned current-thread runtime) so a synchronous app
  can seed in-process at startup.
- IF the blocking wrapper is called from within an async runtime context THEN THE
  SYSTEM SHALL return a typed error rather than panic or deadlock.
- WHEN the caller passes their own `sqlx` transaction THE SYSTEM SHALL run each
  seed file as a nested transaction / SAVEPOINT so a file rollback is scoped to
  that file and the caller retains ownership of the outer transaction.
- THE SYSTEM SHALL implement the Loader (LF-normalized MD5 checksum, manifest
  discovery, `dependsOn` DFS topo-sort with cycle and missing-dependency hard
  errors), the Executor (three actions, five outcomes, FK resolution, partial
  update, per-file transaction + rollback), and the SQLite `Dialect` trait impl.
- THE SYSTEM SHALL model seed values as an explicit internal `Value` enum (scalars
  + an `FkRef` map directive) and SHALL resolve every `FkRef` to a synthesized
  `<field>_id` scalar before binding, rather than relying on runtime dynamic typing.
- THE SYSTEM SHALL compare field values by numeric value using `rust_decimal` such
  that `1300`, `1300.00`, and `1.3e3` compare equal, with precise both-null /
  one-null / numeric-vs-numeric / numeric-vs-string / string-vs-string rules,
  regardless of YAML parser typing or `sqlx` driver return type.
- WHEN an upsert re-applies a field named `userName` (mixed case) against a
  matching column THE SYSTEM SHALL report SKIPPED on the second apply via
  lowercase-both-sides case-folding, not a spurious UPDATED.
- THE SYSTEM SHALL serialize `record_key` as canonical JSON in key-declaration
  order using `serde_json` with `preserve_order` and an `IndexMap`-backed identity
  map (single `{"code":"electronics"}` and composite forms), not sorted and not a
  native map debug format.
- THE SYSTEM SHALL compute the checksum as MD5 (via the `md-5` crate) over
  LF-normalized file bytes, rendered lowercase hex, computed before YAML parsing.
- THE SYSTEM SHALL quote every identifier unconditionally through the SQLite
  `Dialect::quote` (ANSI double-quote + doubling escape) and SHALL NOT consult any
  reserved-word list.
- THE SYSTEM SHALL route bind placeholders through the dialect seam / `sqlx`'s
  backend-correct placeholder rendering so the SQL string and the binding layer
  never disagree on paramstyle.
- THE SYSTEM SHALL parse seed YAML with a maintained library (`serde_norway`, not
  the deprecated `serde_yaml`) and SHALL preserve mapping order for table, entry,
  and key ordering.
- THE SYSTEM SHALL use `thiserror`/`Result` for error handling and SHALL NOT panic
  across the public API boundary on caller-controlled input; entry FAILED is a
  reported outcome, not an `Err`.
- THE SYSTEM SHALL provide a conformance runner that discovers cases from
  `../conformance/cases/`, runs each against a fresh in-memory SQLite database per
  `RUNNER.md` (schema load → optional preload → first apply + four-surface diff →
  second apply asserting idempotency).
- IF the conformance corpus directory is absent THEN THE SYSTEM SHALL fail the test
  loudly rather than report zero cases all-green.
- WHEN the Rust conformance runner executes against the engine THE SYSTEM SHALL
  report **all 18** conformance cases green on both first and second apply,
  identical to the certified Java and Go results.
- THE SYSTEM SHALL be published to crates.io with Cargo feature flags
  `sqlite`/`postgres`/`mysql` selecting `sqlx` backends, laid out under `/rust`,
  with at least one DB feature required to compile.

## Boundaries

- **Not** authoring `/spec/format.md` (`spec-format-doc`), the dialect-seam design
  (`dialect-seam`), or the conformance corpus + `RUNNER.md` (`conformance-suite`).
  This spec **consumes** all three.
- **Not** backporting anything into Java — `java-conformance-wiring` owns the Java
  corrections and the verified oracle. This spec depends on that gate being green.
- **Not** implementing the Postgres or MySQL dialects beyond enabling their feature
  flags and the additive `Dialect` trait shape. The concrete PG/MySQL dialect impls
  are `dialect-pg-mysql`; conformance here is **SQLite-only** (matching the corpus).
- **Not** adding new seeding behavior, actions, entry fields, or FK PK-name
  configurability — the hardcoded `id` PK and all hard-failure behaviors are kept
  exactly as `format.md` mandates.
- **Not** using `sqlx`'s compile-time-checked `query!` macros — the target schema
  is the host app's and is unknown at Sprout compile time; runtime `query()` +
  dynamic bind is the deliberate choice.
- **Not** coupling to a specific async runtime in the async API surface — the
  async `apply()` is runtime-agnostic (`sqlx` works on Tokio; the *blocking
  wrapper* is the only Tokio-specific piece, gated behind a feature).
- **Not** re-deriving behavior — every rule traces to a `format.md` § or catalog §.

## Risks

- **Async-vs-sync seam (the #1 risk).** `sqlx` is async; Sprout's "run at startup"
  use is often sync. The blocking wrapper bridges it, but `block_on` inside an
  existing async context panics/deadlocks. Mitigation: detect the running runtime
  (`Handle::try_current`) and return `Error::BlockingInAsyncContext`; document the
  async path as primary; provide both `apply_blocking` (engine-owned current-thread
  rt) and `apply_blocking_on(handle, ...)`. Test all three paths, including the
  misuse path, in unit tests.
- **Dynamic-YAML → static-Rust modeling.** Collapsing Java's `Object`/`Map`
  dynamism into the `Value` enum is the most error-prone port area. The closed enum
  + exhaustive §6 comparator + "no `FkRef` after resolution" invariant make the
  compiler enforce correctness, but the FK-resolution and change-detection paths
  need dedicated unit tests (the backports.rs cases) beyond the corpus.
- **`serde_yaml` deprecation.** Building on the unmaintained `serde_yaml` is a
  liability; `serde_norway` is the recommended maintained fork. Risk: the fork's
  own maintenance or order-preservation could regress. Mitigation: pin a known-good
  version, verify mapping-order preservation with a fixture at delivery, keep
  `yaml-rust2` as a documented fallback.
- **Decimal representation.** SQLite has NUMERIC affinity, not a true DECIMAL type;
  `sqlx` may return a column as int / float / text depending on stored
  representation. The §6 comparator MUST normalize both sides into `rust_decimal`
  and compare by value — never compare `f64` raw (binary-float drift) and never
  compare decimal *text* (scale-sensitive). Case 13 must pass by the comparator,
  not by SQLite storage accident; the runner reads `price` as a number.
- **`serde_json` map ordering.** `serde_json` does **not** preserve map insertion
  order by default; without `preserve_order` the `record_key` JSON would emit
  sorted keys and fail cases 14/18. Mitigation: enable `serde_json/preserve_order`
  **and** hold the identity map in an `IndexMap`; assert with the composite-key case.
- **Placeholder/paramstyle coordination with `dialect-seam`.** `sqlx` renders
  `$N`/`?` per backend; the seam exposes `placeholder(index)`. If hand-built SQL and
  `sqlx` binding disagree, queries break on Postgres. Mitigation: build SQL via
  `sqlx::QueryBuilder` and route any manual fragment through `dialect.placeholder`;
  raise the cross-spec note flagged above with `dialect-seam` if the seam later
  assumes a non-positional paramstyle.
- **Corpus-path coupling.** `../conformance/cases/` assumes the `/rust` sibling
  layout. Resolve from `CARGO_MANIFEST_DIR`, keep the base path a single constant,
  and fail loudly if absent so a mis-wired path can't masquerade as green.
- **AUTOINCREMENT spelling.** SQLite `AUTOINCREMENT` only attaches to `INTEGER
  PRIMARY KEY`; `BIGINT` silently disables it. Use the exact DDL from `dialect-seam`.

## Validation

- **Backport unit tests (`tests/backports.rs`).** One per corrected behavior,
  independent of the corpus: `userName` upsert converges to SKIPPED; `1300` vs
  `1300.00` SKIPPED; `record_key` == `{"code":"electronics"}` and the composite
  form; reserved-word table/column (`order`/`select`) inserts under always-quote;
  CRLF vs LF bytes hash identically.
- **Value-model tests.** Exhaustive `values_equal` matrix (null/numeric/string/bool
  pairings, §6); FK resolution produces `<field>_id` and drops the directive;
  non-scalar FK criterion → FAILED; missing referenced row → FAILED + file rollback.
- **Async/sync tests.** `apply().await` on a pool; `apply_blocking` with no ambient
  runtime; `apply_blocking_on(handle)` from sync code holding a runtime; and the
  misuse path (`apply_blocking` from inside `#[tokio::test]` returns the typed
  error, does not panic).
- **Transaction-join test.** Pass a caller `Transaction`; force a file FAILED;
  assert the file's work is rolled back (savepoint) while a prior committed
  caller-level write survives.
- **Conformance run.** `cargo test` executes the `RUNNER.md` harness over
  `../conformance/cases/`; confirm **18/18** pass first + second apply, matching the
  Java/Go results. Spot-check bug-catchers 12/13/14 pass.
- **No-panic sweep.** Grep the crate for `unwrap`/`expect`/`panic!` on public paths;
  confirm none are reachable from `apply_*` with caller-controlled input
  (`unreachable!` only behind type-guaranteed invariants).
- **Feature-matrix build.** `cargo build` with each DB feature alone and the
  no-DB-feature compile-error guard; `cargo test --all-features`.

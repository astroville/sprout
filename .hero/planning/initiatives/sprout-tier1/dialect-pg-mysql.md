---
title: "Postgres + MySQL dialects across Java, Go, Rust"
slug: dialect-pg-mysql
type: epic
status: planning
size: x-large
parent: sprout-tier1
depends-on: [go-lib, rust-lib, java-conformance-wiring]
tags: [dialect, postgres, mysql, paramstyle, integration-tests, conformance]
---
# Postgres + MySQL dialects across Java, Go, Rust

> **Delivered (Go + Postgres + MySQL) — 2026-06-28.** The Go slice of this epic is
> implemented and certified against **both** a real local **Postgres 17.10** and a
> real local **MySQL 8.0.46**. Remaining: Java (`java-pg-mysql`) and Rust
> (`rust-pg-mysql`) children. Epic status stays `planning` (multi-language).
>
> **Landed:**
> - `go/dialect_pg_mysql.go` — `PostgresDialect` (ANSI `"` quote + `""` escape, `$N`
>   positional-numbered placeholder, `BIGINT GENERATED ALWAYS AS IDENTITY` +
>   `TIMESTAMPTZ` + `record_key VARCHAR(1024)` metadata DDL) and `MySQLDialect`
>   (backtick quote + backtick-doubling, `?` placeholder, `BIGINT AUTO_INCREMENT` +
>   `DATETIME`/`TIMESTAMP` + `VARCHAR(1024)` non-JSON `record_key` DDL). Both are
>   additive impls of the unchanged Go `Dialect` interface.
> - `go/executor.go` — routed the previously hardcoded `?` placeholders in
>   `writeHistory` / `upsertChecksum` / `storedChecksum` through `dialect.Placeholder`
>   so every bind renders in the dialect's paramstyle (`$N` on Postgres). No engine
>   call-site logic changed beyond placeholder rendering.
> - `conformance/schema.postgres.sql`, `conformance/schema.mysql.sql` — shared,
>   additive per-dialect schema variants (SQLite `schema.sql` and all `expected.yaml`
>   manifests untouched). Note: the case-12 `account` username column is created
>   **unquoted lowercase `username`** in both variants — Postgres is case-sensitive
>   for quoted identifiers, so a quoted `"userName"` would NOT be reachable by the
>   engine's folded lowercase `"username"` and would diverge from the frozen
>   INSERTED expectation; the unquoted form is the faithful realization of "the
>   folded name reaches this column" (which SQLite gets for free via
>   case-insensitive matching). This corrects the epic's earlier
>   quoted-mixed-case assumption.
> - `go/conformance/postgres_test.go` — live Postgres harness (pgx `stdlib` driver,
>   pure-Go) running all 18 cases over `PostgresDialect`, reusing the SQLite
>   harness's comparator; guarded by `SPROUT_PG_DSN` (default
>   `postgres://bwheeler@localhost:5432/sprout_conformance`) with a clean skip when
>   unreachable. Includes a driver-probe test: pgx returns `NUMERIC(10,2)` as
>   `string` and `BIGINT` as `int64`, both already normalized by the §6 comparator
>   (`asDecimal`), so case 13 holds with no second comparator.
> - `go/conformance/mysql_test.go` — live MySQL harness (go-sql-driver/mysql, pure-Go)
>   running all 18 cases over `MySQLDialect`, reusing the same comparator and the
>   shared dialect-aware helpers (`assertTablesD` / `snapshotTablesD` / `secondApplyD`);
>   guarded by `SPROUT_MYSQL_DSN` (default `root@tcp(127.0.0.1:3306)/sprout_conformance`)
>   with a clean skip when unreachable. Per-case reset drops the case tables +
>   metadata tables (FK checks toggled off) and reloads `schema.mysql.sql` split on
>   `;` (no `multiStatements` needed). Driver-probe: the connector returns
>   `DECIMAL(10,2)` as `[]byte` and `BIGINT AUTO_INCREMENT` id as `int64`, both
>   already normalized by the §6 comparator. `lower_case_table_names=2` on the local
>   macOS server; the backtick-quoted reserved-word `` `order` `` / `` `select` ``
>   table (case 15) and lowercase `username` column (case 12) both verified green.
> - `go/dialect_test.go` — PG + MySQL dialect unit tests (DDL strings, quote/escape,
>   placeholder, `$N` arg alignment).
>
> **Result:** `go test ./...` green — existing SQLite lib + 18/18 SQLite
> conformance + 18/18 **live Postgres** + 18/18 **live MySQL** conformance + dialect
> unit tests (54 conformance subtests total).
>
> **MySQL note:** the earlier broken local install was reinstalled and is now live;
> the previously-deferred MySQL conformance is delivered and certified above. The
> `MySQLDialect` is also covered by DDL/quote/placeholder unit tests.

## Summary

Add Postgres and MySQL dialect implementations to every shipped Sprout engine
(Java, Go, Rust) behind the four-operation dialect seam (`dialect-seam`), and
extend conformance from SQLite-only to **real Postgres and MySQL servers** in
each language. The SQLite dialect (`dialect-seam`) and the corrected Java engine
(`java-conformance-wiring`) already prove the seam; this epic realizes its two
remaining concrete dialects across three codebases and certifies them against
live databases.

The work has four interlocking concerns:

1. **Paramstyle realization.** The seam's `placeholder(index)` / `paramStyle()`
   operations exist but ship only the SQLite `?` case. This epic owns the full
   multi-style realization: Postgres positional-**numbered** `$1`/`$2`, MySQL
   anonymous `?`, SQLite `?` (baseline). The realization differs per language
   because the binding layer differs — JDBC normalizes both PG and MySQL to `?`;
   Go `database/sql` placeholders are **driver-specific** (`lib/pq` → `$N`,
   `go-sql-driver/mysql` → `?`); Rust `sqlx` renders per-backend. This is the
   cross-spec finding `go-lib` and `rust-lib` flagged, resolved here.

2. **Per-dialect metadata DDL + quoting** for `sprout_checksum` /
   `sprout_history` — identity clause, timestamp type/default, `record_key`
   column type, and the quote character (PG `"`, MySQL backtick).

3. **Type-coercion + identifier-case interplay** — boolean and decimal
   representation differences, and the interaction between `format.md` §7
   case-folding and each database's unquoted-identifier case behavior. Always-
   quoting (§14) is the lever that makes seeds behave identically across dialects.

4. **Conformance on real DBs** — run the **same** `/conformance` corpus against
   live Postgres and MySQL (not just in-memory SQLite) using Testcontainers
   (Java — deps present), a docker/dockertest harness (Go), and testcontainers-rs
   or a docker harness (Rust). This requires per-dialect `schema.sql` variants and
   a manifest comparator that stays dialect-agnostic across decimal/boolean
   representation differences.

This is an epic. Because it touches three independent codebases, it is delivered
as **per-language children** (`java-pg-mysql`, `go-pg-mysql`, `rust-pg-mysql`),
each independently reviewable and certifiable. See "Delivery decomposition."

This spec is **design only**. No engine code is written here; the per-language
children are the build artifacts.

## Goals

- **Realize the full paramstyle model** across all three languages so the engine's
  parameterized SQL stays correct on each PG/MySQL driver, completing the seam's
  `placeholder`/`paramStyle` contract beyond the SQLite `?` baseline.
- **Implement Postgres + MySQL dialects** in Java, Go, and Rust as **additive**
  implementations of the unchanged `Dialect` interface — no method added,
  removed, or re-signed; no engine call site changed.
- **Pin per-dialect metadata DDL + quoting** (identity clause, timestamp
  type/default, `record_key` column type, quote char + escape) exactly, so the
  two `sprout_*` tables are created idempotently on both engines.
- **State the type-coercion + identifier-case rules** (boolean, decimal,
  unquoted-identifier case folding) so the same seed file converges to the same
  outcomes across SQLite, Postgres, and MySQL.
- **Extend conformance to real Postgres and MySQL** in every language: the same
  18 cases, green on live servers, via a containerized test harness, with
  per-dialect schema variants and a dialect-agnostic manifest comparator.
- **Keep SQLite behavior unchanged** — this epic is purely additive.

Non-goals are under **Boundaries**.

## Background: where this sits in the seam

`dialect-seam` fixed the seam surface and shipped SQLite.
`java-conformance-wiring` wired the corrected Java engine through the seam and
**retained a Postgres dialect** (the minimum PG dialect needed to preserve H2/PG
behavior and the existing `SproutTest`) — it is *not* the full PG deliverable.
`go-lib` and `rust-lib` shipped their engines on the seam with SQLite only, and
each **flagged a paramstyle coordination finding**: the seam's positional
`placeholder(index)` expresses `?` and `$N` but the binding layer differs per
language/driver, and a future PG dialect needs the binding side nailed down. This
epic is where those flags are resolved and the two remaining dialects land.

The seam interface stays the four operations from `dialect-seam`:
`metadataDdl()`, `quote(identifier)`, `placeholder(index)`, `name()`, plus the
declarative `paramStyle()` descriptor. The additivity guarantee from
`dialect-seam` is the entry condition: if any language needs a fifth operation to
express PG or MySQL, the seam was mis-scoped and that is escalated to
`dialect-seam`, not patched per-language.

## The paramstyle model across languages

`format.md` §6 keeps **value** coercion in the driver layer; the **token** that
binds the i-th parameter is the seam's `placeholder(index)`. The three target
paramstyles:

| Dialect | Paramstyle | Token for i-th param (1-based) | `paramStyle()` |
|---|---|---|---|
| SQLite | positional anonymous | `?` (index ignored) | `POSITIONAL_ANONYMOUS` |
| MySQL | positional anonymous | `?` (index ignored) | `POSITIONAL_ANONYMOUS` |
| Postgres | positional numbered | `$` + index (`$1`, `$2`, …) | `POSITIONAL_NUMBERED` |

The engine assembles DML by walking parameters in declaration order and calling
`dialect.placeholder(i)` for each — it never hardcodes `?`. That walk is already
in place from `dialect-seam`. The **per-language difference is not the token — it
is whether the binding layer wants that token at all**, because each language's DB
abstraction sits at a different point relative to the wire protocol.

### Java (JDBC) — both PG and MySQL are `?`; PG needs no placeholder rewrite

JDBC **normalizes** placeholders to positional-anonymous `?` for every driver,
including `org.postgresql` and the MySQL connector. The JDBC driver translates `?`
to the wire protocol's `$N` (Postgres) internally; the engine never sees `$N`.

- `PostgresDialect.placeholder(i)` → `"?"`, `paramStyle()` → `POSITIONAL_ANONYMOUS`.
- `MySqlDialect.placeholder(i)` → `"?"`, `paramStyle()` → `POSITIONAL_ANONYMOUS`.

So the Java PG dialect's real work is **DDL + quoting**, not placeholder
rewriting. The retained `PostgresDialect` from `java-conformance-wiring` already
returns `?`; this epic formalizes it (and adds `MySqlDialect`) but does not change
the placeholder behavior. The `paramStyle()` descriptor still reports
`POSITIONAL_ANONYMOUS` because that is what the engine emits — JDBC's internal
translation to `$N` is below the seam and not the engine's concern.

> **Watch item.** A few Postgres constructs (e.g. casts written `?::int`) interact
> with JDBC `?` handling, but Sprout emits only simple parameterized
> INSERT/UPDATE/DELETE/SELECT with no casts, so the plain `?` path is sufficient.
> Confirm no `$N` literal leaks into Java SQL during delivery (apply-path sweep).

### Go (`database/sql`) — placeholders are **driver-specific**

This is the language where the seam's `placeholder(index)` earns its keep.
`database/sql` does **not** normalize placeholders — each driver defines its own:

| Driver | Backend | Placeholder | `dialect.Placeholder(i)` returns |
|---|---|---|---|
| `github.com/lib/pq` or `jackc/pgx` (stdlib mode) | Postgres | `$1`, `$2`, … | `"$" + strconv.Itoa(i)` |
| `github.com/go-sql-driver/mysql` | MySQL | `?` | `"?"` |
| `modernc.org/sqlite` | SQLite | `?` | `"?"` |

- `PostgresDialect.Placeholder(i)` → `"$" + strconv.Itoa(i)`,
  `ParamStyle()` → `POSITIONAL_NUMBERED`.
- `MySQLDialect.Placeholder(i)` → `"?"`, `ParamStyle()` → `POSITIONAL_ANONYMOUS`.

Because the engine already walks params in order and calls `Placeholder(i)`, the
**args slice passed to `ExecContext(ctx, sql, args...)` is positional and
identical** for all three Go drivers — only the rendered token in the SQL string
differs. The `$N` index MUST match the 1-based ordinal position of the value in
`args...` (Postgres binds `$1` to `args[0]`). The engine's existing ordered-data
discipline (`go-lib`'s ordered key/value slices, never map iteration) guarantees
the token index and the arg position stay aligned.

> **`pgx` note.** `jackc/pgx` is the modern PG driver; used via its `stdlib`
> (`database/sql`) adapter it speaks `$N` like `lib/pq`. Either driver works; pick
> one at delivery. The dialect is driver-agnostic as long as the chosen PG driver
> uses `$N` (both do). Document the chosen driver in the Go child.

### Rust (`sqlx`) — `sqlx` renders per-backend; route hand-built SQL through the seam

`sqlx` already emits backend-correct placeholders: `$1..$N` for Postgres, `?` for
SQLite/MySQL, via `QueryBuilder` and per-backend `Arguments`. The seam's
`placeholder(index)` returns the **same** tokens, so the two never diverge.

- `PostgresDialect::placeholder(i)` → `format!("${i}")`,
  `param_style()` → `PositionalNumbered`.
- `MysqlDialect::placeholder(i)` → `"?"`, `param_style()` → `PositionalAnonymous`.

Build SQL via `sqlx::QueryBuilder` where possible (it emits the right token per
backend) **and** route any hand-assembled fragment through `dialect.placeholder(i)`
so a hand-built string and `sqlx`'s binding can never disagree on paramstyle. The
`rust-lib` design already mandates this; the PG/MySQL dialects make it load-
bearing on a backend where `?` vs `$N` actually differs.

### NAMED paramstyles — out of scope, referenced only

The seam's `ParamStyle` enum also has a `NAMED` member (`@p1` / `:p1`) for some
.NET and Python drivers. **No Java/Go/Rust driver in this epic needs NAMED** —
JDBC, `database/sql`, and `sqlx` all bind positionally for PG and MySQL. The
Python and .NET named styles are owned by **those Tier-2 port specs**; this epic
references the enum member for completeness but designs **only** the positional
styles. If a Tier-2 port later needs the binding-mode side of NAMED (positional
slice vs named-arg map), that generalization is escalated to `dialect-seam`, not
absorbed here.

**Paramstyle resolution (the cross-spec finding, settled):** the seam's
`placeholder(index)` + `paramStyle()` are **sufficient** for PG and MySQL across
Java/Go/Rust as positional styles — no seam signature change. The only language
where the token actually varies is **Go** (`$N` vs `?`, because `database/sql`
doesn't normalize); Java collapses both to `?` via JDBC; Rust delegates to `sqlx`.
The binding mode stays positional everywhere, so the open `go-lib`/`rust-lib`
flags are closed by *using* the existing operations, not extending them. NAMED-
style binding-mode generalization is deferred to whichever Tier-2 port first needs
it.

## Per-dialect DDL + quoting

The logical schema (`format.md` §11) is fixed: `sprout_checksum(file_name,
checksum, applied_at)` and `sprout_history(id, file_name, table_name, record_key,
action, applied_at)`. Only the **spelling** varies. Each dialect's `metadataDdl()`
returns the two `CREATE TABLE IF NOT EXISTS` statements below, in order.

### Postgres `metadataDdl()`

```sql
CREATE TABLE IF NOT EXISTS sprout_checksum (
    file_name  VARCHAR(255) PRIMARY KEY,
    checksum   VARCHAR(32) NOT NULL,
    applied_at TIMESTAMPTZ DEFAULT now()
);

CREATE TABLE IF NOT EXISTS sprout_history (
    id         BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    file_name  VARCHAR(255) NOT NULL,
    table_name VARCHAR(255) NOT NULL,
    record_key VARCHAR(1024) NOT NULL,
    action     VARCHAR(32) NOT NULL,
    applied_at TIMESTAMPTZ DEFAULT now()
);
```

| Axis | Postgres choice | Notes |
|---|---|---|
| Identity clause | `BIGINT GENERATED ALWAYS AS IDENTITY` | SQL-standard, PG 10+. `BIGSERIAL` is the legacy alternative — pick `GENERATED ALWAYS AS IDENTITY` (matches the retained Java PG dialect and `format.md` §10's canonical form). State the choice; do not mix. |
| Timestamp | `TIMESTAMPTZ DEFAULT now()` | `TIMESTAMPTZ` is the correct PG default for an applied-time value; `now()` is the PG idiom (`CURRENT_TIMESTAMP` is an accepted synonym). Plain `TIMESTAMP` is acceptable but `TIMESTAMPTZ` avoids timezone ambiguity. `applied_at` is opaque to the engine (`dialect-seam` risk) — never asserted by conformance. |
| `record_key` | `VARCHAR(1024)` | Holds canonical-JSON identity string as plain text (not `jsonb`). Width 1024 from §11. |
| string cols | `VARCHAR(n)` | `file_name`/`table_name`/`action` widths are generous; not behaviorally load-bearing. |
| quote char | `"` ANSI double-quote, `""` doubling escape | Identical rule to SQLite (`quote` code effectively shared between SQLite + PG). |

> The retained Java `PostgresDialect` (`java-conformance-wiring`) already emits a
> PG-flavored DDL close to this. The Java child **reconciles** it to this exact
> form (notably `record_key VARCHAR(1024)` and the `applied_at` type) so all three
> languages emit the same PG DDL.

### MySQL `metadataDdl()`

```sql
CREATE TABLE IF NOT EXISTS sprout_checksum (
    file_name  VARCHAR(255) PRIMARY KEY,
    checksum   VARCHAR(32) NOT NULL,
    applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS sprout_history (
    id         BIGINT AUTO_INCREMENT PRIMARY KEY,
    file_name  VARCHAR(255) NOT NULL,
    table_name VARCHAR(255) NOT NULL,
    record_key VARCHAR(1024) NOT NULL,
    action     VARCHAR(32) NOT NULL,
    applied_at DATETIME DEFAULT CURRENT_TIMESTAMP
);
```

| Axis | MySQL choice | Notes |
|---|---|---|
| Identity clause | `BIGINT AUTO_INCREMENT` | MySQL idiom; requires the column be a key (it is — PRIMARY KEY). |
| Timestamp | `DATETIME DEFAULT CURRENT_TIMESTAMP` (history) / `TIMESTAMP DEFAULT CURRENT_TIMESTAMP` (checksum) | `DATETIME` has the wider range and no auto-update side effects; a single `TIMESTAMP` column may auto-update on row change depending on `explicit_defaults_for_timestamp` / column position — use `DATETIME` for `sprout_history.applied_at` to avoid the implicit `ON UPDATE` trap. Pick one consistent type per table and document; `applied_at` is opaque/never-asserted regardless. |
| `record_key` | `VARCHAR(1024)` | Plain text. `LONGTEXT` is the alternative if a deployment needs >65535-byte keys, but §11 caps width at 1024 so `VARCHAR(1024)` is exact and indexable. Use `VARCHAR(1024)`; note `LONGTEXT` only if a child hits a row-size limit (it won't at 1024). |
| string cols | `VARCHAR(n)` | As PG. |
| quote char | `` ` `` backtick, `` `` `` doubling escape | The **only** dialect needing a non-`"` quote char — exactly the divergence the seam isolates. `quote(id) = "`" + id.replace("`","``") + "`"`. |
| charset | rely on server/connection default (utf8mb4 expected) | Conformance containers should pin `utf8mb4` so identifier/value bytes are stable; document in the MySQL container config. Not a DDL clause unless a child needs `CHARACTER SET utf8mb4` appended — add only if the container default isn't utf8mb4. |

The `record_key` column **must not** be a MySQL `JSON` type — it holds the
canonical-JSON string as opaque text and is compared byte-for-byte by conformance;
a `JSON` column would normalize/re-order and break the comparison.

## Type-coercion + identifier-case rules

`format.md` §6 keeps value coercion in the driver layer, but the three dialects
diverge on **how** the driver represents two value classes (boolean, decimal) and
on **unquoted-identifier case** — and the rule must be stated so seeds behave
identically across all three.

### Booleans

| Dialect | Native boolean? | Stored form | Read-back concrete type |
|---|---|---|---|
| SQLite | no | `0` / `1` (INTEGER affinity) | `int64` / int |
| Postgres | **yes** (`boolean`) | `true` / `false` | driver bool / `t`/`f` text depending on driver |
| MySQL | no (`tinyint(1)` alias `BOOLEAN`) | `0` / `1` | int / `[]byte` |

**Rule.** The conformance schema does not currently declare a boolean column (the
`/conformance/schema.sql` tables are int/text/decimal). If a per-dialect schema
variant introduces one, the value comparison MUST go through the engine's §6
comparator, which already treats `0`/`1`/`true`/`false` as their normalized form.
The **conservative rule for this epic**: do not add boolean columns to the
conformance corpus (keep the corpus dialect-portable); if a child needs to prove
boolean handling, do it as a language-local unit test against each engine, not a
new corpus case. Boolean coercion is a **driver-layer** concern (§6), out of the
seam, consistent with `dialect-seam`.

### Decimals

`format.md` §6 mandates **value-based** numeric equality (`1300` == `1300.00` ==
`1.3e3`). The hazard is read-back representation, which differs per backend:

| Dialect | `DECIMAL(10,2)` read-back | Comparator handling |
|---|---|---|
| SQLite | `[]byte`/`string`/`float64`/`int64` (NUMERIC affinity) | already handled by `go-lib`/`rust-lib` decimal normalizers |
| Postgres | text/`numeric` → driver decimal or `[]byte` | parse via the same decimal normalizer |
| MySQL | `[]byte`/string (the connector returns DECIMAL as text) | parse via the same decimal normalizer |

**Rule.** Each engine's existing §6 decimal comparator (Java `BigDecimal.compareTo`,
Go `shopspring/decimal`/`big.Rat`, Rust `rust_decimal`) already normalizes the
varied scan types to a value-comparable decimal. PG and MySQL add **no new
comparator code** — they add new *concrete scan types* that the normalizer's
`[]byte`/string/numeric branches already cover. The per-language children MUST add
a **driver-probe test** per backend (scan a known `1300.00` from real PG and real
MySQL, assert the concrete type, confirm the normalizer parses it), exactly as
`go-lib` did for SQLite. This is the standout risk on real DBs: a PG/MySQL DECIMAL
that scans as an unexpected type would silently break case 13.

### Identifier case-folding interplay (the subtle one)

`format.md` §7 folds field/column names to **lowercase** for comparison and
emission, and §14 **always quotes** every identifier. The interaction with each DB:

| Dialect | Unquoted identifier behavior | Quoted-identifier behavior | Net effect under always-quote |
|---|---|---|---|
| SQLite | case-insensitive, stored as written | case-sensitive match to stored name | lowercase + quote → matches lowercase columns |
| Postgres | **folds unquoted to lowercase** | case-**sensitive**, exact match required | lowercase + quote → `"code"` matches PG's folded-lowercase `code` ✓ |
| MySQL | column names case-insensitive; **table names depend on `lower_case_table_names`** / OS filesystem | backtick-quoted, matched per `lower_case_table_names` | lowercase + quote → safe **iff** schema tables are created lowercase |

**The rule, stated clearly:**

1. The engine **always emits lowercase identifiers** (§7 case-folding) **always
   quoted** (§14). This is already true from `dialect-seam`; this epic confirms it
   holds for PG and MySQL.
2. **Postgres:** because PG folds *unquoted* identifiers to lowercase, and the
   engine emits *quoted lowercase* (`"code"`), the quoted name matches the column
   PG actually stored (lowercase). A schema author who created a column with a
   quoted mixed-case name (`"userName"`) would break this — but the conformance
   schema's mixed-case column (`account."userName"`) is the deliberate case-folding
   test (case 12), and on PG it requires the **schema variant to create that column
   quoted-mixed-case** so the §7 fold-to-lowercase mismatch is exercised identically
   to SQLite. (See schema variants below — this is the one case where PG's quoting
   semantics force a schema-variant decision.)
3. **MySQL:** column-name matching is case-insensitive regardless, so lowercase-
   quoted always matches. **Table-name** case-sensitivity depends on
   `lower_case_table_names` (1 on Windows/macOS, 0 on Linux by default). The
   conformance corpus uses lowercase table names (`category`, `product`,
   `membership`, `order`) **except** the reserved-word table `` `order` `` — all
   lowercase, so always-quoting lowercase names is safe on any
   `lower_case_table_names` setting. **Pin `lower_case_table_names=1` in the MySQL
   conformance container** so behavior is deterministic across CI OSes, and
   document it.
4. **Net guarantee:** with always-quote + always-lowercase, the same seed file
   produces the same identity matches and the same outcomes on all three dialects.
   The case-folding bug-catcher (case 12, `userName` → `username`) converges to
   SKIPPED identically because the engine lowercases the *field key* before
   building SQL, independent of the database's own folding.

> **MySQL `lower_case_table_names` is the identifier-case landmine.** It is a
> server-init-time setting (cannot change after init on MySQL 8). The container
> harness MUST set it at container creation, not after. State this in the MySQL
> child and the harness config.

## Conformance on real DBs

The existing corpus (`conformance-suite`) runs on in-memory SQLite with one
`schema.sql`. This epic runs the **same 18 cases** against **real Postgres and
MySQL** servers. Two design problems: the SQLite-flavored `schema.sql`, and
keeping the expected-state manifests dialect-agnostic.

### Per-dialect schema variants

The corpus `schema.sql` is SQLite-flavored (`INTEGER PRIMARY KEY AUTOINCREMENT`,
`DECIMAL(10,2)` with NUMERIC affinity, `"userName"` quoted column, `"order"`
reserved-word table). PG and MySQL need different DDL for the **target** tables
(the metadata tables are still the engine's job via `metadataDdl()`).

**Decision: provide three schema variants, not one portable schema.** A single
portable schema is tempting but impossible to make exact across the three engines'
identity/decimal/reserved-word spellings without losing the very divergences the
corpus tests (notably the `"userName"` case-fold column and the `"order"`
reserved-word table, which spell differently in PG vs MySQL). Layout:

```
/conformance/
  schema.sql            # existing SQLite variant (unchanged — dialect-seam/conformance-suite own it)
  schema.postgres.sql   # NEW — Postgres target-table DDL
  schema.mysql.sql      # NEW — MySQL target-table DDL
  cases/                # UNCHANGED — seeds + expected.yaml are dialect-agnostic
  RUNNER.md             # extended: runner selects the schema variant by dialect name
```

- **`schema.postgres.sql`** — `id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY`;
  `price DECIMAL(10,2)` (PG `numeric`, exact decimal, *no* affinity ambiguity —
  cleaner than SQLite here); `account` with a quoted mixed-case `"userName"` column
  (so case 12's fold-to-lowercase mismatch is exercised — PG stores it mixed-case,
  the engine's lowercase `"username"` would *not* match, which is exactly the §7
  test); reserved-word table `"order"` with column `"select"` (ANSI double-quote).
- **`schema.mysql.sql`** — `id BIGINT AUTO_INCREMENT PRIMARY KEY`; `price
  DECIMAL(10,2)`; `account` with `` `userName` `` (backtick, mixed-case);
  reserved-word table `` `order` `` with column `` `select` `` (backtick).
- The three variants define the **same logical tables, columns, and constraints** —
  only the per-dialect DDL spelling differs. A schema-variant **completeness check**
  (the variants declare identical column sets) is a delivery validation step so a
  variant can't silently drift from the SQLite one.

> Whether the schema variants live in `/conformance` (shared corpus) or are
> generated per-language is a delivery question. **Recommendation: variants live in
> `/conformance` as shared data** (like `schema.sql`), so all three language
> runners load the same PG/MySQL DDL and can't drift. The `conformance-suite` spec
> owns the SQLite `schema.sql`; this epic **adds** the two variants and extends
> `RUNNER.md` to select by dialect — coordinate that addition with
> `conformance-suite` (it is additive; the SQLite case is unchanged).

### Dialect-agnostic manifests

The `expected.yaml` manifests (and the `cases/` seeds) are **unchanged** and stay
dialect-agnostic. The `RUNNER.md` comparator already specifies the rules that make
this work across decimal/boolean representation differences:

- **Decimals compared by numeric value**, never by text — so a PG `numeric`
  `1300.00`, a MySQL DECIMAL text `"1300.00"`, and a SQLite NUMERIC `1300.0` all
  match the manifest's `"1300.00"`. The runner reuses the **engine's §6 comparator**
  (no second comparator) for the `price` column — the `RUNNER.md` anti-drift rule,
  now load-bearing across three backends.
- **Nulls explicit** (`null` = IS NULL; omitted key = not asserted) — identical
  across dialects.
- **`record_key` exact canonical JSON** — the engine produces the byte string;
  storage is plain `VARCHAR`, so the read-back is identical across dialects.
- **`$auto` id sentinel** — never asserts exact id; PG identity, MySQL
  auto-increment, and SQLite rowid all generate different values, so presence-only
  is the only portable assertion (already the rule).
- **`applied_at` / `id` never asserted** — covers the `TIMESTAMPTZ` vs `DATETIME`
  vs `TEXT` divergence.

**Net: the manifests need no change.** The dialect-agnosticism is already designed
into `conformance-suite`'s representation rules; this epic *exercises* it on real
DBs and confirms the comparator's numeric-decimal / explicit-null / `$auto` rules
hold against live Postgres and MySQL. The only **new** corpus artifacts are the two
`schema.*.sql` variants and the `RUNNER.md` selection extension.

### Per-language test harness

Same 18 cases, fresh database per case, real server in a container:

| Language | Harness | Container | Driver(s) | Notes |
|---|---|---|---|---|
| **Java** | Testcontainers (JUnit) | `PostgreSQLContainer`, `MySQLContainer` | JDBC `org.postgresql`, `mysql-connector-j` | `org.testcontainers:postgresql` already a dep (`build.gradle.kts`); add `org.testcontainers:mysql` + the MySQL JDBC driver (test scope). Reuse the existing `ConformanceTest` parameterized runner; parameterize over dialect × case. |
| **Go** | `ory/dockertest` or `testcontainers-go` | postgres + mysql images | `lib/pq`/`pgx` (PG), `go-sql-driver/mysql` (MySQL) | New test-only deps. `dockertest` is lighter; `testcontainers-go` matches Java's model. Pick one at delivery. **cgo-free preserved** — both PG/MySQL Go drivers are pure-Go. Fresh DB per case via a unique schema/database name or container reset. |
| **Rust** | `testcontainers-rs` or a docker harness | postgres + mysql images | `sqlx` `postgres` + `mysql` features (already feature-flagged in `rust-lib`) | Enable the `postgres`/`mysql` Cargo features (already scaffolded). Async runner under `#[tokio::test]`. `sqlx`'s native PG/MySQL async drivers. |

**Fresh-DB-per-case** is harder than SQLite `:memory:`: options are (a) one
container, fresh **database/schema** per case (fast — `CREATE DATABASE` / `CREATE
SCHEMA` + drop, or `TRUNCATE` all tables between cases), or (b) container restart
per case (slow, avoid). **Recommend (a): one container per (language, backend) test
run, isolate cases via a fresh schema** (PG `CREATE SCHEMA case_NN`; MySQL `CREATE
DATABASE case_NN`) loaded with the dialect schema variant, dropped after. The
metadata tables are still engine-created per case. State the isolation mechanism in
each child.

**CI cost + flakiness** is the operational risk: containers are slow to pull/boot
and can flake on CI. Mitigations (state in each child): pin image tags
(`postgres:16`, `mysql:8.4`), reuse one container across all cases in a run (not per
case), gate the container suite behind a tag/profile (`-Dconformance.docker=true`,
`go test -tags=docker`, `cargo test --features docker-conformance`) so the fast
SQLite suite stays the default dev loop, and run the container suite in CI + nightly.
The SQLite conformance gate (`java-conformance-wiring`, `go-lib`, `rust-lib`) remains
the fast pre-merge gate; the real-DB suite is an additional gate, not a replacement.

## Delivery decomposition

This epic touches three independent codebases with three different build systems,
driver ecosystems, and test harnesses. A single monolithic delivery would be
unreviewable. **Recommend splitting into three per-language children**, each
independently deliverable and certifiable:

```
dialect-pg-mysql (epic, this spec)
├── java-pg-mysql   — PG+MySQL dialects in Java; Testcontainers PG+MySQL conformance
├── go-pg-mysql     — PG+MySQL dialects in Go; dockertest/testcontainers-go conformance
└── rust-pg-mysql   — PG+MySQL dialects in Rust; testcontainers-rs conformance
```

**Each child:**
1. Implements the **Postgres + MySQL dialects** as additive `Dialect` impls
   (`metadataDdl`, `quote`, `placeholder`, `paramStyle`, `name`) per this spec's
   DDL/quoting/paramstyle tables — no seam signature change, no engine call-site
   change.
2. Adds the **per-dialect paramstyle** realization (the only real placeholder work
   is Go's `$N`; Java/Rust are `?`/`sqlx`-delegated as specified).
3. Adds the **container-based integration-test harness** (per the harness table)
   and the per-dialect schema-variant loading.
4. **Certifies the same 18 conformance cases green** on **both** real Postgres
   **and** real MySQL.
5. Adds **driver-probe tests** (decimal scan type per backend) and the
   identifier-case checks.

**Dependencies and sequencing:**

- Each child **depends on its language's base lib existing first**: `java-pg-mysql`
  → `java-conformance-wiring`; `go-pg-mysql` → `go-lib`; `rust-pg-mysql` →
  `rust-lib`. (These are the epic's own `depends-on`.)
- **The seam interface must be final — paramstyle included — before any child
  starts.** The cross-spec paramstyle finding is resolved in *this* spec's
  paramstyle model; the children consume it. If a child discovers the seam needs a
  fifth operation or a binding-mode generalization to express PG/MySQL, that is a
  **stop-and-escalate to `dialect-seam`** signal, not a per-child workaround — the
  whole point of `dialect-seam`'s additivity guarantee.
- The two `schema.*.sql` variants + `RUNNER.md` extension are **shared corpus
  additions** coordinated with `conformance-suite`. Sequence: land the variants
  first (or as part of the first child), then all three children load them. The
  first child to land (recommend **Java**, since Testcontainers deps are already
  present and the retained PG dialect gives a head start) authors the shared
  variants; the Go and Rust children consume them.
- The three children are **independent of each other** and can be delivered in
  parallel once the seam is final and the schema variants exist. Recommended order:
  **Java first** (deps present, PG dialect retained), then Go and Rust in parallel.

This decomposition is a recommendation for **delivery time** (`/split
dialect-pg-mysql` or `/compose`), not a hard requirement of this design — but the
three-codebase reality strongly favors it, and the acceptance criteria are written
to be certified per-language.

## Acceptance Criteria

- THE SYSTEM SHALL implement Postgres and MySQL dialects in Java, Go, and Rust as
  additive implementations of the unchanged four-operation `Dialect` seam, with no
  method signature change and no engine call-site change.
- THE SYSTEM SHALL realize the paramstyle model per language: Java emits `?` for
  both PG and MySQL (JDBC-normalized); Go emits `$N` for Postgres (`database/sql`
  driver-specific) and `?` for MySQL; Rust delegates to `sqlx`'s backend-correct
  rendering, with every hand-built fragment routed through `dialect.placeholder`.
- WHEN the engine assembles parameterized DML against Postgres in Go THE SYSTEM
  SHALL render the i-th placeholder as `$i` aligned 1-based to the i-th positional
  argument, so the parameterized SQL binds correctly.
- THE SYSTEM SHALL provide Postgres `metadataDdl()` using `BIGINT GENERATED ALWAYS
  AS IDENTITY`, a timestamp-with-default `applied_at`, `record_key VARCHAR(1024)`,
  and ANSI double-quote identifier quoting with doubling escape.
- THE SYSTEM SHALL provide MySQL `metadataDdl()` using `BIGINT AUTO_INCREMENT`, a
  datetime/timestamp-with-default `applied_at`, `record_key VARCHAR(1024)` (not a
  `JSON` column), and backtick identifier quoting with backtick-doubling escape.
- THE SYSTEM SHALL keep value type-coercion (boolean, decimal) in each engine's
  driver layer per `format.md` §6, reusing the existing §6 decimal comparator for
  PG/MySQL read-back types and adding no coercion operation to the seam.
- THE SYSTEM SHALL emit every identifier lowercase-folded (§7) and always-quoted
  (§14) so the same seed file yields identical identity matches and outcomes across
  SQLite, Postgres, and MySQL.
- WHILE running conformance against MySQL THE SYSTEM SHALL pin
  `lower_case_table_names` at container init so table-name case behavior is
  deterministic across CI operating systems.
- THE SYSTEM SHALL provide per-dialect schema variants (`schema.postgres.sql`,
  `schema.mysql.sql`) declaring the same logical tables/columns as the SQLite
  `schema.sql`, with a completeness check that the variants do not drift.
- THE SYSTEM SHALL keep the `expected.yaml` manifests and `cases/` seeds
  dialect-agnostic, comparing decimals by numeric value, nulls explicitly,
  `record_key` as exact canonical JSON, and never asserting `id`/`applied_at`.
- WHEN each shipped engine runs the conformance corpus against a real Postgres
  server AND a real MySQL server THE SYSTEM SHALL report all 18 cases green on both
  first and second apply, identical to the SQLite result.
- THE SYSTEM SHALL provide a container-based integration-test harness per language
  (Testcontainers for Java, dockertest/testcontainers-go for Go, testcontainers-rs
  or a docker harness for Rust) gated behind an opt-in profile so the fast SQLite
  suite remains the default dev loop.
- THE SYSTEM SHALL add a driver-probe test per backend per language asserting the
  concrete read-back type of a `DECIMAL(10,2)` value and confirming the §6
  comparator normalizes it.
- IF a child discovers the seam needs a fifth operation or a binding-mode change to
  express PG or MySQL THEN THE SYSTEM SHALL escalate to `dialect-seam` rather than
  add a per-language workaround.
- THE SYSTEM SHALL be delivered as per-language children (`java-pg-mysql`,
  `go-pg-mysql`, `rust-pg-mysql`), each certifying PG+MySQL conformance
  independently, rather than as one monolithic change.
- THE SYSTEM SHALL keep SQLite behavior and the existing SQLite conformance gate
  unchanged.

## Boundaries

- **Not** changing the dialect-seam interface — PG and MySQL are additive
  implementations of the existing four operations + `paramStyle()`. A required
  signature change is an escalation to `dialect-seam`, not in-scope work here.
- **Not** designing the **NAMED** paramstyle (`@p1` / `:p1`) realization — that is
  owned by the Python and .NET Tier-2 port specs. This epic references the enum
  member but designs only the positional styles JDBC/`database/sql`/`sqlx` need.
- **Not** authoring the per-language base engines (`go-lib`, `rust-lib`) or the
  Java seam wiring (`java-conformance-wiring`) — those are dependencies that must
  exist first.
- **Not** changing `format.md`, the conformance `cases/`, the `expected.yaml`
  manifest format, or the §6 comparator. This epic adds schema *variants* and a
  `RUNNER.md` *selection* extension; the corpus semantics are unchanged.
- **Not** adding boolean columns to the shared conformance corpus — boolean
  handling, if proven, is a language-local unit test, keeping the corpus portable.
- **Not** implementing connection-based dialect auto-detection beyond what each
  base lib already does — explicit dialect selection in the harness is sufficient
  for conformance; production auto-detection is a separate concern.
- **Not** using a native JSON column type for `record_key` on PG (`jsonb`) or MySQL
  (`JSON`) — it is opaque canonical-JSON text, compared byte-for-byte.
- **Not** pulling this epic earlier in the program — it is deliberately kept off the
  Phase-0 critical path so multi-DB container testing (slower CI, server processes)
  does not gate the foundation work.

## Risks

- **Paramstyle ripple across all languages.** The placeholder token differs only in
  Go (`$N`), but a mistake there (off-by-one between the `$i` token and the i-th
  arg, or a token leaking into a `?`-driver SQL string) breaks every parameterized
  query on Postgres. Mitigation: the engine's existing ordered-param walk + a Go
  unit test asserting `$1..$N` align with `args[0..N-1]`; an apply-path sweep per
  language confirming no cross-dialect token leak.
- **Per-dialect schema variants drift.** Three hand-maintained schema files can
  diverge (a column added to SQLite but not PG/MySQL), silently weakening
  conformance. Mitigation: a completeness check asserting the three variants declare
  identical logical column sets; variants live in shared `/conformance` so one
  source feeds all three languages.
- **Identifier-case interplay.** PG folds unquoted identifiers to lowercase and is
  case-sensitive when quoted; MySQL table-name case depends on
  `lower_case_table_names`. A mis-set container or a mixed-case schema author breaks
  case 12 or the reserved-word case differently per backend. Mitigation: always-
  quote + always-lowercase (already in the seam), pin `lower_case_table_names=1` at
  MySQL container init, and create the case-12 `userName` column quoted-mixed-case in
  the PG/MySQL variants so the §7 fold test is exercised identically.
- **Decimal/boolean read-back representation on real DBs.** PG `numeric` and MySQL
  DECIMAL scan as types (text/`[]byte`/driver-decimal) that differ from SQLite's
  affinity types; an unhandled type silently breaks case 13. Mitigation: per-backend
  driver-probe tests; reuse the engine's §6 comparator (no second comparator); keep
  booleans out of the corpus.
- **Container-based test flakiness + CI cost.** Pulling/booting Postgres + MySQL
  containers is slow and can flake (port races, slow image pulls, resource limits on
  CI). Mitigation: pin image tags, reuse one container per run (not per case), gate
  the suite behind an opt-in profile so the fast SQLite loop is the default, run the
  container suite in CI/nightly, and isolate cases via fresh schema/database (not
  container restart).
- **Three-codebase coordination.** Delivering across Java/Go/Rust risks the dialects
  diverging on DDL/quoting spelling. Mitigation: this spec's DDL/quoting/paramstyle
  tables are the single source of truth; the shared corpus variants force identical
  schema; the same 18 cases certify identical behavior. The per-language split keeps
  each deliverable reviewable while the shared corpus keeps them aligned.
- **MySQL `TIMESTAMP` implicit `ON UPDATE`.** A bare `TIMESTAMP` column can auto-
  update on row change depending on server config, churning `applied_at`. Mitigation:
  use `DATETIME` for `sprout_history.applied_at`; `applied_at` is never asserted by
  conformance regardless, but document the choice to avoid surprise.

## Validation

- **Per-language conformance on real DBs.** Each child runs the 18-case corpus
  against a real Postgres container AND a real MySQL container; confirm 18/18 green
  on first + second apply, matching the SQLite result. This is the primary gate.
- **Paramstyle unit tests.** Go: assert `PostgresDialect.Placeholder(i)` == `$i`
  and that a built INSERT binds `$1..$N` to the i-th args; assert MySQL/SQLite
  return `?`. Java: assert both PG and MySQL return `?`. Rust: assert
  `placeholder` matches `sqlx`'s backend token.
- **DDL execution tests.** Run each dialect's `metadataDdl()` against its real DB
  twice; confirm idempotent creation and that `sprout_history.id` auto-increments
  (PG identity, MySQL auto-increment).
- **Quoting tests.** Assert PG `quote` uses `"`/`""` and MySQL `quote` uses
  `` ` ``/`` `` ``; assert always-quote (no reserved-word list) on both.
- **Driver-probe tests.** Per backend per language: scan a known `1300.00`
  `DECIMAL(10,2)`, assert the concrete type, confirm the §6 comparator equates it
  to YAML `1300`.
- **Identifier-case test.** Case 12 (`userName`) converges to SKIPPED on second
  apply against both PG and MySQL (with the mixed-case column in the variants);
  the reserved-word case (15) inserts successfully into `"order"`/`` `order` ``.
- **Schema-variant completeness.** Assert `schema.postgres.sql` and
  `schema.mysql.sql` declare the same logical columns as `schema.sql`.
- **CI gating check.** Confirm the container suite is opt-in (profile/tag/feature)
  and the default `test` target still runs only the fast SQLite suite.
- **EARS/lint.** `hero spec lint dialect-pg-mysql` and each child slug to confirm
  acceptance criteria classify cleanly.

## Kickoff

Adds Postgres + MySQL dialects to all three Sprout engines (Java, Go, Rust) behind
the dialect seam, realizes the full paramstyle model (`$N`/`?`), and runs the same
18 conformance cases against real Postgres and MySQL in containers. Delivered as
three per-language children.

**Status:** planning — design complete; no code yet. Blocked on `go-lib`,
`rust-lib`, and `java-conformance-wiring` (each language's base lib + the final
seam). The paramstyle cross-spec finding is resolved in this spec.

**Pick up at:** split into `java-pg-mysql`, `go-pg-mysql`, `rust-pg-mysql` via
`/split dialect-pg-mysql`, then deliver **Java first** (Testcontainers deps
already present, PG dialect retained from `java-conformance-wiring`): implement
`MySqlDialect` + formalized `PostgresDialect`, add the `schema.postgres.sql` /
`schema.mysql.sql` corpus variants + `RUNNER.md` selection, and certify 18/18 on
real PG + MySQL. Go and Rust children follow in parallel.

→ `.hero/planning/initiatives/sprout-tier1/dialect-pg-mysql.md`

**Files:** `.hero/planning/initiatives/sprout-foundation/dialect-seam.md` (seam
surface + `paramStyle`), `.hero/planning/initiatives/sprout-foundation/java-conformance-wiring.md`
(retained PG dialect), `.hero/planning/initiatives/sprout-foundation/conformance-suite.md`
(`RUNNER.md` + `schema.sql` to vary), `.hero/planning/initiatives/sprout-tier1/go-lib.md`
+ `rust-lib.md` (the paramstyle coordination flags this resolves)
**Skip:** changing the seam interface (PG/MySQL are additive — escalate to
`dialect-seam` if a 5th op is needed); designing NAMED paramstyle (owned by the
Python/.NET Tier-2 ports); a `jsonb`/`JSON` `record_key` column (opaque text,
byte-compared); boolean columns in the shared corpus (language-local unit tests).

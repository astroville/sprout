---
title: "Ruby port — design-only spec"
slug: ruby-lib-spec
type: feature
status: done
size: large
parent: sprout-tier2
depends-on: [spec-format-doc, seed-json-schema, conformance-suite]
tags: [ruby, design-only, port-spec, rubygem, activerecord]
---
# Ruby port — design-only spec

> **DESIGN-ONLY.** This spec designs the Ruby port of Sprout. It produces **no
> implementation** — the deliverable is a spec a later `/design`/`/deliver`
> pass executes. Delivery is **deferred (Tier 2)**. Every behavioral value
> below traces to `/spec/format.md` (designed in `spec-format-doc`), the
> conformance corpus (`conformance-suite`), the dialect seam (`dialect-seam`),
> or the Java Behavior Catalog. No new semantics are invented here.

## Summary

`sprout` (Ruby) is a RubyGem that applies declarative YAML seed files to a
relational database **idempotently**, with change-tracking, checksum-based
file skipping, and `dependsOn` ordering — the same seed files, with the same
corrected apply semantics, that the Java/Go/Rust/TS engines run. It is a native
re-implementation of `/spec/format.md`, not a binding over another engine.

The Ruby surface mirrors Java's caller-owns-the-connection contract: the host
app passes **its own database connection** to `Sprout.apply(connection)` and the
engine runs at boot/startup, inside the app's own transaction scope where the
app wants that. The core is **driver-agnostic** over the raw Ruby DB driver gems
(`sqlite3`, `pg`, `mysql2`); a thin, **optional ActiveRecord adapter** lets a
Rails app pass its existing AR connection so the seeding shares the app's
transaction and connection pool.

The hard part of a Ruby port is **numeric value-equality** (`format.md` §6):
Ruby's YAML parser (Psych) types `1300` as `Integer` and `1300.00` as `Float`,
while the DB driver returns a `DECIMAL` column as a `BigDecimal` or a `String`
depending on driver. The engine MUST canonicalize both sides through
`BigDecimal` value-comparison so `1300 == 1300.00 == 1.3e3`, and MUST NEVER lean
on `Float#==`. That single decision is the spine of the port.

## Positioning vs Rails `seeds.rb` and fixtures

Rails already ships **two** seeding mechanisms. Sprout-Ruby does **not** replace
either; it occupies a different niche. State this explicitly so the port is not
read as "another `seeds.rb`."

| | Rails `db/seeds.rb` | Rails fixtures | **Sprout-Ruby** |
|---|---|---|---|
| **Form** | imperative Ruby | YAML, test-only | declarative YAML, production-grade |
| **Idempotent** | no (re-running re-inserts / dups unless you hand-code `find_or_create_by`) | n/a (wipes & reloads tables) | **yes** — upsert/create/delete with change detection |
| **Re-run safety** | manual | destructive (truncates) | **checksum-skip** + safe re-apply |
| **Change tracking** | none | none | **`sprout_history`** row per applied entry |
| **Ordering** | source order only | none | **`dependsOn` topo-sort** across files |
| **FK wiring** | manual lookups | label references (test fixtures only) | **declarative FK directives** (`category: {code: electronics}` → `category_id`) |
| **Cross-language** | Ruby-only | Ruby-only | **same seed files run by Java/Go/Rust/TS** |
| **Coupling** | Rails-only | Rails-only | works with **raw `pg`/`mysql2`/`sqlite3`**, AR optional |

**Sprout-Ruby's differentiated value, stated plainly:**

1. **Idempotent, declarative seeds.** `seeds.rb` is imperative and not
   re-run-safe by default; Sprout entries are `upsert`/`create`/`delete` with
   per-field change detection, so re-applying a seed file is a no-op when nothing
   changed (`format.md` §5/§6).
2. **Change-tracking + checksum-skip.** Every non-SKIPPED entry writes a
   `sprout_history` row; unchanged files are skipped entirely via an MD5
   checksum (`format.md` §11/§12). `seeds.rb` offers neither.
3. **`dependsOn` ordering.** Cross-file dependency ordering via a topological
   sort (`format.md` §13) — `seeds.rb` only has source order within one file.
4. **Cross-language consistency.** The same YAML seed files, the same checksums,
   and the same `record_key` history rows are produced by the Java, Go, Rust, and
   TS engines. A polyglot shop (Rails web tier + Go/Java services) seeds shared
   reference data from **one** corpus. This is the value `seeds.rb` structurally
   cannot provide.

It is the **portable, idempotent, tracked** alternative to `seeds.rb` — not a
competitor to it. A Rails team can keep `seeds.rb` for app-specific bootstrap
and use Sprout for the reference/lookup data shared across services.

## Goals

- Specify a Ruby gem (`sprout`) that conforms to `/spec/format.md` and passes
  the `/conformance` corpus, runnable from a Rails or non-Rails Ruby app.
- Pin the **API shape**: a `Sprout.apply(connection)` entry point mirroring
  Java's caller-owns-the-connection contract, with the engine running at
  app boot.
- Decide the **connection abstraction**: driver-agnostic core over raw drivers
  with an **optional** ActiveRecord adapter (recommended below).
- Specify **numeric value-equality** in Ruby's type system via `BigDecimal`,
  spelling out Integer/Float/BigDecimal/String/nil handling so the §6 rule holds
  regardless of how Psych types a scalar or how a driver types a column.
- Specify the four corrected behaviors as they manifest in Ruby (case-folding,
  value-equality, `record_key` canonical JSON, LF-normalized checksum) plus
  partial-update and FK resolution.
- Pin **YAML parsing** (Psych / `YAML.safe_load`) and **optional JSON-Schema
  pre-validation** against `/spec/seed-file.schema.json`.
- Pin **packaging**: gemspec, supported Ruby versions, minimal hard deps,
  `activerecord` as a soft/optional dependency.
- Specify the **conformance runner** the Ruby test harness uses to consume
  `/conformance` (in-memory SQLite, apply, diff `expected.yaml`, second-apply
  idempotency).

Non-goals are under **Boundaries**.

## API design — driver-agnostic core + optional ActiveRecord adapter

### The shape (mirrors Java `apply(connection)`)

The host app owns the connection; Sprout borrows it. The top-level surface:

```ruby
require "sprout"

# Driver-agnostic: pass a raw driver connection.
db = SQLite3::Database.new("app.db")          # or PG.connect(...), Mysql2::Client.new(...)
Sprout.apply(db, base_path: "db/seed/")

# Returns a Sprout::Result — the per-file/per-entry outcomes, mirroring
# Java's List<FileResult>. Callers can inspect it or ignore it.
```

`Sprout.apply` MUST mirror Java's contract:

- **Caller owns the connection lifecycle.** Sprout does not open, close, or
  configure the connection beyond what apply-semantics require (begin/commit/
  rollback per file, §10). It restores the connection's autocommit/transaction
  mode afterward — see "Transaction sharing" below.
- **Runs at app boot/startup.** The intended call site is a Rails initializer,
  a Rack `config.ru`, a Sinatra boot hook, or a plain script's `main`. Sprout is
  a library called by the app, never a daemon or CLI-first tool (a thin
  `sprout` CLI MAY wrap it later — out of scope here).
- **`base_path`** defaults to `db/seed/` (with trailing separator) per
  `format.md` §13; a `seeds.list` manifest under it drives discovery.

Recommended secondary entry points (all delegate to the same core):

```ruby
Sprout.apply(conn, base_path:, history: true)   # default: checksum-skip on
Sprout.force_apply(conn, base_path:)            # bypass checksum, re-run all entries
                                                # (the conformance "second_apply: entries" path)
```

### The connection abstraction — DECISION

**Recommended: a driver-agnostic core defined by a tiny internal `Connection`
port, with an optional ActiveRecord adapter.** This is the Ruby analogue of
Java's JDBC `Connection` being the only DB type the engine knows.

The engine talks to exactly one narrow internal interface — call it
`Sprout::DB::Adapter` — with the operations the apply path needs:

```text
Sprout::DB::Adapter  (internal port; the engine depends only on this)
  exec(sql, binds) -> rows            # parameterized query; rows are Array<Hash{col=>value}>
  exec_update(sql, binds) -> Integer  # INSERT/UPDATE/DELETE; affected-row count
  begin! / commit! / rollback!        # per-file transaction (§10)
  autocommit? / autocommit=(bool)     # capture + restore caller mode (§10)
  dialect -> Sprout::Dialect          # the dialect seam (quote/placeholder/metadata_ddl/name)
```

Sprout ships **two** adapter families behind this port:

1. **Raw-driver adapters** (the core, no Rails):
   - `Sprout::DB::SQLite3Adapter` over the `sqlite3` gem.
   - `Sprout::DB::PGAdapter` over the `pg` gem.
   - `Sprout::DB::Mysql2Adapter` over the `mysql2` gem.

   `Sprout.apply(conn)` **auto-detects** the adapter from the connection's class
   (`SQLite3::Database`, `PG::Connection`, `Mysql2::Client`) and selects the
   matching dialect (`name() => "sqlite"/"postgres"/"mysql"`). An explicit
   `adapter:` / `dialect:` keyword overrides detection.

2. **An optional ActiveRecord adapter** (`Sprout::DB::ActiveRecordAdapter`),
   loaded only when `activerecord` is present:
   - Accepts an `ActiveRecord::ConnectionAdapters::AbstractAdapter` (i.e. what
     `ActiveRecord::Base.connection` returns), **or** is constructed with no
     argument and grabs `ActiveRecord::Base.connection` itself.
   - Issues SQL via `connection.exec_query` / `connection.exec_insert` /
     `connection.exec_delete` (the AR low-level API that takes binds), so it
     shares the **app's connection pool** and can run **inside an open AR
     transaction** the app started.
   - Derives the dialect from `connection.adapter_name` (`"SQLite"`,
     `"PostgreSQL"`, `"Mysql2"`/`"Trilogy"`).

So a Rails app calls:

```ruby
# In a Rails initializer or a rake task:
Sprout.apply(ActiveRecord::Base.connection)        # AR adapter chosen automatically
# or, sharing an explicit app transaction:
ActiveRecord::Base.transaction do
  Sprout.apply(ActiveRecord::Base.connection)
end
```

**Why this split (rationale).** A pure-AR design would exclude every non-Rails
Ruby app (Sinatra, Hanami, plain scripts, Sequel users) and would couple a
data-seeding library to a web framework — the opposite of Sprout's
cross-language, portable positioning. A pure-raw-driver design would force Rails
apps to reach around their own connection pool and open a second connection,
breaking transaction sharing and risking pool exhaustion. The driver-agnostic
core keeps the engine framework-free and conformance-testable against bare
`sqlite3`; the optional AR adapter is a **soft dependency** that lights up only
when AR is loaded, giving Rails apps first-class connection/transaction sharing
without making AR a hard dependency. This is the same boundary `dialect-seam`
draws: the engine knows *which logical operations exist*; the adapter/dialect
knows *how to spell them for this driver*.

### Tie to the dialect seam's `placeholder()`

Placeholder syntax differs by driver and is a **dialect-seam concern**
(`dialect-seam` §3), not an engine concern. The Ruby engine MUST build
parameterized SQL using `dialect.placeholder(i)` rather than hardcoding a token:

- **`sqlite3`** binds positional `?` → `placeholder(i) => "?"`.
- **`mysql2`** binds positional `?` → `placeholder(i) => "?"`.
- **`pg`** (raw `pg` gem) binds numbered `$1, $2, …` → `placeholder(i) => "$#{i}"`.
- **ActiveRecord** normalizes binds across its sub-adapters; the AR adapter
  supplies `ActiveRecord::Relation::QueryAttribute` binds and uses the
  placeholder form AR expects for the underlying connection. The dialect's
  `placeholder` still drives SQL assembly; the AR adapter maps Sprout binds to
  AR bind objects.

This is exactly why `dialect-seam` exposes `placeholder(index)` as additive: the
SQLite and MySQL Ruby dialects return `"?"`, the Postgres Ruby dialect returns
`"$#{i}"`, and the engine's DML-assembly walks parameters in order calling
`placeholder(i)` — never a literal `?`. **Quoting** (`dialect.quote`) and
**metadata DDL** (`dialect.metadata_ddl`) come from the same seam.

## Numeric value-equality in Ruby's type system (`format.md` §6)

This is the port's central hazard. `format.md` §6 mandates **value-based**
numeric equality (`1300 == 1300.00 == 1.3e3`), correcting Java's scale-sensitive
`BigDecimal.equals`. In Ruby the danger is the inverse of Java's: Ruby makes it
*easy* to over-compare with `Float#==` (lossy) and *easy* to get false
inequalities between `Integer`, `Float`, `BigDecimal`, and driver-returned
`String` decimals.

### Canonicalization mechanism (normative for the port)

The engine MUST implement a single comparator `value_equal?(old, new)` used by
change detection, applied to the `(stored, resolved)` pair for each field. The
mechanism: **canonicalize any numeric to `BigDecimal` and compare with
`BigDecimal#==` / `<=>` (value equality), never `Float#==`.**

Precise rules, mapping `format.md` §6 onto Ruby types:

1. **Both `nil`** → equal (no change). (Ruby `nil == nil` → handled explicitly.)
2. **Exactly one `nil`** → change.
3. **Both numeric** → equal iff `to_big_decimal(old) == to_big_decimal(new)`,
   where `to_big_decimal` maps:
   - `Integer` → `BigDecimal(int.to_s)` (exact).
   - `BigDecimal` → itself.
   - `Float` → `BigDecimal(float.to_s)` (use `Float#to_s`, **not**
     `BigDecimal(float, precision)` and **not** the float bit pattern — `1.3.to_s`
     is `"1.3"`, giving the human-meant value, not `1.3000000000000000444…`).
     Rationale: YAML `1300.00` parses to the `Float` `1300.0`; `1300.0.to_s` is
     `"1300.0"`; `BigDecimal("1300.0") == BigDecimal("1300")` is **true** by
     value. Scientific notation `1.3e3` parses to `Float 1300.0` → same path.
   - **Numeric `String` from a driver** (e.g. `pg`/`sqlite3` returning a
     `DECIMAL` column as `"1300.00"`): treated as numeric **only on the stored
     side** when the column is known-numeric — convert via `BigDecimal(str)`.
     A YAML-side `String` is **not** coerced (rule 4). The asymmetry is
     deliberate: a driver's textual decimal is a numeric value in string
     clothing; a YAML string is a string. See "driver decimal representation"
     below.
   - `Rational` (rare; not produced by Psych for seed scalars) → `BigDecimal`
     via `Rational#to_d`. Documented but not a load-bearing path.
4. **Numeric vs non-numeric-string** → **not equal** (never coerce across the
   YAML type boundary; a YAML `"1300"` string never equals a numeric column).
5. **String vs String** → exact `String#==`.
6. **Other scalars** (`true`/`false`, etc.) → `==` by value.

The engine MUST NOT call `Float#==` anywhere in change detection. `BigDecimal`
is in the Ruby stdlib (`require "bigdecimal"`); no third-party dep.

### Driver decimal representation (the §6 `[LIB-JDBC]` analogue for Ruby)

How a `DECIMAL`/`NUMERIC` column comes back varies by driver — the Ruby
equivalent of the catalog's `[LIB-JDBC]` seam, pulled to the engine boundary:

- **`pg`** returns `NUMERIC` as a Ruby `String` (e.g. `"1300.00"`) unless type
  mapping is configured; with `PG::BasicTypeMapForResults`, as `BigDecimal`.
- **`sqlite3`** has NUMERIC affinity: a `DECIMAL(10,2)` literal `1300.00` may
  come back as `Float 1300.0` or `Integer 1300` depending on the stored value
  (SQLite stores the narrowest type). The conformance corpus (`conformance-suite`
  Risks) pins this; the comparator's "both numeric → BigDecimal" path absorbs it.
- **`mysql2`** returns `DECIMAL` as `BigDecimal` by default.
- **ActiveRecord** casts `:decimal` columns to `BigDecimal` via its type system.

The comparator's job is to make all of these compare equal to the YAML value by
**numeric value**. The engine MUST therefore treat a stored numeric-looking
`String` from a known-numeric column as a `BigDecimal`, and MUST route every
numeric through `BigDecimal` before comparing. This guarantees the §6 rule holds
"regardless of how the DB driver types the column."

### Worked example

Seed `price: 1300` (YAML → Ruby `Integer 1300`) against a stored
`DECIMAL(10,2)` value the driver returns as `BigDecimal("1300.00")` (mysql2/AR)
or `"1300.00"` (pg) or `Float 1300.0` (sqlite3):

- `to_big_decimal(Integer 1300)` → `BigDecimal("1300")`
- `to_big_decimal(stored)` → `BigDecimal("1300.00")` / `BigDecimal("1300.00")` /
  `BigDecimal("1300.0")` — all `== BigDecimal("1300")` by value.
- → **no change → SKIPPED.** (Java today: spurious UPDATE; corrected Ruby: SKIP.)

## Corrected behaviors and other apply mechanics in Ruby

### Case-folding (`format.md` §7, fix #1)

Lowercase **both** sides. The engine builds the existing-row hash with
**lowercased** column keys (`row.transform_keys { |k| k.downcase }`) and
lowercases each resolved-data key — **including** synthesized `<field>_id` keys
from FK resolution — before lookup and before emitting into change detection. So
a YAML field `userName` folds to match a `username` (or `"userName"`) column and
converges to SKIPPED on re-run. Use `String#downcase` (ASCII-fold matches the
spec's intent; identifiers are ASCII). The lowercased name is also what gets
written into SQL, quoted per §14.

### Partial-update vs insert (`format.md` §9)

- **INSERT** writes the full resolved data set (key fields + scalars +
  synthesized `<field>_id`) in **declaration/document order**. Ruby Hash
  preserves insertion order, so iterating the resolved-data Hash yields document
  order directly — no separate ordering structure needed.
- **UPDATE** sets **only changed fields** (from the change-detection diff), never
  nulls an omitted column, never includes unchanged fields.
- **WHERE** uses identity columns (key for upsert/create, `match` for delete) in
  declaration order.

### FK resolution (`format.md` §8)

A top-level `data` field whose value is a **Hash** is an FK directive: lookup
table = field name, criteria = the inner Hash (all pairs AND-ed, **scalars
only** — a non-scalar criterion is a hard failure → entry FAILED), output column
= `<field>_id`, value = the referenced row's `id` column (after case-folding).
Missing referenced row → hard failure → entry FAILED → file rollback. FK
resolution applies to top-level `data` only (no recursion). The `id` PK name is
the mandated default (configurable later, kept per latent #6). In Ruby,
"value is a Hash" is the test (`value.is_a?(Hash)`); a `match`/`data` scalar is
anything not a `Hash`/`Array`.

### Checksum on LF-normalized bytes (`format.md` §12, fix #5)

The checksum is **MD5 over the seed file's bytes with line endings normalized to
LF**, computed on the **normalized byte stream before YAML parsing**, rendered
lowercase hex (32 chars). Ruby implementation, normatively:

```ruby
raw   = File.binread(path)                 # bytes, NOT File.read (which may transcode)
norm  = raw.gsub(/\r\n?/, "\n")            # CRLF and lone CR -> LF
digest = Digest::MD5.hexdigest(norm)       # lowercase hex, stdlib `digest`
```

MUSTs for the port:

- Read **raw bytes** with `File.binread` (or open with `"rb"`); do **not** use
  `File.read` with a default external encoding that could transcode, and do
  **not** hash the parsed-then-reserialized YAML. Comments, key order, and
  whitespace (other than line-ending style) still affect the digest.
- Normalize `\r\n` and lone `\r` to `\n` **before** hashing (the easiest Ruby
  mistake here is hashing `File.read` output, which on most platforms is already
  LF but is not guaranteed and is not byte-faithful for the digest contract).
- Applied-state keyed on the file **name** (extension stripped via
  `name.sub(/\.ya?ml\z/, "")`); compare stored vs current by string equality;
  equal → skip the file, different/absent → run all entries. `Digest::MD5` is
  stdlib (`require "digest"`).

### `record_key` canonical JSON (`format.md` §11, fix #3)

The history `record_key` MUST be **canonical JSON** with keys in
**declaration order** (the key/match column order, == WHERE-clause order), no
insignificant whitespace. Ruby implementation:

```ruby
# identity is a Hash built in declaration order; Ruby Hash preserves insertion order
record_key = JSON.generate(identity)
# => {"code":"electronics"}  /  {"tenant_id":"acme","code":"electronics"}
```

MUSTs:

- Build the identity Hash in **declaration order** (iterate the key list, insert
  each into a fresh Hash) so Ruby's insertion-order preservation yields the
  WHERE-clause order. Do **not** sort keys.
- Use `JSON.generate` (alias `JSON.dump` / `to_json`) from the stdlib `json`
  library — it emits `{"code":"electronics"}` with no spaces, double-quoted keys
  and string values, JSON-numeric form for numbers. This is the cross-language
  identity string; it MUST byte-match what Java/Go/Rust/TS emit. (Note: `JSON`
  is stdlib; no dep.)
- Numeric identity values serialize in JSON numeric form (`{"id":1}`), string
  values double-quoted with JSON escaping.

### Transaction & rollback (`format.md` §10)

Each file runs in a single transaction: capture the caller's autocommit/txn
mode, `begin!`, process entries in document order, on the first FAILED entry
`rollback!` the whole file (stop remaining entries, `success=false`, do **not**
update the checksum), otherwise write a `sprout_history` row for each
non-SKIPPED entry **inside** the transaction, then update the checksum inside the
transaction and `commit!`. Restore the caller's autocommit mode in an `ensure`.
**Transaction sharing with Rails** is called out under Risks.

## YAML parsing and JSON-Schema pre-validation

### YAML (Psych / `YAML.safe_load`)

- Parse with the stdlib `psych` library via **`YAML.safe_load`** (not the
  unsafe `YAML.load` / `Psych.unsafe_load`), since seed files are project-owned
  but may live in untrusted CI inputs; `safe_load` rejects arbitrary Ruby object
  deserialization. Permit only the scalar/array/hash types the format uses
  (`permitted_classes: [Date, Time]` only if the format admits date scalars —
  the current format does not, so the default safe set suffices). Use
  `aliases: false` unless the format needs YAML anchors (it does not).
- **How Psych types numbers** (the Ruby `[LIB-YAML]` seam): YAML `1300` →
  `Integer`; `1300.00` and `1.3e3` → `Float`; large integers → `Integer`
  (arbitrary precision, no `Long`/`BigInteger` split like Java); quoted
  `"1300"` → `String`. Psych does **not** produce `BigDecimal` for plain decimal
  scalars — they come through as `Float`. This is precisely why the §6
  comparator routes `Float` through `BigDecimal(float.to_s)`: the engine, not
  the parser, owns numeric canonicalization.
- Top-level structure per `format.md` §3: `dependsOn` (optional array of
  strings), `seed` (required map of table → array of entries). Unknown top-level
  keys are **ignored** (§3 decision). Ruby Hash from Psych preserves YAML mapping
  order, so table order and entry order are document order (§13) for free.

### JSON-Schema pre-validation (optional)

- Sprout-Ruby MAY pre-validate each parsed seed file against
  `/spec/seed-file.schema.json` (the artifact of `seed-json-schema`) using the
  **`json_schemer`** gem. This is an **optional** dependency and an **opt-in**
  feature (`Sprout.apply(conn, validate: true)`), off by default so the gem has
  no hard schema dep.
- When enabled and `json_schemer` is present, a schema violation is a load-time
  hard error (consistent with `format.md`'s load-time hard-error class) reported
  with the offending file and JSON-pointer path, before any apply runs. When
  `validate: true` but `json_schemer` is absent, raise a clear
  `Sprout::MissingDependencyError` directing the user to add the gem — do not
  silently skip validation.
- Schema validation is **structural** only; it does not replace the engine's
  semantic hard errors (bad `key` type, unknown action, etc.), which remain
  enforced in the loader.

## Packaging

- **Gem name:** `sprout`. (If taken on RubyGems at delivery time, fall back to
  `sprout-seed` / `sprout-db`; the delivery pass picks the available name — flag,
  don't block.)
- **Gemspec surface:**
  - **Hard runtime deps: none beyond stdlib.** `bigdecimal`, `digest`, `json`,
    `psych`/`yaml`, `set` are all Ruby stdlib (note: `bigdecimal` became a
    bundled gem rather than default in Ruby 3.4 — declare it as an explicit
    runtime dependency `spec.add_dependency "bigdecimal"` to be safe across
    3.x). The driver gems (`sqlite3`, `pg`, `mysql2`) are **not** hard deps — the
    host app brings whichever driver it uses; Sprout adapters load lazily and
    raise a clear error if the matching driver gem is missing.
  - **Optional/soft deps:** `activerecord` (for the AR adapter) and
    `json_schemer` (for schema validation) are **not** runtime dependencies.
    They are required lazily inside their respective adapters/feature paths
    (`require "active_record"` guarded by `defined?` / rescue `LoadError`), and
    declared as `add_development_dependency` so the test matrix exercises them.
    Document them as "soft dependencies — install if you want the AR adapter /
    schema validation."
  - **Dev deps:** `rspec` (or `minitest` — see conformance), `sqlite3` (for the
    conformance runner's in-memory DB), `activerecord`, `json_schemer`,
    `rubocop`, `standard`.
- **Supported Ruby versions:** target **Ruby 3.1+** (3.1, 3.2, 3.3, 3.4) —
  covers the actively-maintained line at delivery time, gives `Hash` ordering
  guarantees (always true in MRI), pattern matching if useful, and modern
  `BigDecimal`. State `required_ruby_version = ">= 3.1"`. Test matrix runs each
  minor in CI.
- **Layout:** conventional gem layout — `lib/sprout.rb` (top-level
  `Sprout.apply`/`force_apply`), `lib/sprout/loader.rb`, `lib/sprout/executor.rb`,
  `lib/sprout/db/*.rb` (adapters), `lib/sprout/dialect/*.rb` (seam impls),
  `lib/sprout/version.rb`, `sprout.gemspec`. Zeitwerk-style autoloading optional;
  explicit `require`s are fine and keep the no-Rails path dependency-free.

## Conformance-runner plan

The Ruby harness consumes the shared `/conformance` corpus (`conformance-suite`)
and certifies the gem. It is a thin runner implementing the `RUNNER.md` contract,
living in the gem's test suite (not in `/conformance`, which is language-neutral
data).

- **Test framework:** **RSpec** (idiomatic for gems; Minitest is an acceptable
  alternative — the runner logic is framework-agnostic and the choice is the
  delivery pass's, but the spec recommends RSpec). The runner generates one
  example per case directory so each case is an independently-reported
  pass/fail.
- **Per case, the Ruby runner MUST** (per `RUNNER.md`):
  1. **Fresh DB.** Open a brand-new **in-memory SQLite** via the `sqlite3` gem
     (`SQLite3::Database.new(":memory:")`); execute `/conformance/schema.sql`
     verbatim via `execute_batch`. Do **not** create the metadata tables — the
     engine does (assert it did).
  2. **Preload.** If `expected.yaml` has a `preload:` block, INSERT those rows
     directly (bypassing Sprout) so the case can exercise update/skip/delete-of-
     existing paths.
  3. **First apply.** Drive `Sprout.apply` against the SQLite connection using
     the case's `seeds.list`; capture the returned per-entry outcomes in order.
  4. **Diff the four surfaces** against `expected.yaml`: ordered outcomes;
     target-table rows (order-independent, `$auto`/omitted-column rules);
     `sprout_checksum` (`$present`/`$absent`/exact); `sprout_history`
     (order-independent, **canonical-JSON `record_key`**, lowercased `action`).
     Decimals compared **by numeric value** via the same `BigDecimal` comparator
     the engine uses (so the manifest comparator and §6 comparator agree);
     `null` compared explicitly; `applied_at`/`id` never asserted.
  5. **Second apply (idempotency).** Apply the same `seeds.list` again without
     touching the DB. Default expectation: every **file** is checksum-skipped
     (no entry results, no new history, no row churn). For cases flagged
     `second_apply: entries`, call `Sprout.force_apply` and assert every **entry**
     reports SKIPPED.
  6. **Report** per-case PASS/FAIL plus an overall summary; the gem "passes the
     corpus" iff every case passes both applies.
- **Bug-catcher cases (12/13/14)** — case-folding `userName` → SKIPPED on second
  apply, decimal `1300` vs `1300.00` → SKIPPED, `record_key` ==
  `{"code":"electronics"}` — MUST pass for the Ruby gem (it implements the
  corrected behavior natively; there is no "unpatched Ruby" stage).
- **LF determinism.** The runner reads fixtures with `File.binread`; combined
  with `/conformance/.gitattributes` (`eol=lf`), checksums are platform-stable.
  A CI step asserting fixtures are LF is inherited from the corpus.

## Acceptance Criteria

- THE SYSTEM SHALL produce a **design spec only** — no Ruby implementation — that
  a later `/deliver` pass can execute without re-deciding design questions.
- THE SYSTEM SHALL specify a `Sprout.apply(connection)` entry point that mirrors
  Java's caller-owns-the-connection contract, accepts the host app's own DB
  connection, runs at app boot, and restores the caller's autocommit/transaction
  mode afterward.
- THE SYSTEM SHALL specify a **driver-agnostic core** over the raw `sqlite3`,
  `pg`, and `mysql2` gems with adapter auto-detection from the connection class,
  AND an **optional ActiveRecord adapter** that accepts an AR connection (or uses
  `ActiveRecord::Base.connection`) so Rails apps share the app's connection pool
  and transaction.
- THE SYSTEM SHALL keep `activerecord` and `json_schemer` as **soft/optional
  dependencies** (lazily required, not gemspec runtime deps), and declare
  `bigdecimal` as an explicit runtime dependency for Ruby 3.4+ compatibility.
- THE SYSTEM SHALL build parameterized SQL via the dialect seam's
  `placeholder(index)` (`?` for sqlite3/mysql2, `$N` for raw pg) and never
  hardcode a placeholder token.
- THE SYSTEM SHALL define numeric change-detection equality via `BigDecimal`
  value comparison such that YAML `1300` (Integer), `1300.00` (Float), and
  `1.3e3` compare equal to a stored decimal, and SHALL NOT use `Float#==` in
  change detection.
- THE SYSTEM SHALL spell out the `nil`/`Integer`/`Float`/`BigDecimal`/numeric-
  `String`/`String` comparison rules of `format.md` §6 in Ruby types, including
  the `Float#to_s`-via-`BigDecimal` canonicalization and the asymmetric handling
  of driver-returned numeric strings vs YAML strings.
- WHEN an upsert re-applies a field named `userName` (mixed case) THE SYSTEM
  SHALL fold both sides to lowercase and converge to SKIPPED, not a spurious
  UPDATE (case-folding fix #1).
- THE SYSTEM SHALL compute the checksum as `Digest::MD5.hexdigest` over
  LF-normalized **raw file bytes** (`File.binread` + `gsub(/\r\n?/, "\n")`),
  before YAML parsing, rendered lowercase hex — and SHALL NOT hash parsed or
  re-serialized YAML.
- THE SYSTEM SHALL serialize `record_key` as canonical JSON via `JSON.generate`
  over a declaration-order identity Hash (relying on Ruby Hash insertion-order
  preservation), producing `{"code":"electronics"}` and composite
  `{"tenant_id":"acme","code":"electronics"}` byte-identical to the other
  engines, and SHALL NOT sort keys.
- THE SYSTEM SHALL parse seed files with `YAML.safe_load` (Psych), document how
  Psych types numbers, ignore unknown top-level keys, and preserve document
  order from Psych's ordered Hash.
- WHERE schema pre-validation IS ENABLED THE SYSTEM SHALL validate each parsed
  seed file against `/spec/seed-file.schema.json` using `json_schemer`, raise a
  clear missing-dependency error if the gem is absent, and treat a violation as a
  load-time hard error.
- THE SYSTEM SHALL specify packaging: gem name, `required_ruby_version >= 3.1`,
  minimal stdlib-only hard deps plus the driver/AR/schema soft-dep policy, and a
  conventional gem layout.
- THE SYSTEM SHALL specify a conformance runner (RSpec recommended) that, per
  case, loads in-memory SQLite via the `sqlite3` gem + `schema.sql`, optionally
  preloads, applies, diffs the four `expected.yaml` surfaces using the engine's
  own `BigDecimal` comparator, then second-applies asserting checksum-level
  idempotency (or entry-level SKIPPED under `force_apply`).
- THE SYSTEM SHALL articulate Sprout-Ruby's value relative to Rails `seeds.rb`
  and fixtures as idempotent declarative seeds + change-tracking + checksum-skip +
  `dependsOn` ordering + cross-language consistency — not a replacement for
  `seeds.rb`.

## Boundaries

- **Not** writing any Ruby implementation, gemspec, or test code — this is a
  design-only spec; delivery is deferred (Tier 2).
- **Not** authoring `/spec/format.md` (`spec-format-doc`), the JSON-Schema
  (`seed-json-schema`), the dialect seam contract (`dialect-seam`), or the
  `/conformance` corpus (`conformance-suite`) — this spec consumes them.
- **Not** building a Rails generator, Railtie, rake tasks, or a `sprout` CLI —
  those are speculative extras a later spec can add; the entry point is the
  library call `Sprout.apply`.
- **Not** implementing Postgres/MySQL dialects' full behavior here — the port
  targets SQLite for conformance (per `conformance-suite`); pg/mysql adapters are
  specified at the interface level (placeholder/quote/DDL via the seam) but their
  full conformance is downstream (mirrors `dialect-pg-mysql`).
- **Not** adding FK PK-name configurability now — `id` is the mandated default
  (kept, latent #6), documented as a later option.
- **Not** introducing new format features (no new actions, entry fields, or
  semantics) beyond `format.md`.
- **Not** choosing Minitest-over-RSpec as a hard constraint — RSpec is
  recommended; the delivery pass MAY use Minitest if it keeps the runner contract
  identical.

## Risks

- **ActiveRecord-coupling scope creep.** The biggest design risk is letting the
  AR adapter pull AR-isms into the engine (model classes, `find_or_create_by`,
  AR type-casting as the comparison authority). The engine MUST stay
  framework-free and talk only to the internal `Sprout::DB::Adapter` port; the AR
  adapter is a thin SQL-issuing shim. If AR semantics start dictating change
  detection (e.g. relying on AR's `:decimal` cast instead of the §6 `BigDecimal`
  comparator), the cross-language identity breaks. Guard: the conformance runner
  uses the **raw `sqlite3`** adapter, not AR, so the core is proven independent of
  AR.
- **`BigDecimal`/`Float` precision and `to_s`.** The §6 comparator hinges on
  `BigDecimal(float.to_s)`. `Float#to_s` gives the shortest round-trip decimal
  (`1300.0.to_s == "1300.0"`, `0.1.to_s == "0.1"`), which is what we want — but
  `BigDecimal(float)` (without `.to_s`) or `BigDecimal(float, 0)` would expose
  the binary-float artifact (`0.1` → `0.1000000000000000055…`) and produce wrong
  inequalities. The spec mandates the `.to_s` path explicitly; a delivery that
  shortcuts to `BigDecimal(float)` is a conformance bug. Edge: extreme-precision
  decimals beyond `Float`'s ~15 significant digits would lose precision in the
  YAML→Float step itself — but that is a YAML-parser limitation shared by any
  engine whose parser types decimals as floats, and is out of the comparator's
  hands; note it.
- **Transaction sharing with Rails.** When a Rails app wraps
  `Sprout.apply(ActiveRecord::Base.connection)` inside its own
  `ActiveRecord::Base.transaction`, Sprout's per-file `begin!/commit!/rollback!`
  interacts with AR's transaction stack. Options: (a) Sprout uses AR's
  `transaction(requires_new: true)` to get savepoints per file so a failed file
  rolls back to a savepoint without aborting the app's outer transaction; (b)
  Sprout detects an open AR transaction and adapts. The spec's position: the AR
  adapter MUST map per-file transaction boundaries onto **AR savepoints**
  (`requires_new: true`) when an outer transaction is open, so `format.md` §10's
  "roll back the whole file" semantics hold without destroying the caller's
  transaction — and MUST restore autocommit only when it owns the outermost
  transaction. This is the single most delicate AR-adapter decision; the delivery
  pass MUST verify it against a real nested-transaction test. Non-AR raw drivers
  don't have this nesting problem (they own the connection outright).
- **Driver decimal/NULL representation drift.** `pg` returning `NUMERIC` as
  `String`, sqlite3's affinity collapsing `1300.00`→`Float`, mysql2 returning
  `BigDecimal` — if the comparator doesn't treat known-numeric-column strings as
  `BigDecimal`, pg seeds would spuriously UPDATE every run. The comparator's
  numeric-string handling (rule 3) mitigates, but it depends on knowing a column
  is numeric; for the SQLite conformance target this is pinned, for pg/mysql it
  needs driver type metadata. Flagged for the pg/mysql delivery, not the SQLite
  conformance gate.
- **`File.read` vs `File.binread` checksum trap.** The easiest Ruby checksum bug
  is hashing `File.read` (which may apply the default external encoding /
  transcode) or hashing reserialized YAML. The spec mandates `File.binread` +
  explicit LF normalization; a delivery that uses `File.read` may pass on macOS/
  Linux and silently diverge on a transcoding locale.
- **`gem name "sprout"` availability.** The name may be taken on RubyGems at
  delivery time. Fallback names listed in Packaging; delivery resolves it.

## Validation

- **Conformance gate.** The Ruby runner passes **every** `/conformance` case
  (01–18) against in-memory SQLite, both first and second apply, including the
  three bug-catchers (12/13/14). This is the primary acceptance gate and proves
  cross-language equivalence.
- **§6 comparator unit tests.** Direct tests of `value_equal?` across the full
  matrix: `nil/nil`, `nil/value`, `Integer/Float` (`1300`/`1300.0`),
  `Integer/BigDecimal`, `Float`/numeric-`String`, YAML-`String`/numeric (not
  equal), `String`/`String`, `1.3e3` parsing. Explicit assertion that no
  `Float#==` is reachable in the path (e.g. via a `Float#==`-raising refinement
  in the test, or a grep gate over `lib/sprout`).
- **Checksum determinism test.** A fixture saved CRLF and LF yields the same
  `Digest::MD5` digest; a `File.read`-based implementation would fail this.
- **`record_key` byte-match test.** `JSON.generate` over single and composite
  declaration-order identity Hashes equals the exact strings the corpus expects
  (`{"code":"electronics"}`, `{"tenant_id":"acme","code":"x"}`), and is **not**
  Ruby `Hash#inspect`/`to_s`.
- **AR-adapter nested-transaction test.** With an open
  `ActiveRecord::Base.transaction`, a file whose entry FAILs rolls back **that
  file only** (savepoint) without aborting the outer transaction, and a
  successful run commits within the caller's transaction.
- **No-AR purity check.** The gem loads and passes the full conformance corpus
  with **`activerecord` not installed** (only `sqlite3` present), proving AR is a
  genuine soft dependency.
- **Self-containment review.** A reviewer who has read only this spec and
  `format.md` can implement the gem without re-deciding the connection
  abstraction, the comparator mechanism, the checksum/`record_key` encodings, or
  the packaging.

## Kickoff

Design-only spec for the **Ruby port** of Sprout — a RubyGem
(`Sprout.apply(connection)`) that runs the same YAML seed corpus as the
Java/Go/Rust engines, idempotently, with change-tracking and checksum-skip.
Positioned as the portable, idempotent alternative to Rails `seeds.rb`.

**Status:** done — **delivered**. The gem is implemented under `/ruby` and passes
all 18 `/conformance` cases (both applies) against in-memory SQLite plus the unit
suite (45 examples, 0 failures). The §6 `BigDecimal` comparator, `File.binread`+LF
checksum, `JSON.generate` `record_key`, dialect seam, and `Sprout::DB::Adapter`
port + `SQLite3Adapter` are all in place; the optional ActiveRecord adapter is left
as the documented future work it was scoped to be.

**Pick up at:** the next Ruby work item is the **optional ActiveRecord adapter**
(`Sprout::DB::ActiveRecordAdapter` over `connection.exec_query`/`exec_insert`/
`exec_delete`, savepoint-based per-file rollback when an outer AR transaction is
open) and the **pg/mysql2 raw-driver adapters** (the dialect sketches in
`lib/sprout/dialect.rb` are already present; wire the drivers + their decimal/NULL
type handling). Neither was required for this delivery's SQLite conformance gate.

→ `.hero/planning/initiatives/sprout-tier2/ruby-lib-spec.md`

**Files:** `.hero/planning/initiatives/sprout-foundation/spec-format-doc.md`
(§6/§7/§11/§12/§14), `.hero/planning/initiatives/sprout-foundation/dialect-seam.md`
(placeholder/quote/metadata_ddl), `.hero/planning/initiatives/sprout-foundation/conformance-suite.md`
(RUNNER.md + cases 12/13/14), `.hero/knowledge/java-behavior-catalog.md`
**Skip:** a pure-ActiveRecord design (couples to Rails, excludes non-Rails apps);
`Float#==` in change detection (lossy — use `BigDecimal`); hashing `File.read`
or reserialized YAML (use `File.binread` + LF-normalize); a Rails generator /
CLI (out of scope).

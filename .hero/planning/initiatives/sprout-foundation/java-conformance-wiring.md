---
title: "Java engine on the dialect seam, running conformance green (Phase-0 exit gate)"
slug: java-conformance-wiring
type: feature
status: done
size: large
parent: sprout-foundation
depends-on: [conformance-suite, dialect-seam, java-behavior-audit]
tags: [java, conformance, exit-gate, refactor]
---
# Java engine on the dialect seam, running conformance green (Phase-0 exit gate)

## Summary

Finish making the Java reference engine conformant: **four of the five corrected
behaviors are already landed in the current Java source with passing regression
tests** (case-folding, decimal value-equality, `record_key` canonical JSON, and
LF-normalized checksum). What remains is the fifth correction (always-quote
identifiers, fix #4), routing all dialect-specific SQL through the `dialect-seam`
abstraction (SQLite + a retained Postgres dialect), and adding a Java conformance
runner that certifies the engine green against the shared `/conformance` corpus on
in-memory SQLite. This is the **real Phase-0 exit gate**: until the Java engine —
the behavioral oracle — runs the shared corpus green *through the seam* and with
the corrected semantics, no port (`go-lib`, `rust-lib`) has a trustworthy
reference to certify against.

Engine semantics are already corrected and test-covered; this spec finishes the
quoting/seam refactor and proves all of it green against the shared conformance
suite. The remaining work has four parts, in dependency order:

1. **Land the last correction (fix #4, always-quote identifiers)** so Java's
   observable behavior matches the corrected `format.md`. The other four
   corrections — case-folding, decimal value-equality, `record_key` canonical
   JSON, LF-normalized checksum — are **already LANDED this session with
   regression tests** (see the backport change-list). Fix #4 is delivered as part
   of the seam refactor: delete `quoteIdentifier`/`RESERVED_WORDS` and route every
   identifier through `dialect.quote(...)`.
2. **Seam refactor** — introduce the `Dialect` interface, move metadata DDL and
   identifier quoting behind it, ship the SQLite dialect, and retain a Postgres
   dialect (Java already emits PG-flavored DDL; keep it working) so no
   Postgres-only SQL remains hardcoded in the apply path.
3. **Conformance harness** — a Gradle test that implements `RUNNER.md` against
   in-memory SQLite (`sqlite-jdbc`), discovering cases from `../conformance/cases/`,
   loading `schema.sql`, applying, diffing the four surfaces against
   `expected.yaml` (parsed with the Jackson YAML already on the classpath), then
   re-applying to assert idempotency.
4. **Gate assertion** — all 18 conformance cases pass against the corrected Java
   engine. This is the milestone that unblocks `go-lib` and `rust-lib`.

This adds **no new seeding behavior**. The five backports change existing
behavior to the already-decided corrected rules (four already landed, #4 lands
with the seam refactor); the seam refactor makes existing behavior
dialect-pluggable; the harness verifies it.

## Goals

- Make the Java engine's observable behavior **conformant** with the corrected
  `format.md` — specifically the five deviations enumerated in `spec-format-doc`'s
  "Corrected vs Java behavior" table.
- Move **all** dialect-specific SQL (metadata-table DDL, identifier quoting, bind
  placeholders) behind the Java `Dialect` seam — which realizes **four of the
  seam's five operations** (`paramStyle()` omitted — JDBC is uniformly
  positional-anonymous; see "Java Dialect realizes four of five seam operations"
  below) — so no baked-in dialect SQL remains in the apply path.
- Ship the **SQLite** dialect (the conformance target) and **retain a Postgres**
  dialect so the existing PG-flavored behavior and any PG/H2 tests keep working.
  (Full PG + MySQL formalization is the separate `dialect-pg-mysql` spec — not
  this one.)
- Add a Java **conformance runner** implementing `RUNNER.md`, wired into the
  Gradle test build, that certifies the engine green against the full
  `/conformance` corpus on in-memory SQLite, including the second-apply
  idempotency check.
- Keep the **pre-existing `SproutTest` suite green** alongside the new runner.
- **Certify the gate:** all 18 conformance cases pass → Phase-0 exit, unblocking
  `go-lib` and `rust-lib`.

Non-goals are under **Boundaries**.

## Approach

### Sequence the remaining parts so each is independently verifiable

Backports #1 (case-folding), #2 (decimal value-equality), #3 (`record_key`
canonical JSON), and #5 (LF-normalized checksum) are **already landed this session
with passing regression tests** — they are pure engine-logic / serialization edits
that did not need the seam. The remaining engine correction, quoting (#4), is
*deleted from the engine and reborn on the seam*, and the metadata DDL moves to
the seam at the same time, so the seam refactor is the natural carrier for it.
Recommended order for the remaining work:

1. Land the seam refactor, which subsumes backport #4 (quoting) and the metadata
   DDL move. Inject a `Dialect` into `SeedExecutor`; the existing `SproutTest`
   gets the **Postgres dialect** so its H2 `BIGINT GENERATED ALWAYS AS IDENTITY`
   DDL and double-quote behavior are preserved.
2. Add the conformance harness on SQLite and assert all 18 cases green.

Each step keeps the build green, so a red gate localizes to the step that broke it.
(Backports #1/#2/#3/#5 already landed independently with their own regression
tests, so any post-refactor red localizes to the quoting/seam change, not to the
already-verified engine semantics.)

### A red gate is a signal to fix upstream, not to paper over Java

If a conformance case fails after the backports, the disagreement is between
`format.md` / the corpus / the seam and Java's *intended* corrected behavior.
Treat it as a signal to fix the spec, the corpus, or the audit — **not** to bend
the Java runner to pass. That fidelity is the whole reason this gate exists.

## Backport change-list

Five deviations, each backported so Java stays the reference implementation.
**Four of the five are already LANDED in the current Java source this session,
each covered by a passing regression test** (status column below). Only fix #4
(always-quote identifiers) remains, and it is delivered as part of the seam
refactor. The table maps `file:line → current → corrected`. Line numbers are from
the current source (read in-session); treat them as anchors, not literals — the
surrounding method is the real target.

| # | Area (format.md §) | Status | File:line | Current/Corrected behavior | Regression test |
|---|---|---|---|---|---|
| 1 | **Case-folding** (§7) | **LANDED** (this session) | `SeedExecutor.resolveReferences`, `SeedExecutor.detectChanges`, `SeedFile.lookupValues()` | `resolveReferences` now lowercases resolved-data + synthesized `<field>_id` keys; `detectChanges` compares against the lowercased existing row; **and** `SeedFile.lookupValues()` lowercases identity/WHERE-clause keys too (both halves done). `userName` now matches `username` → converges to SKIPPED. Full cross-dialect verification (mixed-case identity column under always-quoting on SQLite) is confirmed at the conformance gate. | `mixedCaseFieldDoesNotCauseSpuriousUpdate` |
| 2 | **Decimal/value equality** (§6) | **LANDED** (this session) | `SeedExecutor.valuesEqual` (replaced old `normalize`) | The old scale-sensitive `normalize` + `Objects.equals` is replaced by a value-based comparator: both-null → equal; one-null → change; both numeric → `BigDecimal.compareTo == 0` (scale-insensitive: `1300` == `1300.00` == `1.3e3`); numeric-vs-string → not equal; string-vs-string → exact; other scalars → `equals`. | `decimalScaleDifferenceIsNotAChange` |
| 3 | **`record_key` serialization** (§11) | **LANDED** (this session) | `SeedExecutor.recordHistory` (via `toCanonicalJson`) | `recordHistory` writes canonical JSON via `toCanonicalJson` (Jackson) instead of `LinkedHashMap.toString()`: `{"code":"electronics"}`; composite `{"tenant_id":"acme","code":"x"}` in declaration order, no insignificant whitespace, JSON-escaped string values, JSON numeric form for numbers. | `recordKeyIsCanonicalJson` |
| 4 | **Identifier quoting** (§14) | **STILL PENDING** (this spec's remaining engine job) | `SeedExecutor.java:~398-412` (`quoteIdentifier` + `RESERVED_WORDS`); call sites `:216-217`, `:238-239`, `:256-259`, `:271-272` | Currently quotes only words in a partial `RESERVED_WORDS` set, double-quote only, no escaping → breaks on un-listed reserved words and on MySQL. **Delete** `quoteIdentifier` and `RESERVED_WORDS` entirely; route every identifier through the dialect seam's always-quote `dialect.quote(...)` (always-quote with the dialect's quote char + doubling escape) at the four DML call sites. Done as part of the seam refactor. | (pending — lands with the seam refactor) |
| 5 | **Checksum** (§12) | **LANDED** (this session) | `SeedLoader.checksum` (via `normalizeLineEndings`) | `checksum` now digests `normalizeLineEndings(content)` (convert `\r\n` and lone `\r` to `\n`) before MD5, lowercase hex, so all `load(...)` paths and `parse(...)` see the same digest regardless of CRLF/LF checkout. | `checksumIsLineEndingInsensitive` |

**Kept (NOT deviations) — replicate Java as-is:** hardcoded `id` PK in FK
resolution (`SeedExecutor.java:306` `referenced.get("id")`, latent #6); metadata
DDL behind the seam rather than removed (latent #7); all hard-failure behaviors —
unknown action → load error (`SeedLoader.java:148`), bad `key` type → error
(`SeedFile.java:40`), missing key field → entry FAILED (`SeedFile.java:55-58`),
empty `match` on delete → SKIPPED (`SeedExecutor.java:196-199`), non-scalar FK
criteria → hard failure (latent #8).

### Backport detail notes

Notes #1/#2/#3/#5 below describe the corrections **as implemented this session**
(each has a passing regression test per the change-list); they are retained as the
rationale record for the landed work. Note #4 is the one still-pending engine
correction, delivered with the seam refactor.

- **#1 case-folding** — the cleanest fix lowercases the key at the single point
  it is synthesized in `resolveReferences` (both the `field + "_id"` and the
  `field` pass-through branches), so the resolved map is already lowercase-keyed
  by the time `detectChanges` and `insertRecord` consume it. `detectChanges`'s
  `existing.get(field)` then matches the lowercased existing-row map from
  `findRecord:230`. `lookupValues()` in `SeedFile.java` builds the WHERE-clause
  identity from `data` keys in YAML case; per format.md §7 the column written into
  SQL is the case-folded (lowercase) form, so the identity-map keys must also be
  lowercased before they reach `findRecord`/`updateRecord`/`deleteRecord`. Decide
  one consistent lowering point (recommended: lowercase keys as the engine
  consumes `lookupValues()` and `resolveReferences()` output, so SQL emission and
  comparison share one normalized key space). Confirm the existing all-lowercase
  fixtures still behave identically (they must — lowercasing a lowercase key is a
  no-op), which is why `SproutTest` stays green.
- **#2 value equality** — keep the `normalize`/`Objects.equals` shape but make the
  numeric branch use `compareTo`. Concretely: if both normalized values are
  `BigDecimal` (or coerce both `Number`s to `BigDecimal` first), compare with
  `compareTo(...) == 0`; otherwise fall back to `Objects.equals`. Preserve the
  null rules (`Objects.equals(null,null)` true; one-null false) and the
  numeric-vs-string rule (a `Number` and a `String` are never equal — do not
  coerce the string). This flips case 13 and the product re-run path from
  "spurious UPDATE" to SKIPPED while leaving genuinely-changed values UPDATED.
- **#3 record_key** — build the JSON by hand or via the Jackson `ObjectMapper`
  already imported in `SeedLoader` (a JSON-flavored mapper, not the YAML one).
  Key-declaration order is already guaranteed because `result.key()` is a
  `LinkedHashMap` built in key order (`SeedFile.lookupValues()` /
  `executeDelete` match map). Emit compact JSON (no spaces) so the corpus's
  `record_key: '{"code":"electronics"}'` matches byte-for-byte.
- **#4 quoting** — see the seam refactor; this row is delivered there.
- **#5 checksum** — `checksum(byte[])` is `static`; normalize inside it (or in a
  small private helper it calls) so every caller — `load(List)`, the
  test-content `load(List, Map)`, and external `parse(...)` callers like
  `SproutTest` — gets LF-normalized digests without each call site re-deriving
  the rule. Note the **one-time re-hash on upgrade** (format.md §12): existing
  `sprout_checksum` rows computed under the old raw-byte rule will mismatch once
  and the file re-runs harmlessly (actions are idempotent), then the new digest
  is stored. This is expected behavior, not a regression — document it in a
  code comment and in the spec's Risks.

## Seam refactor plan

Per `dialect-seam`, introduce a Java `Dialect` interface that realizes **four of
the seam's five operations** (`paramStyle()` omitted — see below) and route the
engine through it. This subsumes backport #4 and moves the metadata DDL off the
hardcoded Postgres form.

### 1. The `Dialect` interface (`dev.sprout.dialect.Dialect`)

Java realization of the language-neutral seam from `dialect-seam`:

```java
public interface Dialect {
    List<String> metadataDdl();        // ordered CREATE TABLE IF NOT EXISTS for sprout_checksum, sprout_history
    String quote(String identifier);    // always-quote with the dialect quote char + doubling escape
    String placeholder(int index);      // bind token for the 1-based i-th param ("?" for JDBC dialects)
    String name();                      // stable lowercase dialect id ("sqlite", "postgres")
}
```

#### Java `Dialect` realizes four of five seam operations (`paramStyle()` deliberately omitted)

The language-neutral seam in `dialect-seam` defines **five** operations:
`metadataDdl()`, `quote()`, `placeholder()`, `paramStyle()`, and `name()`. This
Java realization deliberately implements **four of them and omits `paramStyle()`**.
This is an explicit, documented decision — not an oversight or a drift from the
seam spec.

**Why omit `paramStyle()` in Java.** JDBC normalizes *all* placeholders to
positional-anonymous `?`. For every JDBC-backed dialect the engine could ship —
SQLite, the retained Postgres dialect, and any future JDBC dialect — `paramStyle`
is therefore a constant: `POSITIONAL_ANONYMOUS`. A constant carries no information
the engine needs and nothing in the Java apply path branches on it. The seam's
`paramStyle()` operation exists for **non-JDBC** ports (the Python/.NET drivers
that must configure a driver-level paramstyle, e.g. `paramstyle = "named"`, or
select `$N` for a native-protocol Postgres binding); those ports realize the fifth
operation. The Java reference, being uniformly positional-anonymous over JDBC,
needs only `placeholder(i)` (which returns `"?"`), so adding `paramStyle()` here
would be dead surface.

The Java interface therefore **stays at four methods**; the omission is the
documented Java-specific realization of the five-operation seam, not a contradiction
of it.

### 2. `SqliteDialect` (`dev.sprout.dialect.SqliteDialect`)

The shipped conformance dialect, exact per `dialect-seam`'s "SQLite concrete
implementation":

- `name()` → `"sqlite"`.
- `quote(id)` → `"\"" + id.replace("\"", "\"\"") + "\""` (ANSI double-quote,
  doubling escape, always quote).
- `placeholder(i)` → `"?"`.
- `metadataDdl()` → the two `CREATE TABLE IF NOT EXISTS` statements with
  `sprout_history.id INTEGER PRIMARY KEY AUTOINCREMENT`, `applied_at TEXT DEFAULT
  CURRENT_TIMESTAMP`, all string columns `TEXT`, `record_key TEXT` (canonical
  JSON as plain text). Use the exact DDL from `dialect-seam`.

### 3. `PostgresDialect` (`dev.sprout.dialect.PostgresDialect`) — retained

Java today emits PG/H2-flavored DDL (`BIGINT GENERATED ALWAYS AS IDENTITY`,
`TIMESTAMP DEFAULT CURRENT_TIMESTAMP`, `VARCHAR(n)`) and double-quotes
identifiers. Preserve that exact behavior as a `PostgresDialect` so the existing
`SproutTest` (on H2, which accepts the PG-standard identity clause and ANSI
quotes) keeps passing and the library remains usable against Postgres:

- `name()` → `"postgres"`.
- `quote(id)` → ANSI `"` with `""` escaping (same rule as SQLite; now
  *always-quote*, which is a behavior change from the old reserved-word-only
  quoting — but a safe one for H2/Postgres, which accept quoted lowercase
  identifiers).
- `placeholder(i)` → `"?"` (JDBC).
- `metadataDdl()` → the current `SeedExecutor.java:124-142` DDL verbatim
  (`VARCHAR(255)`/`VARCHAR(64)`/`VARCHAR(1024)`, `BIGINT GENERATED ALWAYS AS
  IDENTITY PRIMARY KEY`, `TIMESTAMP DEFAULT CURRENT_TIMESTAMP`).

This is intentionally **not** the full `dialect-pg-mysql` deliverable — it is the
minimum PG dialect needed so the existing tests and the current PG-targeting
behavior survive the refactor. `dialect-pg-mysql` later formalizes PG + adds
MySQL as additive implementations of this same unchanged interface.

> **Watch item:** `SproutTest` currently creates its own `category`/`product`
> tables with `BIGINT AUTO_INCREMENT` and lets `ensureSproutTables` create the
> metadata tables. Under the Postgres dialect the metadata DDL is unchanged, so
> `SproutTest` should stay green as-is. The always-quote change means the engine
> now emits `"code"`, `"name"` etc. for those tables — H2 accepts quoted
> lowercase identifiers, so this is safe; verify during delivery.

### 4. Engine wiring (`SeedExecutor.java`)

- Add a `private final Dialect dialect;` field; inject via constructor (see
  "Dialect selection at the apply() boundary" below). Keep a convenience
  constructor for back-compat where a default applies.
- `ensureSproutTables` (`:124-142`) → loop over `dialect.metadataDdl()` and
  `stmt.execute(each)` instead of the two inline heredocs.
- **Delete** `quoteIdentifier` (`:376-379`) and `RESERVED_WORDS` (`:381-390`).
- The four DML builders (`findRecord:216-217`, `insertRecord:238-239`,
  `updateRecord:256-259`, `deleteRecord:271-272`) call `dialect.quote(...)`
  for every table/column identifier.
- The `"?"` literals in the four DML builders become `dialect.placeholder(i)`
  (engine already walks params in order; pass the running index). For the JDBC
  dialects shipped here every call returns `"?"`, so this is behavior-preserving;
  it exists so the future native-Postgres `$N` case is purely additive.

### 5. Apply-path cleanliness check

After the refactor, grep the engine for inline DDL, bare quote characters, and
hardcoded `"?"` outside the seam (per `dialect-seam`'s "apply-path sweep"
validation). The apply path must be dialect-clean.

## Conformance harness design

A new Gradle test (`src/test/java/dev/sprout/conformance/ConformanceTest.java`,
or similar) that implements the `RUNNER.md` contract from `conformance-suite`
against in-memory SQLite. It is a per-case parameterized test so each case is an
independently-reported pass/fail.

### Case discovery

The corpus lives under `/conformance` at the repo root (built by
`conformance-suite`; `repo-restructure` relocates the Java engine to `/java`).
The harness discovers cases from **`../conformance/cases/`** relative to the
`/java` module root — each immediate subdirectory is one case. Resolve the path
from the module/project directory (e.g. a Gradle property or
`System.getProperty("user.dir")`-relative `../conformance/cases`), not the
classpath, since the corpus is sibling data, not a test resource. Sort case
directories by name for deterministic ordering. Fail loudly (not silently empty)
if the corpus directory is absent, so a mis-wired path can't masquerade as
"0 cases, all green".

### Per-case runner (implements `RUNNER.md`)

For each case directory:

1. **Fresh DB.** Open a new in-memory SQLite connection
   (`jdbc:sqlite::memory:`). Execute `/conformance/schema.sql` verbatim. Do
   **not** create the metadata tables — the engine does (assert they exist
   after apply).
2. **Preload.** If `expected.yaml` has a `preload:` block, INSERT those rows
   directly (bypassing the engine), representing values per the manifest rules.
3. **First apply.** Drive the engine to apply the case's `seeds.list` against the
   connection using the **SQLite dialect**. Capture the returned per-entry
   outcomes in apply order. The harness builds `SeedFile`s from the case's seed
   YAML(s) + `seeds.list` (reuse `SeedLoader.load(List, Map<String,byte[]>)` by
   reading the case files into the content map, or point a `SeedLoader` at the
   case directory).
4. **Diff first apply** against `expected.yaml`, all four surfaces:
   - returned outcomes == `outcomes` (exact ordered sequence, incl. FAILED);
   - target-table rows == `tables` (order-independent; `$auto` id presence-only;
     omitted columns not asserted);
   - `sprout_checksum` == `checksum` (`$present` / `$absent` / exact);
   - `sprout_history` == `history` (order-independent; canonical-JSON
     `record_key`; lowercased `action`; `id`/`applied_at` never asserted).
   Any mismatch → case FAIL, reporting which surface diverged.
5. **Second apply (idempotency).** Re-apply the same `seeds.list` without
   modifying the DB. Default expectation: every file is **checksum-skipped** (no
   entry results, no new history, no row churn). A case carrying
   `second_apply: entries` instead expects every **entry** SKIPPED (checksum
   bypassed via `forceApply`). Assert target rows, `sprout_checksum`, and
   `sprout_history` are unchanged from the post-first-apply state.
6. **Report.** Per-case PASS/FAIL; the corpus passes iff all 18 cases pass both
   applies.

### Manifest comparator (per `RUNNER.md` "comparison algorithm")

Implement the comparison rules precisely so this runner diffs identically to any
future port's runner:

- **Parse `expected.yaml`** with the Jackson YAML `ObjectMapper` already on the
  classpath (`jackson-dataformat-yaml`) — no new parser dependency.
- **Rows order-independent:** sort both expected and actual rows by primary/
  identity columns before diffing.
- **Decimals by numeric value:** compare `price`-style columns with
  `BigDecimal.compareTo == 0` (the same §6 rule the engine now uses), so
  `"1300.00"`, `"1300"`, `"1.3e3"` all match a stored `1300.00`. This mirrors
  the corpus's representation rule (decimals are quoted scale-preserving strings).
- **Nulls explicit:** YAML `null` means the column IS NULL; an omitted column key
  means "do not assert".
- **Strings exact**, including `record_key` (literal canonical JSON).
- **Sentinels:** `$auto` (id present + unique, value not asserted), `$present`
  (a checksum row exists with a 32-char lowercase-hex value), `$absent` (no
  checksum row for that file_name — the rollback case).
- `applied_at` and identity `id` columns are **never** asserted.

### Test dependencies (new)

- **`org.xerial:sqlite-jdbc`** (`testImplementation`) — the in-memory SQLite
  driver for the conformance target. Pin a current version (e.g. `3.45.x`).
- **YAML parser for `expected.yaml`** — **none needed**: `jackson-dataformat-yaml`
  is already a (main) dependency and is on the test classpath. Reuse it.

No production dependency changes — `sqlite-jdbc` is test-scope only. (SQLite is
the conformance target; it does not become a runtime dependency of the library.)

## Dialect selection at the apply() boundary

`Sprout.apply(Connection)` and friends must decide which `Dialect` the
`SeedExecutor` uses. Options:

1. **Detect from connection metadata** — read
   `connection.getMetaData().getDatabaseProductName()` and map (`"SQLite"` →
   `SqliteDialect`, `"PostgreSQL"`/`"H2"` → `PostgresDialect`), defaulting to
   Postgres for unknown products to preserve today's behavior.
2. **Explicit parameter / overload** — add `apply(Connection, Dialect)` (and a
   loader-taking variant), with the no-dialect overloads delegating to a default.
3. **Both (recommended).** Add the explicit `Dialect` overloads as the precise
   path, and have the no-dialect overloads **auto-detect** from connection
   metadata, falling back to `PostgresDialect` (the current de-facto behavior, so
   existing callers and `SproutTest` are unchanged). The conformance harness uses
   the **explicit** `SqliteDialect` overload so case behavior is never at the
   mercy of detection.

**Recommendation: option 3.** Auto-detection keeps the public API
backward-compatible (existing `Sprout.apply(conn)` callers get the right dialect
for H2/Postgres with no code change), while the explicit overload gives the
conformance harness and advanced callers deterministic control. Detection is a
convenience over the explicit seam, not a replacement for it — the seam remains
the source of truth. Document the detection table and the default.

> `SeedExecutor` is constructed inside `Sprout.apply*`; thread the chosen
> `Dialect` into its constructor there. The `forceApply` and
> `apply(Connection, List<SeedFile>)` overloads get the same treatment.

## Acceptance Criteria

- THE SYSTEM SHALL backport all **five** corrected deviations into the Java
  engine — case-folding (§7), decimal value-equality (§6), `record_key` canonical
  JSON (§11), always-quote identifiers (§14), and LF-normalized checksum (§12) —
  each matching the corrected `format.md` rule.
- WHEN an upsert re-applies a field named `userName` (mixed case) against a
  matching column THE SYSTEM SHALL report SKIPPED on the second apply, not a
  spurious UPDATED (proves case-folding backport #1).
- WHEN an upsert seeds `price: 1300` against a stored `1300.00` THE SYSTEM SHALL
  detect no change and report SKIPPED (proves decimal value-equality backport #2).
- THE SYSTEM SHALL serialize `sprout_history.record_key` as canonical JSON in
  key-declaration order (e.g. `{"code":"electronics"}`,
  `{"tenant_id":"acme","code":"x"}`), not Java `Map.toString()` (backport #3).
- THE SYSTEM SHALL quote **every** identifier unconditionally via
  `dialect.quote(...)` with the dialect's quote char and doubling escape, and
  SHALL NOT retain `quoteIdentifier` or `RESERVED_WORDS` (backport #4).
- THE SYSTEM SHALL compute the checksum as MD5 over **LF-normalized** file bytes,
  lowercase hex, so CRLF and LF checkouts of the same logical file yield the same
  digest (backport #5), accepting a one-time re-hash on upgrade.
- THE SYSTEM SHALL implement the Java `Dialect` seam as four of the seam's five
  operations (`metadataDdl`, `quote`, `placeholder`, `name`; `paramStyle()` omitted
  — JDBC is uniformly positional-anonymous) and route **all** dialect-specific SQL
  through it, so no baked-in Postgres-only DDL, bare quote characters, or hardcoded
  `"?"` placeholders remain in the apply path.
- THE SYSTEM SHALL ship a SQLite dialect (exact DDL: `sprout_history.id INTEGER
  PRIMARY KEY AUTOINCREMENT`, `applied_at TEXT DEFAULT CURRENT_TIMESTAMP`, all
  string columns `TEXT`) and retain a Postgres dialect preserving the current
  PG/H2-flavored DDL and ANSI quoting.
- WHEN `Sprout.apply(Connection)` is called without an explicit dialect THE
  SYSTEM SHALL select a dialect from connection metadata, defaulting to Postgres
  for unknown products, and SHALL also expose an explicit-dialect overload.
- THE SYSTEM SHALL provide a Gradle conformance test that discovers cases from
  `../conformance/cases/`, runs each against fresh in-memory SQLite per
  `RUNNER.md` (schema load → optional preload → first apply + four-surface diff →
  second apply asserting idempotency).
- THE SYSTEM SHALL parse `expected.yaml` with the Jackson YAML parser already on
  the classpath and compare rows order-independently, decimals by numeric value,
  nulls explicitly, and `record_key` as exact canonical JSON, honoring the
  `$auto`/`$present`/`$absent` sentinels.
- IF the conformance corpus directory is absent THEN THE SYSTEM SHALL fail the
  test loudly rather than report zero cases all-green.
- WHEN the conformance runner executes against the corrected engine THE SYSTEM
  SHALL report **all 18** cases green (outcomes, target rows, checksums, and
  history all matching expected) on both first and second apply.
- THE SYSTEM SHALL keep the pre-existing `SproutTest` suite passing alongside the
  new conformance runner.
- THE SYSTEM SHALL constitute the Phase-0 exit gate that unblocks `go-lib` and
  `rust-lib`: all 18 cases green against the corrected Java engine is the
  certification milestone.

## Boundaries

- **Not** authoring `/spec/format.md` (`spec-format-doc`), the dialect-seam
  design (`dialect-seam`), or the conformance corpus + `RUNNER.md`
  (`conformance-suite`). This spec **consumes** all three and makes Java conform.
- **Not** formalizing the full Postgres dialect or adding MySQL — that is
  `dialect-pg-mysql`. This spec ships SQLite and retains the **minimum** Postgres
  dialect needed to preserve current behavior and the existing tests; the seam is
  designed (in `dialect-seam`) so those are additive.
- **Not** adding new seeding behavior, actions, entry fields, or FK PK-name
  configurability. The hardcoded `id` PK and all hard-failure behaviors are
  **kept** exactly as Java does them today.
- **Not** relocating the Java engine to `/java` or creating `/conformance` /
  `/spec` directories — those are `repo-restructure` / `conformance-suite`. This
  spec assumes the `../conformance/cases/` layout exists at delivery time and
  depends on it; if delivery runs before the corpus lands, the harness is written
  but the gate assertion waits on the corpus.
- **Not** changing the public history/checksum *schema* (logical columns are
  fixed by `format.md` §11); only the DDL spelling moves behind the seam and only
  `record_key`'s *value serialization* changes.
- **Not** a native-protocol `$N` Postgres binding — `placeholder` returns `"?"`
  for the JDBC dialects here; the `$N` case is left additive for `dialect-pg-mysql`.

## Risks

- **`SproutTest` uses H2, conformance uses SQLite — migrate or coexist?**
  Recommendation: **coexist**. Keep `SproutTest` on H2 with the **Postgres
  dialect** (its DDL and ANSI quoting are H2-compatible) as the unit-test layer,
  and run the **conformance corpus on SQLite** as the cross-language certification
  layer. Migrating `SproutTest` wholesale to SQLite is unnecessary churn and would
  lose the H2/PG-shaped coverage that protects the retained Postgres dialect. The
  one watch item is the **always-quote** change: H2 accepts quoted lowercase
  identifiers, so `SproutTest`'s lowercase-column fixtures stay green — verify
  this early (it is the most likely source of a surprise red after the seam
  refactor).
- **Red gate forces upstream rework.** If a case fails after the backports, the
  spec / corpus / seam disagrees with Java's intended behavior. That is the gate
  working as designed, but it can cascade into `format.md` / `conformance-suite` /
  the audit. Treat a red gate as an upstream-fix signal, not a reason to bend the
  Java runner. Sequence the backports (parts 1→4) so a red gate localizes.
- **Checksum migration surprise (#5).** The LF-normalization fix changes existing
  digests; on first run after the fix, stored `sprout_checksum` rows mismatch once
  and files re-run harmlessly (actions are idempotent), then the new digest is
  stored. Document this in code + Risks so the one-time re-run is not read as a
  regression by the conformance idempotency check (use fresh in-memory DBs per
  case, so the corpus itself never sees the migration — it only matters for real
  upgrades).
- **SQLite DECIMAL affinity (case 13).** SQLite has no true DECIMAL; a
  `DECIMAL(10,2)` column has NUMERIC affinity and may store `1300.0` vs `1300.00`
  depending on the literal. The harness comparator MUST read `price` back as a
  number and compare by `BigDecimal.compareTo`, never by text, or case 13 could
  pass/fail by storage accident rather than by the engine's §6 comparator.
- **`AUTOINCREMENT` spelling.** SQLite's `AUTOINCREMENT` only attaches to a column
  declared exactly `INTEGER PRIMARY KEY`; `BIGINT` silently disables it. Use the
  exact SQLite DDL from `dialect-seam`; do not "modernize" the type.
- **Corpus-path coupling.** The `../conformance/cases/` relative path assumes the
  `/java` module layout from `repo-restructure`. If the engine has not yet been
  relocated, the path resolution must be adjusted (e.g. repo-root-relative). Make
  the base path a single resolvable constant/property so a layout change is a
  one-line edit, and fail loudly if it is wrong.
- **`sqlite-jdbc` ↔ schema mismatch.** Confirm the in-memory SQLite driver
  accepts `schema.sql` (reserved-word `"order"` table, `"userName"` column,
  composite PK on `membership`) exactly as the corpus authors them; a driver/SQL
  mismatch would fail cases for the wrong reason.

## Validation

- **Backport unit tests.** Four of the five fixes already have passing
  regression tests landed this session (independent of the corpus):
  `mixedCaseFieldDoesNotCauseSpuriousUpdate` (#1, `userName` upsert converges to
  SKIPPED), `decimalScaleDifferenceIsNotAChange` (#2, `1300` vs `1300.00`
  SKIPPED), `recordKeyIsCanonicalJson` (#3, `record_key` equals
  `{"code":"electronics"}` and the composite form), and
  `checksumIsLineEndingInsensitive` (#5, CRLF vs LF bytes hash identically). The
  remaining fix #4 needs a targeted test: a reserved-word table/column inserts
  under always-quote once quoting routes through `dialect.quote(...)`. These prove
  the engine corrections directly.
- **Seam tests.** Run `SqliteDialect.metadataDdl()` against in-memory SQLite
  twice (idempotent; `sprout_history.id` auto-increments); assert `quote` always
  wraps + doubles an embedded quote; assert `RESERVED_WORDS`/`quoteIdentifier`
  no longer exist (grep). Confirm `PostgresDialect` reproduces the current DDL.
- **Apply-path sweep.** Grep the engine for inline DDL, bare quote chars, and
  hardcoded `"?"` outside the seam; confirm none remain.
- **Conformance run.** Execute the harness against the corpus on SQLite; confirm
  **all 18** cases pass first + second apply. Spot-check that the three
  bug-catcher cases (12/13/14) FAIL against a pre-backport build and PASS after,
  proving the backports are load-bearing.
- **Existing suite.** Run the full `SproutTest` suite; confirm green under the
  Postgres dialect (H2), especially after the always-quote change.
- **Build commands.** `./gradlew test` runs both `SproutTest` and the conformance
  harness. The gate is green iff both pass and the harness reports 18/18.
- **EARS/lint.** `hero spec lint java-conformance-wiring` to confirm acceptance
  criteria classify cleanly.

## Kickoff

Finishes making the Java engine conformant: four of the five corrected behaviors
(case-folding, decimal value-equality, `record_key` canonical JSON, LF-normalized
checksum) are **already landed this session with regression tests**; this spec
lands the fifth (always-quote, #4) via the seam refactor, routes all dialect SQL
through the `Dialect` seam (SQLite + retained Postgres), and adds a Java
conformance runner that certifies 18/18 green on SQLite — the Phase-0 exit gate
that unblocks the Go and Rust ports.

**Status:** done — all five corrections are landed (#4 always-quote delivered via
the seam refactor this session; #1/#2/#3/#5 already landed). The `Dialect` seam
(SqliteDialect + retained PostgresDialect), dialect selection at the `apply()`
boundary (auto-detect + explicit overload), and the SQLite conformance harness
are coded and green. `./gradlew test` passes 37 tests: **all 18 conformance
cases** plus 14 `SproutTest` and 5 `DialectTest`. Phase-0 exit gate certified —
`go-lib` and `rust-lib` are unblocked.

**Pick up at:** `/deliver java-conformance-wiring` — backports #1/#2/#3/#5 are
already landed (`mixedCaseFieldDoesNotCauseSpuriousUpdate`,
`decimalScaleDifferenceIsNotAChange`, `recordKeyIsCanonicalJson`,
`checksumIsLineEndingInsensitive`). Remaining work: the seam refactor (subsumes
#4 quoting + metadata DDL move; inject `Dialect` into `SeedExecutor`, ship
`SqliteDialect`, retain `PostgresDialect`), then the SQLite conformance harness
discovering `../conformance/cases/`, then dialect selection at the `apply()`
boundary. Keep `SproutTest` (H2 + Postgres dialect) green throughout.

→ `.hero/planning/initiatives/sprout-foundation/java-conformance-wiring.md`

**Files:** `src/main/java/dev/sprout/SeedExecutor.java` (`:230,:306,:323,:325,:335-338,:347,:376-390` backports + seam wiring), `src/main/java/dev/sprout/SeedLoader.java:130-138,:193-203` (checksum #5), `src/main/java/dev/sprout/Sprout.java:34-90` (dialect selection), `build.gradle.kts:34-40` (add `sqlite-jdbc` test dep), `.hero/planning/initiatives/sprout-foundation/dialect-seam.md` + `conformance-suite.md` (seam + RUNNER contracts)
**Skip:** migrating `SproutTest` off H2 (keep H2+Postgres dialect for unit tests, SQLite for conformance); formalizing full PG / adding MySQL (that's `dialect-pg-mysql`); a `$N` placeholder binding (return `"?"`); a `coerce()`/`bindValue()` seam op (driver-layer).

## Delivered (actual files changed)

New:
- `java/src/main/java/dev/sprout/dialect/Dialect.java` — the four-operation Java seam (`metadataDdl`/`quote`/`placeholder`/`name`; `paramStyle()` omitted, documented).
- `java/src/main/java/dev/sprout/dialect/SqliteDialect.java` — conformance dialect: ANSI-quote, `?`, exact SQLite DDL (`INTEGER PRIMARY KEY AUTOINCREMENT`).
- `java/src/main/java/dev/sprout/dialect/PostgresDialect.java` — retained PG/H2 dialect: ANSI-quote, `?`, `BIGINT GENERATED ALWAYS AS IDENTITY` DDL.
- `java/src/test/java/dev/sprout/conformance/ConformanceTest.java` — `@TestFactory` SQLite harness implementing `RUNNER.md`; one dynamic test per case, fails loudly on a missing corpus.
- `java/src/test/java/dev/sprout/dialect/DialectTest.java` — seam unit tests (quote escaping, idempotent SQLite DDL + AUTOINCREMENT, retained PG DDL).

Modified:
- `java/src/main/java/dev/sprout/SeedExecutor.java` — inject `Dialect`; `ensureSproutTables()` emits `dialect.metadataDdl()`; four DML builders route identifiers through `dialect.quote(...)` and binds through `dialect.placeholder(i)`; **deleted** `quoteIdentifier` + `RESERVED_WORDS` (fix #4).
- `java/src/main/java/dev/sprout/Sprout.java` — `detectDialect(Connection)` (SQLite product → SqliteDialect, else PostgresDialect); explicit `apply(conn, seedFiles, Dialect)` overload; existing overloads auto-detect.
- `java/src/test/java/dev/sprout/SproutTest.java` — H2 URL `+ CASE_INSENSITIVE_IDENTIFIERS=TRUE` (always-quote gotcha); added `reservedWordTableAndColumnAreAlwaysQuoted` (fix #4 regression).
- `java/build.gradle.kts` — `testImplementation("org.xerial:sqlite-jdbc:3.45.3.0")` (test-scope).

Result: `./gradlew test` → 37 tests, 0 failures (18 conformance + 14 SproutTest + 5 DialectTest).

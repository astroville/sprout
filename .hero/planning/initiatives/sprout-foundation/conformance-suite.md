---
title: "Shared conformance suite under /conformance"
slug: conformance-suite
type: feature
status: done
size: large
parent: sprout-foundation
depends-on: [spec-format-doc, java-behavior-audit]
tags: [conformance, fixtures, testing, cross-language]
---
# Shared conformance suite under /conformance

## Context

Sprout is a YAML database-seeding engine that today exists only in Java
(`src/main/java/dev/sprout/`). The **Sprout Foundation** initiative
(`.hero/planning/initiatives/sprout-foundation/spec.md`) turns the *behavior* —
not the Java code — into the product, so native engines (Go, Rust, Python, TS,
C#) can be built and proven interchangeable.

Two upstream artifacts make this spec possible:

- **`spec-format-doc`** authored `/spec/format.md`, the single normative
  behavior spec. The user has fixed **CORRECTED** behavior for five of the
  catalog's latent issues (case-folding, decimal value-equality, `record_key`
  canonical JSON, always-quote identifiers, LF-normalized checksum). `format.md`
  defines the corrected rules; `java-conformance-wiring` backports them into
  Java. **This corpus asserts the corrected semantics, not Java's current bugs.**
- **`java-behavior-audit`** produced the Java Behavior Catalog
  (`.hero/knowledge/java-behavior-catalog.md`): 11 behavior areas plus 8 latent
  issues with file:line evidence. The catalog tells us exactly which Java
  behaviors are buggy so we can author fixtures that *catch* engines replicating
  those bugs.

This spec designs the **shared conformance corpus** under `/conformance`: a
language-agnostic test corpus every engine certifies against. The corpus is data
+ a contract, not code. Each language ships its own thin runner that loads the
corpus, drives its engine, and diffs against the expected-state manifests. A
conforming engine passes every case; a divergent one fails loudly.

The corpus is the **executable counterpart** of `format.md`: where `format.md`
states rules in prose, the corpus encodes the same rules as data an engine is
measured against.

## Goal

A populated `/conformance` tree containing: a SQLite `schema.sql`, a set of
self-contained fixture **case directories** (each with seed YAML(s), a
`seeds.list`, and an expected-final-state manifest), a single declarative
expected-state format, and a written **runner contract** any language harness
implements. The corpus covers the full apply-semantics surface and includes
**bug-catcher cases** that FAIL against today's buggy Java and PASS against the
corrected spec. "Done" = an engineer in any language can build a runner from the
contract alone, point it at `/conformance`, and get a deterministic per-case
pass/fail that is identical across all conforming engines — including the
second-apply idempotency check and the LF-normalized checksum behavior.

## Kickoff

The shared `/conformance` corpus — schema + fixture cases + expected-state
manifests + a language-neutral runner contract — that every Sprout engine
certifies against to prove behavioral equivalence. Asserts the CORRECTED
semantics (the five fixes), with bug-catcher cases that fail buggy Java.

**Status:** planning — design complete; corpus not yet built. `format.md` and
the behavior catalog are the source of truth for every expected value.

**Pick up at:** `/deliver conformance-suite` — create `/conformance/schema.sql`
and the case directories from the case catalog in this spec. Start with
`schema.sql` and the `01-upsert-insert-update-skip` case (fully worked below),
then the remaining cases. Every expected value traces to a `format.md` § or a
catalog §.

→ `.hero/planning/initiatives/sprout-foundation/conformance-suite.md`

**Files:** `.hero/planning/initiatives/sprout-foundation/spec-format-doc.md`,
`.hero/knowledge/java-behavior-catalog.md`,
`src/test/resources/db/seed/` (fixtures to adapt),
`src/test/java/dev/sprout/SproutTest.java`
**Skip:** Postgres/MySQL type representations — conformance is SQLite-only here;
cross-dialect coverage is a later concern.

## Approach

### Corpus is data, runners are per-language

The corpus is **declarative**: schema, seed YAMLs, manifests. No executable code
lives in `/conformance`. Each language repo implements one small runner against
the **runner contract** (below). This keeps the corpus a single source of truth
and prevents the runner logic from drifting per language.

### Assert corrected behavior, not Java's bugs

The `spec-format-doc` "Corrected vs Java behavior" table lists five fixes. The
corpus encodes the **corrected** outcome for each. Three cases are explicit
**bug-catchers** designed so a naive port that replicated Java would fail:

- **Case-folding (fix #1)** — a `userName` field must converge to **SKIPPED** on
  second apply. Buggy Java emits a spurious **UPDATED** every run.
- **Decimal value-equality (fix #2)** — YAML `1300` vs stored `1300.00` must be
  **equal** (no UPDATE). Buggy Java's scale-sensitive `BigDecimal.equals`
  reports a spurious **UPDATED** every run.
- **`record_key` canonical JSON (fix #3)** — `sprout_history.record_key` must be
  `{"code":"electronics"}`. Buggy Java stores `{code=electronics}`
  (`Map.toString()`).

The corpus does **not** test the always-quote fix (#4) or checksum LF
normalization (#5) as *bug-catchers* in the buggy-Java-fails sense at the SQL
level — but it **does** exercise both: a reserved-word table/column proves
quoting works at all (an engine that emits a bare reserved word fails on SQLite),
and the LF acceptance criterion plus a checksum-skip case prove the checksum is
deterministic.

### SQLite only — type representation is deliberately scoped

The catalog flags numeric/identifier behavior as partly `[LIB-JDBC]`
driver-dependent. Conformance pins **SQLite** as the single target so type
representation is fixed and cross-engine diffs are unambiguous. Postgres/MySQL
representation differences are **out of scope** here (see Risks). SQLite's
type-affinity model matters for two cases (decimal equality, value
representation in manifests) — the schema and manifest format below pin exact
representations so an engine cannot pass by luck.

### Manifests are the contract surface

The expected-state manifest is where conformance is won or lost. It must capture
**four** things per case, all order-independent where order is not semantically
meaningful: target-table rows, `sprout_checksum` rows, per-entry **outcomes in
order**, and `sprout_history` rows (including canonical-JSON `record_key`). The
format pins how nulls and decimals are represented so two engines produce
byte-identical diffs.

### Reuse the existing fixtures as a starting point

`V01_categories.yaml`, `V02_products.yaml`, `V03_cleanup.yaml`, and `seeds.list`
in `src/test/resources/db/seed/` already model category→product FK resolution,
`create` skip, and `delete`. Adapt them into cases `01`, `05`, `06`, and `09`
rather than inventing new shapes. The Java `SproutTest.java` assertions
(`applySeedsEndToEnd`, `idempotentOnSecondRun`, `checksumSkipsUnchangedFiles`,
`upsertUpdatesChangedValues`, `createActionSkipsExistingRecord`) are the
behavioral ground truth those cases encode — except where the user chose
corrected behavior.

## Changes

### 1. `/conformance/schema.sql` — the SQLite target schema

A single `schema.sql` loaded into a fresh in-memory SQLite DB before each case.
It defines the user (target) tables; the `sprout_checksum` / `sprout_history`
metadata tables are created **by the engine** under test (per `format.md` §11),
not by `schema.sql` — the runner asserts the engine created them. Tables:

- `category` — FK target with PK named `id` (mandated default, catalog §4):
  - `id INTEGER PRIMARY KEY AUTOINCREMENT`
  - `code TEXT UNIQUE NOT NULL`
  - `name TEXT NOT NULL`
  - `sort_order INTEGER DEFAULT 0` (proves partial-update leaves it untouched)
- `product` — FK child + DECIMAL value-equality surface:
  - `id INTEGER PRIMARY KEY AUTOINCREMENT`
  - `code TEXT UNIQUE NOT NULL`
  - `name TEXT NOT NULL`
  - `price DECIMAL(10,2)` (the decimal value-equality case targets this)
  - `category_id INTEGER REFERENCES category(id)`
- `account` — **mixed-case column** for the case-folding bug-catcher:
  - `id INTEGER PRIMARY KEY AUTOINCREMENT`
  - `email TEXT UNIQUE NOT NULL`
  - `"userName" TEXT` (column physically created mixed-case; the YAML field
    `userName` must fold to match it — case-folding governs comparison/identity)
- `membership` — **composite key** (no surrogate `id`; identity is two columns):
  - `tenant_id TEXT NOT NULL`
  - `code TEXT NOT NULL`
  - `role TEXT NOT NULL`
  - `PRIMARY KEY (tenant_id, code)` (proves composite-key WHERE order +
    composite `record_key`)
- `"order"` — **reserved-word table** with a **reserved-word column** for the
  always-quote requirement (catalog §9, format.md §14):
  - `id INTEGER PRIMARY KEY AUTOINCREMENT`
  - `code TEXT UNIQUE NOT NULL`
  - `"select" TEXT` (reserved-word column; an engine that emits it bare fails
    to parse on SQLite)

State at the top of `schema.sql` (as a SQL comment) that the metadata tables are
the engine's responsibility and are intentionally absent.

### 2. `/conformance/` layout

```
/conformance/
  README.md                       # points engineers at the runner contract + format.md
  schema.sql                      # the SQLite target schema (above)
  .gitattributes                  # *.yaml, *.list, *.yml -> text eol=lf  (see §5 below)
  cases/
    01-upsert-insert-update-skip/
      seeds.list
      V01_seed.yaml
      expected.yaml               # the expected-final-state manifest
    02-create-skip-if-exists/
      ...
    ...
  RUNNER.md                       # the language-neutral runner contract (Change 4)
```

Each case directory is **fully self-contained**: its own `seeds.list`, its own
seed YAML(s), and exactly one `expected.yaml`. A case is the unit of
pass/fail. Cases that need a pre-existing row (e.g. create-skip, update-changed)
declare it via a **`preload:`** block in `expected.yaml` (see Change 3) so the
runner seeds the DB before applying — no separate fixture mechanism.

### 3. Expected-final-state manifest format (`expected.yaml`)

**Chosen representation: one YAML manifest per case (`expected.yaml`).** YAML is
picked over JSON for human-authorability and because the seed inputs are already
YAML; the runner parses it with the same parser it already has. The manifest is
purely declarative and language-neutral. Top-level keys:

```yaml
# expected.yaml — schema for every case manifest
description: <one line: what this case proves>

# OPTIONAL: rows the runner INSERTs into the fresh DB *before* applying seeds,
# so the case can exercise update/skip/delete-of-existing paths. Same shape as
# `tables` below. Omitted when the case starts from an empty DB.
preload:
  <table>:
    - { <col>: <value>, ... }

# After a SINGLE apply of the case's seeds, the runner asserts:

# (a) per-entry outcomes, IN APPLY ORDER (across all files, post topo-sort).
#     Each entry: the file, table, identity, and expected outcome.
outcomes:
  - { file: V01_seed, table: category, key: { code: electronics }, outcome: INSERTED }
  - { file: V01_seed, table: category, key: { code: books },       outcome: SKIPPED  }

# (b) expected target-table rows. Order-INDEPENDENT match (the runner sorts
#     both sides by primary/identity columns before diffing). `id` columns that
#     auto-generate use the sentinel `"$auto"` — the runner asserts presence and
#     uniqueness but not the exact value (SQLite rowid is not portable).
tables:
  category:
    - { id: "$auto", code: electronics, name: Electronics, sort_order: 0 }
    - { id: "$auto", code: books,       name: Books,        sort_order: 0 }

# (c) expected sprout_checksum rows. `checksum` uses the sentinel "$present"
#     (the runner asserts a row exists with a 32-char lowercase-hex value) unless
#     the case pins an exact precomputed digest. file_name is the stripped name.
checksum:
  - { file_name: V01_seed, checksum: "$present" }

# (d) expected sprout_history rows, order-INDEPENDENT (sorted by
#     file_name,table_name,record_key,action). `record_key` is the CANONICAL
#     JSON string per format.md §11 — declaration order, no whitespace.
#     `id` and `applied_at` are not asserted.
history:
  - { file_name: V01_seed, table_name: category, record_key: '{"code":"electronics"}', action: inserted }
```

**Representation rules (so cross-language diffing is unambiguous):**

- **Null** is the YAML literal `null` (never empty string, never absent). A row
  asserting `price: null` means the column IS NULL; an *omitted* column key in
  a `tables` row means "do not assert that column" (lets a case ignore
  auto-generated or default columns it doesn't care about).
- **Decimals** are written in canonical fixed-point with the column's scale
  preserved as a **quoted string** to defeat YAML numeric coercion:
  `price: "1300.00"`. The runner compares the DB value to the manifest value by
  **numeric value** (per format.md §6), so `"1300.00"`, `"1300"`, and `"1.3e3"`
  all match a stored `1300.00`; the manifest SHOULD use the column-scale form
  for readability. (This mirrors the engine's own value-equality rule — the
  manifest comparator and the engine's change-detection comparator follow the
  same §6 numeric rule.)
- **Strings** are exact. `record_key` values are quoted YAML strings holding the
  literal canonical JSON (note the single-quote YAML wrapper around
  `'{"code":"electronics"}'`).
- **`action`** in `history` is the **lowercased** outcome name (`inserted`,
  `updated`, `deleted`) per catalog §10/format.md §11. SKIPPED and FAILED
  entries produce **no** history row — the manifest must not list them.
- **`outcome`** in `outcomes` is the UPPERCASE outcome enum
  (`INSERTED|UPDATED|DELETED|SKIPPED|FAILED`).
- **Sentinels:** `"$auto"` (auto-generated id, presence+uniqueness only),
  `"$present"` (checksum row exists with a valid 32-hex value), `"$absent"`
  (used in `checksum` to assert NO row exists for a file_name, e.g. the rollback
  case).

### 4. `/conformance/RUNNER.md` — the runner contract

A prose document (committed in the corpus) defining what every language harness
MUST do. The contract:

**Per case, the runner MUST:**

1. **Fresh DB.** Open a brand-new in-memory SQLite database. Execute
   `schema.sql` verbatim. Do **not** create the metadata tables — the engine
   does that.
2. **Preload.** If `expected.yaml` has a `preload:` block, INSERT those rows
   into the target tables (direct SQL, bypassing the engine).
3. **First apply.** Drive the engine to apply the case's `seeds.list` against
   the DB (the engine discovers, topo-sorts, resolves FKs, executes per file in
   a transaction — all per `format.md`). Capture the returned per-entry
   outcomes in order.
4. **Diff first apply** against `expected.yaml`:
   - returned outcomes == `outcomes` (exact sequence, including FAILED);
   - target-table rows == `tables` (order-independent, `$auto`/omitted-column
     rules);
   - `sprout_checksum` == `checksum` (`$present`/`$absent`/exact);
   - `sprout_history` == `history` (order-independent, canonical-JSON
     `record_key`, lowercased `action`).
   Any mismatch ⇒ **case FAIL** (report which of the four surfaces diverged).
5. **Second apply (idempotency).** Apply the **same** `seeds.list` a second
   time without modifying the DB. Assert:
   - every **file** is **SKIPPED via checksum** (unchanged bytes ⇒ engine skips
     the file entirely; the engine returns no entry results for it), **OR** —
     when a case opts out of checksum-skip via a `second_apply: entries` flag —
     every **entry** reports **SKIPPED**. Default expectation is
     file-level checksum skip. A case sets `second_apply: entries` only when it
     specifically tests entry-level idempotency with checksums bypassed (the
     `force`-apply path).
   - target-table rows, `sprout_checksum`, and `sprout_history` are **unchanged**
     from the post-first-apply state (no new history rows, no row churn).
   Any change ⇒ **case FAIL** (idempotency violation).
6. **Report.** Emit a per-case PASS/FAIL line and an overall summary. A
   language "passes the corpus" iff **every** case passes both applies. The
   runner SHOULD emit a machine-readable list of `{case, pass, failed_surface}`
   so cross-engine results are comparable. The corpus is the source of truth for
   *which* cases exist; each engine reports *which it passes*.

**The contract MUST state:**
- The DB is **in-memory SQLite**, fresh per case (no shared state, no ordering
  dependence between cases).
- Identifier quoting is the engine's job (always-quote, format.md §14); the
  runner asserts behavior via the reserved-word case, not by inspecting SQL.
- The runner compares **decimals by numeric value** and **nulls explicitly**,
  per the representation rules in Change 3.
- `applied_at` / `id` timestamp+identity columns are **never** asserted.

### 5. LF line-ending acceptance criterion

The checksum is MD5 over **LF-normalized** bytes (format.md §12). A fixture
committed with CRLF would *parse* fine but its on-disk bytes differ — and an
engine that has NOT yet implemented LF-normalization, or a runner that reads raw
bytes on Windows, must still see the LF-normalized digest. To make the corpus
deterministic across platforms:

- Add `/conformance/.gitattributes` forcing `*.yaml`, `*.yml`, `*.list`, and
  `*.sql` to `text eol=lf` so every checkout materializes LF on disk. This is
  the corpus-local enforcement; it composes with `repo-restructure`'s root
  `.gitattributes` (this spec owns the `/conformance/**` rules).
- All fixture files MUST be committed with LF and a single trailing newline.
- Document in `RUNNER.md` that a CRLF fixture breaks checksum determinism and is
  a corpus defect — a CI check (`git ls-files --eol`) SHOULD assert no
  `/conformance` fixture is CRLF.

### Delivered files

Built by `/deliver conformance-suite`:

- `conformance/schema.sql` — SQLite target schema (category, product+FK, account
  with mixed-case `"userName"`, composite-key membership, reserved-word `"order"`
  with `"select"`, DECIMAL price); metadata tables intentionally absent.
- `conformance/.gitattributes` — forces `*.yaml`/`*.yml`/`*.list`/`*.sql` to
  `text eol=lf`.
- `conformance/RUNNER.md` — language-neutral runner contract (fresh in-memory
  SQLite → schema → preload → first apply + four-surface diff → second apply
  idempotency), including the normative comparison algorithm.
- `conformance/README.md` — updated to point at `RUNNER.md` and `/spec/format.md`.
- `conformance/cases/01..18/` — all 18 catalog cases, each with `seeds.list`,
  seed YAML(s), and `expected.yaml`. Bug-catchers 12/13/14 encode the corrected
  semantics (case-fold SKIP, decimal value-equality SKIP, canonical-JSON
  record_key).

## Case catalog

Each case is a directory under `/conformance/cases/`. The table maps each case
to the rule it proves and the relevant `format.md` §/catalog §.

| # | Case dir | Proves | Ref |
|---|---|---|---|
| 01 | `upsert-insert-update-skip` | upsert: absent→INSERTED, changed→UPDATED (only changed field), unchanged→SKIPPED | fmt §5/§9, cat §5/§11 |
| 02 | `create-skip-if-exists` | create on existing row → SKIPPED, **existing row left untouched** even though seed data differs | fmt §5, cat §5 |
| 03 | `create-insert-when-absent` | create on empty table → INSERTED full resolved set | fmt §5 |
| 04 | `delete-present` | delete with matching row → DELETED | fmt §5, cat §5 |
| 05 | `delete-absent` | delete, non-empty `match`, no row → SKIPPED (idempotent) | fmt §5, cat §5 |
| 06 | `delete-empty-match` | delete with empty/absent `match` → SKIPPED, **MUST NOT delete all rows** | fmt §5, cat §5 (latent #8) |
| 07 | `fk-resolution-success` | nested-map `category: {code: electronics}` → `category_id` resolved; INSERT writes the FK column | fmt §8, cat §4 |
| 08 | `fk-missing-rollback` | missing referenced row → entry **FAILED** → whole-file rollback (**nothing** from that file persists; checksum `$absent`) | fmt §8/§10, cat §4/§6 |
| 09 | `multi-file-depends-on` | V01→V02→V03 topo order via `dependsOn`; FK across files; delete in last file; manifest order tie-break | fmt §13, cat §8 |
| 10 | `checksum-reapply-skip` | second apply of unchanged bytes → **file SKIPPED via checksum**, no entry results, no new history | fmt §12, cat §7 |
| 11 | `idempotency-force-entries` | with checksum bypassed (`second_apply: entries`), every entry → SKIPPED on re-apply | fmt §5/§6/§7 |
| 12 | `case-folding-username` **(bug-catcher)** | `userName` (mixed case) vs `"userName"` column: first apply INSERTED, **second apply SKIPPED — NOT a spurious UPDATE** | fmt §7, cat §2, fix #1 |
| 13 | `decimal-value-equality` **(bug-catcher)** | preload `price=1300.00`; upsert `price: 1300` → **SKIPPED** (no UPDATE), proving value-equality | fmt §6, cat §1, fix #2 |
| 14 | `record-key-canonical-json` **(bug-catcher)** | history `record_key` == `{"code":"electronics"}` (single) and `{"tenant_id":"acme","code":"x"}` (composite, declaration order) — **NOT** `Map.toString()` | fmt §11, cat §10, fix #3 |
| 15 | `reserved-word-quoting` | seed into table `order` with column `select` → always-quoted, INSERT succeeds on SQLite | fmt §14, cat §9, fix #4 |
| 16 | `null-handling` | `null` in data inserts NULL; null-vs-null on re-apply → no change (SKIPPED); null-vs-value → change | fmt §6, cat §1 |
| 17 | `partial-update-untouched` | preload a row with `sort_order=5`; upsert without `sort_order` → only changed field updated, `sort_order` stays 5 (never nulled) | fmt §9, cat §11 |
| 18 | `composite-key` | `key: [tenant_id, code]` into `membership`: WHERE in declaration order; composite `record_key` in declaration order | fmt §9/§11, cat §3/§11 |

**Bug-catchers (12, 13, 14)** are the cases that PASS against the corrected spec
and FAIL against today's buggy Java — the constraint that drives this spec.

## Worked example — case `01-upsert-insert-update-skip`

A complete case directory illustrating the format. It exercises all three upsert
outcomes in one apply by preloading two rows.

**`/conformance/cases/01-upsert-insert-update-skip/seeds.list`**
```
# upsert: insert / update-changed / skip-unchanged
V01_seed.yaml
```

**`/conformance/cases/01-upsert-insert-update-skip/V01_seed.yaml`**
```yaml
seed:
  category:
    # books: preloaded with same name -> SKIPPED (unchanged)
    - key: code
      data:
        code: books
        name: Books
    # electronics: preloaded with 'Old Name' -> UPDATED (only name changes)
    - key: code
      data:
        code: electronics
        name: Electronics
    # toys: absent -> INSERTED
    - key: code
      data:
        code: toys
        name: Toys
```

**`/conformance/cases/01-upsert-insert-update-skip/expected.yaml`**
```yaml
description: >
  upsert exercises all three outcomes: SKIPPED on unchanged, UPDATED on a single
  changed field (sort_order untouched), INSERTED when absent. Second apply is a
  checksum-level file skip.

preload:
  category:
    - { code: books,       name: Books,    sort_order: 0 }
    - { code: electronics, name: "Old Name", sort_order: 7 }

outcomes:
  - { file: V01_seed, table: category, key: { code: books },       outcome: SKIPPED  }
  - { file: V01_seed, table: category, key: { code: electronics }, outcome: UPDATED  }
  - { file: V01_seed, table: category, key: { code: toys },        outcome: INSERTED }

tables:
  category:
    - { id: "$auto", code: books,       name: Books,       sort_order: 0 }
    # name updated to 'Electronics'; sort_order STAYS 7 (partial update, not nulled)
    - { id: "$auto", code: electronics, name: Electronics, sort_order: 7 }
    - { id: "$auto", code: toys,        name: Toys,        sort_order: 0 }

checksum:
  - { file_name: V01_seed, checksum: "$present" }

history:
  # SKIPPED 'books' produces NO history row. Only UPDATED + INSERTED do.
  - { file_name: V01_seed, table_name: category, record_key: '{"code":"electronics"}', action: updated  }
  - { file_name: V01_seed, table_name: category, record_key: '{"code":"toys"}',        action: inserted }
```

The runner: loads `schema.sql`, preloads `books`/`electronics`, applies
`V01_seed`, diffs the three surfaces, then applies a second time and asserts the
file is checksum-skipped with no new history and unchanged rows.

## Acceptance Criteria

- THE SYSTEM SHALL provide `/conformance/schema.sql` defining `category`,
  `product` (FK to `category`), `account` (mixed-case `"userName"` column),
  `membership` (composite primary key), and `"order"` (reserved-word table with
  reserved-word column `"select"`), and SHALL NOT create the metadata tables.
- THE SYSTEM SHALL provide one self-contained case directory per catalog case
  (cases 01–18), each containing its `seeds.list`, seed YAML(s), and exactly one
  `expected.yaml`.
- THE SYSTEM SHALL define a single declarative expected-state format capturing,
  per case: per-entry outcomes in apply order, expected target-table rows
  (order-independent), expected `sprout_checksum` rows, and expected
  `sprout_history` rows including canonical-JSON `record_key`.
- THE SYSTEM SHALL represent nulls as the literal `null`, decimals as
  value-comparable scale-preserving strings, and `record_key` as the canonical
  JSON string in key-declaration order, so cross-language diffing is
  unambiguous.
- THE SYSTEM SHALL provide a language-neutral runner contract requiring: fresh
  in-memory SQLite + `schema.sql`, optional preload, first apply + four-surface
  diff, then a second apply asserting all-SKIPPED idempotency and no state
  change.
- WHEN an upsert re-applies a field named `userName` (mixed case) THE SYSTEM
  SHALL expect SKIPPED on the second apply, not a spurious UPDATED (proves
  case-folding fix #1).
- WHEN an upsert seeds `price: 1300` against a stored `1300.00` THE SYSTEM SHALL
  expect no change / SKIPPED (proves decimal value-equality fix #2).
- THE SYSTEM SHALL expect `sprout_history.record_key` to be canonical JSON
  (e.g. `{"code":"electronics"}`), not Java `Map.toString()` (proves
  `record_key` fix #3).
- IF a referenced FK row is missing THEN THE SYSTEM SHALL expect the entry
  FAILED, the whole file rolled back (no rows from that file persisted), and the
  checksum row absent.
- WHEN a delete has an empty or absent `match` THE SYSTEM SHALL expect SKIPPED
  and SHALL NOT expect any rows deleted.
- THE SYSTEM SHALL commit all `/conformance` fixture files with LF line endings
  and a single trailing newline, enforced by a `/conformance/.gitattributes`
  forcing `*.yaml`/`*.yml`/`*.list`/`*.sql` to `text eol=lf`.
- WHEN any conforming engine runs the corpus THE SYSTEM SHALL yield an identical
  per-case pass result across all engines.

## Boundaries

- **Not** authoring the per-language runners. This spec ships the corpus + the
  `RUNNER.md` contract; each engine repo implements its own runner.
- **Not** backporting the five fixes into Java — that is
  `java-conformance-wiring`. This corpus *asserts* the corrected behavior; making
  Java pass is the wiring spec's job. (Until then, the three bug-catcher cases
  are expected to FAIL against unpatched Java — that is the point.)
- **Not** covering Postgres or MySQL. Conformance is SQLite-only; cross-dialect
  type representation is deliberately out of scope (Risks).
- **Not** specifying identifier quote chars or metadata-table DDL — those are
  `dialect-seam` / `format.md` §14. The corpus asserts *behavior* (reserved-word
  insert succeeds), not the SQL text.
- **Not** re-deriving behavior. Every expected value traces to a `format.md` § or
  a catalog §; no new semantics are invented here.
- **Not** testing the `dependsOn` cycle / missing-target hard errors as cases —
  those are load-time exceptions, not apply outcomes; they belong to engine
  unit tests, not the apply-diff corpus. (Optionally add a `19-load-errors` case
  later if the runner contract is extended to assert thrown load errors.)

## Risks

- **SQLite type affinity vs DECIMAL.** SQLite has no true DECIMAL type — a
  `DECIMAL(10,2)` column has NUMERIC affinity and may store `1300.0` or
  `1300.00` depending on the inserted literal. The decimal-equality case (13)
  must pin the preload value and assert by **numeric value**, not text, or it
  could pass/fail by SQLite storage accident rather than by the engine's §6
  comparator. The manifest comparator MUST use numeric-value equality for the
  `price` column. Mitigation: preload `price` via a SQL literal `1300.00`, and
  have the runner read it back as a number for comparison.
- **Auto-increment id portability.** SQLite `AUTOINCREMENT` rowids are not
  portable across engines/runs; the `$auto` sentinel exists so cases never
  assert exact ids. Risk if a case author hardcodes an id — guard in review.
- **Cross-dialect representation deliberately excluded.** Pinning SQLite means a
  Postgres engine could pass the SQLite corpus yet diverge on Postgres type
  representation (e.g. NUMERIC text form, identifier case). This is an
  **accepted** scope cut: conformance here proves *apply semantics*, not
  dialect-specific type marshaling. A future `dialect-conformance` spec can add
  Postgres/MySQL targets. State this explicitly in `RUNNER.md`.
- **Bug-catchers fail against unpatched Java.** Cases 12–14 will FAIL until
  `java-conformance-wiring` lands the fixes. This is intended, but a CI that
  runs the corpus against Java *before* the wiring spec will show red. Sequence:
  land the corpus, then wiring; or gate the corpus run on the wiring spec.
- **Checksum determinism hinges on LF.** A single CRLF fixture silently changes
  a digest and breaks case 10/the second-apply skip cross-platform. The
  `.gitattributes` + the `git ls-files --eol` CI check are the guard; if either
  is missing the failure is platform-specific and hard to debug.
- **Manifest comparator drift.** If each language's runner implements the
  order-independent / null / decimal comparison slightly differently, "identical
  pass result" is undermined. `RUNNER.md` MUST specify the comparison algorithm
  precisely (sort keys, numeric-value decimal compare, explicit-null) so every
  runner diffs identically.

## Validation

- **Corpus completeness check.** Confirm a case directory exists for every row
  in the case catalog (01–18), each with `seeds.list`, seed YAML(s), and
  `expected.yaml`.
- **Bug-catcher proof.** Run cases 12, 13, 14 against the **current unpatched**
  Java engine and confirm they **FAIL** (spurious UPDATE on `userName`, spurious
  UPDATE on `1300` vs `1300.00`, `{code=electronics}` record_key). Then confirm
  they **PASS** once `java-conformance-wiring` lands. This is the primary proof
  the corpus asserts corrected behavior, not Java's bugs.
- **Reference-runner spot check.** Implement one reference runner (Java, reusing
  the H2/SQLite harness shape from `SproutTest.java` but pointed at in-memory
  SQLite) and run the full corpus; every non-bug-catcher case passes against
  unpatched Java, and all cases pass against patched Java.
- **LF enforcement.** Run `git ls-files --eol conformance/` and confirm no
  fixture reports `crlf`/`mixed`. Confirm `/conformance/.gitattributes` forces
  `eol=lf` for the fixture extensions.
- **Idempotency surface.** For every case, confirm the second apply produces no
  new `sprout_history` rows and no target-table churn.
- **Manifest-format self-containment.** A reviewer who has read only `RUNNER.md`
  and one `expected.yaml` can state the expected DB state without reading the
  seed YAML — i.e. the manifest fully specifies the assertion.

---
title: "Normative spec — /spec/format.md"
slug: spec-format-doc
type: feature
status: planning
size: large
parent: sprout-foundation
depends-on: [java-behavior-audit]
tags: [spec, normative, format]
---
# Normative spec — /spec/format.md

## Context

This is the keystone deliverable of the **Sprout Foundation** initiative
(`.hero/planning/initiatives/sprout-foundation/spec.md`). Sprout is a YAML
database-seeding engine that exists today only in Java
(`src/main/java/dev/sprout/`). The polyglot program will grow native engines in
Go, Rust, Python, TypeScript, and C#. For those engines to be interchangeable,
the **behavior** — not the Java code — must become the product.

The behavior has already been characterized. `java-behavior-audit` produced the
**Java Behavior Catalog** (`.hero/knowledge/java-behavior-catalog.md`): 11
behavior areas, each with file:line evidence, a worked example, and a normative
cross-language rule, plus a "Latent issues" list of 8 corners where the Java
behavior is arguably wrong or accidental.

This spec designs `/spec/format.md` — the single normative document every engine
implements. The whole deliverable is a **prose document**. There is no runtime
code in this spec; the build artifact is one markdown file under `/spec/`. This
design therefore embeds the complete section-by-section outline of `format.md`
and a drafted skeleton, so authoring it is mechanical.

`format.md` is the source of truth that gates two downstream specs directly
(`seed-json-schema`, `dialect-seam`) and one more transitively
(`conformance-suite`), and is the reference for every future port. If it is
ambiguous, two conforming engines can diverge silently.

### Decisions already fixed with the user (CORRECTED behavior)

The catalog documents what Java *does today*. For five of the eight latent
issues, the user has decided the Java behavior is a **bug to be fixed**.
`format.md` defines the **corrected** behavior, and `java-conformance-wiring`
backports each fix into the Java engine so Java stays the reference
implementation. These five decisions are encoded verbatim below and listed
together in **§ Corrected vs Java behavior** so the backport spec knows exactly
what to change:

1. **Case-folding** (catalog §2) — normalize both sides: lowercase data/`_id`
   keys before comparing against the (already-lowercased) existing columns.
   `userName` matches `username`; no spurious UPDATE.
2. **Decimal equality** (§1) — value-based numeric equality: `1300` == `1300.00`
   == `1.3e3`. Replace Java's scale-sensitive `BigDecimal.equals` with
   `compareTo`-style value equality.
3. **`record_key` serialization** (§6) — canonical JSON with key-declaration
   order, not Java `Map.toString()`.
4. **Identifier quoting** (§9) — always-quote using the dialect's quote char,
   with proper escaping. Drop Java's partial reserved-word set.
5. **Checksum** (§7) — MD5 over the file bytes **with line endings normalized to
   LF** before hashing, lowercase hex.

Everything else in the catalog is replicated as-is (the corner behaviors that are
correct, and the three remaining latent issues that are deliberately *kept*:
hardcoded `id` PK, DDL dialect lock-in moved behind a seam, and the hard-failure
behaviors).

## Goal

Author `/spec/format.md`: a normative document precise enough that an engineer in
any language can build a conforming Sprout engine from it **alone**, without
reading the Java source. It encodes every corner-case decision from the behavior
catalog as an explicit MUST-level rule, defines the five corrected behaviors, and
describes a structure machine-validatable enough that `seed-json-schema` can be
derived from §3–§4 directly. "Done" = a reviewer can point at any of the 11
catalog behavior areas and the 8 latent issues and find each one explicitly
decided in `format.md`, with a rule and a worked example.

## Kickoff

The normative `/spec/format.md` — the seed-file format and apply-semantics spec
every Sprout engine (Java now, Go/Rust/Python/TS/C# later) implements from
scratch. Encodes the behavior catalog's decisions as MUST rules, including the
five Java bugs we're fixing-and-backporting.

**Status:** planning — design complete; `format.md` not yet written. The full
section outline and a drafted skeleton live in this spec, so delivery is
mechanical.

**Pick up at:** `/deliver spec-format-doc` — write `/spec/format.md` from the
drafted skeleton in this spec's "Drafted skeleton of format.md" section. Fill
each `§` with the rule + worked example already specified here. Do not invent new
behavior; every decision is fixed. Then cross-check every catalog §1–§11 and all
8 latent issues are covered.

→ `.hero/planning/initiatives/sprout-foundation/spec-format-doc.md`

**Files:** `.hero/knowledge/java-behavior-catalog.md` (the reference for every
rule), `src/main/java/dev/sprout/SeedExecutor.java`,
`src/main/java/dev/sprout/SeedLoader.java`,
`src/main/java/dev/sprout/SeedFile.java`
**Skip:** specifying per-dialect DDL or quote chars here — that's `dialect-seam`.
`format.md` only declares the seam exists and what it must cover.

## Approach

`format.md` is a **normative specification document**, so it follows
spec-document conventions, not code conventions:

- **RFC 2119 keywords** (MUST / MUST NOT / SHALL / SHOULD / MAY) for every
  conformance requirement. The catalog's "normative cross-language rule"
  paragraphs become numbered MUST clauses.
- **Rule + worked example per behavior.** Each section states the rule, then a
  concrete YAML→SQL or YAML→outcome example. The catalog already supplies the
  examples; lift and tighten them.
- **Implementation-neutral.** No Java types (`BigDecimal`, `LinkedHashMap`),
  no JDBC. Describe the *engine's normalization* of driver/parser variance,
  not the variance itself. Where a behavior depends on the YAML parser's
  scalar typing or the DB driver's column typing, specify the engine's
  required handling of *both* numeric and string inputs so the rule holds
  regardless of how a given parser/driver types a value (this is the catalog's
  `[LIB-YAML]`/`[LIB-JDBC]` seam, pulled to the engine boundary).
- **Dialect seam referenced, not specified.** Identifier quoting (§9) and
  metadata-table DDL (§10) are dialect concerns. `format.md` states the
  *logical* requirement and the *contract the seam must satisfy*; the concrete
  per-dialect behavior belongs to `dialect-seam`.
- **Schema-shaped structure.** §3 (file structure) and §4 (entry shape) are
  written so a JSON-Schema (`seed-json-schema`) can be mechanically derived:
  every field's type, required-ness, and allowed values are stated explicitly.

The document is the corrected behavior. Where corrected differs from Java, the
section says so inline ("Java currently …; the corrected rule is …") **and** the
deviation is collected in § "Corrected vs Java behavior" for the backport spec.

### Document section map

`format.md` is organized as 13 top-level sections. The numbering below is the
target structure of the document itself (not the catalog's):

1. Scope & conformance language
2. Terminology
3. File structure (`dependsOn`, `seed:`)
4. Entry shape (`key`, `action`, `data`, `match`)
5. Actions, state machines & the five outcomes
6. Value semantics: numeric equality, null/missing, string vs numeric
7. Column & field case-folding
8. Foreign-key resolution
9. Partial-update vs insert payload semantics
10. Per-file transaction & rollback
11. Metadata tables (logical schema) & `record_key` serialization
12. Checksum & applied-state
13. Discovery & ordering
14. Identifier quoting & the dialect seam

(14 sections; "§N" below refers to this `format.md` numbering. Catalog areas are
written "catalog §N".)

## Changes

The single build artifact is `/spec/format.md`. Delivery writes that one file
from the outline and skeleton below. (`/spec/` is created by `repo-restructure`;
do **not** create it as part of this design.)

The normative content of each section, stated as rule + worked example, is the
substance of this spec. Delivery transcribes these into `format.md` prose.

### §1 — Scope & conformance language

**Rule.** State that `format.md` is the single normative spec for the Sprout seed
format and apply semantics; that every engine MUST conform; that conformance is
verified by the shared corpus (`conformance-suite`). Define RFC 2119 keywords.
State that where this document and any implementation disagree, this document
wins and the implementation is non-conforming (including Java — Java is the
reference impl *because* it is kept conformant, not because it defines behavior).

### §2 — Terminology

Define: **seed file**, **manifest** (`seeds.list`), **entry**, **table**,
**key**, **match**, **data**, **FK directive**, **resolved data**, **outcome**,
**dialect**, **dialect seam**, **applied state**, **checksum**. One sentence each.

### §3 — File structure

**Rule.** A seed file is a YAML document with two recognized top-level keys:

- `dependsOn`: optional list of seed-file *names* (strings). Absent → no
  dependencies. MUST be a list of strings if present.
- `seed`: required map of `table-name → list-of-entries`. Table order in the map
  is significant (document order, §13). Each value MUST be a list.

No other top-level keys are defined; engines SHOULD ignore unknown top-level keys
or MAY reject them (state which — recommend **ignore** for forward-compatibility,
but this is a normative pick: choose **reject unknown top-level keys** is *not*
mandated; mandate **ignore**). Decide and state one. **Decision: ignore unknown
top-level keys.**

**Worked example.**
```yaml
dependsOn: [V01_categories]
seed:
  product:
    - key: code
      data: { code: laptop-1, name: Laptop, category: { code: electronics } }
```

### §4 — Entry shape

**Rule.** Each entry is a map with these fields:

| Field | Type | Required | Meaning |
|---|---|---|---|
| `key` | string OR list-of-strings | required for `upsert`/`create`; ignored for `delete` | identity columns sourced from `data` |
| `action` | string | optional, default `upsert` | one of `upsert`, `create`, `delete`, `ensure_absent` (case-insensitive) |
| `data` | map | required for `upsert`/`create` | column→value pairs; a map value is an FK directive (§8) |
| `match` | map | used by `delete` only | identity columns for the delete; scalars |

Normative MUSTs:
- `key` MUST be a string or a list of strings; any other type is a **load-time
  hard error** (catalog §3, latent issue 8 — kept).
- For `upsert`/`create`, each `key` field MUST be present in `data`; a missing
  key field FAILS the entry (→ file rollback). (Kept hard failure.)
- Key field **order** is significant: it determines WHERE-clause column order
  (§9 payload ordering).
- `action` matching is case-insensitive; `ensure_absent` is an alias of
  `delete`; an unknown action string is a **load-time hard error** that aborts
  the whole load (not a per-entry FAILED) (catalog §5, kept).

**Worked examples.**
- `key: code`, `data: {code: electronics, name: Electronics}` → identity
  `{code: electronics}`.
- `key: [tenant_id, code]`, `data` missing `tenant_id` → entry FAILED → file
  rollback.
- `action: ensure_absent`, `match: {code: obsolete}` → behaves exactly as
  `action: delete`.

### §5 — Actions, state machines & the five outcomes

**Rule.** Five outcomes: `INSERTED`, `UPDATED`, `DELETED`, `SKIPPED`, `FAILED`.
Three actions with exact state machines:

**UPSERT** (default):
1. Resolve FK directives in `data` (§8) → resolved data.
2. Find existing row by the key identity (from `data`).
3. Existing + no detected changes (§6/§7) → **SKIPPED**.
4. Existing + changes → UPDATE **only the changed fields** (§9) → **UPDATED**.
5. Absent → INSERT the full resolved data set (§9) → **INSERTED**.

**CREATE**:
1. Find existing row by key identity **before** resolving FKs.
2. Existing → **SKIPPED**, existing row left **completely untouched** (no merge,
   data ignored).
3. Absent → resolve FK directives → INSERT full resolved set → **INSERTED**.

(The FK-resolution-after-existence-check ordering is normative; catalog §5.)

**DELETE** (and `ensure_absent`):
1. Identity = `match` map (key is ignored).
2. Empty/absent `match` → **SKIPPED** (no-op; MUST NOT delete all rows) (kept
   hard rule, latent issue 8).
3. `match` non-empty but no row found → **SKIPPED**.
4. Row found → DELETE → **DELETED**.

Any thrown error in any branch → **FAILED** (→ file rollback, §10).

**Worked examples** (lift from catalog §5): upsert SKIPPED on unchanged,
UPDATED on changed name only, INSERTED when absent; create SKIPPED preserving
existing row even when seed data differs; delete DELETED when present then
SKIPPED when absent (idempotent).

### §6 — Value semantics: numeric equality, null/missing **(CORRECTED — fix #2)**

**Rule.** Change detection compares each resolved field's new value against the
existing stored value. The comparison is **value-based**, not
representation-based. Precisely, for a pair `(old, new)`:

1. Both `null` → **equal** (no change).
2. Exactly one `null` → **change**.
3. Both numeric → compare **by numeric value**: `1300`, `1300.00`, and `1.3e3`
   are all equal; trailing zeros and scale are irrelevant; integer vs decimal of
   the same value are equal.
4. Numeric vs string (one side numeric, the other a string) → **not equal**
   (never coerce across the type boundary).
5. String vs string → **exact** string equality.
6. Other scalar types (bool, etc.) → equality by value.

This MUST hold regardless of how the YAML parser types the scalar (int / long /
float / decimal / bigint) and regardless of how the DB driver types the column
(INT / BIGINT / NUMERIC / DECIMAL). The engine MUST normalize both sides into a
value-comparable numeric form before comparing.

**This corrects Java.** Java uses scale-sensitive `BigDecimal.equals`
(`new BigDecimal(n.toString())`, `SeedExecutor.java:325,335-338`), so `1300`
(scale 0) ≠ `1300.00` (scale 2) → spurious UPDATE every run. The corrected rule
uses `compareTo`-style value equality. Java backports this (§ Corrected vs Java).

**Worked example.** Seed `price: 1300` (YAML integer) against stored
`DECIMAL(10,2)` value `1300.00`: numeric-value compare → equal → **no change** →
SKIPPED. (Java today: spurious UPDATE every run.)

### §7 — Column & field case-folding **(CORRECTED — fix #1)**

**Rule.** Field-name comparison between a seed entry's `data`/`match` keys and the
existing row's columns MUST be **case-insensitive via lowercase normalization of
both sides**. The engine:
1. Builds the existing-row map with **lowercased** column names.
2. Lowercases each resolved-data key (including synthesized `<field>_id` keys
   from FK resolution, §8) before looking it up against the existing map and
   before emitting it into change detection.

So `userName` in YAML matches a `username` column; no spurious UPDATE; the entry
converges to SKIPPED on re-run.

**This corrects Java.** Java lowercases only the existing-row keys
(`SeedExecutor.java:230`) and keeps the original YAML case for resolved-data keys
(`:323`), so any non-lowercase YAML field misses the lookup → spurious UPDATE
every run (catalog §2, the priority finding). The corrected rule lowercases both
sides. Java backports this.

**Worked example.** `data: {userName: alice}` against existing column `username`
with value `alice`: lowercase both → `username` vs `username`, `alice` == `alice`
→ no change → SKIPPED. (Java today: UPDATED every run.)

**Note on SQL emission.** Case-folding governs *comparison/identity* only. The
actual identifier written into SQL is governed by §14 (always-quote). State that
the column name written in SQL is the name as it appears after case-folding
normalization (lowercase), quoted per the dialect.

### §8 — Foreign-key resolution

**Rule.** Within an entry's top-level `data` (only — no recursion into nested
maps), any field whose **value is a map** is an **FK directive**:
- lookup **table name = the field name**;
- lookup **criteria = the inner map**, all pairs AND-ed; criteria values MUST be
  **scalars** (a non-scalar criterion value is a **hard failure** → entry FAILED;
  kept, latent issue 8);
- the referenced row's primary key is read from the column named **`id`** (after
  case-folding, §7). The PK name defaults to `id`; it is documented as
  **configurable in a later spec** but `id` is the mandated default (kept, latent
  issue 6);
- the resolved output is a synthesized column **`<field>_id`** holding the
  referenced PK value; the original map-valued field is dropped from resolved
  data;
- a **missing referenced row is a hard failure** → entry FAILED → file rollback
  (kept).

Non-map values pass through unchanged. FK resolution applies to top-level `data`
only.

**Worked example.** `data: { code: laptop-1, name: Laptop, category: { code:
electronics } }` against a `category` table: lookup `SELECT … FROM category WHERE
code = 'electronics'` → row PK `id = 1` → resolved data becomes
`{ code: laptop-1, name: Laptop, category_id: 1 }`; the INSERT/UPDATE writes
`category_id`.

### §9 — Partial-update vs insert payload semantics

**Rule.**
- **INSERT** writes the **full resolved data set** — key fields + scalar fields +
  synthesized `<field>_id` FK columns — in **deterministic document/declaration
  order**. Columns not present rely on DB defaults; the engine MUST NOT
  fabricate values for absent columns.
- **UPDATE** sets **only the fields detected as changed** (§6/§7). It MUST NOT
  null or reset a column absent from the seed `data`, and MUST NOT include
  unchanged fields in the SET clause.
- The **WHERE** clause for SELECT/UPDATE/DELETE uses the identity columns only
  (key for upsert/create, match for delete), in declaration order.
- Column and value ordering MUST be deterministic and stable (declaration/
  document order) so emitted SQL is diff-able and conformance fixtures are
  comparable.

**Worked example.** Existing `category {id:1, code:electronics, name:'Old Name',
sort_order:5}`; seed upsert `{code: electronics, name: Electronics}` → changes =
`{name: Electronics}` → `UPDATE category SET "name" = 'Electronics' WHERE "code"
= 'electronics'`; `sort_order` and `code` untouched. INSERT path on an empty
table writes `("code", "name") VALUES ('electronics', 'Electronics')`; `id`
auto-generates, `sort_order` takes its DB default.

### §10 — Per-file transaction & rollback

**Rule.** Each seed file executes as a **single transaction**:
1. Begin a transaction (the engine MUST restore the caller's original
   autocommit/transaction mode afterward).
2. Process entries in document order. For each: execute, record the outcome.
   - On the **first FAILED** entry: **roll back the whole file**, stop processing
     remaining entries, return a file result with `success = false`, and **do NOT
     update the checksum** (so the file re-runs next invocation).
   - Otherwise, if history recording is enabled AND outcome ≠ SKIPPED: write one
     `sprout_history` row **inside the same transaction** (so a later rollback
     also discards earlier history rows).
3. After all entries succeed: update the checksum (§12) **inside the
   transaction**, then commit.

SKIPPED entries never produce a history row. The checksum is committed only on
full-file success.

**Worked example.** File `[A:INSERTED, B:FAILED, C:…]`: A inserts + writes
history; B fails → rollback erases A's insert and history; C never runs;
`success=false`; checksum not updated → file re-runs next time.

### §11 — Metadata tables & `record_key` serialization **(record_key CORRECTED — fix #3)**

**Rule (logical schema).** Two metadata tables, defined **logically** (column
names, semantics); the concrete DDL — identity/auto-increment clause, timestamp
type, `CREATE TABLE IF NOT EXISTS` — belongs to the **dialect seam** (§14). Both
MUST be created idempotently before any checksum/history access.

`sprout_checksum`:
| Column | Logical type | Notes |
|---|---|---|
| `file_name` | string, PK | seed file name (extension stripped) |
| `checksum` | string | lowercase hex MD5 (§12) |
| `applied_at` | timestamp | defaults to now |

`sprout_history`:
| Column | Logical type | Notes |
|---|---|---|
| `id` | auto-identity, PK | dialect-specific identity clause |
| `file_name` | string | |
| `table_name` | string | |
| `record_key` | string, width **1024** | canonical-JSON serialization (below) |
| `action` | string | lowercased outcome name |
| `applied_at` | timestamp | defaults to now |

**`record_key` serialization (CORRECTED).** The record key MUST be serialized as
**canonical JSON** with keys in **key-declaration order** — i.e. the order the
key/match columns are declared in the entry (which is also the WHERE-clause
order, §9). Format: a JSON object, no insignificant whitespace, keys in
declaration order, string values double-quoted with JSON escaping, numeric values
in their JSON numeric form.

- Single key: `key: code`, identity `{code: electronics}` →
  `{"code":"electronics"}`.
- Composite key: `key: [tenant_id, code]` → `{"tenant_id":"acme","code":"electronics"}`
  (declaration order, **not** sorted — mirrors WHERE-clause order).

**This corrects Java.** Java stores `result.key().toString()` — a Java
`LinkedHashMap.toString()` producing `{code=electronics}` /
`{tenant_id=acme, code=electronics}` (`SeedExecutor.java:347`), which is not JSON
and not portable. The corrected rule mandates canonical JSON so history rows are
identical across engines. Java backports this.

*(Rationale for key-declaration order over sorted: the WHERE clause already emits
columns in declaration order; using the same order for `record_key` keeps the
history row visually aligned with the SQL the engine ran, and avoids a second
ordering rule. State this rationale in `format.md`.)*

### §12 — Checksum & applied-state **(CORRECTED — fix #5)**

**Rule.** The checksum is **MD5 of the seed file's bytes with line endings
normalized to LF** (strip all `\r` bytes / convert `\r\n` and lone `\r` to `\n`),
computed on the **normalized byte stream before YAML parsing**, rendered as
**lowercase hex** (32 chars). The hash is over the normalized raw bytes — not the
parsed structure — so comments, key order, and whitespace (other than line-ending
style) still affect it.

Applied-state: keyed on the seed file **name** (extension stripped). Compare the
stored `sprout_checksum.checksum` against the current file's checksum by string
equality. Equal → skip the file entirely. Different or absent → execute all
entries. A changed file re-runs **all** its entries; idempotency for changed
files relies on the action semantics (§5) being safely re-runnable.

**This corrects Java.** Java hashes the **raw bytes** including `\r`
(`SeedLoader.java:130-138,193-203`), so the same logical file checked out with
CRLF vs LF yields different checksums → no-op file re-runs cross-platform. The
corrected rule normalizes to LF first.

**Conformance + migration notes (MUST state in `format.md`):**
- Conformance fixtures MUST be stored with **LF** line endings (enforced via the
  repo's `.gitattributes`, owned by `conformance-suite`).
- This changes the digest of existing files relative to Java's current behavior.
  `java-conformance-wiring` MUST account for a **one-time re-hash on upgrade**:
  on first run after the fix, existing `sprout_checksum` rows computed under the
  old raw-byte rule will mismatch and the file will re-run once; because actions
  are idempotent this is safe, and the new (LF-normalized) checksum is then
  stored. State this explicitly so the behavior change is not mistaken for a bug.

**Worked example.** A file saved CRLF on Windows and LF on macOS: both normalize
to the same LF byte stream → same MD5 → no spurious re-run.

### §13 — Discovery & ordering

**Rule.**
- **Discovery.** Default base path `db/seed/` (with trailing separator). A
  `seeds.list` manifest lists seed files relative to the base path. The manifest
  is parsed UTF-8 line-by-line: each line is **trimmed**; **blank lines and lines
  starting with `#` are ignored**; every other line is a filename. A **missing
  manifest → empty result (no-op)**, not an error.
- **Name derivation.** A file's `name` = filename with a trailing `.yaml` or
  `.yml` stripped (regex `\.ya?ml$`, case as written).
- **Within-file ordering.** Entries execute in **document order**: tables in the
  `seed:` map's order, and within each table the entries-list order.
- **Across-file ordering.** Files are ordered by a **DFS topological sort over
  `dependsOn`** (dependencies first). For independent files (no ordering
  constraint between them), **manifest order is the deterministic tie-breaker**.
- **Hard errors.** A `dependsOn` **cycle** is a hard error; a `dependsOn` target
  **not present** in the loaded set is a hard error.

**Worked example.** `seeds.list` = `[# comment, V01_categories.yaml,
V02_products.yaml, V03_cleanup.yaml]`; V02 and V03 both
`dependsOn: [V01_categories]`. Names: `V01_categories`, `V02_products`,
`V03_cleanup`. Topo order: V01 before V02 and V03; V02/V03 keep manifest order
(V02 then V03).

### §14 — Identifier quoting & the dialect seam **(quoting CORRECTED — fix #4)**

**Rule (quoting, CORRECTED).** The engine MUST **always quote** identifiers
(table names, column names) using the **dialect's quote character**, with proper
**escaping of any embedded quote character** (the quote char doubled, per SQL
convention). It MUST NOT rely on a reserved-word list. The quote character is a
**dialect property**: ANSI double-quote (`"`) for SQLite and Postgres, backtick
(`` ` ``) for MySQL.

**This corrects Java.** Java quotes only words in a partial `RESERVED_WORDS` set
and only with double-quotes, no escaping (`SeedExecutor.java:376-390`) — breaks on
un-listed reserved words and on MySQL. The corrected rule is always-quote with a
dialect-supplied quote char and escaping; the reserved-word set is dropped. Java
backports this.

**Dialect seam (referenced, not specified here).** `format.md` declares that the
following are **dialect concerns** delegated to the dialect seam
(`dialect-seam` spec), and states the *contract* the seam MUST satisfy without
specifying any concrete dialect:
- the **identifier quote character** and escaping (above);
- the **metadata-table DDL**: the identity/auto-increment clause for
  `sprout_history.id`, the timestamp type and default, and idempotent
  `CREATE TABLE IF NOT EXISTS` (catalog §10, latent issue 7 — kept as a seam
  concern);
- any other SQL-syntax that varies by engine.

`format.md` MUST NOT enumerate per-dialect quote chars or DDL beyond naming
SQLite/Postgres/MySQL as illustrative examples of the quote-char property; the
concrete dialect implementations are `dialect-seam`'s deliverable.

## Corrected vs Java behavior (backport checklist for `java-conformance-wiring`)

Exactly five deviations from current Java. Each must be backported so Java stays
the reference implementation. (The other catalog corners are already correct in
Java and are replicated unchanged.)

| # | Area | Java today | Corrected rule | Java source to change |
|---|---|---|---|---|
| 1 | **Case-folding** (§7) | Lowercases existing-row keys only; resolved-data keys keep YAML case → non-lowercase fields miss the lookup → spurious UPDATE every run | Lowercase **both** sides (resolved-data + synthesized `_id` keys) before comparison | `SeedExecutor.java:230,306,323` (`detectChanges`/`resolveReferences`/`findRecord` key spaces) |
| 2 | **Decimal equality** (§6) | Scale-sensitive `BigDecimal.equals`: `1300` ≠ `1300.00` → spurious UPDATE | Value-based equality (`compareTo`-style): `1300` == `1300.00` == `1.3e3`; precise null/string/numeric rules per §6 | `SeedExecutor.java:325,335-338` (`detectChanges`/`normalize`) |
| 3 | **`record_key` serialization** (§11) | Java `Map.toString()` → `{code=electronics}` (not JSON, not portable) | Canonical JSON, key-declaration order → `{"code":"electronics"}` | `SeedExecutor.java:347` (`recordHistory`) |
| 4 | **Identifier quoting** (§14) | Quote only partial reserved-word set; double-quote only; no escaping | Always-quote with dialect quote char + escaping; drop reserved-word set | `SeedExecutor.java:376-390` + call sites `:216-217,238-239,256-259,271-272` |
| 5 | **Checksum** (§12) | MD5 of raw bytes incl. `\r` → CRLF/LF mismatch re-runs files | MD5 of LF-normalized bytes (strip `\r` before hashing); lowercase hex; one-time re-hash on upgrade | `SeedLoader.java:130-138,193-203` (`readResource`/`checksum`) |

**Kept (not deviations) — replicate Java as-is:** hardcoded `id` PK in FK
resolution (latent #6, default mandated, configurable later); metadata-table DDL
behind a dialect seam (latent #7); all hard-failure behaviors — unknown action →
load error, bad `key` type → error, missing key field → entry FAILED, empty
`match` on delete → SKIPPED, non-scalar FK criteria → hard failure (latent #8).

## Acceptance Criteria

- THE SYSTEM SHALL define the file structure (§3), entry shape (§4), the three
  actions and their state machines, and the five outcomes (§5) unambiguously,
  each with a worked example.
- THE SYSTEM SHALL state the FK resolution rule (§8) including table = field
  name, criteria = inner scalar map (AND-ed), output column `<field>_id`,
  referenced PK defaulting to `id`, missing-row and non-scalar-criteria hard
  failures.
- THE SYSTEM SHALL state the discovery + topo-sort + cycle/missing-dependency
  rules (§13) with manifest order as the deterministic tie-breaker.
- THE SYSTEM SHALL define numeric value-based equality (§6) such that `1300`,
  `1300.00`, and `1.3e3` compare equal, with precise both-null / one-null /
  numeric-vs-numeric / numeric-vs-string / string-vs-string rules.
- THE SYSTEM SHALL define case-folding (§7) as lowercase-both-sides normalization
  of data/`_id` keys against existing columns.
- THE SYSTEM SHALL define `record_key` serialization (§11) as canonical JSON in
  key-declaration order, with single- and composite-key examples.
- THE SYSTEM SHALL define the checksum (§12) as MD5 over LF-normalized file bytes
  rendered lowercase hex, computed before YAML parse, and state the LF-fixture
  requirement and the one-time upgrade re-hash.
- THE SYSTEM SHALL define identifier quoting (§14) as always-quote with a
  dialect-supplied quote char and escaping, and delegate concrete per-dialect
  quote chars and metadata DDL to the dialect seam without specifying them.
- THE SYSTEM SHALL describe `sprout_checksum` and `sprout_history` as logical
  schemas (§11) independent of dialect DDL, with `record_key` width 1024 holding
  the canonical-JSON form.
- THE SYSTEM SHALL specify partial-update semantics (§9): UPDATE sets only
  changed fields and never nulls omitted columns; INSERT writes the full resolved
  set in deterministic declaration order.
- THE SYSTEM SHALL specify per-file transaction/rollback (§10): first FAILED
  rolls back the whole file, stops remaining entries, and does not update the
  checksum; history rows are written inside the transaction for non-SKIPPED
  entries.
- THE SYSTEM SHALL list every corrected deviation from Java (the five fixes) in a
  dedicated section so `java-conformance-wiring` can backport them.
- THE SYSTEM SHALL explicitly decide **every** latent issue from the behavior
  catalog (all 8): each appears in `format.md` as either a corrected rule (#1–#5)
  or an explicitly-kept rule (hardcoded `id` PK, DDL-behind-seam, hard failures).
- THE SYSTEM SHALL state §3 and §4 with sufficient type/required/allowed-value
  precision that a JSON-Schema (`seed-json-schema`) can be derived mechanically —
  i.e. a JSON-Schema-able structure is implied.
- WHEN an engineer reads only `format.md` THE SYSTEM SHALL give them enough to
  build a conforming engine without consulting the Java source.

## Boundaries

- **Not** writing `/spec/format.md` under `/spec/` as part of this design — that
  directory is created by `repo-restructure` and the file is the *delivery*
  artifact of this spec. This design embeds the full outline + skeleton.
- **Not** specifying per-dialect quote characters, metadata-table DDL, or any
  concrete dialect behavior — that is `dialect-seam`. `format.md` only declares
  the seam and its contract.
- **Not** authoring the JSON-Schema — that is `seed-json-schema`, derived from
  §3/§4. This spec only ensures the structure is schema-derivable.
- **Not** building fixtures, the SQLite schema, the expected-state format, or the
  runner contract — that is `conformance-suite`.
- **Not** changing the Java engine — the five backports are `java-conformance-wiring`'s
  work; this spec only enumerates them.
- **Not** introducing new format features beyond what the catalog documents
  (no new actions, no new entry fields, no FK PK-name configurability *now* —
  documented as later).

## Risks

- **Over-specifying driver/parser-dependent behavior.** The catalog tags
  `[LIB-YAML]` (scalar typing) and `[LIB-JDBC]` (column typing) as
  library-defined. `format.md` MUST specify the engine's *normalization* of
  those inputs (§6's both-numeric / numeric-vs-string rules), not the inputs
  themselves. Pull the conformance line at the engine boundary. If `format.md`
  mandates a specific parser's typing, ports with different parsers can't conform.
- **Ambiguity that lets two engines diverge.** Every catalog implicit decision
  must become an explicit MUST. The acceptance criterion "every latent issue is
  explicitly decided" is the guard; deliver-time review must check all 8.
- **Ordering rules drift.** Three ordering rules must stay mutually consistent:
  WHERE-clause column order (§9), `record_key` key order (§11), and within-file
  entry order (§13). All three are **declaration/document order**; state this
  once and reference it so they cannot diverge.
- **Checksum migration surprise.** The LF-normalization fix changes existing
  digests. If `format.md` doesn't flag the one-time re-hash, `java-conformance-wiring`
  may read the re-run as a regression. The §12 migration note mitigates this.
- **Scope creep into the seam.** The temptation to "just specify SQLite quoting
  here" must be resisted — it would duplicate/contradict `dialect-seam`. Keep §14
  to the contract only.

## Validation

- **Catalog coverage check.** Walk all 11 catalog behavior areas and all 8 latent
  issues; confirm each maps to a `format.md` section with a rule + example. This
  is the primary acceptance gate.
- **Backport-list completeness.** Confirm the "Corrected vs Java behavior" table
  has exactly the five fixes, each with Java source line refs, and that the
  "Kept" list covers the remaining three latent issues.
- **Schema-derivability spot check.** Confirm §3/§4 state type, required-ness, and
  allowed values for every field — enough that `seed-json-schema` could be written
  from them without re-reading Java.
- **Self-containment review.** A reviewer who has *not* read the Java source reads
  `format.md` and confirms they could implement each behavior. Any "see the Java
  code" gap is a defect.
- **EARS/lint.** Run `hero spec lint spec-format-doc` to confirm acceptance
  criteria classify cleanly.

## Drafted skeleton of /spec/format.md

The following is the drafted skeleton delivery transcribes and fills. Each `§`
maps to the normative content above; the rule text and worked example are already
specified in `## Changes`, so filling this in is mechanical.

```markdown
# Sprout Seed Format & Apply Semantics — Normative Specification

> This is the single normative specification for the Sprout seed-file format and
> apply semantics. Every Sprout engine, in every language, MUST conform.
> Conformance is verified by the shared conformance corpus. Where this document
> and any implementation (including the Java reference engine) disagree, this
> document is authoritative and the implementation is non-conforming.

## 1. Scope & conformance language
- RFC 2119 keywords (MUST / MUST NOT / SHALL / SHOULD / MAY).
- This document is authoritative; conformance is verified by the corpus.

## 2. Terminology
- seed file, manifest, entry, table, key, match, data, FK directive, resolved
  data, outcome, dialect, dialect seam, applied state, checksum.

## 3. File structure
- Top-level `dependsOn` (optional list of strings) and `seed` (required map of
  table → list of entries). Table order significant. Unknown top-level keys
  ignored.
- [worked example]

## 4. Entry shape
- Field table: key / action / data / match — type, required-ness, meaning.
- key: string|list, hard error otherwise; key fields MUST be in data
  (upsert/create); key order significant.
- action: default upsert; case-insensitive; ensure_absent == delete; unknown =>
  load-time hard error.
- [worked examples]

## 5. Actions, state machines & outcomes
- Five outcomes: INSERTED / UPDATED / DELETED / SKIPPED / FAILED.
- UPSERT state machine.
- CREATE state machine (existence check before FK resolve; existing untouched).
- DELETE / ensure_absent state machine (empty match => SKIPPED, never delete-all).
- Any error => FAILED.
- [worked examples]

## 6. Value semantics — numeric equality & null handling  [CORRECTED]
- Value-based comparison rules: both-null, one-null, numeric==numeric (by value),
  numeric vs string (never equal), string==string (exact), other scalars.
- Normalize both sides regardless of parser/driver typing.
- Note: corrects Java's scale-sensitive BigDecimal.equals.
- [worked example: 1300 vs 1300.00]

## 7. Column & field case-folding  [CORRECTED]
- Lowercase BOTH sides (existing columns + resolved-data keys incl. `_id`).
- Governs comparison/identity only; SQL emission per §14.
- Note: corrects Java's one-sided lowercasing.
- [worked example: userName vs username]

## 8. Foreign-key resolution
- Map-valued data field => FK directive: table = field, criteria = inner scalar
  map (AND-ed), output `<field>_id` = referenced `id` (case-folded).
- Missing row => hard failure; non-scalar criteria => hard failure; top-level
  data only; `id` PK default (configurable later).
- [worked example: category: {code: electronics} => category_id]

## 9. Payload semantics — insert vs partial update
- INSERT writes full resolved set in declaration order.
- UPDATE sets only changed fields; never nulls omitted columns.
- WHERE uses identity columns in declaration order.
- Deterministic ordering for diff-ability.
- [worked example]

## 10. Per-file transaction & rollback
- One transaction per file; restore caller autocommit.
- First FAILED => rollback whole file, stop remaining, success=false, checksum
  NOT updated.
- History rows for non-SKIPPED entries, inside the transaction.
- Checksum update + commit only on full success.
- [worked example: A inserted, B failed, C skipped]

## 11. Metadata tables & record_key serialization  [record_key CORRECTED]
- Logical schema for sprout_checksum and sprout_history (DDL => dialect seam).
- record_key: canonical JSON, key-declaration order, width 1024.
- Note: corrects Java Map.toString().
- [worked examples: single + composite key]

## 12. Checksum & applied-state  [CORRECTED]
- MD5 over LF-normalized bytes (strip \r), before parse, lowercase hex.
- Applied-state keyed on file name; string-equality compare; changed => re-run
  all entries.
- Conformance fixtures MUST be LF; one-time re-hash on upgrade.
- Note: corrects Java's raw-byte hashing.
- [worked example: CRLF vs LF same digest]

## 13. Discovery & ordering
- Base path db/seed/; seeds.list manifest (trim, ignore blank/`#`); missing
  manifest => no-op.
- name = filename minus `.ya?ml`.
- Within-file: document order. Across-file: DFS topo-sort over dependsOn,
  manifest order as tie-breaker.
- Cycle and missing-dependency => hard errors.
- [worked example: V01/V02/V03]

## 14. Identifier quoting & the dialect seam  [quoting CORRECTED]
- Always-quote identifiers with the dialect's quote char + escaping; drop
  reserved-word set.
- Dialect seam contract: quote char, metadata-table DDL (identity/timestamp/
  IF NOT EXISTS), other syntax variance. Concrete dialects => dialect-seam spec.
- Note: corrects Java's partial reserved-word + double-quote-only quoting.
- [worked example: "order", "date" always quoted]

## Appendix A — Corrected vs Java reference behavior
- The five backported fixes (case-folding, decimal equality, record_key,
  quoting, checksum), each with the corrected rule. Kept behaviors listed.
```

# Sprout Seed Format & Apply Semantics — Normative Specification

> This is the single normative specification for the Sprout seed-file format and
> apply semantics. Every Sprout engine, in every language, MUST conform.
> Conformance is verified by the shared conformance corpus. Where this document
> and any implementation (including the Java reference engine) disagree, this
> document is authoritative and the implementation is non-conforming.

**Version:** 1.0
**Status:** Normative

This document is self-contained. An engineer who has never read the Java
reference implementation can build a conforming Sprout engine from this document
alone.

---

## 1. Scope & conformance language

### 1.1 Scope

This specification defines:

- the **structure** of a Sprout seed file (§3) and of the entries within it (§4);
- the **apply semantics** — the three actions, their state machines, and the five
  outcomes (§5);
- the **value-comparison** and **case-folding** rules used for change detection
  (§6, §7);
- **foreign-key resolution** (§8) and **insert vs. partial-update payload**
  construction (§9);
- the **per-file transaction and rollback** model (§10);
- the **metadata tables**, the **`record_key`** serialization, the **checksum**,
  and the **applied-state** tracking that make seeding idempotent (§11, §12);
- **discovery and ordering** of seed files (§13);
- **identifier quoting** and the **dialect seam** contract (§14).

It does **not** define concrete per-dialect SQL (quote characters, metadata-table
DDL, identity-column clauses). Those are delegated to the **dialect seam** and
specified in a separate dialect specification. This document states only the
*logical* requirements and the *contract* the seam MUST satisfy (§11, §14).

### 1.2 Conformance language

The key words **MUST**, **MUST NOT**, **REQUIRED**, **SHALL**, **SHALL NOT**,
**SHOULD**, **SHOULD NOT**, **MAY**, and **OPTIONAL** in this document are to be
interpreted as described in RFC 2119 and RFC 8174 when, and only when, they
appear in all capitals.

- A **conforming engine** is one that satisfies every MUST / MUST NOT / SHALL /
  SHALL NOT requirement in this document.
- This document is **authoritative**. Where this document and any implementation
  disagree, this document wins and the implementation is non-conforming. This
  includes the **Java reference engine**: Java is the reference implementation
  *because* it is kept conformant to this document, **not** because its source
  defines behavior.
- Conformance is verified by the **shared conformance corpus** (a
  language-neutral fixture suite with expected-state manifests). An engine is
  conforming when it passes every case in the corpus.

### 1.3 Library-boundary note (parser and driver variance)

Two classes of behavior depend on components outside the engine: the **YAML
parser's** scalar typing (which numbers a parser materializes as integer, long,
float, decimal, etc.) and the **database driver's** column typing (what a driver
returns for INT / BIGINT / NUMERIC / DECIMAL columns). This specification pins
conformance at the **engine boundary**: it defines how the engine MUST
*normalize* both numeric and string inputs (§6) so that the observable rule holds
**regardless** of how a given parser or driver types a value. A conforming engine
MUST NOT make its behavior depend on a specific parser's or driver's typing
choices.

---

## 2. Terminology

| Term | Definition |
|---|---|
| **seed file** | A single YAML document describing seed data for one or more tables, plus optional dependencies. |
| **manifest** | The `seeds.list` text file that names the seed files to process, in order. |
| **entry** | One element of a table's entry list: a single seed action against one logical row (§4). |
| **table** | A target database table named by a key under `seed:`. |
| **key** | The identity column name(s) for an `upsert`/`create` entry, sourced from `data` (§4). |
| **match** | The identity column→value map for a `delete` entry (§4). |
| **data** | The column→value map an entry writes (§4); a map-valued field is an FK directive (§8). |
| **FK directive** | A `data` field whose value is a map; resolved to a `<field>_id` column (§8). |
| **resolved data** | `data` after FK directives have been replaced by their `<field>_id` columns and all keys case-folded (§7, §8). |
| **outcome** | The result of executing one entry: `INSERTED`, `UPDATED`, `DELETED`, `SKIPPED`, or `FAILED` (§5). |
| **dialect** | A database-engine-specific set of SQL behaviors (quote character, DDL syntax) supplied by the dialect seam (§14). |
| **dialect seam** | The interface through which dialect-specific behavior is supplied; its contract is defined in §11/§14, its implementations in a separate spec. |
| **applied state** | The persisted record (in `sprout_checksum`) of which seed files have been applied and at what checksum (§12). |
| **checksum** | The MD5 digest, over LF-normalized file bytes, that identifies a seed file's content (§12). |
| **canonical JSON** | A JSON serialization with no insignificant whitespace and keys in a defined order, used for `record_key` (§11). |

---

## 3. File structure

### 3.1 Rule

A seed file MUST be a single YAML document whose root is a mapping. Two top-level
keys are recognized:

| Key | Type | Required | Meaning |
|---|---|---|---|
| `dependsOn` | list of strings | optional | Names of seed files this file depends on (§13). Absent means no dependencies. |
| `seed` | mapping of `table-name → list-of-entries` | required | The seed payload. Each value MUST be a list of entries (§4). |

Normative requirements:

- If `dependsOn` is present, it MUST be a list of strings. Each string is a seed
  file **name** (a manifest filename with its `.yaml`/`.yml` extension stripped,
  §13). An absent `dependsOn` is equivalent to an empty list.
- `seed` is REQUIRED. It MUST be a mapping. Each value under `seed` MUST be a
  list; each element of that list is an **entry** (§4).
- The **order of tables** in the `seed` mapping is significant and MUST be
  preserved as document order (§9, §13). The **order of entries** within a
  table's list is significant and MUST be preserved as document order.
- **Unknown top-level keys MUST be ignored.** An engine MUST NOT reject a seed
  file solely because it contains a top-level key other than `dependsOn` or
  `seed`. (This preserves forward-compatibility as the format grows.)

### 3.2 Worked example

```yaml
dependsOn:
  - V01_categories
seed:
  product:
    - key: code
      data:
        code: laptop-1
        name: Gaming Laptop
        price: 1299.99
        category:
          code: electronics
```

This file declares one dependency (`V01_categories`) and one entry in the
`product` table. The `category` field is a map and therefore an FK directive
(§8).

---

## 4. Entry shape

### 4.1 Rule

Each entry is a mapping with the following fields:

| Field | Type | Required | Meaning |
|---|---|---|---|
| `key` | string OR list of strings | REQUIRED for `upsert`/`create`; ignored for `delete`/`ensure_absent` | Identity column name(s), sourced from `data`. |
| `action` | string | OPTIONAL, default `upsert` | One of `upsert`, `create`, `delete`, `ensure_absent` (case-insensitive). |
| `data` | mapping | REQUIRED for `upsert`/`create` | Column→value pairs; a map-valued field is an FK directive (§8). |
| `match` | mapping | used by `delete`/`ensure_absent` only | Identity column→value pairs (scalars) for the delete. |

Normative requirements:

1. **`key` type.** `key` MUST be a string or a list of strings. Any other type
   (number, mapping, list containing non-strings) is a **load-time hard error**
   that aborts the entire load (not a per-entry `FAILED`). *(Kept behavior.)*
2. **Key fields present in `data`.** For `upsert`/`create`, every name listed in
   `key` MUST be present as a field in `data`. A missing key field causes the
   entry to **FAIL** (→ file rollback, §10). The engine MUST NOT default or skip
   a missing key field. *(Kept hard failure.)*
3. **Key-field order is significant.** The order of names in `key` determines the
   identity-column order, which is the WHERE-clause column order (§9) and the
   `record_key` key order (§11). This is the single document/declaration ordering
   shared across §9, §11, and §13.
4. **`action` parsing.** `action` matching is **case-insensitive**: the engine
   lowercases the `action` string before matching. The recognized values are
   `upsert`, `create`, `delete`, and `ensure_absent`. The default (when `action`
   is absent) is `upsert`.
5. **`ensure_absent` is an alias of `delete`.** It MUST behave identically to
   `action: delete` in every respect.
6. **Unknown action.** An `action` string that, after lowercasing, is not one of
   the four recognized values is a **load-time hard error** that aborts the whole
   load. It MUST NOT be reported as a per-entry `FAILED`. *(Kept behavior.)*

### 4.2 Worked examples

- **Single key.** `key: code`, `data: {code: electronics, name: Electronics}` →
  identity is `{code: electronics}`.
- **Composite key.** `key: [tenant_id, code]`. The identity is built from both
  `tenant_id` and `code` in `data`, in that order.
- **Missing key field.** `key: [tenant_id, code]` with `data` that omits
  `tenant_id` → the entry is **FAILED**, triggering a file rollback (§10).
- **Bad key type.** `key: {col: code}` (a mapping) → **load-time hard error**;
  the whole load aborts.
- **Delete alias.** `action: ensure_absent`, `match: {code: obsolete}` → behaves
  exactly as `action: delete` with the same `match`.

---

## 5. Actions, state machines & the five outcomes

### 5.1 The five outcomes

Every executed entry produces exactly one outcome:

| Outcome | Meaning |
|---|---|
| `INSERTED` | A new row was inserted. |
| `UPDATED` | An existing row was updated (one or more fields changed). |
| `DELETED` | An existing row was deleted. |
| `SKIPPED` | No database change was made (no-op). |
| `FAILED` | The entry raised an error; the file rolls back (§10). |

`SKIPPED` entries never produce a `sprout_history` row (§10, §11). A `FAILED`
entry triggers file rollback and stops processing of the remaining entries (§10).

### 5.2 Action state machines

There are three actions: **UPSERT** (default), **CREATE**, and **DELETE**
(`ensure_absent` is an alias of DELETE). Any error thrown in **any** branch of
**any** state machine below results in **FAILED** for that entry.

#### UPSERT (default)

1. **Resolve FK directives** in `data` (§8) → resolved data.
2. **Find** the existing row by the key identity (key fields read from `data`,
   §4.1).
3. If a row exists and change detection (§6, §7) finds **no changes** →
   **SKIPPED**.
4. If a row exists and change detection finds changes → **UPDATE only the changed
   fields** (§9) → **UPDATED**.
5. If no row exists → **INSERT** the full resolved data set (§9) → **INSERTED**.

#### CREATE

1. **Find** the existing row by the key identity. *(FK directives are NOT
   resolved yet.)*
2. If a row exists → **SKIPPED**. The existing row MUST be left **completely
   untouched**: no merge, no update, `data` ignored.
3. If no row exists → **resolve FK directives** (§8) → **INSERT** the full
   resolved data set (§9) → **INSERTED**.

> The ordering is normative: CREATE checks existence **before** resolving FK
> directives. A CREATE that skips an existing row therefore never issues the FK
> lookups, and an unresolvable FK on an already-present row does not fail the
> entry.

#### DELETE (and `ensure_absent`)

1. The identity is the **`match`** mapping; `key` is ignored.
2. If `match` is empty or absent → **SKIPPED**. An engine MUST NOT delete all
   rows of the table in this case. *(Kept hard rule.)*
3. If `match` is non-empty but no matching row is found → **SKIPPED**.
4. If a matching row is found → **DELETE** it → **DELETED**.

DELETE is therefore idempotent: deleting an already-absent row is a `SKIPPED`
no-op, not an error.

### 5.3 Worked examples

- **UPSERT, unchanged.** `upsert category {code: electronics, name: Electronics}`
  where the stored row already has `name = 'Electronics'` → no changes →
  **SKIPPED**.
- **UPSERT, changed.** Same entry where the stored row has `name = 'Old Name'` →
  change set `{name: Electronics}` → UPDATE sets only `name` → **UPDATED**.
- **UPSERT, absent.** Same entry on an empty table → INSERT → **INSERTED**.
- **CREATE, existing preserved.** `create product {code: laptop-1, name: Different
  Name}` where `laptop-1` already exists with `name = 'Gaming Laptop'` →
  **SKIPPED**; the stored `name` stays `'Gaming Laptop'` even though the seed said
  `Different Name`.
- **DELETE, present then absent.** `delete category match {code: obsolete}` when
  the row exists → **DELETED**; on a later run when it is gone → **SKIPPED**.

---

## 6. Value semantics: numeric equality, null & string handling  *(CORRECTED — fix #2)*

### 6.1 Rule

Change detection (used by UPSERT, §5) compares each resolved field's new value
against the value currently stored for that column. The comparison MUST be
**value-based**, not representation-based. For a pair `(old, new)`:

1. **Both `null`** → **equal** (no change).
2. **Exactly one `null`** → **change**.
3. **Both numeric** → compare **by numeric value**. Scale and trailing zeros are
   irrelevant: `1300`, `1300.00`, and `1.3e3` are all equal; an integer and a
   decimal of the same value are equal.
4. **One side numeric, the other a string** → **never equal**. The engine MUST
   NOT coerce across the numeric/string boundary.
5. **Both strings** → **exact** (byte-for-byte / code-point-for-code-point)
   string equality.
6. **Other scalar types** (boolean, etc.) → equality by value.

This rule MUST hold **regardless** of how the YAML parser typed the scalar
(integer, long, float, decimal, bigint) and **regardless** of how the database
driver typed the column (INT, BIGINT, NUMERIC, DECIMAL). The engine MUST normalize
**both** sides into a value-comparable numeric form before comparing (e.g. parse
both into an arbitrary-precision decimal and compare by value, not by scale).

### 6.2 Correction note

This **corrects** the legacy Java behavior. Legacy Java used scale-sensitive
decimal equality, so `1300` (scale 0) was treated as *unequal* to `1300.00`
(scale 2), producing a spurious UPDATE on every run for any integer-vs-decimal
field. The corrected rule compares by value. (Java has been backported; see
Appendix A.)

### 6.3 Worked example

A seed entry sets `price: 1300` (a YAML integer) on a column stored as
`DECIMAL(10,2)` whose current value is `1300.00`:

- Normalize both sides to a value-comparable decimal: `1300` and `1300.00`.
- Compare by value → **equal** → no change → the entry is **SKIPPED** on re-run.

A seed entry sets `price: "1300"` (a YAML string) on the same numeric column:
string-vs-numeric → **never equal** → treated as a change.

---

## 7. Column & field case-folding  *(CORRECTED — fix #1)*

### 7.1 Rule

Field-name comparison between a seed entry's `data`/`match` keys and the existing
row's columns MUST be **case-insensitive via lowercase normalization of both
sides**. Concretely, the engine MUST:

1. Build the **existing-row** map using **lowercased** column names (the names
   returned by the driver, lowercased).
2. Lowercase **every resolved-data key** — including the synthesized
   `<field>_id` keys produced by FK resolution (§8) and the identity (key/match)
   keys — **before** looking them up against the existing-row map and **before**
   emitting them into change detection (§6) or into SQL (§9).

As a result, a YAML field `userName` matches an existing column `username`; no
spurious UPDATE occurs; and the entry converges to `SKIPPED` on re-run.

Case-folding uses simple ASCII lowercasing. Engines MUST apply the same
lowercasing on both sides so the two key spaces always line up.

### 7.2 Scope: comparison/identity only

Case-folding governs **comparison and identity** only. The identifier actually
written into emitted SQL is governed by §14 (always-quote). The column name
written into SQL MUST be the name **after** case-folding (i.e. lowercase),
quoted per the dialect (§14). An engine MUST NOT emit the original mixed-case
YAML key as a quoted identifier, because the quoted lowercase column is the one
that exists in the database after case-folding.

### 7.3 Correction note

This **corrects** the legacy Java behavior, which lowercased only the
existing-row column names and kept the original YAML case for resolved-data keys.
Any non-lowercase YAML field therefore missed the lookup and produced a spurious
UPDATE on every run. The corrected rule lowercases **both** sides. (Java has been
backported; see Appendix A.)

### 7.4 Worked example

`data: {userName: alice}` against an existing column `username` whose stored value
is `alice`:

- Lowercase the existing column → `username`. Lowercase the resolved-data key →
  `username`.
- Compare `username` vs `username`: values `alice` == `alice` → no change →
  **SKIPPED**.

---

## 8. Foreign-key resolution

### 8.1 Rule

Within an entry's **top-level** `data` (and only there — no recursion into nested
maps), any field whose **value is a map** is a **foreign-key directive**. The
engine resolves it as follows:

- **Lookup table name** = the field name.
- **Lookup criteria** = the inner map; all key/value pairs are **AND-ed**
  together. Every criterion value MUST be a **scalar**. A non-scalar criterion
  value (a map or list) is a **hard failure** → the entry is **FAILED** (→ file
  rollback, §10). *(Kept behavior.)*
- The referenced row's **primary key** is read from the column named **`id`**
  (after case-folding, §7). The PK column name **defaults to `id`**; making it
  configurable is deferred to a later specification, but `id` is the mandated
  default. *(Kept behavior.)*
- The resolved output is a synthesized column named **`<field>_id`** holding the
  referenced PK value; the original map-valued field is **removed** from the
  resolved data.
- A **missing referenced row** (the lookup matches no row) is a **hard failure**
  → the entry is **FAILED** (→ file rollback, §10). *(Kept behavior.)*

Non-map values pass through unchanged (with their key case-folded per §7). FK
resolution applies to top-level `data` only; it is NOT applied to `match`, and it
does NOT recurse into the inner criteria map.

### 8.2 Worked example

```yaml
data:
  code: laptop-1
  name: Laptop
  category:
    code: electronics
```

Resolution against a `category` table:

1. `category` is map-valued → FK directive. Lookup table = `category`, criteria =
   `{code: electronics}`.
2. Issue the lookup (`SELECT * FROM category WHERE code = 'electronics'`). Suppose
   it returns a row whose `id` column is `1`.
3. Replace the `category` field with `category_id: 1`.

Resolved data becomes `{code: laptop-1, name: Laptop, category_id: 1}`. The
subsequent INSERT/UPDATE writes `category_id`.

If the lookup returns no row, the entry is **FAILED**. If a criterion value were
itself a map (e.g. `category: {parent: {code: x}}`), that is a non-scalar
criterion → the entry is **FAILED**.

---

## 9. Partial-update vs. insert payload semantics

### 9.1 Rule

- **INSERT** writes the **full resolved data set** — key fields, scalar fields,
  and synthesized `<field>_id` FK columns — in **deterministic document/
  declaration order**. Columns not present in the resolved data rely on the
  database's own defaults; the engine MUST NOT fabricate values for absent
  columns.
- **UPDATE** sets **only the fields detected as changed** (§6, §7). It MUST NOT
  null or reset a column that is absent from the seed `data`, and it MUST NOT
  include unchanged fields in the SET clause.
- The **WHERE** clause for SELECT / UPDATE / DELETE uses the **identity columns
  only** — the key fields for upsert/create, the `match` fields for delete — in
  declaration order.
- Column and value ordering MUST be **deterministic and stable** (document/
  declaration order). This is the same single ordering used for key fields (§4.1),
  `record_key` (§11), and within-file entry order (§13), so emitted SQL is
  diff-able and conformance fixtures are byte-comparable.

### 9.2 Worked example

Existing row in `category`:

```
{ id: 1, code: electronics, name: 'Old Name', sort_order: 5 }
```

Seed upsert `{key: code, data: {code: electronics, name: Electronics}}`:

- Change detection → `{name: Electronics}` (`code` matches; `sort_order` is not in
  the seed and is never considered).
- UPDATE: `UPDATE "category" SET "name" = 'Electronics' WHERE "code" =
  'electronics'`. `code` and `sort_order` are untouched.

INSERT path for the same entry on an empty table:

- `INSERT INTO "category" ("code", "name") VALUES ('electronics', 'Electronics')`.
- `id` auto-generates; `sort_order` takes its database default.

*(Identifier quoting shown here per §14; the exact quote character is a dialect
concern.)*

---

## 10. Per-file transaction & rollback

### 10.1 Rule

Each seed file MUST execute as a **single transaction**:

1. **Begin** a transaction. The engine MUST capture the caller's original
   autocommit / transaction mode and **restore it** when the file finishes
   (success or failure).
2. **Process entries in document order** (§13). For each entry, execute it and
   record its outcome.
   - On the **first `FAILED`** entry: **roll back the whole file**, stop
     processing the remaining entries, return a file result with `success =
     false`, and **do NOT update the checksum** (so the file re-runs on the next
     invocation, §12).
   - Otherwise, if history recording is enabled **and** the outcome is **not**
     `SKIPPED`: write exactly one `sprout_history` row (§11) **inside the same
     transaction**, so that a later rollback also discards the history rows of
     earlier entries.
3. After **all** entries succeed: update the checksum (§12) **inside the
   transaction**, then **commit**.

`SKIPPED` entries MUST NOT produce a `sprout_history` row. The checksum MUST be
written (committed) only on full-file success.

History recording MAY be disabled by the caller; when disabled, no
`sprout_history` rows are written, but all other behavior (transaction, rollback,
checksum) is unchanged.

### 10.2 Worked example

A file with entries `[A, B, C]` where A → `INSERTED`, B → `FAILED`:

- A inserts its row and writes its history row (both inside the transaction).
- B fails → the engine rolls back the whole file, erasing A's insert **and** A's
  history row. C never runs.
- The file result reports `success = false`. The checksum is **not** updated, so
  the file re-runs on the next invocation.

---

## 11. Metadata tables & `record_key` serialization  *(record_key CORRECTED — fix #3)*

### 11.1 Logical schema

A conforming engine maintains two metadata tables. Their **logical schema**
(column names and semantics) is fixed by this specification; the concrete DDL —
identity/auto-increment clause, timestamp column type, and `CREATE TABLE IF NOT
EXISTS` idempotency — is a **dialect concern** owned by the dialect seam (§14).
Both tables MUST be created **idempotently** and **before** any checksum or
history access.

**`sprout_checksum`**

| Column | Logical type | Notes |
|---|---|---|
| `file_name` | string, PRIMARY KEY | The seed file's name (extension stripped, §13). |
| `checksum` | string | Lowercase-hex MD5 of the file (§12). |
| `applied_at` | timestamp | Defaults to the current time. |

**`sprout_history`**

| Column | Logical type | Notes |
|---|---|---|
| `id` | auto-identity, PRIMARY KEY | The identity/auto-increment clause is dialect-specific (§14). |
| `file_name` | string | The seed file's name. |
| `table_name` | string | The target table. |
| `record_key` | string, width **1024** | The canonical-JSON serialization of the entry's identity (§11.2). |
| `action` | string | The outcome name, lowercased (e.g. `inserted`, `updated`, `deleted`). |
| `applied_at` | timestamp | Defaults to the current time. |

One `sprout_history` row is written per non-`SKIPPED` entry (§10). The `action`
column holds the **outcome** name in lowercase.

### 11.2 `record_key` serialization  *(CORRECTED)*

The `record_key` value MUST be serialized as **canonical JSON** with keys in
**key-declaration order** — i.e. the order in which the identity (key or match)
columns are declared in the entry, which is the same order used for the WHERE
clause (§9). The serialization MUST be:

- a JSON **object**;
- with **no insignificant whitespace** (no spaces after `:` or `,`, no surrounding
  whitespace);
- with keys in **declaration order** (NOT sorted);
- string values **double-quoted** with standard JSON string escaping;
- numeric values in their JSON numeric form.

Examples:

- **Single key.** `key: code`, identity `{code: electronics}` →
  `{"code":"electronics"}`.
- **Composite key.** `key: [tenant_id, code]`, identity
  `{tenant_id: acme, code: electronics}` →
  `{"tenant_id":"acme","code":"electronics"}` (declaration order, **not** sorted).

The keys serialized are the **case-folded** (lowercase) identity column names
(§7), matching the columns used in the WHERE clause.

> **Rationale for declaration order over sorted.** The WHERE clause already emits
> identity columns in declaration order (§9). Using the same order for
> `record_key` keeps each history row visually aligned with the SQL the engine
> ran and avoids introducing a second ordering rule. The three orderings — WHERE
> columns (§9), `record_key` keys (§11), and within-file entry order (§13) — are
> all the same document/declaration order.

### 11.3 Correction note

This **corrects** the legacy Java behavior, which stored the result of Java's
native map-to-string rendering (e.g. `{code=electronics}`, `{tenant_id=acme,
code=electronics}`) — a format that is neither JSON nor portable across
languages. The corrected rule mandates canonical JSON so history rows are
byte-identical across engines. (Java has been backported; see Appendix A.)

---

## 12. Checksum & applied-state  *(CORRECTED — fix #5)*

### 12.1 Checksum rule

The checksum of a seed file MUST be the **MD5 digest of the file's bytes with
line endings normalized to LF**, rendered as **lowercase hexadecimal** (32
characters). Specifically:

1. Take the **raw bytes** of the seed file.
2. **Normalize line endings to LF**: convert every `\r\n` (CRLF) and every lone
   `\r` (CR) to a single `\n` (LF). No other byte is altered.
3. Compute the **MD5** of the normalized byte stream.
4. Render the digest as **lowercase hex** (two hex digits per byte, 32
   characters total).

The hash MUST be computed over the **normalized raw bytes**, **before** YAML
parsing. Therefore comments, key order, and whitespace (other than line-ending
style) still affect the checksum; only line-ending style is normalized away.

### 12.2 Applied-state rule

Applied state is keyed on the seed file's **name** (its filename with a trailing
`.yaml` or `.yml` stripped, §13). To decide whether to run a file:

- Read the stored `sprout_checksum.checksum` for that `file_name`.
- Compare it to the current file's checksum by **string equality**.
- **Equal** → the file is unchanged → **skip the entire file** (no entries run).
- **Different, or no stored row** → **execute all entries** of the file.

A changed file re-runs **all** of its entries. Idempotency for a changed file
therefore relies on the action semantics (§5) being safely re-runnable (upsert
converges to SKIPPED, create skips existing, delete skips absent).

### 12.3 Correction note & migration

This **corrects** the legacy Java behavior, which hashed the **raw bytes
including `\r`**. The same logical file checked out with CRLF on one platform and
LF on another produced **different** checksums, causing a no-op file to re-run
across platforms. The corrected rule normalizes to LF first. (Java has been
backported; see Appendix A.)

Two consequences MUST be observed:

- **Fixture line endings.** Conformance fixtures MUST be stored with **LF** line
  endings (enforced by the conformance repository's `.gitattributes`). This keeps
  expected checksums deterministic.
- **One-time re-hash on upgrade.** Adopting this rule changes the digest of
  existing files relative to the legacy raw-byte rule. On the first run after the
  fix, any `sprout_checksum` row computed under the old rule will mismatch and its
  file will re-run **once**. Because the actions are idempotent, this is safe; the
  new (LF-normalized) checksum is then stored. This one-time re-run is expected
  behavior, **not** a regression.

### 12.4 Worked example

A file saved with CRLF on Windows and with LF on macOS: both normalize to the
same LF byte stream → the same MD5 → the same checksum → no spurious re-run on
either platform.

---

## 13. Discovery & ordering

### 13.1 Discovery

- **Base path.** The default base path for seed files is `db/seed/` (with a
  trailing separator). An engine MAY allow this to be configured.
- **Manifest.** A `seeds.list` manifest under the base path lists the seed files
  to process, each as a filename relative to the base path. The manifest MUST be
  parsed as **UTF-8, line by line**: each line is **trimmed**; **blank lines and
  lines whose first non-whitespace character is `#` are ignored**; every other
  line is a filename.
- **Missing manifest.** A missing manifest is **not** an error: it yields an
  **empty result** (a no-op apply).

### 13.2 Name derivation

A file's **name** is its filename with a trailing `.yaml` or `.yml` stripped
(regex `\.ya?ml$`, applied as written, case-sensitive on the extension). The name
is used as the `dependsOn` target identifier (§3), the `sprout_checksum`/
`sprout_history` `file_name` (§11), and the applied-state key (§12).

### 13.3 Within-file ordering

Entries execute in **document order**: the tables in the `seed` mapping in their
document order, and within each table the entries in their list order. This is the
same ordering as key fields (§4.1), the WHERE clause (§9), and `record_key` (§11).

### 13.4 Across-file ordering

Files MUST be ordered by a **depth-first topological sort over `dependsOn`**, so
that every dependency executes before the file that depends on it. For files with
no ordering constraint between them (independent files), **manifest order is the
deterministic tie-breaker**: the DFS is seeded in manifest order.

### 13.5 Hard errors

- A `dependsOn` **cycle** is a hard error (the load aborts).
- A `dependsOn` target that is **not present** in the loaded set of files is a
  hard error (the load aborts).

### 13.6 Worked example

`seeds.list`:

```
# Test seed files
V01_categories.yaml
V02_products.yaml
V03_cleanup.yaml
```

The `#` comment line is ignored. Derived names: `V01_categories`, `V02_products`,
`V03_cleanup`. Both `V02_products` and `V03_cleanup` declare
`dependsOn: [V01_categories]`.

Topological order: `V01_categories` first (it is a dependency of the other two);
`V02_products` and `V03_cleanup` are independent of each other, so they keep
manifest order — `V02_products` then `V03_cleanup`. Final execution order:
`V01_categories`, `V02_products`, `V03_cleanup`.

---

## 14. Identifier quoting & the dialect seam  *(quoting CORRECTED — fix #4)*

### 14.1 Identifier quoting  *(CORRECTED)*

The engine MUST **always quote** identifiers — table names and column names —
using the **dialect's quote character**, with proper **escaping of any embedded
quote character** (the quote character doubled, per standard SQL convention). The
engine MUST NOT rely on a reserved-word list to decide whether to quote.

The quote character is a **dialect property** supplied by the dialect seam (§14.2).
Illustratively, the ANSI double-quote (`"`) is used by SQLite and PostgreSQL, and
the backtick (`` ` ``) is used by MySQL — but this document does **not** fix
per-dialect quote characters beyond naming these as examples; the seam owns them.

The column name quoted into SQL is the **case-folded (lowercase)** column name
(§7.2).

### 14.2 The dialect seam (contract, referenced not specified)

This document declares that the following are **dialect concerns** delegated to
the **dialect seam**, defined in a separate dialect specification. This document
states only the **contract** the seam MUST satisfy; it does NOT specify any
concrete dialect behavior:

- **Identifier quote character and escaping** (§14.1): the seam supplies the quote
  character and the escaping rule for embedded quote characters.
- **Metadata-table DDL** (§11): the seam supplies the identity/auto-increment
  clause for `sprout_history.id`, the timestamp column type and its default, and
  idempotent `CREATE TABLE IF NOT EXISTS` semantics. The **logical schema**
  (column names, the `record_key` width of 1024, semantics) is fixed by §11 and is
  the same across all dialects; only the DDL syntax varies. *(Kept as a seam
  concern.)*
- **Any other SQL syntax** that varies by database engine.

This document MUST NOT enumerate per-dialect quote characters or metadata-table
DDL beyond naming SQLite / PostgreSQL / MySQL as illustrative examples. The
concrete dialect implementations are the dialect specification's deliverable.

### 14.3 Correction note

This **corrects** the legacy Java behavior, which quoted only identifiers found in
a partial reserved-word set, used the double-quote character only, and performed
no escaping — breaking on un-listed reserved words and on MySQL. The corrected
rule is always-quote with a dialect-supplied quote character and escaping; the
reserved-word set is dropped. (Java has been backported; see Appendix A.)

### 14.4 Worked example

Columns named `order` and `date` are **always** quoted regardless of whether they
are reserved words: under an ANSI-quoting dialect, `"order"` and `"date"`; under a
backtick dialect, `` `order` `` and `` `date` ``. An identifier containing the
dialect's quote character has that character doubled (e.g. ANSI `"a""b"`).

---

## Appendix A — Corrected vs. legacy Java reference behavior

The Java engine is the reference implementation because it is kept conformant to
this document. Five behaviors in this specification were **corrected** relative to
the engine's earlier (legacy) behavior; each correction has been backported into
Java. They are collected here so that a reader cross-referencing the legacy engine
or older history understands exactly what changed.

| # | Area (§) | Legacy behavior | Corrected rule (this spec) |
|---|---|---|---|
| 1 | **Case-folding** (§7) | Lowercased existing-row column names only; resolved-data keys kept their YAML case, so any non-lowercase field missed the lookup → spurious UPDATE every run. | Lowercase **both** sides — existing columns **and** resolved-data keys (including synthesized `<field>_id` and identity keys) — before comparison. |
| 2 | **Numeric value-equality** (§6) | Scale-sensitive decimal equality: `1300` (scale 0) ≠ `1300.00` (scale 2) → spurious UPDATE every run. | Value-based numeric equality: `1300` == `1300.00` == `1.3e3`; precise both-null / one-null / numeric-vs-numeric / numeric-vs-string / string-vs-string rules (§6.1). |
| 3 | **`record_key` serialization** (§11) | Native map-to-string rendering (e.g. `{code=electronics}`) — not JSON, not portable. | **Canonical JSON** in key-declaration order (e.g. `{"code":"electronics"}`). |
| 4 | **Identifier quoting** (§14) | Quoted only a partial reserved-word set, double-quote only, no escaping. | **Always-quote** with the dialect's quote character and escaping; the reserved-word set is dropped. |
| 5 | **Checksum** (§12) | MD5 of raw bytes including `\r` → CRLF/LF mismatch re-ran no-op files cross-platform. | MD5 of **LF-normalized** bytes (strip/convert `\r` before hashing), lowercase hex; one-time re-hash on upgrade. |

### Kept behaviors (replicated as-is, **not** corrections)

These corners of the legacy engine are correct and are replicated unchanged by
every conforming engine:

- **Hardcoded `id` PK in FK resolution** (§8): the referenced PK column defaults
  to `id`; configurability is deferred to a later spec, but `id` is the mandated
  default.
- **Metadata-table DDL behind a dialect seam** (§11, §14): the logical schema is
  fixed; the concrete DDL (identity clause, timestamp type, `IF NOT EXISTS`) is a
  seam concern.
- **Hard failures** (kept exactly):
  - Unknown `action` → **load-time hard error** (aborts the load), not a per-entry
    `FAILED` (§4).
  - Bad `key` type (not a string or list of strings) → **load-time hard error**
    (§4).
  - Missing key field in `data` for upsert/create → entry **FAILED** → file
    rollback (§4, §10).
  - Empty/absent `match` on delete → **SKIPPED** (never delete-all) (§5).
  - Missing referenced FK row → entry **FAILED** → file rollback (§8).
  - Non-scalar FK criterion value → entry **FAILED** → file rollback (§8).

---
title: Java Sprout Engine — Normative Behavior Catalog
type: knowledge
subtype: reference
status: active
created: 2026-06-27
tags: [sprout, reference, cross-language-port, behavior-spec, seeding]
summary: >
  Precise characterization of what the Java reference implementation of Sprout
  actually does in every underspecified corner. Every language port (Go, Rust,
  Python, TS, C#) must replicate these behaviors exactly. Each item gives the
  behavior, file:line evidence, a worked example, and the normative cross-language
  rule. Ends with the latent issues the port spec must explicitly decide.
---

# Java Sprout Engine — Normative Behavior Catalog

This is a **behavior audit**, not a bug report. It characterizes the observable behavior of
the Java reference implementation so that ports can match it byte-for-byte. Where the behavior
is arguably wrong, it is flagged in the final "Latent issues" section — but the catalog body
documents what the code *does*, not what it *should* do.

## Claim provenance

Every claim about Sprout's own code below is `read` (inspected in-session from the cited
file:line). Two classes of claim rest on **third-party library / JDBC behavior** that was not
executed in this session and is stated from knowledge — they are tagged **[LIB]** inline and
must be re-verified by each port against its own YAML parser and DB driver:

- **[LIB-YAML]** Jackson `YAMLFactory` scalar→Java-type mapping (which numbers become
  `Integer` vs `Long` vs `Double` vs `BigInteger`/`BigDecimal`).
- **[LIB-JDBC]** What `ResultSet.getObject(c)` returns for INT / BIGINT / NUMERIC / DECIMAL
  columns (driver-dependent; H2 used in tests).

The Sprout logic that consumes those types is fully specified regardless; only the *inputs*
to that logic are library-defined.

Source files audited:
`Sprout.java`, `SeedLoader.java`, `SeedExecutor.java`, `SeedFile.java`, `SproutTest.java`,
and `src/test/resources/db/seed/{V01_categories,V02_products,V03_cleanup}.yaml`, `seeds.list`.

---

## 1. Numeric equality / change detection

**Behavior.** Change detection in `detectChanges` compares each resolved field's new value
against the existing DB value using `Objects.equals(normalize(old), normalize(new))`.
`normalize` converts *any* `java.lang.Number` to `new BigDecimal(n.toString())`; non-Number
values pass through untouched. A field is added to the change set only when the normalized
values are unequal.

**Evidence.**
- `SeedExecutor.java:325` — `if (!Objects.equals(normalize(oldValue), normalize(newValue)))`
- `SeedExecutor.java:335-338` — `normalize`: `if (value instanceof Number n) return new java.math.BigDecimal(n.toString()); return value;`
- `SeedExecutor.java:230` — existing values come from `rs.getObject(c)` **[LIB-JDBC]**
- New values come from the parsed YAML map **[LIB-YAML]**

**Key mechanics of `new BigDecimal(n.toString())`:**
- `BigDecimal.equals` is **scale-sensitive**: `new BigDecimal("1").equals(new BigDecimal("1.0"))`
  is **false** (`compareTo` would be 0, but `equals` is not used). This is the critical subtlety.
- `Integer 1` → `"1"` → `BigDecimal("1")`. `Long 1L` → `"1"` → `BigDecimal("1")`. These **match**
  each other (same unscaled value AND scale 0).
- `Double 1.0` → `"1.0"` → `BigDecimal("1.0")` (scale 1). Does **not** `.equals` `BigDecimal("1")`
  (scale 0). So an integer `1` vs a double `1.0` are treated as **different**.
- A DB `DECIMAL(10,2)` value typically returns as `BigDecimal("1.00")` (scale 2) **[LIB-JDBC]**.
  `BigDecimal("1.00")` is a `Number`, so it is re-normalized via `n.toString()` → `"1.00"` →
  `BigDecimal("1.00")` (scale 2). This does **not** `.equals` `BigDecimal("1")` or `BigDecimal("1.0")`.
- `String "1"` is **not** a `Number`, passes through as the String `"1"`, and `"1".equals(BigDecimal("1"))`
  is **false**. A YAML string vs a numeric DB column never compares equal.
- `null` → `normalize(null)` returns `null` (the `instanceof` is false for null). `Objects.equals(null, null)`
  is true; `Objects.equals(null, anything)` is false. So null vs null → no change; null vs value → change.

**Worked example.** Upsert `product` with `price: 1299.99` (YAML → `Double 1299.99` **[LIB-YAML]**).
DB column is `DECIMAL(10,2)`, returns `BigDecimal("1299.99")` (scale 2) **[LIB-JDBC]**.
- old = `BigDecimal("1299.99")` → normalize → `BigDecimal("1299.99")` (scale 2)
- new = `Double 1299.99` → `"1299.99"` → `BigDecimal("1299.99")` (scale 2)
- Equal → **SKIPPED** on re-run. ✅ (This is why `idempotentOnSecondRun` passes for products.)

But change `price: 1300` (YAML integer → `Integer 1300` **[LIB-YAML]**) against a stored
`DECIMAL` of `BigDecimal("1300.00")`:
- old → `BigDecimal("1300.00")` (scale 2); new → `BigDecimal("1300")` (scale 0)
- `.equals` is **false** → **spurious UPDATE every run**, even though the numeric values are equal.

**Normative cross-language rule.** A port MUST reproduce **scale-sensitive decimal comparison**,
not pure numeric equality. The canonical rule:
1. If both sides are null → equal.
2. If exactly one is null → not equal.
3. If both are numeric (integer or decimal in the source/DB type system), compare using a
   **string-decimal representation that preserves trailing zeros / scale** — i.e. emulate
   `new BigDecimal(value.toString()).equals(...)`, NOT `compareTo == 0`. `1` ≠ `1.0` ≠ `1.00`.
   Integers of different width (`int 1` / `long 1`) ARE equal (both stringify to `"1"`).
4. If either side is non-numeric (string, bool, etc.), compare by value-type equality; a numeric
   and a string are never equal.
   A port that uses numeric `==` or `compareTo`-style equality will **under-report** changes
   (treat `1` and `1.0` as equal) and diverge from Java. A port that wants to *fix* the spurious-update
   behavior must do so as an explicit, documented deviation (see Latent Issues).

---

## 2. Column case-folding (PRIORITY FINDING)

**Behavior.** `findRecord` builds the "existing" map by lowercasing **every** result-set column
name: `meta.getColumnName(c).toLowerCase()`. `detectChanges` then looks up old values by the
**resolved-data key**, which retains the **original case from the YAML** (and, for FK fields, the
synthesized `<field>_id` which inherits the YAML field's case). The two key spaces only line up
when the YAML field name is already lowercase.

**Evidence.**
- `SeedExecutor.java:230` — `result.put(meta.getColumnName(c).toLowerCase(), rs.getObject(c));`
- `SeedExecutor.java:323` — `var oldValue = existing.get(field);` where `field` is the resolved-data key (original YAML case)
- `SeedExecutor.java:306` / `:308` — resolved keys are `field + "_id"` or `field`, never lowercased
- `SeedFile.java:48-62` — `lookupValues()` preserves YAML key case for the WHERE clause too

**Trace for a mixed-case field `userName`.** Upsert a row whose `data` contains `userName: alice`:
1. `findRecord` returns existing map keyed `username` (lowercased) → `existing = {... "username": "alice" ...}`.
2. `detectChanges` iterates resolved data; field = `"userName"`.
3. `existing.get("userName")` → **null** (the map only has `"username"`).
4. `normalize(null)` = null; `normalize("alice")` = `"alice"`. `Objects.equals(null, "alice")` = false → **change recorded**.
5. Result: `userName` is added to the change set on **every run**. An UPDATE is emitted setting
   `userName = 'alice'` every time, and the entry reports **UPDATED** instead of **SKIPPED**.
   It never converges to no-op. (The UPDATE itself succeeds because the DB resolves `userName`/`username`
   case-insensitively for unquoted identifiers on H2/Postgres, but Sprout *believes* a change happened.)

**Why the test suite doesn't catch it.** All shipped seed fixtures (`V01`/`V02`/`V03`) and all
inline test YAML use **all-lowercase** field names (`code`, `name`, `price`). With lowercase keys,
`existing.get("code")` finds `"code"` and comparison works. The bug is latent precisely because the
fixtures dodge it.

**This is a latent bug the port spec MUST explicitly decide.** It produces a **spurious UPDATE every
run** for any non-lowercase YAML field, breaking idempotency and emitting a history row each run.

**Normative cross-language rule.** The port spec must pick ONE and state it normatively:
- **(a)** Mandate lowercase column/field names in seed YAML (document the constraint; optionally
  validate and reject non-lowercase keys at parse time), OR
- **(b)** Normalize **both** sides to a common case before comparison — lowercase the resolved-data
  keys (and the synthesized `_id` keys) the same way the existing-row keys are lowercased — so
  `userName` ↔ `username` matches.
  Option (b) is the behavior-preserving fix and is recommended; option (a) matches the *de facto*
  behavior of the current fixtures. A port that does neither will replicate the latent bug. Whatever
  is chosen must be identical across all ports so seed files are portable.

---

## 3. `key` semantics

**Behavior.** A seed entry's `key` selects the lookup/identity columns. It may be a single string
or a list of strings (`keyFields()`). `lookupValues()` derives the lookup map differently by action:
- For **UPSERT/CREATE**: it extracts each key field's value **from `data`**. If a key field is
  absent from `data` (or `data` is null), it throws `IllegalStateException`.
- For **DELETE**: it ignores `key` entirely and returns the explicit **`match`** map (or empty map
  if `match` is null).

The thrown `IllegalStateException` propagates to `executeEntry`'s catch → entry **FAILED**.
An empty `match` on a DELETE → **SKIPPED** (handled in `executeDelete`, never reaches lookup).

**Evidence.**
- `SeedFile.java:37-41` — `keyFields()`: String → `List.of(s)`; List → cast; else `IllegalStateException("key must be a string or list...")`
- `SeedFile.java:48-62` — `lookupValues()`: DELETE → `match` (or `Map.of()`); else iterate key fields out of `data`, throw if missing
- `SeedFile.java:55-58` — `IllegalStateException("Key field '" + k + "' not found in data...")`
- `SeedExecutor.java:151-154` — any exception in `executeEntry` → `Outcome.FAILED`
- `SeedExecutor.java:196-199` — DELETE with empty match → `SKIPPED`

**Worked examples.**
- `key: code`, `data: {code: electronics, name: Electronics}` → lookup `{code: electronics}`.
- `key: [tenant_id, code]`, `data` missing `tenant_id` → `IllegalStateException` → entry FAILED →
  file rolls back (§6).
- `action: delete`, `match: {code: obsolete}`, no `key` → lookup `{code: obsolete}` (key ignored).
- `action: delete`, `match: {}` or absent → lookup `{}` → **SKIPPED** (no DELETE issued).

**Normative cross-language rule.** Ports MUST:
1. Accept `key` as scalar-string OR list-of-strings; reject any other type as a hard error.
2. For upsert/create, build the identity map by reading **each** key field's value out of `data`;
   if any is missing, FAIL the entry (do not default, do not skip).
3. For delete, source the identity map from `match` ONLY; ignore `key`. An empty/absent `match`
   yields a **SKIP**, not a delete-all and not a failure.
4. Preserve key field **order** as written (it determines WHERE-clause ordering; Java uses
   `LinkedHashMap` insertion order — see §11).

---

## 4. Foreign-key resolution

**Behavior.** During `resolveReferences`, any `data` field whose **value is a Map** is treated as
an FK lookup: Sprout issues `SELECT * FROM <field> WHERE <each criteria col> = ?` (via `findRecord`),
takes the referenced row's **`id`** column, and writes it into a synthesized column named
`<field>_id`. The original Map-valued field is dropped from the resolved data. Non-Map values pass
through unchanged.

Critical specifics:
- The lookup **table name == the field name** (`cloud_type: {...}` → table `cloud_type`).
- The PK column name is **hardcoded to `id`** — `referenced.get("id")`. Because `findRecord`
  lowercases keys (§2), this reads the lowercased `id`; an `ID`/`Id` DB column still lands as `id`
  in the map, so the hardcoded lowercase `"id"` lookup works. A table whose PK is *not* named `id`
  (e.g. `pk`, `uuid`) yields `null` → inserts a null `<field>_id`.
- A missing referenced record → `IllegalStateException("Referenced record not found: ...")` →
  entry FAILED → file rollback (§6).

**Evidence.**
- `SeedExecutor.java:297-306` — Map value branch: `lookupTable = field`; `findRecord(lookupTable, refMap)`;
  null → `IllegalStateException`; else `resolved.put(field + "_id", referenced.get("id"))`
- `SeedExecutor.java:307-309` — non-Map → `resolved.put(field, value)`
- `SeedExecutor.java:301` — criteria is the entire `refMap` cast to `Map<String,Object>`
- Worked in fixtures: `V02_products.yaml:11-12` `category: {code: electronics}` → `category_id`

**Nested criteria values.** `findRecord` binds each criterion via `stmt.setObject(i++, where.get(col))`
(`SeedExecutor.java:222`). There is **no recursion** in FK criteria — `resolveReferences` is applied
only to the top-level entry `data`, not to the inner `refMap`. So if a criterion value is itself a
Map (nested reference inside an FK lookup), it is passed straight to `setObject` as a Map, which is
**not** a valid JDBC bind type and will throw `SQLException` → entry FAILED. **FK criteria values
must be scalars.** Multi-column FK criteria (multiple scalar key/values in the inner map) ARE
supported and AND-ed together.

**Worked example.** `category: {code: electronics}` against `category` table → `SELECT * FROM category
WHERE code = 'electronics'` → row `{id: 1, code: electronics, name: Electronics}` (keys lowercased) →
resolved data gets `category_id: 1`, and `category` is removed. The INSERT then writes `category_id`.

**Normative cross-language rule.** Ports MUST:
1. Treat a Map-valued `data` field as an FK directive: lookup table = field name, criteria = the
   inner map (all pairs AND-ed, scalars only), output column = `<field>_id`, output value = the
   referenced row's **`id`** column (case-folded per §2's decision).
2. Hardcode the referenced PK as `id` to match Java (or make it configurable as an explicit,
   documented deviation — but the default MUST be `id`).
3. FAIL the entry when the referenced record is not found.
4. Reject / fail non-scalar FK criteria values (no nested-map recursion inside FK criteria).
5. Apply FK resolution to top-level `data` only.

---

## 5. Action semantics + outcomes

**Behavior.** Three internal actions (`UPSERT`, `CREATE`, `DELETE`) and one alias. `parseEntry`
maps the YAML `action` string (default `"upsert"`, case-insensitive via `toLowerCase()`):
- `"upsert"` → UPSERT
- `"create"` → CREATE
- `"delete"` **or** `"ensure_absent"` → DELETE
- anything else → `IllegalArgumentException("Unknown seed action...")` thrown **at parse time**
  (in the loader, before execution — aborts the whole load, not a per-entry FAILED).

Outcomes (`EntryResult.Outcome`): `INSERTED, UPDATED, DELETED, SKIPPED, FAILED`.

- **UPSERT** (`executeUpsert`): resolve FKs → `findRecord` by key.
  - exists + `detectChanges` empty → **SKIPPED**
  - exists + changes → `updateRecord(only changed fields)` → **UPDATED**
  - absent → `insertRecord(full resolved data)` → **INSERTED**
- **CREATE** (`executeCreate`): `findRecord` by key (note: FK resolution happens **after** the
  existence check, only on the insert path).
  - exists → **SKIPPED** (existing row untouched; data ignored — see `createActionSkipsExistingRecord` test)
  - absent → resolve FKs → insert → **INSERTED**
- **DELETE** (`executeDelete`): match map from `match`.
  - empty match → **SKIPPED**
  - match non-empty but no row found → **SKIPPED**
  - row found → `deleteRecord` → **DELETED**
- Any thrown exception in any branch → **FAILED** (caught in `executeEntry`).

**Evidence.**
- `SeedLoader.java:144-149` — action parse + default `"upsert"` + `ensure_absent` alias + unknown→throw
- `SeedExecutor.java:157-177` — UPSERT branch (SKIPPED/UPDATED/INSERTED)
- `SeedExecutor.java:179-192` — CREATE branch (existence check before FK resolve; SKIPPED/INSERTED)
- `SeedExecutor.java:194-210` — DELETE branch (empty→SKIPPED, absent→SKIPPED, present→DELETED)
- `SeedExecutor.java:31-44` — Outcome enum
- `SeedExecutor.java:144-155` — exception→FAILED wrapper

**Worked examples.**
- UPSERT `category` `{code: electronics, name: Electronics}` when row exists with same name →
  changes empty → **SKIPPED**.
- UPSERT same with DB name `'Old Name'` → change `{name: Electronics}` → UPDATE only `name` → **UPDATED**
  (`upsertUpdatesChangedValues` test).
- CREATE `product laptop-1` when it exists → **SKIPPED**, existing `name` preserved even though seed
  said `Different Name` (`createActionSkipsExistingRecord` test).
- DELETE `category` `match {code: obsolete}` when present → **DELETED**; on a run where it's absent → **SKIPPED**.

**Normative cross-language rule.** Ports MUST implement exactly these state machines and the same
five outcomes. Specifically: CREATE must check existence **before** resolving FKs and must leave an
existing row **completely untouched** (no merge); UPSERT must update **only changed fields**; DELETE
keys off `match` and treats both empty-match and not-found as SKIPPED (idempotent). The `ensure_absent`
spelling MUST be accepted as an alias of `delete`. Unknown action strings MUST be a hard load-time
error, and the default action MUST be `upsert`. Action matching is case-insensitive.

---

## 6. Transaction / rollback

**Behavior.** `execute(seedFile)` wraps an entire file in one transaction:
1. Capture `originalAutoCommit = connection.getAutoCommit()`, then `setAutoCommit(false)`.
2. Iterate entries in order. For each: run it; append result.
   - If outcome **FAILED** → `connection.rollback()`, return `FileResult(name, results-so-far, success=false)`
     **immediately**. Remaining entries are **NOT processed**.
   - Else if `recordHistory` enabled AND outcome ≠ SKIPPED → insert a `sprout_history` row.
3. After all entries succeed → `updateChecksum(name, checksum)` (upsert into `sprout_checksum`) →
   `connection.commit()` → return `FileResult(..., success=true)`.
4. On any thrown `SQLException` → `rollback()` then rethrow.
5. `finally` → `setAutoCommit(originalAutoCommit)` (restores caller's mode).

History is written **inside** the transaction, so a later FAILED entry rolls back the history rows
of earlier entries in the same file too. SKIPPED entries never get a history row. The checksum is
updated only on full-file success and is part of the committed transaction.

**`record_key` serialization.** `recordHistory` stores `result.key().toString()` — a Java
`LinkedHashMap.toString()`, producing e.g. `{code=electronics}` (Java map syntax: `{k=v, k2=v2}`,
braces, `=`, `, ` separators, insertion order). This format is **Java-specific** and is NOT JSON
(`{"code":"electronics"}`). For a composite key: `{tenant_id=acme, code=electronics}`.

**Evidence.**
- `SeedExecutor.java:75-103` — full transaction lifecycle (autocommit capture/restore, rollback on FAILED, commit on success)
- `SeedExecutor.java:84-87` — FAILED → rollback + early return, remaining entries skipped
- `SeedExecutor.java:88-90` — history per non-SKIPPED entry, inside txn
- `SeedExecutor.java:93-94` — `updateChecksum` then `commit`
- `SeedExecutor.java:97-102` — catch rolls back & rethrows; finally restores autocommit
- `SeedExecutor.java:347` — `stmt.setString(3, result.key().toString())` ← Java Map.toString()

**Worked example.** File has entries [A:INSERTED, B:FAILED, C:...]. A inserts + writes history; B
fails → rollback erases A's insert *and* A's history row; C never runs; `FileResult.success=false`;
checksum NOT updated (so the file re-runs next invocation).

**Normative cross-language rule.** Ports MUST:
1. Execute each file in a single transaction; restore the caller's original autocommit/txn mode after.
2. On the first FAILED entry: roll back the whole file, stop processing remaining entries, return a
   file result with `success=false`, and do **not** update the checksum.
3. Write a history row for every non-SKIPPED entry, **inside** the same transaction (so rollback also
   discards history).
4. Update the checksum and commit only after all entries succeed.
5. **Define a language-neutral `record_key` serialization** (the Java `Map.toString()` format
   `{k=v, k2=v2}` is an implementation accident). Recommended: canonical JSON with sorted-or-insertion-
   ordered keys, agreed across all ports, so history rows are comparable. Document the exact format;
   do not let each port emit its native map-printing.

---

## 7. Checksum

**Behavior.** `SeedLoader.checksum(byte[])` computes **MD5 over the raw file bytes** and renders it
as lowercase hex via `String.format("%02x", b)` per byte (32 chars). The hash input is the **raw
bytes read from the resource** (`is.readAllBytes()`), taken **before** YAML parsing — so whitespace,
comments, key order, and **line endings** all affect it.

`isAlreadyApplied` keys on the seed file **name** (filename minus extension) and compares the stored
`sprout_checksum.checksum` against the current file's checksum. Equal → skip the file entirely;
different (or no row) → execute. A **changed file re-runs ALL its entries** — idempotency for changed
files relies entirely on upsert/create/delete being safe to re-apply.

**Evidence.**
- `SeedLoader.java:193-203` — MD5, `String.format("%02x", b)` lowercase hex
- `SeedLoader.java:130-138` — `readResource` → `is.readAllBytes()` (raw bytes, pre-parse)
- `SeedLoader.java:57` / `:73` — `checksum(content)` computed on the raw content
- `SeedExecutor.java:108-119` — `isAlreadyApplied`: keyed on `file_name`, string-equality on checksum
- `Sprout.java:50-53` / `:69-72` — skip when already applied
- Tests: `checksumSkipsUnchangedFiles` (unchanged → empty results), `idempotentOnSecondRun` (forceApply re-runs)

**Worked example — line-ending sensitivity.** The exact same logical YAML saved with **LF** vs **CRLF**
line endings produces **different MD5s** (CRLF adds `\r` bytes). A file checked out on Windows
(autocrlf) will have a different checksum than the same file on Linux/macOS, so a no-op file can
appear "changed" and re-run all its entries on the other platform.

**Normative cross-language rule.** Ports MUST:
1. Compute the checksum as **MD5 of the exact raw file bytes**, before any parsing or normalization,
   rendered as **lowercase hex**. Do not hash the parsed structure; do not trim, re-encode, or
   normalize newlines (unless the spec deliberately decides to — see Latent Issues).
2. Key the applied-state on the **file name** (extension stripped), and compare stored vs current
   checksum by string equality. Equal → skip; otherwise run all entries.
3. Accept that idempotency for a changed file depends on the action semantics being safely re-runnable.
4. Be aware that this design is **line-ending sensitive**; the spec must decide whether to normalize
   newlines before hashing (cross-platform stable) or preserve Java's raw-byte behavior (bit-compatible
   with existing `sprout_checksum` rows). The two are mutually exclusive — pick one and document it.

---

## 8. Discovery / ordering

**Behavior.** Default discovery uses a `seeds.list` manifest on the classpath under `basePath`
(default `"db/seed/"`, trailing slash enforced). The manifest is read line-by-line UTF-8: each line
is `trim()`-med; **blank lines and lines starting with `#` are ignored**; everything else is a
filename relative to basePath. If no manifest resource is found, `load()` returns an empty list.

For each listed file: read raw bytes, derive `name` by stripping a trailing `.yaml`/`.yml`
(`replaceFirst("\\.ya?ml$", "")`), compute checksum, parse. Files are keyed by parsed `name` in a
`LinkedHashMap` (manifest order). Then `resolveDependencyOrder` runs a **DFS topological sort** over
`dependsOn`:
- For each file (in manifest order), DFS visits dependencies first, then appends the file.
- A node currently on the DFS stack revisited → `IllegalStateException("Circular dependency...")`.
- A `dependsOn` target not present in the loaded set → `IllegalStateException("Seed file dependency
  not found...")`.

**Ordering guarantees:**
- **Within a file**: entry order = YAML document order. `parse` iterates the `seed` map's tables in
  insertion order (Jackson preserves YAML mapping order **[LIB-YAML]**) and, within each table, the
  records list in order.
- **Across files**: dependency topo order; for independent files, manifest order is the tie-breaker
  (DFS seeded by `LinkedHashMap` key iteration).

**Evidence.**
- `SeedLoader.java:28-34` — basePath default `"db/seed/"`, trailing-slash enforcement, context classloader
- `SeedLoader.java:113-128` — manifest read: trim, skip blank, skip `#`
- `SeedLoader.java:41-47` — no manifest → empty list
- `SeedLoader.java:56` / `:72` — name = `fileName.replaceFirst("\\.ya?ml$", "")`
- `SeedLoader.java:96-105` — parse iterates `seed` map then records (document order)
- `SeedLoader.java:160-188` — DFS topo sort; cycle & missing-dependency throws
- Tests: `loadsAndParsesManifest`, `dependencyOrderIsCorrect`, `circularDependencyThrows`
- `seeds.list` fixture shows a `# Test seed files` comment line that is ignored.

**Worked example.** `seeds.list` = [`# Test seed files`, `V01_categories.yaml`, `V02_products.yaml`,
`V03_cleanup.yaml`]. Names: `V01_categories`, `V02_products`, `V03_cleanup`. `V02` and `V03` both
`dependsOn: [V01_categories]`. Topo order: V01 before V02 and before V03; V02/V03 relative order
follows manifest (V02 then V03).

**Normative cross-language rule.** Ports MUST:
1. Default base path `db/seed/` (with a trailing separator), with a `seeds.list` manifest.
2. Parse the manifest as UTF-8, trimming each line, ignoring blank lines and `#`-comment lines.
3. Derive the file `name` by stripping a trailing `.yaml` or `.yml` (case as written; regex `\.ya?ml$`).
4. Order entries within a file by document order (table-map order, then record-list order) and order
   files by a DFS topological sort over `dependsOn`, with **manifest order as the deterministic
   tie-breaker** for independent files.
5. Throw a hard error on dependency **cycles** and on **missing** `dependsOn` targets.
6. Missing manifest → empty result (no-op), not an error.

---

## 9. Identifier quoting

**Behavior.** `quoteIdentifier(name)` double-quotes the identifier **only if** `name.toUpperCase()`
is in a fixed `RESERVED_WORDS` set; otherwise it emits the identifier **bare/unquoted**. Quoting uses
ANSI double quotes (`"name"`), with no escaping of embedded quotes. Applied to table names, column
names in WHERE/SET/INSERT clauses.

**Evidence.**
- `SeedExecutor.java:376-379` — `RESERVED_WORDS.contains(name.toUpperCase()) ? "\"" + name + "\"" : name`
- `SeedExecutor.java:381-390` — the reserved-word set (Postgres/ANSI-flavored, ~75 words)
- Used at `:216-217` (SELECT), `:238-239` (INSERT), `:256-259` (UPDATE), `:271-272` (DELETE)

**Cross-dialect hazards.**
- The set is **partial**: it covers common Postgres/ANSI keywords but omits many (e.g. `DATE`, `TIME`,
  `TIMESTAMP`, `LEVEL`, `ROWS`, `VALUE`, `TYPE`, `NAME` is not reserved, etc.). A column named with an
  un-listed reserved word will be emitted bare and the SQL will fail on that dialect.
- The quote character is **ANSI double-quote**. **MySQL** by default uses **backticks** (`` `name` ``)
  and rejects double-quoted identifiers unless `ANSI_QUOTES` is set. So the current quoting is
  effectively Postgres/H2/ANSI-only.
- No escaping: an identifier containing a `"` would break out of the quoting (not a concern for the
  fixtures, but a port should not introduce identifiers from untrusted sources).

**Worked example.** Column `order` → `toUpperCase()` = `ORDER` ∈ set → emitted `"order"`. Column
`date` → `DATE` ∉ set → emitted bare `date` → fails on dialects where `DATE` is reserved. On MySQL,
`"order"` is a string literal, not an identifier → syntax error.

**Normative cross-language rule.** Ports MUST move identifier quoting behind a **dialect seam**. The
Java default (ANSI double-quote, partial reserved-word list) is the *reference* behavior, but a port
should: (a) parameterize the quote character per dialect (backtick for MySQL, double-quote for
Postgres/ANSI), and (b) ideally **always quote** identifiers (the safe default) rather than rely on a
hand-maintained reserved-word set. If a port chooses to replicate the partial-set behavior for
bit-compatibility, it MUST reproduce the exact set and the uppercase-membership test. Document this
as a known portability hazard.

---

## 10. Metadata tables

**Behavior.** `ensureSproutTables` runs two `CREATE TABLE IF NOT EXISTS` statements:

`sprout_checksum`:
- `file_name VARCHAR(255) PRIMARY KEY`
- `checksum VARCHAR(64) NOT NULL`
- `applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP`

`sprout_history`:
- `id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY`
- `file_name VARCHAR(255) NOT NULL`
- `table_name VARCHAR(255) NOT NULL`
- `record_key VARCHAR(1024) NOT NULL`
- `action VARCHAR(32) NOT NULL`
- `applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP`

`ensureSproutTables` is called from `Sprout.apply/forceApply`, from `execute` indirectly via callers,
and defensively at the top of `isAlreadyApplied`.

**Evidence.**
- `SeedExecutor.java:124-142` — both DDL statements
- `SeedExecutor.java:134` — `BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY` (SQL-standard identity)
- `:130` / `:139` — `TIMESTAMP DEFAULT CURRENT_TIMESTAMP`
- `Sprout.java:44`, `:65`, `:82` and `SeedExecutor.java:109` — call sites

**Dialect hazards.**
- `BIGINT GENERATED ALWAYS AS IDENTITY` is SQL-standard and works on Postgres/H2, but **not** on
  older MySQL (needs `AUTO_INCREMENT`) or other engines. This is the most dialect-specific line.
- `TIMESTAMP DEFAULT CURRENT_TIMESTAMP` is broadly supported but column type spelling varies
  (`TIMESTAMP` vs `DATETIME` vs `TIMESTAMPTZ`).
- `record_key VARCHAR(1024)` caps the serialized key length; long composite keys could overflow.

**Normative cross-language rule.** Ports MUST keep the **logical schema** identical (table names,
column names, semantics, the `record_key` width of 1024) but move the **DDL behind a dialect seam**:
- identity/auto-increment clause per dialect (`GENERATED ALWAYS AS IDENTITY` for Postgres/H2,
  `AUTO_INCREMENT`/`SERIAL`/`BIGSERIAL` equivalents elsewhere),
- timestamp type + default per dialect,
- `CREATE TABLE IF NOT EXISTS` idempotency.
The reference DDL is the Postgres/H2 form. The schema must be created idempotently and before any
checksum/history access.

---

## 11. Insert vs update payload (partial-update semantics)

**Behavior.**
- `insertRecord` inserts the **entire resolved data map** — this includes the key fields themselves
  and any FK-resolved `<field>_id` columns. The raw Map-valued FK fields have already been replaced
  by `<field>_id` in `resolveReferences`, so they are not inserted directly. Column list and value
  list are derived from `data.keySet()` in `LinkedHashMap` (insertion/document) order.
- `updateRecord` sets **only the changed fields** (the `changes` map from `detectChanges`). It never
  touches columns absent from the seed YAML, and it never sets a column to NULL just because the YAML
  omits it. WHERE clause is the lookup (key) columns.

So Sprout performs **partial updates**: a field present in the DB but absent from the seed YAML is
left untouched on UPDATE. A field present in the YAML but equal to the DB value is excluded from the
SET clause (it's not in `changes`). INSERT, by contrast, writes the full provided field set (and
omitted columns get the DB's own default / null).

**Evidence.**
- `SeedExecutor.java:236-250` — `insertRecord` uses full `data.keySet()`
- `SeedExecutor.java:173` / `:189` — insert path passes `resolvedData` (full map)
- `SeedExecutor.java:252-267` — `updateRecord` uses `changes.keySet()` for SET, `where.keySet()` for WHERE
- `SeedExecutor.java:169` — UPDATE called with the `changes` subset only
- `SeedExecutor.java:318-330` — `detectChanges` only emits fields that differ

**Worked example.** Existing `category {id:1, code:electronics, name:'Old Name', sort_order:5}`.
Seed upsert `{code: electronics, name: Electronics}`:
- `detectChanges` → `{name: Electronics}` (code matches; `sort_order` not in seed so never considered).
- UPDATE sets only `name`; `sort_order` stays `5`, `code` unchanged. ✅ Partial update, no nulling.

For the INSERT path of the same entry on an empty table: INSERT `(code, name) VALUES ('electronics',
'Electronics')` — `id` auto-generates, `sort_order` takes its DB default/null.

**Normative cross-language rule.** Ports MUST implement **partial-update semantics**:
1. INSERT writes the full resolved field set (key fields + scalar fields + `<field>_id` FK columns),
   in deterministic insertion/document order; columns not present rely on DB defaults.
2. UPDATE sets **only** the fields detected as changed; it MUST NOT null or reset columns that are
   absent from the seed YAML, and MUST NOT include unchanged fields in the SET clause.
3. The WHERE clause for UPDATE/DELETE/SELECT uses the lookup (key/match) columns only.
4. Column/value ordering must be deterministic (Java uses insertion order via `LinkedHashMap`); a
   port using an unordered map would still produce correct SQL but should fix an order for stable,
   diff-able output.

---

## Latent issues the spec must explicitly decide

These are corners where the Java behavior is arguably wrong or accidental. The port spec must make a
**deliberate, documented** decision for each — replicate it, or fix it uniformly across all ports.

1. **Column case-folding mismatch (§2, PRIORITY).** Existing-row keys are lowercased; resolved-data
   keys keep YAML case. Any non-lowercase YAML field → `existing.get(field)` misses → **spurious
   UPDATE every run**, breaking idempotency and emitting a history row each run. Fixtures dodge it by
   using only lowercase keys. **Decide:** mandate lowercase keys (and validate), or lowercase both
   sides before comparison (recommended, behavior-preserving for lowercase, fixes the rest).

2. **`record_key` serialization is Java `Map.toString()` (§6).** Stored as `{code=electronics}`
   (Java map syntax, not JSON). Not portable; ports would each emit their native format and diverge.
   **Decide:** a single language-neutral serialization (recommend canonical JSON with a fixed key
   order) used by all ports.

3. **Partial reserved-word set + ANSI-only quoting (§9).** `RESERVED_WORDS` is an incomplete,
   Postgres/ANSI-flavored list; quoting uses double-quotes only. Breaks on un-listed reserved words
   and on MySQL (backticks). **Decide:** dialect-aware quoting and preferably always-quote, behind a
   dialect seam.

4. **Checksum line-ending sensitivity (§7).** MD5 over raw bytes means CRLF vs LF (e.g. Windows
   autocrlf checkout) changes the checksum, causing a no-op file to re-run cross-platform. **Decide:**
   normalize newlines before hashing (cross-platform stable) vs. preserve raw-byte behavior
   (bit-compatible with existing `sprout_checksum` rows). Mutually exclusive.

5. **Scale-sensitive decimal comparison → spurious updates (§1).** `BigDecimal.equals` treats
   `1300` (scale 0) ≠ `1300.00` (scale 2). A YAML integer against a DECIMAL column updates every run.
   **Decide:** keep scale-sensitive equality (bit-compatible, but flaky for int-vs-decimal) or switch
   to scale-insensitive `compareTo`-style numeric comparison (fixes the flake) — uniformly across ports.

6. **Hardcoded `id` PK in FK resolution (§4).** `referenced.get("id")` assumes the referenced table's
   PK is named `id`; a differently-named PK silently yields a null `<field>_id`. **Decide:** keep
   hardcoded `id` (document the constraint) or make the referenced PK configurable.

7. **DDL dialect lock-in (§10).** `BIGINT GENERATED ALWAYS AS IDENTITY` and ANSI timestamp defaults
   are Postgres/H2-shaped. **Decide:** dialect seam for metadata-table DDL.

8. **(Minor) Non-scalar FK criteria (§4)** and **missing key field / bad `key` type (§3)** are hard
   failures by design; confirm ports fail (not silently skip) to match.

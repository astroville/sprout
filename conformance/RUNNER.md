# Sprout Conformance Runner Contract

This document is the **language-neutral runner contract** for the Sprout
conformance corpus. Any language harness that drives a Sprout engine against
this corpus MUST implement exactly this behavior. The corpus is data; this
contract is the only code-shaped agreement. A conforming engine passes **every**
case (both applies); a divergent one fails loudly.

The corpus is the executable counterpart of [`/spec/format.md`](../spec/format.md):
every expected value in every `expected.yaml` traces to a `format.md` §. When
this contract and `format.md` appear to disagree, `format.md` is authoritative.

---

## 1. The corpus layout

```
conformance/
  schema.sql                  # SQLite target tables (NO metadata tables)
  .gitattributes              # forces *.yaml/*.yml/*.list/*.sql to LF
  RUNNER.md                   # this file
  cases/
    <NN-name>/
      seeds.list              # the manifest for this case
      <V..>.yaml              # one or more seed files
      expected.yaml           # the expected-final-state manifest
```

Each case directory is **fully self-contained** and is the unit of pass/fail.
There is no shared state between cases.

---

## 2. Target database: in-memory SQLite, fresh per case

- The DB is **in-memory SQLite**, created **fresh for every case**. No shared
  state, no ordering dependence between cases.
- Conformance is **SQLite-only** here. Pinning a single dialect fixes type
  representation so cross-engine diffs are unambiguous. A Postgres or MySQL
  engine could pass this SQLite corpus yet still diverge on Postgres/MySQL type
  representation (NUMERIC text form, identifier case): that is an **accepted
  scope cut**. This corpus proves *apply semantics*, not dialect-specific type
  marshaling. A future `dialect-conformance` spec adds other targets.
- `schema.sql` creates ONLY the user (target) tables. The metadata tables
  `sprout_checksum` and `sprout_history` are the **engine's** responsibility
  (`format.md` §11): the engine creates them idempotently before any
  checksum/history access. The runner asserts they exist after the first apply.

---

## 3. Per-case procedure

For each case directory, the runner MUST do the following, in order.

### 3.1 Fresh DB

Open a brand-new in-memory SQLite database. Execute `schema.sql` verbatim. Do
**not** create the metadata tables — the engine does that.

### 3.2 Preload

If `expected.yaml` has a `preload:` block, INSERT those rows into the named
target tables using **direct SQL, bypassing the engine**. This seeds the DB so
the case can exercise update / skip / delete-of-existing paths. The `preload`
shape is identical to the `tables` shape (§5.2). A `DECIMAL` preload value MUST
be inserted as a numeric SQL literal (e.g. `1300.00`) so the decimal-equality
case (13) is not decided by SQLite storage accident.

### 3.3 First apply

Drive the engine to apply this case's `seeds.list` against the DB. The engine
discovers files from the manifest, derives names, topo-sorts on `dependsOn`,
resolves FK directives, and executes each file in its own transaction — all per
`format.md`. The base path the engine reads from is the case directory itself.

Capture the engine's returned **per-entry outcomes, in apply order** (across all
files, post topo-sort, document order within a file).

### 3.4 Diff the first apply against `expected.yaml`

Assert all **four surfaces**. Any mismatch ⇒ **case FAIL**; the report MUST name
which of the four surfaces diverged.

1. **outcomes** — the engine's returned per-entry outcome sequence MUST equal
   the manifest's `outcomes` list **exactly, in order**, including any `FAILED`.
2. **tables** — the target-table rows MUST equal the manifest's `tables`,
   **order-independent** (see §5.2 for the matching algorithm).
3. **checksum** — the `sprout_checksum` rows MUST equal the manifest's
   `checksum` (`$present` / `$absent` / exact; see §5.3).
4. **history** — the `sprout_history` rows MUST equal the manifest's `history`,
   **order-independent**, with canonical-JSON `record_key` and lowercased
   `action` (see §5.4).

### 3.5 Second apply (idempotency)

Apply the **same** `seeds.list` a second time, **without modifying the DB**
between applies. Assert:

- **Outcome of the second apply** depends on the case's `second_apply` mode:
  - **Default (`second_apply` absent, or `second_apply: checksum`):** every
    **file** is **SKIPPED via checksum**. The file's bytes are unchanged, so the
    engine skips the entire file and returns **no entry results** for it
    (`format.md` §12).
  - **`second_apply: entries`:** the case bypasses the checksum-skip (the
    `force`-apply path) to test entry-level idempotency directly. Every **entry**
    MUST report **SKIPPED**. A case uses this mode **only** when it specifically
    tests entry-level convergence with checksums bypassed.
- **No state change.** The target-table rows, `sprout_checksum`, and
  `sprout_history` MUST be **unchanged** from the post-first-apply state: no new
  history rows, no row churn, no checksum change.

Any deviation ⇒ **case FAIL** (idempotency violation).

> **Bug-catcher note.** Cases 12, 13, and 14 are bug-catchers: their second
> apply is the assertion that bites. A naive port that replicated legacy Java
> would emit a spurious `UPDATED` (cases 12/13) or store a `Map.toString()`
> `record_key` (case 14) and FAIL. They PASS only against the corrected
> semantics in `format.md`.

### 3.6 Report

Emit a per-case PASS/FAIL line and an overall summary. A language "passes the
corpus" iff **every** case passes **both** applies. The runner SHOULD emit a
machine-readable list of `{case, pass, failed_surface}` so cross-engine results
are directly comparable. The corpus is the source of truth for *which* cases
exist; each engine reports *which it passes*. For two conforming engines the
per-case pass result MUST be identical.

---

## 4. Comparison algorithm (normative — so every runner diffs identically)

Manifest comparator drift would undermine "identical pass result across
engines". Every runner MUST compare exactly as follows.

### 4.1 Row matching (order-independent surfaces: `tables`, `history`)

1. For each asserted row, build the set of **asserted columns** (the keys
   present in that manifest row). Columns **omitted** from a manifest row are
   **not asserted** — the runner ignores them on the DB side (this lets a case
   ignore auto-generated or default columns it does not care about).
2. Sort both the manifest rows and the DB rows by the table's identity columns
   (the primary/identity key columns), then by the remaining asserted columns,
   to produce a stable canonical order.
3. The surfaces match iff they have the **same number of rows** and each
   manifest row matches its positional DB counterpart **on every asserted
   column** under the value rules in §4.2.

### 4.2 Value comparison rules

- **Null.** The manifest literal `null` matches a DB `NULL` and nothing else.
  An asserted non-null value never matches a DB `NULL`.
- **Decimals / numerics.** Compared **by numeric value**, never by text
  (`format.md` §6). The manifest writes decimals as **quoted, scale-preserving
  strings** (`"1300.00"`) to defeat YAML numeric coercion; the runner parses
  both the manifest value and the DB value into an arbitrary-precision decimal
  and compares by value. Thus `"1300.00"`, `"1300"`, and `"1.3e3"` all match a
  stored `1300.00`. This is the **same** §6 numeric rule the engine's own
  change-detection uses, applied here in the comparator.
- **Strings.** Exact (code-point-for-code-point). `record_key` values are exact
  strings holding literal canonical JSON.
- **Booleans / other scalars.** Equality by value.

### 4.3 The `$auto` sentinel

A `tables` row column with value `"$auto"` asserts the column is **present and
non-null** but does **not** pin its value, and that across the matched rows the
`$auto` values are **distinct** (presence + uniqueness only). SQLite
`AUTOINCREMENT` rowids are not portable across engines/runs, so cases never
assert an exact `id`.

### 4.4 The `$present` / `$absent` sentinels (checksum surface only)

- `$present` — a `sprout_checksum` row exists for that `file_name` with a valid
  **32-character lowercase-hex** `checksum` value.
- `$absent` — **no** `sprout_checksum` row exists for that `file_name` (used by
  the FK-rollback case 08, where the failed file must not record a checksum).

### 4.5 Columns never asserted

`applied_at` (both metadata tables) and `sprout_history.id` are timestamp /
surrogate-identity columns and are **NEVER** asserted by the runner.

---

## 5. The `expected.yaml` manifest format

One YAML manifest per case. Purely declarative and language-neutral; the runner
parses it with the same YAML parser the engine already uses. A reviewer who has
read only this contract and one `expected.yaml` can state the expected DB state
without reading the seed YAML.

Top-level keys:

### 5.0 `description` (required)

One line stating what the case proves.

### 5.0a `second_apply` (optional)

`checksum` (default) or `entries`. See §3.5.

### 5.1 `preload` (optional)

Rows the runner INSERTs into the fresh DB **before** applying seeds (§3.2). Same
shape as `tables`. Omitted when the case starts from an empty DB.

```yaml
preload:
  category:
    - { code: books, name: Books, sort_order: 0 }
```

### 5.2 `tables` (required)

The expected target-table rows after the first apply. Order-independent (§4.1).

```yaml
tables:
  category:
    - { id: "$auto", code: electronics, name: Electronics, sort_order: 0 }
```

- `id: "$auto"` — auto-generated id, presence + uniqueness only (§4.3).
- An **omitted** column key means "do not assert that column" (§4.1).
- Decimals are quoted scale-preserving strings: `price: "1300.00"` (§4.2).
- Null is the literal `null`.

### 5.3 `checksum` (required)

The expected `sprout_checksum` rows. `file_name` is the stripped name
(`format.md` §13.2).

```yaml
checksum:
  - { file_name: V01_seed, checksum: "$present" }
```

`checksum` is `$present`, `$absent`, or an exact 32-hex digest.

### 5.4 `history` (required)

The expected `sprout_history` rows after the first apply. Order-independent,
sorted by `file_name, table_name, record_key, action` (§4.1).

```yaml
history:
  - { file_name: V01_seed, table_name: category, record_key: '{"code":"electronics"}', action: inserted }
```

- `record_key` is the **canonical JSON** identity string (`format.md` §11.2):
  a JSON object, no insignificant whitespace, keys in **declaration order**
  (not sorted), string values double-quoted. Wrap it in single quotes in YAML:
  `'{"code":"electronics"}'`. Composite:
  `'{"tenant_id":"acme","code":"x"}'`.
- `action` is the **lowercased** outcome name (`inserted`, `updated`,
  `deleted`).
- **SKIPPED and FAILED entries produce NO history row** — the manifest MUST NOT
  list them.

### 5.5 `outcomes` (required)

The expected per-entry outcomes **in apply order** (§3.3). The runner asserts
the engine's returned sequence equals this exactly.

```yaml
outcomes:
  - { file: V01_seed, table: category, key: { code: electronics }, outcome: INSERTED }
```

- `outcome` is the UPPERCASE enum: `INSERTED | UPDATED | DELETED | SKIPPED |
  FAILED`.
- `file` is the stripped seed-file name; `table` and `key` identify the entry.
  `key` is the identity map (the case-folded identity columns → values).

---

## 6. Line endings & checksum determinism

The checksum is MD5 over **LF-normalized** bytes (`format.md` §12). A fixture
committed with CRLF would parse fine but its on-disk bytes differ; an engine that
reads raw bytes on Windows, or one that has not yet implemented LF-normalization,
would compute a different digest. To keep the corpus deterministic across
platforms:

- `conformance/.gitattributes` forces `*.yaml`, `*.yml`, `*.list`, and `*.sql`
  to `text eol=lf` so every checkout materializes LF on disk.
- All fixture files are committed with LF and a single trailing newline.
- **A CRLF fixture is a corpus defect** — it silently changes a digest and
  breaks the second-apply checksum-skip cross-platform. A CI check SHOULD assert
  no `/conformance` fixture is CRLF, e.g.:

  ```sh
  git ls-files --eol conformance/ | grep -E 'w/crlf|w/mixed' && exit 1 || true
  ```

---

## 7. What the runner MUST NOT do

- MUST NOT create the metadata tables (that is the engine's job, §2).
- MUST NOT assert `applied_at` or `sprout_history.id` (§4.5).
- MUST NOT inspect the engine's emitted SQL text to verify quoting. Identifier
  quoting (always-quote, `format.md` §14) is asserted **behaviorally** via the
  reserved-word case (15): if the engine emits a bare reserved word the INSERT
  fails to parse on SQLite and the case fails.
- MUST NOT compare decimals by text or assert exact auto-increment ids.
- MUST NOT share DB state between cases.

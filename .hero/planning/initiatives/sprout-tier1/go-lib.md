---
title: "Native Go seeding engine"
slug: go-lib
type: feature
status: done
size: large
parent: sprout-tier1
depends-on: [java-conformance-wiring]
tags: [go, engine, port, conformance]
---
# Native Go seeding engine

## Summary

A native, idiomatic Go implementation of the Sprout seeding engine that mirrors
the Java reference's `Sprout.apply(connection)` contract and certifies **green
against all 18 cases of the shared `/conformance` corpus** on in-memory SQLite.
The engine implements the **corrected** `format.md` semantics (the five fixes:
case-folding, decimal value-equality, canonical-JSON `record_key`, always-quote
identifiers, LF-normalized checksum), not Java's current bugs — `go-lib` is a
port of the *behavior*, certified against the same corpus the corrected Java
engine certifies against.

The public surface accepts the host application's **own** `database/sql` handle.
Like Java (where the caller owns the `Connection`), Go callers own the `*sql.DB`
or `*sql.Tx`: when given a `*sql.Tx`, the engine **joins** that transaction and
**never commits or rolls back** it (the caller owns the boundary); when given a
`*sql.DB`, the engine runs **one transaction per seed file** (the §10 per-file
transaction/rollback semantics) and commits each on success. Seed discovery
supports **both** a directory path **and** an `fs.FS` (so `go:embed` ships seed
assets inside the application binary), which is the idiomatic Go equivalent of
Java's classpath-resource loading.

The library lives in its own Go module under `/go` (module path
`github.com/<org>/sprout/go`), depends on `gopkg.in/yaml.v3` for parsing,
`modernc.org/sqlite` (pure-Go, cgo-free) for the conformance driver, and a
decimal representation (`math/big.Rat` or `shopspring/decimal`) for the §6
value-equality comparator — the standout risk of this port.

This spec is **design only**. No engine code is written here; the build artifact
is the `/go` module produced by `/deliver go-lib`.

## Goals

- **Mirror the Java apply contract.** Expose `Apply(ctx, db *sql.DB, opts...)
  (Results, error)` and a `*sql.Tx`-joining variant. Caller owns the connection
  lifecycle; the engine never closes a `*sql.DB` or commits a caller's `*sql.Tx`.
- **Certify 18/18 conformance green.** A Go test harness implements `RUNNER.md`
  against `modernc.org/sqlite` in-memory, discovers cases from
  `../conformance/cases/`, runs the four-surface diff and the second-apply
  idempotency check, and passes every case identically to the corrected Java
  engine.
- **Get value-equality right.** Implement §6 numeric value-equality over the
  varied concrete types `database/sql` produces (`int64`, `float64`, `[]byte`,
  `string`, `nil`) so `1300`, `1300.00`, and `1.3e3` compare equal and no
  spurious UPDATE is emitted. This is the #1 risk and the load-bearing decision.
- **Implement the corrected behaviors natively.** Case-folding (lowercase both
  sides), partial-update, FK nested-map resolution, MD5-over-LF-normalized-bytes
  checksum, canonical-JSON `record_key` in declaration order.
- **Realize the dialect seam as a Go interface** with a `modernc.org/sqlite`
  implementation, and flag the param-naming coordination item with `dialect-seam`.
- **Be idiomatic Go.** Wrapped errors (no panics across the public boundary),
  `context.Context` threaded through, narrow interfaces, ordered data structures
  where map-iteration nondeterminism would break correctness.
- **Ship seeds in the binary.** `go:embed` + `fs.FS` discovery so an application
  embeds `db/seed/*.yaml` + `seeds.list` and applies them with no filesystem
  dependency at runtime.

Non-goals are under **Boundaries**.

## API design

### Public surface (`package sprout`)

The public entry point mirrors `Sprout.apply(Connection)`. The Java method takes
a JDBC `Connection` the caller owns; the Go analogue takes the caller's `*sql.DB`
or `*sql.Tx`. Two apply functions, distinguished by the connection type they
join:

```go
package sprout

// Apply discovers, orders, and applies seeds against db. Because db is a *sql.DB
// (a pool, not a transaction), the engine runs ONE TRANSACTION PER SEED FILE
// (format.md §10) and commits each file on success. The caller owns db: the
// engine never closes it.
func Apply(ctx context.Context, db *sql.DB, opts ...Option) (Results, error)

// ApplyTx applies seeds joining the caller's existing transaction. The engine
// runs all work on tx and NEVER commits or rolls back tx — the caller owns the
// boundary (this mirrors a JDBC caller who began their own transaction and
// passes the Connection mid-transaction). See "DB vs Tx semantics" below for
// how per-file rollback is emulated within a single caller transaction.
func ApplyTx(ctx context.Context, tx *sql.Tx, opts ...Option) (Results, error)

// Plan runs the full pipeline — discovery, topo-sort, FK resolution, change
// detection — and reports the would-be Outcome per entry WITHOUT persisting
// anything: it writes no sprout_history rows, updates no sprout_checksum row,
// and rolls back every per-file transaction. It is the no-commit preview backing
// the CLI's `plan` / `apply --dry-run`. Results carries the projected Outcomes
// exactly as a real Apply would have produced them. The caller owns db; the
// engine never closes it. Plan is sugar for Apply with WithDryRun() — both paths
// share one execution function (see "Dry-run / Plan mode" below).
func Plan(ctx context.Context, db *sql.DB, opts ...Option) (Results, error)

// Status reads the engine's applied-state metadata — the contents of
// sprout_checksum and sprout_history — so a caller (e.g. the CLI's `status`
// command) does not re-spell metadata SQL. It is read-only: it runs
// dialect.MetadataDDL() defensively (idempotent CREATE TABLE IF NOT EXISTS, so a
// never-applied DB returns empty rather than erroring) then SELECTs both tables.
// The caller owns db; the engine never closes it.
func Status(ctx context.Context, db *sql.DB, opts ...Option) (StatusReport, error)
```

Discovery source and behavior flags are functional options:

```go
type Option func(*config)

// WithFS sources seeds from an fs.FS (e.g. a go:embed embed.FS), rooted at
// basePath. This is the idiomatic Go path: the app embeds its seeds in the
// binary. Exactly one of WithFS / WithDir must be provided.
func WithFS(fsys fs.FS, basePath string) Option

// WithDir sources seeds from a real directory on disk at path.
func WithDir(path string) Option

// WithForce bypasses the checksum skip (format.md §12) and re-runs every file's
// entries — the Go analogue of Java's forceApply. Used by conformance case 11.
func WithForce() Option

// WithDryRun runs the full pipeline but persists nothing: every per-file
// transaction is rolled back, no history is written, no checksum is updated.
// Results still carries the projected Outcome per entry. Apply(ctx, db,
// WithDryRun()) and Plan(ctx, db) are equivalent. Implies checksum bypass (a
// dry run must preview already-applied files too, so it does not skip on a
// matching checksum).
func WithDryRun() Option

// WithHistory toggles sprout_history recording (default on).
func WithHistory(enabled bool) Option

// WithDialect overrides dialect auto-selection with an explicit Dialect.
func WithDialect(d Dialect) Option
```

`basePath` defaults to `db/seed/` (format.md §13) when `WithFS` is given without
an explicit path; `WithDir` takes the directory verbatim. A missing `seeds.list`
under the base path is a no-op (empty `Results`, nil error), not an error
(§13).

### Results shape

`Results` mirrors Java's per-file `FileResult` list with per-entry outcomes, so
the conformance harness can assert outcomes in apply order:

```go
type Results struct {
    Files []FileResult
}

type FileResult struct {
    Name    string        // seed file name, extension stripped (§13)
    Success bool          // false if a FAILED entry rolled the file back (§10)
    Skipped bool          // true if the whole file was checksum-skipped (§12)
    Entries []EntryResult // empty when Skipped; in document order otherwise
}

type EntryResult struct {
    Table   string
    Key     map[string]any // identity map in DECLARATION order — see record_key
    Outcome Outcome        // INSERTED | UPDATED | DELETED | SKIPPED | FAILED
    Err     error          // set (and wrapped) only when Outcome == FAILED
}

type Outcome int
const (
    Inserted Outcome = iota
    Updated
    Deleted
    Skipped
    Failed
)
func (o Outcome) String() string // "INSERTED" etc. — uppercase for outcomes
```

`EntryResult.Key` must preserve **declaration order** (key/match column order) so
`record_key` canonical-JSON serialization (§11) and the WHERE-clause column order
(§9) share one ordered structure. A Go `map` does **not** preserve order — the
identity is carried as an **ordered key/value slice** internally and exposed as a
map only at the API edge (or the API exposes an ordered type; see the record_key
section). The conformance harness asserts the canonical-JSON form, not the Go map.

For a `Plan` / `WithDryRun` run, `FileResult.Entries` carries the **projected**
Outcomes (what a real Apply would have produced) and `FileResult.Success`/`Skipped`
report what *would* have happened; nothing was persisted. `EntryResult.Outcome`
values are the same five enum members — a dry run reports `INSERTED`/`UPDATED`/
`DELETED`/`SKIPPED`/`FAILED` as projections, not as committed facts.

### StatusReport shape (read accessor)

`Status` returns the engine's applied-state metadata so a caller never re-spells
metadata SQL — go-lib stays the single source of truth for the §11 metadata
schema:

```go
type StatusReport struct {
    Checksums []ChecksumRow // sprout_checksum contents, ordered by file_name
    History   []HistoryRow  // sprout_history contents, ordered by id (apply order)
}

type ChecksumRow struct {
    FileName  string // sprout_checksum.file_name (extension-stripped name)
    Checksum  string // lowercase-hex MD5 (§12)
    AppliedAt string // opaque applied-time string (§11 — TEXT on SQLite)
}

type HistoryRow struct {
    FileName  string // sprout_history.file_name
    TableName string // sprout_history.table_name
    RecordKey string // canonical-JSON identity (§11), e.g. {"code":"electronics"}
    Action    string // lowercased outcome name (inserted | updated | deleted)
    AppliedAt string // opaque applied-time string
}
```

`Status` is read-only: it runs `dialect.MetadataDDL()` defensively (so a DB that
has never been applied to returns empty slices rather than an error on missing
tables) then `SELECT`s both tables via the dialect-quoted column names. It honors
`context.Context` like the apply paths. `id` is intentionally not surfaced
(non-portable rowid); `AppliedAt` is an opaque string per §11. Keep the surface
minimal — no filtering/pagination in this spec; the CLI formats the raw rows.

### Dry-run / Plan mode — no-commit preview

The CLI's `plan` / `apply --dry-run` needs the engine's projected Outcomes
**without** persisting — this is engine logic the CLI must not re-implement
(re-implementing discovery + FK resolution + change detection in the CLI would
duplicate the §6/§7/§8 rules and drift). go-lib owns it.

**Decision: ship both `Plan(ctx, db, opts...)` and `WithDryRun()`, with `Plan`
as thin sugar over `Apply(ctx, db, WithDryRun())`.** Rationale: `Plan` is the
discoverable, intention-revealing entry point the CLI calls; `WithDryRun()` keeps
the dry-run/real paths sharing **one** execution function so projected Outcomes
are guaranteed identical to what a real Apply produces (no second, drifting
projection path). Only `Apply` (the `*sql.DB` path) gets dry-run — it owns its
transactions and can roll them back. `ApplyTx` does **not** get a dry-run flag:
the engine never controls the caller's transaction, so it cannot guarantee a
rollback; a caller wanting a dry run on their own tx simply rolls their tx back
themselves after `ApplyTx`. State this asymmetry explicitly.

**Execution semantics (respecting caller-owns-the-connection + per-file txn):**

- Same pipeline as `Apply`: per seed file, `db.BeginTx`, run `metadataDdl`
  defensively, resolve FKs, detect changes, compute the per-entry Outcome.
- **Persist nothing.** Do not write `sprout_history` rows, do not upsert
  `sprout_checksum`. After computing all entry Outcomes for the file, **always
  `tx.Rollback()`** — even on full success — so the DB is untouched. (Reads
  inside the transaction still see preloaded/committed data, so change detection
  against existing rows is accurate.)
- **Implies checksum bypass.** A dry run must preview *every* file, including ones
  whose checksum already matches (the user wants to see "would be SKIPPED" /
  "would be no-op"), so `WithDryRun` forces the §12 skip off (like `WithForce`)
  but, unlike `WithForce`, commits nothing.
- **Projected FAILED still rolls its file.** A would-be FAILED entry (e.g. FK not
  found) reports `Outcome == Failed` and the projection stops processing the rest
  of that file (mirroring the real §10 stop-at-first-FAILED), then rolls back —
  identical to the committed path minus the commit.
- The dry-run rollback uses the same per-file execution function as `Apply`,
  parameterized by a "commit vs always-rollback" terminal step, so the two paths
  cannot diverge in discovery/resolution/detection.

Because no `*sql.DB` write is committed, `Plan`/`WithDryRun` is safe to run
against a production database read-path-style: it leaves `sprout_checksum`,
`sprout_history`, and all target tables exactly as it found them.

### DB vs Tx semantics — the per-file transaction precisely

This is the crux of mirroring Java's `execute(seedFile)` transaction lifecycle
(catalog §6) in Go's two-type (`*sql.DB` / `*sql.Tx`) world.

**`Apply(ctx, db *sql.DB, ...)` — engine owns per-file transactions.**
For each seed file, in topo order:

1. `tx, err := db.BeginTx(ctx, nil)` — begin a transaction for this file.
2. Run `dialect.metadataDdl()` (idempotent `CREATE TABLE IF NOT EXISTS`) before
   any checksum/history access; check the stored checksum (§12). If the checksum
   matches and `WithForce` is unset, **commit immediately** (no-op) and record
   the file as `Skipped` — no entry results.
3. Otherwise process entries in document order on `tx`:
   - On the **first FAILED** entry: `tx.Rollback()`, stop processing remaining
     entries, set `FileResult.Success = false`, do **not** update the checksum
     (file re-runs next invocation). The wrapped entry error is carried on the
     `EntryResult.Err` and surfaced (see error model).
   - For each non-SKIPPED success, insert one `sprout_history` row **on `tx`** so
     a later rollback also discards it.
4. After all entries succeed: upsert the checksum (§12) on `tx`, then
   `tx.Commit()`. Set `FileResult.Success = true`.

Files are independent transactions: file N committing does not roll back when
file N+1 fails — matching Java, where each `execute(seedFile)` commits per file.

Go has no JDBC `autocommit` concept, so the "restore caller autocommit" step of
catalog §6 is **not applicable** — `database/sql` is implicitly autocommitting on
`*sql.DB` and explicit on `*sql.Tx`. This is a clean simplification; state it so a
reader doesn't look for the autocommit save/restore.

**`ApplyTx(ctx, tx *sql.Tx, ...)` — caller owns the one transaction.**
The engine runs **all files and all entries on the single caller `tx`** and
**never calls `tx.Commit()` or `tx.Rollback()`** — the caller owns that boundary
(mirrors a JDBC caller mid-transaction). The per-file rollback semantics of §10
are emulated with **savepoints**:

- Before each file: `SAVEPOINT sprout_file_<n>` (via `dialect`-aware SQL; SQLite
  and Postgres both support `SAVEPOINT`/`ROLLBACK TO SAVEPOINT`/`RELEASE`).
- On the first FAILED entry in a file: `ROLLBACK TO SAVEPOINT sprout_file_<n>`
  (undoes that file's inserts + history within the caller's still-open tx), mark
  the file failed, and **continue to the next file** (or stop — see decision
  below) — but never roll back the whole caller transaction.
- On file success: `RELEASE SAVEPOINT sprout_file_<n>`, leaving the work staged
  in the caller's tx for the caller to commit.

**Decision to confirm at delivery:** whether `ApplyTx` *stops* at the first
failed file (Java `execute` returns `success=false` per file but the loop over
files in `applyAll` continues to the next file) or aborts the whole run. The Java
reference processes files independently and continues; mirror that — a failed
file is rolled back to its savepoint and the next file proceeds. The caller
inspects `Results` to decide whether to commit. Document this and cover it with a
conformance/unit test. (Conformance case 08 `fk-missing-rollback` is single-file,
so it exercises the rollback but not the cross-file continuation; add a Go unit
test for the multi-file-with-one-failed-file path.)

**Why savepoints, not a nested `*sql.Tx`:** `database/sql` has no nested
transactions; `db.BeginTx` on a connection already in a tx is not how the API
works. Savepoints are the standard SQL mechanism and both target drivers support
them. The engine's DML is identical between `Apply` and `ApplyTx` — only the
transaction-boundary management differs, so factor the per-file execution into one
function that takes an `execer` (an interface satisfied by both `*sql.Tx` and a
savepoint-scoped wrapper) and a "begin/commit/rollback file scope" strategy.

### Connection abstraction

Internally the engine executes against a minimal interface satisfied by `*sql.Tx`
(and, for the savepoint path, a thin wrapper), so the same execution code serves
both entry points:

```go
type execer interface {
    ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
    QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
    QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}
```

Both `*sql.Tx` and `*sql.DB` satisfy this, but the engine always operates on a
transaction (per-file for `Apply`, the caller's for `ApplyTx`), never directly on
the pool, so reads and writes in a file are consistent.

## Value-equality & decimal handling (the standout risk)

`format.md` §6 mandates **value-based** equality: `1300`, `1300.00`, `1.3e3` are
equal; trailing zeros and scale are irrelevant; numeric-vs-string never coerces;
null rules are explicit. The corrected rule is `compareTo`-style (NOT Java's
broken scale-sensitive `BigDecimal.equals`), so the Go port implements the
*corrected* §6, which is conveniently the more natural thing to write — but the
hazard is entirely in **what `database/sql` Scan hands you.**

### The hazard: `database/sql` Scan returns varied dynamic types

`detectChanges` compares each resolved seed field's value (from YAML, typed by
`yaml.v3`) against the existing stored value (from `database/sql`, typed by the
driver). Both sides arrive as `any` with driver/parser-dependent concrete types:

| Source | Column / scalar | `modernc.org/sqlite` Scan into `any` typically yields |
|---|---|---|
| DB | INTEGER / BIGINT | `int64` |
| DB | REAL / FLOAT | `float64` |
| DB | `DECIMAL(10,2)` (NUMERIC affinity) | **`[]byte` or `string`** — SQLite stores no true decimal; a literal `1300.00` may come back as text, or as `float64`/`int64` depending on storage class |
| DB | TEXT | `string` (or `[]byte`) |
| DB | NULL | `nil` |
| YAML | integer scalar | `int` / `int64` (yaml.v3) |
| YAML | float scalar | `float64` |
| YAML | quoted string | `string` |

Comparing these by Go `==` or by converting both to `float64` is **wrong**:

- `int64(1300) == float64(1300.0)` is a **compile error** (different types); via
  `any`, `==` compares type-then-value, so `any(int64(1300)) != any(float64(1300))`
  — a **spurious UPDATE** for an integer-vs-float pair that is numerically equal.
- `[]byte("1300.00")` from a DECIMAL column compared to `int(1300)` from YAML by
  `==` is never equal — **spurious UPDATE every run** (the exact §6 / case-13 bug
  the corpus catches). A `[]byte` is also not comparable to a number at all.
- `float64` parsing of `"1.3e3"` and `1300.00` loses precision for large/precise
  decimals — float comparison can both **mis-match equal values** and **mis-equal
  unequal ones** (e.g. `0.1 + 0.2`). Money columns are exactly where this bites.

### Design: a §6 value-equality comparator over a normalized decimal form

Implement a single comparator `valueEqual(old, new any) bool` realizing §6's
six rules, with a `toDecimal(any) (decimal, bool)` normalizer that converts any
numeric-bearing concrete type to a **canonical decimal** that compares by value,
not representation.

**Recommended representation: `shopspring/decimal`** (or `math/big.Rat`).
Rationale:

- **`shopspring/decimal`** — arbitrary-precision base-10 decimal. `decimal.Decimal`
  comparison via `.Equal()` is value-based and scale-insensitive (`1300` ==
  `1300.00` == `1.3e3`), exactly §6. Parses cleanly from string (`NewFromString`),
  `int64`, and `float64` (`NewFromFloat` — but prefer string parsing of the DB's
  `[]byte`/`string` form to avoid float rounding). It is the closest analogue to
  Java `BigDecimal.compareTo`. One small, well-maintained dependency.
- **`math/big.Rat`** — stdlib, no dependency; exact rational arithmetic, value
  comparison via `.Cmp() == 0`. Works, but parsing decimal/scientific notation
  into a `Rat` is fiddlier (`SetString` accepts `"1.3e3"` and `"1300.00"`), and
  rationals are less natural to round-trip to a canonical string for debugging.
- **Canonical string** — normalize each side to a trimmed fixed-point string and
  string-compare. Brittle for scientific notation and sign/zero edge cases; not
  recommended as the primary path.

**Decision: `shopspring/decimal`** as the comparison engine, because it maps
1:1 to the corrected `BigDecimal.compareTo` rule, parses all four numeric concrete
types Go produces, and keeps the comparator readable. `math/big.Rat` is the
stdlib-only fallback if the team wants zero non-test dependencies — call this out
and let delivery pick, but default to `shopspring/decimal`. (Note: `decimal` is a
**runtime** dependency of the library if used in the comparator, unlike
`modernc.org/sqlite` which is test-only. Weigh that in the choice; `big.Rat`
avoids any runtime dependency.)

**`toDecimal(v any) (decimal.Decimal, bool)` — per concrete type:**

| Concrete type | Handling |
|---|---|
| `nil` | not a decimal → `(_, false)` (null handled before numeric path) |
| `int`, `int8`…`int64` | `decimal.NewFromInt(int64(v))` → `(d, true)` |
| `uint`…`uint64` | convert to `int64`/`big.Int`, `decimal.NewFromBigInt` → `(d, true)` |
| `float64`, `float32` | parse via the **shortest exact string** of the float (`strconv.FormatFloat(f, 'g', -1, 64)` then `NewFromString`) to avoid binary-float artifacts; `(d, true)` |
| `[]byte` | `decimal.NewFromString(string(b))`; success → `(d, true)`; parse error → `(_, false)` (it's a text value, not numeric) |
| `string` | `decimal.NewFromString(s)`; success → `(d, true)`; parse error → `(_, false)` |
| `bool`, other | `(_, false)` (handled by the non-numeric path) |

The `[]byte`/`string` branches are what make DECIMAL columns work: a stored
`"1300.00"` parses to the same decimal value as YAML integer `1300`.

**`valueEqual(old, new any) bool` — the §6 state machine:**

1. Both `nil` → **equal**.
2. Exactly one `nil` → **not equal**.
3. `od, okOld := toDecimal(old); nd, okNew := toDecimal(new)`:
   - both numeric (`okOld && okNew`) → `od.Equal(nd)` (value equality,
     scale-insensitive).
   - **exactly one numeric** → **not equal** (§6 rule 4: numeric-vs-string never
     coerces — a stored text `"1300"` vs YAML int `1300` is NOT equal; but note
     the `[]byte`/`string` → numeric path means a *parseable-numeric* text on the
     DB side IS treated as numeric. Pin this carefully: §6 says "numeric vs
     string → not equal," and the corpus's representation rule treats decimal
     columns as numeric. The boundary is: **a value that parses as a number via a
     DECIMAL/NUMERIC column is numeric; a genuine TEXT column value is a string.**
     Because Go can't see the column type from the scanned `any` alone, decide the
     rule by **whether `toDecimal` succeeds on each side**, and document that the
     §6 numeric-vs-string distinction is realized as "both sides parse-as-decimal
     vs not." This is the one §6 subtlety where Go's type erasure forces an
     explicit, documented convention — flag it for conformance review against
     case 13 and case 16.)
4. Both non-numeric:
   - both `string`/`[]byte` → compare as strings (normalize `[]byte`→`string`),
     **exact** equality (case-folding applies to *keys*, not *values* — §7).
   - `bool` vs `bool` → value equality.
   - otherwise → `reflect.DeepEqual` / type-then-value equality.

**Test the comparator directly** (Go unit tests, independent of the corpus):
`1300` vs `1300.00` (int vs `[]byte`) equal; `1300` vs `1300.01` not equal;
`nil` vs `nil` equal; `nil` vs `0` not equal; `"abc"` vs `"abc"` equal;
`float64(1299.99)` vs `[]byte("1299.99")` equal; `0.1+0.2`-style precision case;
genuine-text `"1300"` vs int `1300` — assert the documented convention. These map
to conformance cases 13 and 16 but prove the comparator in isolation first.

## Corrected behaviors in Go

The five corrected `format.md` behaviors, each with its Go-specific hazard and
implementation note.

### Case-folding (§7) — lowercase both sides

Lowercase **both** the existing-row column names (from `sql.Rows.Columns()`) and
every resolved-data key (including synthesized `<field>_id` FK keys) before
comparison, using `strings.ToLower`. Java's bug was one-sided lowering; the Go
port lowercases at one consistent point: as `resolveReferences` output and the
identity/`lookupValues` map are built, so the resolved map and the existing-row
map share one lowercase key space. The column name written into SQL is the
lowercase form, quoted by the dialect (§14). Unicode note: use `strings.ToLower`
(simple, matches Java `toLowerCase()` for ASCII identifiers); conformance
identifiers are ASCII (`userName` → `username`), so locale-specific folding is not
a concern — state this.

### Partial-update (§9)

UPDATE sets **only** changed fields (the change set from `detectChanges`); INSERT
writes the full resolved set in **declaration order**. Go's map nondeterminism is
a real hazard here: column/value order for both the SET clause and the INSERT
column list must be **deterministic document/declaration order**, so the resolved
data is carried in an **ordered structure** (a `[]struct{Key string; Val any}` or
an ordered-map helper), never a bare `map[string]any` whose iteration is
randomized. Never `range` a `map` to emit SQL column lists. WHERE columns use
identity (key/match) order, also from the ordered structure.

### FK resolution (§8)

Within top-level `data` only, a field whose value **is a map** (`map[string]any`
after yaml.v3 decode) is an FK directive: lookup table = field name, criteria =
inner scalar map AND-ed, output column `<field>_id` = the referenced row's `id`
(lowercased per §7). Go's hazard is the "is this value a map?" test — Java uses
`instanceof Map`; Go uses a **type switch**:

```go
switch ref := value.(type) {
case map[string]any:   // FK directive
    // ... resolve, AND criteria, read referenced "id"
default:               // scalar — pass through unchanged
}
```

yaml.v3 decodes a YAML mapping into `map[string]any` by default (when decoding
into `any`/`map[string]any`); confirm the decode target so nested maps surface as
`map[string]any`, not `map[any]any` (the latter is the older `yaml.v2` behavior —
yaml.v3 uses `map[string]any` for string-keyed maps, but **verify** during
delivery and normalize if needed). Non-scalar FK criteria values → hard failure
(entry FAILED); missing referenced row → hard failure (entry FAILED → file
rollback). Referenced PK hardcoded to `id` (kept; latent #6).

### Checksum (§12) — MD5 over LF-normalized bytes

Read the **raw file bytes** (`fs.ReadFile` / `os.ReadFile`), normalize line
endings to LF **before** hashing (convert `\r\n` and lone `\r` to `\n` — i.e.
strip `\r` after collapsing `\r\n`), then `crypto/md5` over the normalized byte
stream, rendered **lowercase hex** (`hex.EncodeToString(sum[:])`, 32 chars).
Hash the normalized **raw bytes**, not the parsed structure — comments, key
order, and whitespace (other than line-ending style) still affect the digest.
Normalization: `bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))` then
`bytes.ReplaceAll(b, []byte("\r"), []byte("\n"))`. Applied-state keyed on file
name (extension stripped), string-equality compare against stored
`sprout_checksum.checksum`. Conformance fixtures are LF (enforced by the corpus's
`.gitattributes`), so the Go runner sees LF on disk and the digest matches the
corpus's `$present` assertion.

### `record_key` canonical JSON (§11) — Go map ordering is the trap

`record_key` is canonical JSON with keys in **key-declaration order** (the
WHERE-clause / identity order), compact (no insignificant whitespace), string
values double-quoted with JSON escaping, numbers in JSON numeric form. Single key
`{"code":"electronics"}`; composite `{"tenant_id":"acme","code":"electronics"}`
in declaration order, **not sorted**.

**The Go hazard: `json.Marshal(map[string]any)` sorts keys alphabetically and
loses declaration order.** That would produce `{"code":"...","tenant_id":"..."}`
(sorted) instead of declaration order — a conformance failure on case 18
(composite key). The identity must therefore be serialized from an **ordered
structure**, not a Go map:

- Carry the identity as an **ordered key/value slice** (declaration order
  preserved from `key`/`match` parsing).
- Build the JSON **manually** in declaration order (or marshal each value with
  `json.Marshal` for correct escaping/numeric form, and assemble the object
  string by hand): for each pair, append `"<key>":` then the `json.Marshal`ed
  value, comma-separated, wrapped in `{}`. Using `json.Marshal` on the *value*
  gives correct string escaping and numeric formatting; assembling the object
  manually gives declaration order. Do **not** `json.Marshal` the whole map.
- A `json.Encoder` with `SetEscapeHTML(false)` may be needed so values like `&`
  aren't escaped to `&` (match the corpus's literal expectation); confirm
  against the corpus's `record_key` strings.

Test the composite-key serialization directly against case 18's expected
`{"tenant_id":"acme","code":"x"}`.

### Always-quote identifiers (§14)

Delegated to the dialect seam — `dialect.Quote(id)` always quotes with the
dialect's quote char + doubling escape, no reserved-word list. See the seam
section.

## Idiomatic Go errors & context

- **Wrapped errors, no panics across the boundary.** Every failure returns an
  `error`; use `fmt.Errorf("...: %w", err)` to wrap so callers can
  `errors.Is`/`errors.As`. Define sentinel/typed errors for the hard-failure
  cases the spec names: unknown action (load error), bad `key` type, missing key
  field, missing FK referenced row, non-scalar FK criteria, dependency cycle,
  missing dependency. Example:

  ```go
  var ErrUnknownAction = errors.New("sprout: unknown seed action")
  type FKNotFoundError struct{ Table string; Criteria map[string]any }
  func (e *FKNotFoundError) Error() string { ... }
  ```

  Load-time hard errors (unknown action, dependency cycle/missing) are returned
  from discovery/parse **before** any apply, aborting the whole run — matching
  Java's parse-time throw. Entry-level hard failures (missing key field, FK not
  found, non-scalar criteria) become `Outcome == Failed` on the `EntryResult`
  with the wrapped error on `EntryResult.Err`, triggering the §10 file rollback —
  the engine does **not** panic, it records FAILED and rolls back.
- **The public API never panics.** Internal invariant violations may panic in
  dev, but the `Apply`/`ApplyTx` boundary recovers nothing it shouldn't and
  returns errors for all expected failure modes. (Acceptance criterion.)
- **`context.Context` threaded everywhere.** `Apply(ctx, ...)` passes `ctx` to
  every `ExecContext`/`QueryContext`/`BeginTx` call, so a cancelled context
  aborts the run (and rolls back the in-flight file transaction). No bare `Exec`
  / `Query` without context. This is the idiomatic Go addition over the Java
  contract (which has no cancellation surface).

## Dialect seam + SQLite driver choice

### The seam as a Go interface

Realize the four-operation `dialect-seam` contract as a Go interface:

```go
package sprout // or a sprout/dialect subpackage

type Dialect interface {
    // MetadataDDL returns the ordered CREATE TABLE IF NOT EXISTS statements for
    // sprout_checksum then sprout_history (format.md §11, dialect-seam (1)).
    MetadataDDL() []string
    // Quote always-quotes an identifier with the dialect quote char + doubling
    // escape, no reserved-word list (format.md §14, dialect-seam (2)).
    Quote(identifier string) string
    // Placeholder returns the bind token for the 1-based index-th parameter
    // (dialect-seam (3)). "?" for SQLite; "$N" for native Postgres.
    Placeholder(index int) string
    // Name is the stable lowercase dialect id, e.g. "sqlite" (dialect-seam (4)).
    Name() string
}
```

`SQLiteDialect` implements it exactly per `dialect-seam`'s SQLite section:

- `Name()` → `"sqlite"`.
- `Quote(id)` → `"\"" + strings.ReplaceAll(id, "\"", "\"\"") + "\""` (ANSI
  double-quote, doubling escape, always quote).
- `Placeholder(i)` → `"?"` (SQLite positional; index ignored).
- `MetadataDDL()` → the two exact statements from `dialect-seam`:
  `sprout_history.id INTEGER PRIMARY KEY AUTOINCREMENT`, `applied_at TEXT DEFAULT
  CURRENT_TIMESTAMP`, all string columns `TEXT`, `record_key TEXT` (canonical
  JSON as plain text). Use the exact DDL — the `INTEGER PRIMARY KEY AUTOINCREMENT`
  spelling is load-bearing (BIGINT silently disables AUTOINCREMENT on SQLite).

Dialect selection: the conformance harness injects `SQLiteDialect` explicitly via
`WithDialect`. For the general `Apply` path, default to SQLite for the shipped
build (Go has no JDBC `getDatabaseProductName` equivalent that's portable across
drivers without a query; auto-detection is a `WithDialect`-overridable convenience
deferred to a later spec). Document that the shipped Go lib targets SQLite; PG/
MySQL Go dialects are additive later (mirrors Java's retained-Postgres pattern but
out of scope here).

### SQLite driver: `modernc.org/sqlite` over `mattn/go-sqlite3`

**Recommendation: `modernc.org/sqlite`** (pure-Go, cgo-free), not
`mattn/go-sqlite3` (cgo). Rationale:

- **No cgo.** `modernc.org/sqlite` is a pure-Go transpilation of SQLite, so it
  builds with `CGO_ENABLED=0`, cross-compiles trivially (the whole point of
  shipping seeds in a Go binary via `go:embed`), and has no C toolchain
  requirement in CI or downstream consumers' builds. `mattn/go-sqlite3` needs cgo
  and a C compiler, complicating cross-compilation and static binaries — directly
  at odds with the embed-and-ship goal.
- **Conformance is test-scope.** The SQLite driver is a **test dependency** of
  `go-lib` (the conformance harness target), exactly as `sqlite-jdbc` is test-only
  in Java. It does not become a runtime dependency of applications using the lib
  against their own DB. So the choice is about the *test/CI* build ergonomics,
  where cgo-free wins decisively.
- **Scan-type behavior is the §6 risk surface.** `modernc.org/sqlite`'s
  `database/sql` Scan into `any` returns the varied types tabulated above
  (`int64`, `float64`, `[]byte`/`string` for NUMERIC). The §6 comparator is
  designed against exactly these. Pin the driver version and **verify the actual
  scanned types for the `DECIMAL(10,2)` `price` column during delivery** (write a
  probe test that scans a known `1300.00` and asserts the concrete Go type), since
  this drives the `toDecimal` `[]byte`/`string` branch. (Both drivers wrap the
  same SQLite type-affinity model, so the scanned types are similar, but verify
  the chosen one.)

Driver registration: `import _ "modernc.org/sqlite"`, open with
`sql.Open("sqlite", "file::memory:?cache=shared")` (or `:memory:` per-connection
— the harness needs a fresh DB per case; use a fresh `*sql.DB` per case to
guarantee isolation, since `:memory:` is connection-scoped).

### Placeholder / paramstyle — cross-spec coordination item

`dialect-seam` models the placeholder as `placeholder(index) -> String` (a
**positional** token: `?` vs `$N`). For SQLite this is sufficient (`?`). **But
this Go design surfaces a coordination finding for `dialect-seam`:** the seam
likely needs to expose **param-NAMING / paramstyle**, not just a positional
token, because:

- Go SQL drivers differ on placeholder *style*, not just the token: `?`
  (SQLite/MySQL, positional), `$N` (lib/pq, ordinal), `@name`/`:name`/`?NNN`
  (named, used by some drivers and by `database/sql`'s `sql.Named`). A single
  `Placeholder(index) string` can express `?` and `$N` but **cannot express named
  parameters** (`@p1`, `:name`) without also dictating how args are passed
  (`sql.Named` vs positional `args ...any`).
- The engine assembles DML by walking parameters in order and calling
  `Placeholder(i)`, passing positional `args ...any` to `ExecContext`. That works
  for `?` and `$N`. A future named-param dialect would need the seam to also say
  *how to bind* (positional slice vs `[]sql.NamedArg`), which the current
  4-operation surface doesn't cover.

**Action:** flag to `dialect-seam` that the placeholder operation may need to
generalize to a **paramstyle** concept (token form + binding mode) before a
named-param dialect (or a Go Postgres dialect using `pgx`'s `$N` with native
binding) is added. For SQLite-only `go-lib` this is **not blocking** — `?` works
today — but record it as a cross-spec note so the seam's additivity guarantee
holds when Go's PG dialect lands. (This is a design observation, not a `go-lib`
deliverable; the §Risks and §Boundaries reflect that.)

## YAML library (`gopkg.in/yaml.v3`)

Use `gopkg.in/yaml.v3`. Scalar typing — the §6 input side — works as follows:

- **Integer scalars** decode to `int` (Go platform int) when decoding into `any`;
  large values may become `int64`. The `toDecimal` int branch handles all widths.
- **Float scalars** (`1.3`, `1.3e3`, `1300.00` written unquoted) decode to
  `float64`. The `toDecimal` float branch uses shortest-exact-string parsing to
  avoid binary-float drift. Note: a YAML `1300.00` written unquoted is a
  `float64`; the corpus deliberately quotes decimals as strings in `expected.yaml`
  (`price: "1300.00"`) to defeat coercion, but **seed YAML** (`V*.yaml`) may write
  `price: 1300` (int) — both must compare equal to a stored `1300.00`, which the
  comparator guarantees.
- **Quoted scalars** (`"1300"`, `'electronics'`) decode to `string`. A quoted
  numeric string stays a `string` and (per the §6 convention) is treated by the
  comparator as numeric only if `toDecimal` parses it — see the documented §6
  numeric-vs-string boundary above; pin behavior against the corpus.
- **Mappings** decode to `map[string]any` (string-keyed) — this is what the FK
  type switch keys on. **Verify** yaml.v3 yields `map[string]any` (not
  `map[any]any`) for the FK nested-map case and the top-level `seed:`/`data:`
  maps; if a `map[any]any` surfaces, normalize keys to strings at decode.
- **Mapping order:** yaml.v3 does **not** preserve mapping order when decoding
  into `map[string]any`. Per format.md §13/§9/§11, table order, entry `data`
  order, and key/match order must be **document order**. So decode order-sensitive
  structures via `yaml.Node` (which preserves order) and walk the node's
  `Content` in order, OR decode into ordered structs/slices. **This is the YAML
  analogue of the record_key map hazard:** do not rely on `map[string]any`
  iteration for any document-order requirement. Decode the `seed:` mapping, each
  table's entry list, and each entry's `data`/`match`/`key` via `yaml.Node` to
  capture declaration order, then materialize ordered structures the engine uses.

`seeds.list` manifest is **not** YAML — parse it as UTF-8 lines (trim, skip blank
and `#`-comment lines) per §13, using `bufio.Scanner` over the file/`fs.FS` bytes.

## Conformance-runner plan

A Go test (`go/conformance/conformance_test.go`) implementing `RUNNER.md` against
`modernc.org/sqlite` in-memory, one subtest per case (`t.Run(caseName, ...)`) so
each case reports independently.

### Discovery

Discover cases from **`../conformance/cases/`** relative to the `/go` module root
(the corpus is sibling data, like Java's `../conformance/cases/`). Resolve the
path from the test's working directory (Go tests run in the package dir, so
`../../conformance/cases` from `go/conformance/`, or a resolvable constant). Sort
case directory names for deterministic ordering. **Fail loudly** if the corpus
directory is absent (mirrors Java's "don't masquerade as 0 cases all-green").

### Per-case execution (implements `RUNNER.md`)

1. **Fresh DB.** New `*sql.DB` via `sql.Open("sqlite", ":memory:")` per case
   (fresh memory DB, no shared state). Execute `/conformance/schema.sql` verbatim.
   Do **not** create metadata tables — the engine does (assert they exist after
   apply).
2. **Preload.** If `expected.yaml` has `preload:`, INSERT those rows directly
   (bypassing the engine), per the manifest representation rules.
3. **First apply.** Drive `ApplyTx` or `Apply` with the case's seeds sourced via
   `WithDir(caseDir)` (or `WithFS` over an `os.DirFS(caseDir)`), explicit
   `WithDialect(SQLiteDialect{})`. Capture per-entry outcomes in apply order.
4. **Four-surface diff** against `expected.yaml` (parsed with `yaml.v3`):
   - returned outcomes == `outcomes` (exact ordered sequence, incl. FAILED);
   - target rows == `tables` (order-independent; `$auto` id presence-only; omitted
     columns not asserted);
   - `sprout_checksum` == `checksum` (`$present` / `$absent` / exact);
   - `sprout_history` == `history` (order-independent; canonical-JSON
     `record_key`; lowercased `action`; `id`/`applied_at` never asserted).
   Mismatch → case FAIL reporting which surface diverged.
5. **Second apply (idempotency).** Re-apply same seeds without modifying the DB.
   Default: every file checksum-skipped (no entry results, no new history, no row
   churn). A case carrying `second_apply: entries` expects every entry SKIPPED
   (checksum bypassed via `WithForce`). Assert target rows, `sprout_checksum`,
   `sprout_history` unchanged.
6. **Report.** Per-case PASS/FAIL; corpus passes iff all 18 cases pass both
   applies.

### Manifest comparator (per `RUNNER.md`)

- Parse `expected.yaml` with `yaml.v3`.
- Rows order-independent: sort expected and actual by primary/identity columns
  before diffing.
- **Decimals by numeric value:** compare `price`-style columns with the **same §6
  comparator** the engine uses (`toDecimal` + `decimal.Equal`), so `"1300.00"`,
  `"1300"`, `"1.3e3"` all match a stored `1300.00`. Reuse the engine's
  comparator — do not write a second one (guards against comparator drift across
  the engine and the harness, a `RUNNER.md` risk).
- Nulls explicit: YAML `null` → column IS NULL; omitted key → not asserted.
- Strings exact, including `record_key` (literal canonical JSON).
- Sentinels: `$auto` (id present + unique, value not asserted), `$present`
  (checksum row exists, 32-char lowercase-hex), `$absent` (no checksum row).
- `applied_at` / `id` never asserted.

### SQLite affinity caveat (case 13)

SQLite's NUMERIC affinity may store `DECIMAL(10,2)` as `1300.0` vs `1300.00`
depending on the literal. The harness reads `price` back through the §6
comparator (numeric value), never by text, so case 13 passes by the engine's
comparator, not by storage accident. Preload `price` via a SQL literal `1300.00`.

## Packaging

Go module under `/go`:

```
/go/
  go.mod                       # module github.com/<org>/sprout/go ; go 1.22+
  go.sum
  sprout.go                    # package sprout: Apply, ApplyTx, Plan, Status, Options, Results, StatusReport
  loader.go                    # discovery, seeds.list parse, name derivation, topo-sort, checksum
  executor.go                  # per-file txn / savepoint, the 5 outcomes, detectChanges, FK resolve
  equality.go                  # valueEqual + toDecimal (the §6 comparator)
  recordkey.go                 # canonical-JSON record_key (ordered)
  dialect.go                   # Dialect interface + SQLiteDialect
  ordered.go                   # ordered key/value structure helpers (no map for SQL order)
  errors.go                    # sentinel + typed errors
  embed_example_test.go        # documents go:embed usage (//go:embed db/seed/*)
  conformance/
    conformance_test.go        # the RUNNER.md harness over ../../conformance/cases
  internal/...                 # if any non-exported helpers grow large
```

- **Module path** `github.com/<org>/sprout/go` (replace `<org>` with the real
  org at delivery). Independent module under `/go` so Go tooling treats it as its
  own module (matches the `/java` relocation pattern from `repo-restructure`).
- **`go:embed` support.** The library accepts an `fs.FS` via `WithFS`, so a
  consuming application writes:

  ```go
  //go:embed db/seed/*.yaml db/seed/seeds.list
  var seeds embed.FS
  // ...
  sprout.Apply(ctx, db, sprout.WithFS(seeds, "db/seed"))
  ```

  The seeds ship inside the application binary; no runtime filesystem dependency.
  Provide a short doc example (`embed_example_test.go`) demonstrating this.
- **Dependencies:** `gopkg.in/yaml.v3` (runtime), the decimal lib
  (`shopspring/decimal` runtime, **or** `math/big.Rat` stdlib — see §value-
  equality decision), `modernc.org/sqlite` (**test-only** — `go.mod` direct dep
  used only by the conformance harness; not imported by the library packages).
  Keep the runtime dependency surface minimal; if avoiding any runtime dep
  matters, choose `math/big.Rat` and drop `shopspring/decimal`.
- **Build/test commands:** `cd go && go test ./...` runs unit tests + the
  conformance harness; `CGO_ENABLED=0 go build ./...` must succeed (proves the
  cgo-free choice). The gate: `go test ./conformance/` reports 18/18.

## Acceptance Criteria

- THE SYSTEM SHALL expose `Apply(ctx, db *sql.DB, opts ...Option) (Results,
  error)` and `ApplyTx(ctx, tx *sql.Tx, opts ...Option) (Results, error)`,
  accepting the caller's own `database/sql` handle and never closing a `*sql.DB`.
- WHEN given a `*sql.DB` THE SYSTEM SHALL run one transaction per seed file,
  committing each file on success and rolling back a file on its first FAILED
  entry without updating that file's checksum (format.md §10).
- WHEN given a `*sql.Tx` THE SYSTEM SHALL run all work on the caller's
  transaction, emulate per-file rollback via savepoints, and SHALL NOT commit or
  roll back the caller's transaction.
- THE SYSTEM SHALL expose `Plan(ctx, db, opts...) (Results, error)` and a
  `WithDryRun()` option, with `Plan` equivalent to `Apply(ctx, db, WithDryRun())`
  and both sharing one execution function so projected Outcomes match a real
  Apply.
- WHEN run in dry-run / Plan mode THE SYSTEM SHALL run the full pipeline
  (discovery, FK resolution, change detection), populate `Results` with the
  projected per-entry Outcome, write no `sprout_history` rows, update no
  `sprout_checksum` row, and roll back every per-file transaction so the database
  is left unchanged.
- WHILE in dry-run mode THE SYSTEM SHALL bypass the §12 checksum skip so
  already-applied files are still previewed.
- THE SYSTEM SHALL expose `Status(ctx, db, opts...) (StatusReport, error)`
  returning the contents of `sprout_checksum` and `sprout_history`, performing no
  writes, so callers do not re-spell metadata SQL.
- IF `Status` is called against a database with no Sprout metadata tables THEN THE SYSTEM SHALL create them idempotently and return empty results rather than erroring.
- THE SYSTEM SHALL discover seeds from either a directory (`WithDir`) or an
  `fs.FS` (`WithFS`, enabling `go:embed`), defaulting the base path to `db/seed/`,
  and SHALL treat a missing `seeds.list` as a no-op (empty Results, nil error).
- THE SYSTEM SHALL implement format.md §6 value-equality over the concrete types
  `database/sql` Scan produces (`int64`, `float64`, `[]byte`, `string`, `nil`)
  via a decimal comparator, such that `1300`, `1300.00`, and `1.3e3` compare equal
  and a stored `DECIMAL` value equal to a YAML integer produces no UPDATE.
- THE SYSTEM SHALL compare both-null as equal, exactly-one-null as a change, and
  SHALL NOT coerce a genuine string value against a numeric value (per the
  documented §6 numeric-vs-string convention).
- THE SYSTEM SHALL case-fold by lowercasing both existing-row column names and
  resolved-data keys (including synthesized `<field>_id` keys) before comparison
  (format.md §7).
- THE SYSTEM SHALL serialize `record_key` as compact canonical JSON in key-
  declaration order (not Go map-sorted order), e.g. `{"code":"electronics"}` and
  `{"tenant_id":"acme","code":"x"}` (format.md §11).
- THE SYSTEM SHALL compute the checksum as MD5 over LF-normalized file bytes,
  lowercase hex, computed before YAML parsing (format.md §12).
- THE SYSTEM SHALL resolve FK directives by type-switching on `map[string]any`
  values in top-level `data`, AND-ing inner scalar criteria, writing `<field>_id`
  from the referenced row's `id`, and failing the entry on a missing referenced
  row or non-scalar criteria (format.md §8).
- THE SYSTEM SHALL emit INSERT/UPDATE/WHERE columns in deterministic declaration
  order using an ordered structure, never bare Go map iteration (format.md §9).
- THE SYSTEM SHALL implement the four-operation `Dialect` interface
  (`MetadataDDL`, `Quote`, `Placeholder`, `Name`) and a `SQLiteDialect` realizing
  it per the dialect-seam SQLite spec (ANSI-quote with doubling escape, `?`
  placeholder, exact `INTEGER PRIMARY KEY AUTOINCREMENT` DDL).
- THE SYSTEM SHALL use `modernc.org/sqlite` (pure-Go, cgo-free) for the
  conformance harness, and `CGO_ENABLED=0 go build ./...` SHALL succeed.
- THE SYSTEM SHALL thread `context.Context` through every database call so a
  cancelled context aborts the run and rolls back the in-flight file transaction.
- IF an error occurs THEN THE SYSTEM SHALL return a wrapped `error` value and
  SHALL NOT panic across the `Apply`/`ApplyTx` boundary; load-time hard errors
  abort the run, and entry-level hard failures become `Outcome == Failed` with a
  wrapped `EntryResult.Err`.
- THE SYSTEM SHALL provide a Go conformance harness that discovers cases from
  `../conformance/cases/`, runs each against a fresh in-memory SQLite DB per
  `RUNNER.md` (schema load → optional preload → first apply + four-surface diff →
  second apply asserting idempotency), failing loudly if the corpus is absent.
- WHEN the Go conformance harness runs against the corpus THE SYSTEM SHALL report
  **all 18 cases green** (outcomes, target rows, checksums, history matching
  expected) on both first and second apply, identical to the corrected Java
  result.
- THE SYSTEM SHALL package as a Go module under `/go` (module path
  `github.com/<org>/sprout/go`) with the SQLite driver as a test-only dependency.

## Changes (delivered)

The `/go` module (`github.com/bdwheeler/sprout/go`) was created with:

- `go/go.mod` / `go/go.sum` — module declaration; runtime deps `gopkg.in/yaml.v3`
  and `github.com/shopspring/decimal`; `modernc.org/sqlite` is test-only (imported
  only by the conformance harness and the engine's `_test.go` files).
- `go/sprout.go` — public surface: `Apply`, `ApplyTx`, `Plan`, `Status`, the
  functional `Option`s, `Results`/`FileResult`/`EntryResult`, `Outcome`,
  `StatusReport`; per-file txn (`applyFileDB`) and savepoint (`applyFileTx`)
  execution with a commit-vs-always-rollback terminal step shared by dry-run.
- `go/loader.go` — manifest + dir/`fs.FS` discovery, content-map entry point,
  name derivation, MD5-over-LF-normalized checksum, order-preserving YAML parse
  via `yaml.Node`, depth-first topo-sort.
- `go/executor.go` — the three action state machines, the five outcomes, FK
  resolution, case-folding, partial-update, change detection, history/checksum SQL.
- `go/equality.go` — the §6 `valueEqual` + `toDecimal` comparator over
  `database/sql`'s varied scan types (`shopspring/decimal`).
- `go/recordkey.go` — ordered canonical-JSON `record_key` (declaration order,
  HTML-escaping disabled, built by hand — never `json.Marshal(map)`).
- `go/dialect.go` — `Dialect` interface (four operations; `paramStyle` omitted as
  Java did) + `SQLiteDialect`.
- `go/ordered.go` — `orderedMap` (insertion-ordered key/value structure used
  everywhere document/declaration order matters).
- `go/errors.go` — sentinel + typed errors (`ErrUnknownAction`, `ErrBadKeyType`,
  `ErrDependencyCycle`, `ErrMissingDependency`, `MissingKeyFieldError`,
  `FKNotFoundError`, `NonScalarCriterionError`).
- `go/conformance/conformance_test.go` — the `RUNNER.md` harness over
  `../../conformance/cases/` (18 subtests; four-surface diff + second-apply
  idempotency; reuses the engine's decimal comparator).
- `go/equality_test.go`, `go/recordkey_test.go`, `go/sprout_test.go`,
  `go/errors_test.go`, `go/embed_example_test.go` (+ `go/testdata/db/seed/*`) —
  comparator/driver-probe/order-determinism/tx-semantics/dry-run/Status/checksum/
  no-panic unit tests and the `go:embed` doc example.

## Boundaries

- **Not** changing `format.md`, the conformance corpus / `RUNNER.md`, or the
  dialect-seam design — `go-lib` **consumes** all three and certifies against
  them. A red Go case is a signal to fix the Go port (or, if the spec is wrong,
  escalate upstream), not to bend the corpus.
- **Not** delivering Postgres or MySQL Go dialects. The shipped lib targets
  SQLite; PG/MySQL Go dialects are additive later (the seam is designed for it).
  The native-`$N` / named-param paramstyle generalization is a **coordination
  note to `dialect-seam`**, not a `go-lib` deliverable.
- **Not** generalizing the dialect seam's `Placeholder` operation — that is a
  flagged cross-spec finding for `dialect-seam` (see §dialect seam). `go-lib`
  implements the current 4-operation surface as-is for SQLite.
- **Not** adding new seeding behavior, actions, entry fields, or FK PK-name
  configurability. The hardcoded `id` PK and all hard-failure behaviors are kept
  exactly as the corrected `format.md` specifies.
- **Not** implementing connection auto-detection beyond a SQLite default +
  `WithDialect` override — production dialect detection is deferred.
- **Not** offering dry-run on `ApplyTx`. Dry-run requires the engine to control
  the transaction boundary (to guarantee rollback); on a caller-owned `*sql.Tx`
  the caller rolls their own tx back. `Plan`/`WithDryRun` are `*sql.DB`-path only.
- **Not** adding filtering, pagination, or formatting to `Status` — it returns
  raw `sprout_checksum`/`sprout_history` rows; the CLI (go-cli) owns presentation.
- **Not** depending on cgo. `mattn/go-sqlite3` is explicitly rejected for the
  cgo-free `modernc.org/sqlite`.
- **Not** beginning delivery before `java-conformance-wiring` certifies the
  corrected Java engine green — that is the Phase-0 exit gate that produces the
  trustworthy oracle and green corpus `go-lib` certifies against.

## Risks

- **Decimal scan types (#1 risk).** `database/sql` + `modernc.org/sqlite` return
  DECIMAL/NUMERIC as `[]byte` or `string`, BIGINT as `int64`, REAL as `float64`,
  NULL as `nil`. Comparing by Go `==` or float conversion mis-detects changes →
  spurious UPDATE (or missed change). Mitigation: the `toDecimal` normalizer +
  `decimal.Equal` comparator with explicit `[]byte`/`string`/`int64`/`float64`/
  `nil` branches, plus a **driver-probe test** that asserts the actual scanned Go
  type for the `price DECIMAL(10,2)` column before relying on the `[]byte` branch.
  The §6 numeric-vs-string boundary (a parseable-numeric text vs a genuine TEXT
  value) is the one place Go's type erasure forces a documented convention —
  pin it against conformance cases 13 and 16 at delivery.
- **Go map iteration randomization.** Two correctness hazards: (a) `record_key`
  canonical JSON must be declaration order, but `json.Marshal(map)` sorts keys;
  (b) INSERT/UPDATE/WHERE column order must be document order, but `range` over a
  `map` is randomized. Mitigation: carry all order-sensitive data (identity,
  resolved `data`, key/match) in **ordered structures**; build `record_key` JSON
  manually in order; never `range` a map to emit SQL or JSON. Tested against
  composite-key case 18.
- **cgo / driver choice.** `mattn/go-sqlite3` (cgo) would break cross-compilation
  and `CGO_ENABLED=0` static builds, defeating the `go:embed`-and-ship goal.
  Mitigation: `modernc.org/sqlite` (pure Go); enforce `CGO_ENABLED=0 go build` in
  CI as an acceptance check.
- **yaml.v3 mapping order + map type.** yaml.v3 does not preserve mapping order
  into `map[string]any`, and FK nested maps must decode to `map[string]any` (not
  `map[any]any`). Mitigation: decode order-sensitive structures via `yaml.Node`
  to capture document order; verify/normalize the FK nested-map type at decode.
- **Savepoint emulation in `ApplyTx`.** Emulating per-file rollback via
  `SAVEPOINT`/`ROLLBACK TO` within the caller's transaction must exactly match
  the per-file isolation `Apply` gets from real transactions, including the
  cross-file continuation decision. Mitigation: factor one per-file execution
  function with a pluggable scope strategy; add a Go unit test for the multi-file
  one-failed-file path (not covered by the single-file corpus case 08).
- **Comparator drift between engine and harness.** If the harness implements its
  own decimal/null comparison, "identical pass result" across engines is
  undermined. Mitigation: the harness reuses the engine's exported §6 comparator.
- **Paramstyle coordination.** The seam's positional `Placeholder` can't express
  named params; a future Go Postgres dialect (pgx `$N` + native binding) may need
  a paramstyle generalization. Non-blocking for SQLite `go-lib`; recorded as a
  `dialect-seam` coordination note so the seam's additivity holds when Go's PG
  dialect lands.
- **`completed_at`/applied-state across runs is not tested by the corpus** (fresh
  DB per case), so the §12 one-time-rehash-on-upgrade behavior is not exercised
  by conformance; it only matters for real upgrades. Note it; do not over-engineer
  a migration path the corpus can't assert.

## Validation

- **Conformance gate.** `cd go && go test ./conformance/` reports **18/18** green
  on first and second apply against the corrected corpus. This is the primary
  acceptance gate. Spot-check that bug-catcher cases 12 (`userName` SKIPPED), 13
  (`1300` vs `1300.00` SKIPPED), 14 (canonical-JSON `record_key`) pass — they are
  the cases a naive port fails.
- **Comparator unit tests.** Direct `valueEqual`/`toDecimal` tests over `int64`/
  `float64`/`[]byte`/`string`/`nil` pairs (the §6 matrix), independent of the
  corpus, including the precision and numeric-vs-string boundary cases.
- **Driver-probe test.** Scan a known `DECIMAL(10,2)` `1300.00` from
  `modernc.org/sqlite` and assert the concrete Go type, validating the `toDecimal`
  `[]byte`/`string` branch assumption.
- **Record-key test.** Serialize single and composite identities; assert exact
  `{"code":"electronics"}` / `{"tenant_id":"acme","code":"x"}` in declaration
  order (guards the map-sort hazard).
- **Order determinism test.** Apply a multi-column entry repeatedly; assert
  stable INSERT/SET/WHERE column order (guards map-iteration randomization).
- **Tx-semantics tests.** (a) `Apply` per-file rollback leaves prior committed
  files intact; (b) `ApplyTx` never commits/rolls back the caller tx, savepoint
  rollback undoes only the failed file, and the caller can commit the rest;
  (c) cancelled `context` aborts mid-run and rolls back the in-flight file.
- **Dry-run / Plan tests.** Run `Plan` (and `Apply` with `WithDryRun()`) against a
  preloaded DB; assert (a) `Results` Outcomes match what a real `Apply` produces
  for the same seeds (run the same case both ways, compare projected vs committed
  Outcomes); (b) after the dry run, `sprout_history`, `sprout_checksum`, and all
  target tables are byte-for-byte unchanged (no writes leaked); (c) an
  already-applied (checksum-matching) file is still previewed; (d) a projected
  FAILED entry stops its file and reports `Failed`.
- **Status tests.** After an `Apply`, `Status` returns the expected
  `ChecksumRow`/`HistoryRow` contents (matching what the conformance harness reads
  directly); `Status` against a fresh never-applied DB creates the metadata tables
  idempotently and returns empty slices with no error; `Status` performs no writes
  to target tables.
- **cgo-free build.** `CGO_ENABLED=0 go build ./...` succeeds.
- **Checksum cross-platform test.** Same logical file as CRLF vs LF bytes hashes
  identically (LF normalization), matching the corpus digest.
- **No-panic boundary test.** Force each hard-failure mode (unknown action, bad
  key type, missing key field, FK not found, non-scalar criteria, dependency
  cycle/missing); assert an `error` (not a panic) and correct
  load-abort-vs-entry-FAILED classification.
- **EARS/lint.** `hero spec lint go-lib` to confirm acceptance criteria classify
  cleanly.

## Kickoff

Native Go port of the Sprout seeding engine: `Apply(ctx, db)` / `ApplyTx(ctx,
tx)` / `Plan(ctx, db)` (dry-run) / `Status(ctx, db)` (metadata read) mirroring
Java's caller-owns-the-connection contract, seeds discovered from a dir or
`go:embed` `fs.FS`, certified 18/18 against the shared `/conformance` corpus on
pure-Go `modernc.org/sqlite`. The standout work is the §6 decimal value-equality
comparator over `database/sql`'s varied scan types.

**Status:** done — the `/go` module is delivered and certifies **18/18 against
the shared `/conformance` corpus** on pure-Go `modernc.org/sqlite`, with the
mandated unit tests (comparator, record-key, tx-semantics incl. the multi-file
savepoint path, dry-run/Plan, Status, LF-checksum, no-panic boundary) all green.
`CGO_ENABLED=0 go test ./...` is fully green; `go vet`/`gofmt` clean. Module path
`github.com/bdwheeler/sprout/go`.

**Pick up at:** `/deliver go-lib` — scaffold the `/go` module
(`github.com/<org>/sprout/go`), then build in this order: (1) `equality.go` —
`toDecimal` + `valueEqual` with direct unit tests (the #1 risk, prove it first);
(2) `dialect.go` `SQLiteDialect`; (3) `loader.go` discovery/topo/LF-checksum +
`recordkey.go` ordered canonical JSON; (4) `executor.go` outcomes + per-file txn /
savepoint, with a "commit vs always-rollback" terminal step so `Plan`/`WithDryRun`
shares the path; (5) `Status` read accessor; (6) the `conformance/` harness over
`../../conformance/cases/`. Gate: `go test ./conformance/` reports 18/18.

→ `.hero/planning/initiatives/sprout-tier1/go-lib.md`

**Files:** `.hero/planning/initiatives/sprout-foundation/spec-format-doc.md`
(§6/§7/§8/§9/§11/§12 rules), `.hero/planning/initiatives/sprout-foundation/conformance-suite.md`
(`RUNNER.md` contract + expected.yaml format), `.hero/planning/initiatives/sprout-foundation/dialect-seam.md`
(seam surface + SQLite DDL), `.hero/knowledge/java-behavior-catalog.md` (§1 numeric, §2 case-folding hazards)
**Skip:** `mattn/go-sqlite3` (cgo — use `modernc.org/sqlite`); `json.Marshal(map)` for record_key (sorts keys — build ordered JSON by hand); float comparison for §6 (use decimal); Postgres/MySQL Go dialects (additive later); dry-run on `ApplyTx` (caller owns that tx — rolls back themselves); a second projection path for Plan (share the Apply execution function).

---
title: "Cross-language CLI over go-lib"
slug: go-cli
type: feature
status: done
size: medium
parent: sprout-tier1
depends-on: [go-lib]
tags: [go, cli, binary, tooling]
---
# Cross-language CLI over go-lib

## Delivered

Implemented under `/go/cmd/sprout` (`package main`, same module as `go-lib`):

- `cmd/sprout/main.go` — subcommand dispatch (stdlib `flag`, hand-rolled, zero new
  CLI dependency), SIGINT-cancellable context, `version`/`--version`, usage with
  the exit-code contract, binary-only `import _ "modernc.org/sqlite"`.
- `cmd/sprout/commands.go` — `apply`/`force-apply`/`plan` (over `sprout.Apply` +
  `WithDir`/`WithDialect`/`WithForce`/`WithDryRun`/`WithHistory`), `status` (over
  `sprout.Status`), `validate` flag wrapper, connection open/ping/close lifecycle,
  schema-path auto-discovery.
- `cmd/sprout/dsn.go` — single scheme→driver/dialect mapping table; sqlite/file
  supported, postgres/mysql recognized and erroring clearly (deferred to
  `dialect-pg-mysql`); SQLite DSN normalization to modernc's `file:` form.
- `cmd/sprout/output.go` — table + JSON renderers for apply/status (one
  serialization of `go-lib`'s `Results`/`StatusReport`), exit-code derivation.
- `cmd/sprout/validate.go` — DB-free schema gate (`santhosh-tekuri/jsonschema/v6`,
  pure Go), normalize-then-validate on `action`, no `database/sql` import on path.
- `cmd/sprout/{cli,dsn}_test.go` + `cmd/sprout/testdata/` — apply/plan/status/
  validate/exit-code/DSN tests against temp SQLite.
- `.goreleaser.yaml` — CGO_ENABLED=0 matrix (linux/darwin/windows × amd64/arm64),
  version ldflags, archives + checksums.
- `go.mod`/`go.sum` — added `santhosh-tekuri/jsonschema/v6` (+ pure-Go transitives).
  `go-lib`'s engine and the library's runtime dep surface are unchanged.

**Notable resolution:** the headline dry-run risk is moot — `go-lib` shipped
`WithDryRun`/`Plan`/`Status`, so `plan` and `status` are fully delivered through
the engine, not stubbed or re-implemented in the CLI.

## Summary

`sprout` is the single cross-language command-line tool for the Sprout seeding
program: a **thin wrapper over `go-lib`** compiled to a single static binary that
any project can use to apply YAML seeds, regardless of the application's own
language. Where `go-lib` is consumed **in-process** (the host app owns its
`*sql.DB`/`*sql.Tx` and calls `Apply`), the CLI is the **manual-ops / out-of-
process** surface: an operator runs `sprout apply --dsn …` against a database
from a shell, a Makefile, a CI step, or a container entrypoint. The CLI therefore
**opens and owns its own connection** (the one architectural difference from the
library's caller-owns-the-handle contract) and otherwise delegates *all* engine
behavior to `go-lib`.

The binary lives under `/go` as `cmd/sprout`, builds with `CGO_ENABLED=0` (which
works precisely because `go-lib` chose pure-Go `modernc.org/sqlite`), and ships
multi-platform via goreleaser.

Command surface:

- `apply` — discover and apply seeds from a directory/manifest against the DB at
  `--dsn`, skipping unchanged files via checksum (the default `go-lib` path).
- `force-apply` — re-apply ignoring checksums, re-running every entry (wraps
  `go-lib`'s `WithForce`).
- `status` — read `sprout_checksum` + `sprout_history` and show applied files /
  history; read-only, no engine apply.
- `validate` — structurally validate a seed directory against
  `/spec/seed-file.schema.json` with **no DB connection**.
- `plan` / `--dry-run` — preview what would change without committing. **This is
  the one capability the CLI cannot satisfy from `go-lib`'s current design** —
  see the dry-run coordination note; the CLI must not invent engine behavior.

The **thinness principle** is the governing constraint: the CLI is argument
parsing + DSN→driver/dialect mapping + connection lifecycle + output formatting +
exit codes. Any seeding behavior it appears to need that `go-lib` doesn't expose
is a signal to push that behavior **down into `go-lib`**, not to implement it in
the CLI.

## Goal

A single static `sprout` binary (no cgo, no runtime filesystem or C-toolchain
dependency) exposing `apply`, `force-apply`, `status`, `validate`, and a dry-run
preview, each a thin pass-through to `go-lib`. `sprout apply --dsn sqlite://./app.db --dir ./db/seed`
applies pending seeds and prints a human table of per-file/per-entry outcomes;
`--format json` emits the same as machine-readable JSON; the process exits
non-zero when any entry FAILED. `validate` runs the JSON-Schema gate with zero
database access. The DSN scheme selects the `database/sql` driver and the
`go-lib` dialect. "Done" = the binary builds under `CGO_ENABLED=0`, the five
commands behave as specified against a real SQLite DSN, exit codes are meaningful,
and the dry-run dependency on `go-lib` is either satisfied (go-lib ships a plan
mode) or explicitly deferred with the coordination item recorded.

## Kickoff

The `sprout` CLI — one static binary wrapping `go-lib` so any project (any
language) can apply YAML seeds from the shell. Commands: `apply`, `force-apply`,
`status`, `validate` (no DB), and a dry-run/`plan` preview. Owns its own DB
connection (manual-ops), maps DSN scheme → driver + dialect, prints human tables
or `--format json`, exits non-zero on FAILED.

**Status:** done — all five commands delivered under `/go/cmd/sprout` as a thin
wrapper over the completed `go-lib`. `go test ./...` is green (lib + conformance +
CLI), the binary builds CGO-free and cross-compiles the full matrix as a static
binary. **The dry-run coordination item resolved in `go-lib`'s favor:** the
delivered `go-lib` already ships `WithDryRun()`, `Plan()`, and `Status()`, so
`plan`/`apply --dry-run` is **fully delivered** (not stubbed) and `status` uses
`go-lib`'s read accessor rather than re-spelling metadata SQL.

**Pick up at:** nothing — feature complete. Future work: wire Postgres/MySQL
once `dialect-pg-mysql` ships (the DSN router already recognizes those schemes and
errors clearly); install `goreleaser` in CI to exercise `.goreleaser.yaml`.

→ `.hero/planning/initiatives/sprout-tier1/go-cli.md`

**Files:** `.hero/planning/initiatives/sprout-tier1/go-lib.md` (the API this
wraps — `Apply`/`ApplyTx`/`Option`/`Results`/`Dialect`),
`.hero/planning/initiatives/sprout-foundation/seed-json-schema.md` (the schema
`validate` runs), `.hero/planning/initiatives/sprout-foundation/dialect-seam.md`
(DSN→dialect mapping)
**Skip:** adding any seeding behavior in the CLI (push it into `go-lib`);
`mattn/go-sqlite3` (cgo — breaks the static build); implementing `plan` before
go-lib exposes a no-commit mode.

## Approach

### Thinness boundary — what the CLI is allowed to do

The CLI is a **process shell around `go-lib`**. Its entire responsibility set:

1. **Argument/flag parsing** — subcommands, flags, help text, usage errors.
2. **DSN handling** — parse the connection string, map scheme → `database/sql`
   driver and `go-lib` `Dialect`, `sql.Open` the handle, and own its lifecycle
   (close on exit). This is the *only* place the CLI does something the library
   deliberately doesn't: the library takes the caller's handle; the CLI **is** the
   caller, so it owns `Open`/`Close`.
3. **Invocation** — translate flags into `go-lib` options (`WithDir`/`WithFS`,
   `WithForce`, `WithHistory`, `WithDialect`) and call `Apply` (the `*sql.DB`
   entry point — the CLI manages no outer transaction, so per-file transactions
   from `Apply` are exactly right; `ApplyTx` is not used by the CLI).
4. **Output formatting** — render `go-lib`'s `Results` as a human table or JSON.
5. **Exit codes** — derive a meaningful process exit code from `Results` +
   errors.

Everything else — discovery, topo-sort, checksum, FK resolution, value-equality,
the five outcomes, per-file transactions, `record_key`, metadata-table DDL — is
`go-lib`. The CLI **reads** `go-lib`'s `Results`; it never re-derives any of it.

**The push-down rule (acceptance-level):** if a command needs behavior `go-lib`
doesn't expose, the resolution is to add it to `go-lib`, not to the CLI. The
dry-run/`plan` mode is the concrete instance of this rule in this spec (below).

### Library entry point the CLI uses

From `go-lib`'s public surface (`.hero/planning/initiatives/sprout-tier1/go-lib.md`),
the CLI uses exactly:

```go
func Apply(ctx context.Context, db *sql.DB, opts ...Option) (Results, error)
// Options: WithDir(path), WithFS(fsys, base), WithForce(), WithHistory(enabled), WithDialect(d)
// Results{ Files []FileResult }, FileResult{ Name; Success; Skipped; Entries []EntryResult }
// EntryResult{ Table; Key map[string]any; Outcome; Err error }
// Outcome: Inserted|Updated|Deleted|Skipped|Failed (String() -> "INSERTED" etc.)
// Dialect interface { MetadataDDL; Quote; Placeholder; Name }, SQLiteDialect
```

`apply` calls `Apply` with `WithDir(--dir)`; `force-apply` adds `WithForce()`.
`go-lib`'s `Apply` already runs **one transaction per seed file** and commits each
on success — which is the correct semantics for a standalone CLI run that owns no
outer transaction. The CLI never touches `ApplyTx` (no caller transaction to
join). `--no-history` maps to `WithHistory(false)`.

### `status` reads metadata directly — but reuses go-lib's schema knowledge

`status` is read-only and does **not** run an apply. It queries `sprout_checksum`
(applied files + checksums + `applied_at`) and `sprout_history` (per-entry
history with canonical-JSON `record_key`, action, timestamps). The table/column
names and the canonical-JSON `record_key` format are fixed by `format.md` §11 and
realized by `go-lib`'s `Dialect.MetadataDDL()`. To stay thin and avoid drift, the
CLI should query through whatever read accessor `go-lib` exposes if one exists; if
`go-lib` exposes only `Apply`/`ApplyTx`, the CLI issues the read SELECTs itself
using the dialect's quoting — this is a **borderline** case worth flagging to
`go-lib` (a `Status(ctx, db)` read API would keep the CLI thinner). See the
coordination notes.

### Validate is the only DB-free path

`validate` loads `/spec/seed-file.schema.json` (draft 2020-12, from
`seed-json-schema`), parses each seed YAML in the target directory to a
JSON-equivalent document, and runs structural validation **with no `sql.Open`,
no driver import on that path, and no DSN required**. This mirrors `seed-json-schema`'s
"stage 0" consumer role and the go-lib risk that "the schema-validation path
shares no code that requires a live connection." Use a Go draft-2020-12 validator
(`santhosh-tekuri/jsonschema/v6`, recommended by `seed-json-schema`). Because
the schema validates the **canonical lowercase** `action` enum, `validate`
lowercases `action` before checking (or treats an `action` enum miss as advisory)
per `seed-json-schema`'s documented schema-vs-engine seam — state which; recommend
**normalize-then-validate** so a real-world `action: Upsert` isn't falsely
rejected.

### Flag/arg parsing library — recommendation

Three viable choices:

- **stdlib `flag`** — zero dependencies, but no native subcommand support
  (each subcommand needs a hand-rolled `flag.FlagSet` + a dispatch switch), weak
  help/usage ergonomics, no built-in `--format`/global-flag inheritance.
- **`spf13/cobra`** — the heavyweight standard (kubectl, gh). Rich, but pulls a
  large dependency tree (pflag, and commonly viper) — heavier than a five-command
  wrapper warrants, and at mild tension with the minimal-surface goal.
- **`urfave/cli/v2`** — lightweight, first-class subcommands, global + per-command
  flags, clean help, single small dependency.

**Recommendation: `urfave/cli/v2`.** It gives real subcommands and good help with
a far smaller footprint than cobra, and the five commands here don't need cobra's
generator/middleware machinery. stdlib `flag` is the fallback if the team wants
**zero** CLI dependencies (acceptable, at the cost of hand-rolled subcommand
dispatch). Record the choice at delivery; default to `urfave/cli/v2`.

### Module placement

The CLI is **`package main` at `/go/cmd/sprout/`**, importing the `go-lib`
package (`github.com/<org>/sprout/go`). It lives in the **same module** as
`go-lib` (a `cmd/` subdirectory is the idiomatic Go binary layout and keeps the
CLI versioned in lockstep with the engine it wraps). The SQLite driver
(`modernc.org/sqlite`), which is a **test-only** dependency of the `go-lib`
*library*, becomes a **runtime** dependency of the **CLI binary** (the CLI must
actually open SQLite connections at runtime) — registered via a blank import in
`cmd/sprout`, not in the library. This keeps the library's runtime dep surface
unchanged while the binary carries the drivers it needs.

## Command surface

Each command below: purpose, flags, behavior. Global flags apply to all DB-touching
commands: `--dsn <string>` (connection string; required for `apply`/`force-apply`/
`status`/`plan`, **not** for `validate`), `--format <table|json>` (default
`table`), `--no-history` (maps to `go-lib` `WithHistory(false)`; not on
`validate`).

### `apply`

- **Purpose.** Apply pending seeds against the DB, skipping unchanged files by
  checksum (the default `go-lib.Apply` path).
- **Flags.** `--dsn` (required), `--dir <path>` (seed directory; default
  `db/seed`), `--format`, `--no-history`.
- **Behavior.** Parse `--dsn` → driver + `Dialect`; `sql.Open`; `ping` to fail
  fast on a bad DSN; call `sprout.Apply(ctx, db, WithDir(dir), WithDialect(d)[,
  WithHistory(false)])`; render `Results`; `db.Close()`; exit per the exit-code
  rules. Threads a `context.Context` (cancellable on SIGINT) into `Apply`.

### `force-apply`

- **Purpose.** Re-apply **every** file's entries, ignoring stored checksums
  (`go-lib` `WithForce`, the analogue of Java `forceApply`).
- **Flags.** Same as `apply`.
- **Behavior.** Identical to `apply` but adds `WithForce()`. Every file is
  processed; entries that produce no change still resolve to `SKIPPED` (not
  checksum-skipped at the file level). Same rendering and exit-code rules.

### `status`

- **Purpose.** Show applied state: which files are recorded in `sprout_checksum`
  (with checksum + applied-at) and the `sprout_history` rows.
- **Flags.** `--dsn` (required), `--format`. Optional `--file <name>` to filter
  history to one seed file. **No** `--dir`, **no** apply.
- **Behavior.** Open the connection read-only in intent (no writes, no metadata
  DDL creation — if the tables are absent, report "no seeds applied" rather than
  creating them). Query `sprout_checksum` and `sprout_history`; render. This is
  the one command that may need a `go-lib` read accessor (see coordination notes)
  to avoid the CLI re-spelling metadata SQL.

### `validate`

- **Purpose.** Structurally validate a seed directory against
  `/spec/seed-file.schema.json`. **No database.**
- **Flags.** `--dir <path>` (default `db/seed`), `--format`. **No `--dsn`** (and
  it is an error to pass one — fail with a clear "validate needs no DSN" message,
  or ignore it; recommend a soft warning, not a hard failure, to stay
  script-friendly).
- **Behavior.** Discover seed YAML files in `--dir` (honoring `seeds.list` if
  present, or all `*.ya?ml`), parse each to JSON-equivalent, normalize `action`
  to lowercase, validate against the draft-2020-12 schema. Report per-file
  pass/fail with the failing JSON pointer + message on rejection. Exit non-zero
  if any file is structurally invalid. **Imports no SQL driver on this path.**

### `plan` / `apply --dry-run`

- **Purpose.** Preview what `apply` *would* change — per-file/per-entry intended
  outcomes — **without committing**.
- **Flags.** As `apply`, plus the mode is reached either as a distinct `plan`
  subcommand or as `apply --dry-run` (pick one surface at delivery; recommend
  **`apply --dry-run`** so plan and apply share one flag set, with `plan` as an
  optional alias).
- **Behavior — gated on `go-lib`.** A faithful dry-run must run discovery, FK
  resolution, and change-detection (to know which entries *would* INSERT/UPDATE/
  DELETE/SKIP) and then **roll back instead of commit**. That is **engine
  behavior**: the CLI must not re-implement detect-changes or open-a-throwaway-
  transaction-and-roll-back logic, because that duplicates `go-lib`'s executor and
  would drift from real apply semantics. **`go-lib`'s current design exposes no
  no-commit/plan mode.** Therefore this command is **blocked on a `go-lib`
  coordination item** (next section). Until `go-lib` ships a plan mode, `plan`/
  `--dry-run` is **not delivered** by this spec (it surfaces a clear "dry-run
  requires go-lib plan support (tracked)" message), rather than being faked in the
  CLI.

## DSN handling + dialect mapping

The CLI owns connection setup. A DSN is parsed for its **scheme**, which selects
both the `database/sql` driver name and the `go-lib` `Dialect`:

| DSN scheme | `database/sql` driver | go-lib `Dialect` | Status |
|---|---|---|---|
| `sqlite://`, `file:`, `sqlite3://` | `sqlite` (`modernc.org/sqlite`) | `SQLiteDialect` | **supported now** (conformance-verified) |
| `postgres://`, `postgresql://` | `pgx`/`postgres` (deferred) | Postgres dialect (deferred) | **routed, errors clearly** until `dialect-pg-mysql` ships |
| `mysql://` | `mysql` (deferred) | MySQL dialect (deferred) | **routed, errors clearly** until `dialect-pg-mysql` ships |

Rules:

- **Scheme → driver + dialect is a single mapping table**, structured so adding
  PG/MySQL later is **config (a new table row), not a rewrite**. This honors the
  go-lib stub's risk: "design the routing so adding them later is config, not a
  rewrite."
- **SQLite DSN normalization.** Strip the `sqlite://`/`sqlite3://` scheme to the
  path/`modernc.org/sqlite` DSN form (e.g. `sqlite://./app.db` →
  `file:./app.db`, `sqlite://:memory:` → `:memory:` or `file::memory:`). Pass
  driver-specific query params through.
- **Non-SQLite DSNs fail clearly before any connection attempt.** A `postgres://`
  or `mysql://` DSN given **before** `dialect-pg-mysql` exists must produce a
  precise, actionable error: e.g. `"postgres dialect not yet available (tracked
  in dialect-pg-mysql); only sqlite DSNs are supported today"` — never a generic
  driver-not-registered panic. The dialect routing recognizes the scheme (so the
  error is specific) even though the dialect isn't wired.
- **Connection lifecycle is the CLI's.** `sql.Open` → `db.PingContext` (fail fast
  on bad DSN/unreachable DB) → pass `db` to `go-lib` → `db.Close()` on exit
  (`defer`). The CLI **never** hands `go-lib` a transaction; it hands the pool and
  lets `go-lib`'s `Apply` own per-file transactions.
- **`WithDialect` is always passed explicitly** from the DSN mapping rather than
  relying on `go-lib`'s SQLite default — so the CLI's dialect selection is
  explicit and PG/MySQL routing is a one-line change when those land.

## Dry-run coordination note (back to go-lib)

**This spec surfaces a coordination item for `go-lib`.** The CLI cannot honestly
implement `--dry-run`/`plan` without engine support, because a real preview
requires running discovery + FK resolution + change detection and then **not
committing** — all of which is `go-lib`'s executor. Two acceptable `go-lib`
shapes would unblock the CLI:

1. **A plan/no-commit option** — e.g. `WithDryRun()` (or `Plan(ctx, db, opts...)
   (Results, error)`) that performs the full detect-changes pass, populates
   `Results` with the would-be `Outcome`s, and **rolls back every file
   transaction** instead of committing (and writes no history, no checksum). The
   CLI would then call `Apply(..., WithDryRun())` and render `Results` exactly as
   for a real apply, labeled "(dry run — no changes committed)".
2. **A caller-driven rollback via `ApplyTx`** — if `go-lib` guarantees `ApplyTx`
   never commits the caller's `tx`, the CLI could `BeginTx`, call
   `ApplyTx(ctx, tx, ...)`, capture `Results`, and `tx.Rollback()`. *However*,
   `go-lib` emulates per-file isolation in `ApplyTx` via **savepoints within one
   caller transaction**, and a failed file rolls back to its savepoint while later
   files proceed — so a whole-transaction rollback at the end does yield a clean
   "nothing committed" preview, but this leans on `ApplyTx` internals and is less
   explicit than option 1. **Recommend option 1** (`WithDryRun`) as the clean,
   intent-revealing API.

**Action:** raise this with `go-lib` (advisory/spec-out peer call or a note on the
`go-lib` spec). Until resolved, the CLI ships `apply`/`force-apply`/`status`/
`validate` and stubs `plan`/`--dry-run` with a "requires go-lib plan support"
message. This is a **design observation + cross-spec dependency**, not a license
to implement engine logic in the CLI.

**Secondary (softer) coordination item — `status` read API.** `go-lib` currently
exposes only `Apply`/`ApplyTx`. A small read accessor (`Status(ctx, db)
(AppliedState, error)` returning the `sprout_checksum`/`sprout_history` contents)
would let `status` avoid re-spelling metadata-table SQL in the CLI and keep the
single source of truth for the metadata schema in `go-lib`. Non-blocking (the CLI
can issue the SELECTs itself using `Dialect.Quote`), but flag it.

## Output / exit codes

### Output formats

- **`table` (default, human).** For `apply`/`force-apply`: a per-file section with
  the file name, file status (applied / checksum-skipped / failed), and a table of
  entries (`TABLE`, `KEY` as canonical-JSON-ish identity, `OUTCOME`), plus a
  summary line (`N inserted, M updated, K deleted, S skipped, F failed across P
  files`). For `status`: a table of applied files (file, checksum, applied-at) and
  a history table. For `validate`: per-file `OK` / `INVALID <pointer>: <message>`.
- **`--format json` (machine).** A stable JSON document mirroring `go-lib`'s
  `Results` for `apply`/`force-apply` (files → entries with `outcome` strings from
  `Outcome.String()`, `success`, `skipped`, and `error` text on FAILED entries),
  the metadata rows for `status`, and a per-file verdict array for `validate`.
  JSON output is for scripting; keep the schema stable and documented.

Both formats render the **same** `go-lib` data — JSON is not a second computation,
just a second serialization of `Results`.

### Exit codes

- **`0`** — success: apply/force-apply completed with no FAILED entry; status
  rendered; validate found all files structurally valid.
- **non-zero (`1`)** — **any file has a FAILED entry** (the spec's hard rule:
  "non-zero when any file has a FAILED entry"). `go-lib` rolls that file back; the
  CLI surfaces the failure and exits non-zero so CI fails. A run where some files
  succeed and one fails is **still** a non-zero exit (partial success is a
  failure for scripting purposes), with the per-file detail in the output.
- **non-zero (`2`)** — usage / DSN / connectivity errors (bad flags, unparseable
  DSN, unreachable DB, unsupported dialect, missing `--dsn` where required,
  schema-load failure for `validate`). Distinguish "the seeds failed" (`1`) from
  "we couldn't even run" (`2`) so scripts can branch.
- **`validate`** exits `1` if any seed file is structurally invalid, `0` if all
  pass, `2` on operational error (dir missing, schema unreadable).

State the exit-code contract in `--help` and the README so CI authors can rely on
it.

## Distribution (static binary, goreleaser)

- **Single static binary, `CGO_ENABLED=0`.** The binary builds and links with
  cgo disabled — possible **only because** `go-lib` selected pure-Go
  `modernc.org/sqlite` over cgo `mattn/go-sqlite3`. This is the load-bearing
  payoff of that go-lib decision: `sprout` cross-compiles to every target with no
  C toolchain and produces a self-contained binary. `CGO_ENABLED=0 go build
  ./cmd/sprout` succeeding is an acceptance criterion.
- **Layout.** `package main` at `/go/cmd/sprout/main.go` (+ supporting files:
  `dsn.go` for scheme→driver/dialect mapping, `output.go` for table/JSON
  rendering, `commands_*.go` per subcommand). Same module as `go-lib`.
- **Driver registration.** `import _ "modernc.org/sqlite"` lives in `cmd/sprout`
  (binary-only), not in the library packages — so the library's runtime
  dependency surface stays as `go-lib` designed it.
- **goreleaser.** A `/go/.goreleaser.yaml` builds the matrix
  (linux/darwin/windows × amd64/arm64) with `CGO_ENABLED=0`, injects version/
  commit/date via `-ldflags -X`, produces archives + checksums, and (optionally)
  a Homebrew tap / container image. A `sprout version` subcommand reports the
  injected build metadata.
- **Version stamping.** `main` carries `var version, commit, date string` set by
  goreleaser ldflags; `sprout version` and `--version` print them.

## Acceptance Criteria

- THE SYSTEM SHALL build to a single static binary via `CGO_ENABLED=0 go build
  ./cmd/sprout` with no cgo and no C-toolchain dependency.
- THE SYSTEM SHALL provide `apply`, `force-apply`, `status`, and `validate`
  subcommands, and SHALL surface a `plan`/`--dry-run` preview mode (delivered only
  if `go-lib` exposes a no-commit/plan capability; otherwise stubbed with a clear
  "requires go-lib plan support" message — see Risks).
- WHEN `apply` runs THE SYSTEM SHALL call `go-lib`'s `Apply` with `WithDir` (and
  `WithDialect` from the DSN), skipping unchanged files by checksum, and SHALL add
  no discovery, ordering, checksum, FK, change-detection, or transaction logic of
  its own.
- WHEN `force-apply` runs THE SYSTEM SHALL invoke `go-lib`'s `WithForce` option so
  every file's entries are re-evaluated ignoring stored checksums.
- WHEN `status` runs THE SYSTEM SHALL read `sprout_checksum` and `sprout_history`
  and render applied files + history without performing an apply and without
  creating the metadata tables if absent.
- WHEN `validate` runs THE SYSTEM SHALL validate the seed directory against
  `/spec/seed-file.schema.json` WITHOUT opening a database connection and WITHOUT
  importing a SQL driver on that path.
- THE SYSTEM SHALL parse `--dsn` connection strings for sqlite, postgres, and
  mysql schemes and select the `database/sql` driver and `go-lib` `Dialect` from
  the scheme via a single mapping structured for additive PG/MySQL support.
- IF a non-sqlite DSN is supplied before the PG/MySQL dialects ship THEN THE
  SYSTEM SHALL fail with a specific, actionable error naming the unavailable
  dialect, not a generic driver panic.
- THE SYSTEM SHALL open, ping, and close its own database connection (the CLI owns
  the connection lifecycle), passing the `*sql.DB` to `go-lib`'s `Apply` and never
  managing an outer transaction.
- THE SYSTEM SHALL render command output as a human-readable table by default and
  as machine-readable JSON under `--format json`, both serializing the same
  `go-lib` `Results`/metadata data.
- WHEN any seed file has a FAILED entry THE SYSTEM SHALL exit non-zero (`1`); WHEN
  a usage/DSN/connectivity error occurs THE SYSTEM SHALL exit non-zero (`2`);
  otherwise THE SYSTEM SHALL exit `0`.
- THE SYSTEM SHALL keep all engine behavior in `go-lib` and add no seeding
  behavior in the CLI; any apparently-needed engine behavior SHALL be raised as a
  `go-lib` change, not implemented in the CLI.
- THE SYSTEM SHALL ship a goreleaser configuration producing multi-platform
  archives (linux/darwin/windows × amd64/arm64) built with `CGO_ENABLED=0`, and a
  `version` subcommand reporting build metadata.

## Boundaries

- **Not** implementing any seeding/engine behavior — discovery, topo-sort,
  checksum, FK resolution, value-equality, the five outcomes, per-file
  transactions, `record_key`, or metadata DDL. All of it is `go-lib`. A need that
  isn't in `go-lib` is a `go-lib` change request, not CLI code.
- **Not** implementing the dry-run engine logic in the CLI. A faithful `plan`
  requires a `go-lib` no-commit/plan mode (coordination item). The CLI does not
  fake it by re-implementing change detection or throwaway-transaction rollback.
- **Not** delivering the Postgres or MySQL drivers/dialects — the DSN router
  recognizes their schemes and errors clearly; wiring them is `dialect-pg-mysql`
  plus the corresponding `go-lib` dialects.
- **Not** changing `go-lib`'s public API, `format.md`, the conformance corpus, the
  seed JSON-Schema, or the dialect seam. The CLI **consumes** all of them.
- **Not** authoring `/spec/seed-file.schema.json` (that is `seed-json-schema`) —
  `validate` only loads and runs it.
- **Not** adding the CLI as a runtime dependency of the `go-lib` library — the CLI
  imports the library, not vice versa; the SQLite driver becomes a binary-only
  runtime dep in `cmd/sprout`.

## Risks

- **Dry-run depends on `go-lib` (the headline risk).** Without a `go-lib` plan/
  no-commit mode the CLI cannot honestly preview changes. Mitigation: raise the
  coordination item with `go-lib` (recommend `WithDryRun`); until then ship the
  other four commands and stub `plan`/`--dry-run` with an explicit "requires
  go-lib plan support (tracked)" message rather than faking engine behavior in the
  CLI. Do **not** let dry-run pressure leak engine logic into the CLI.
- **DSN parsing per driver.** Each driver spells its DSN differently
  (`modernc.org/sqlite` path/`file:` form, `pgx` URL, `go-sql-driver/mysql`'s
  non-URL `user:pass@tcp(host)/db` form). The scheme→driver map must normalize the
  user-facing `sqlite://`/`postgres://`/`mysql://` scheme into each driver's
  native DSN. Mitigation: a single `dsn.go` mapping with per-scheme normalizers
  and table-driven unit tests; for now only the SQLite normalizer must be correct,
  with PG/MySQL stubs that error specifically.
- **Pure-static build regressions.** A stray cgo dependency (e.g. an accidental
  `mattn/go-sqlite3` import, or a transitive cgo dep from the flag/validator libs)
  would break `CGO_ENABLED=0`. Mitigation: enforce `CGO_ENABLED=0 go build
  ./cmd/sprout` in CI as an acceptance gate; choose pure-Go deps (`urfave/cli/v2`,
  `santhosh-tekuri/jsonschema` are pure Go); blank-import the SQLite driver only
  in `cmd/sprout`.
- **`validate` accidentally pulling a DB dependency.** If the validate path shares
  code with the apply path, it could transitively require a driver/connection.
  Mitigation: keep `validate` in its own command file that imports only the schema
  validator + YAML parser, never the DSN/driver code; assert (test) that running
  `validate` performs no `sql.Open`.
- **`status` re-spelling metadata SQL.** Issuing the `sprout_checksum`/
  `sprout_history` SELECTs in the CLI duplicates schema knowledge owned by
  `go-lib`/`format.md` §11, risking drift. Mitigation: prefer a `go-lib` read
  accessor (soft coordination item); if issuing SELECTs directly, route
  identifiers through `Dialect.Quote` and pin the column set against `format.md`
  §11 / the dialect DDL.
- **Exit-code contract drift.** Scripts depend on `1` = seeds failed vs `2` =
  couldn't run. Mitigation: centralize exit-code derivation in one function over
  `Results`+error, document it in `--help`/README, and unit-test the FAILED-entry
  → exit-1 and bad-DSN → exit-2 paths.
- **`action` case seam in `validate`.** The schema's `action` enum is
  case-sensitive lowercase; a real `action: Upsert` is engine-valid but
  schema-invalid. Mitigation: normalize `action` to lowercase before schema
  validation (per `seed-json-schema`'s documented seam), and document that
  `validate` checks the canonical form.

## Validation

- **Build gate.** `CGO_ENABLED=0 go build ./cmd/sprout` succeeds and produces a
  static binary (`file`/`ldd` shows no dynamic libc dependency on linux). The
  goreleaser config builds the full matrix in a dry-run (`goreleaser build
  --snapshot --clean`).
- **`apply` end-to-end (exercise the feature).** Against a real
  `sqlite://` DSN with a small seed dir: first run applies and prints the outcome
  table; second run checksum-skips (no entry results); `force-apply` re-evaluates
  all files. Verify the rendered outcomes match `go-lib`'s `Results`.
- **`validate` no-DB proof.** Run `validate --dir <good>` (exit 0) and
  `validate --dir <malformed>` (exit 1) **with no DSN**; assert via test/trace
  that no `sql.Open` occurs on the validate path. Cross-check a few rows of
  `seed-json-schema`'s accept/reject matrix (e.g. `key: 7` rejected,
  `action: merge` rejected, valid seed accepted).
- **`status` read-only.** After an apply, `status` lists the applied file with a
  32-hex checksum and the history rows with canonical-JSON `record_key`; against a
  fresh DB with no metadata tables, `status` reports "no seeds applied" without
  creating tables.
- **DSN mapping tests.** Table-driven unit tests: `sqlite://./x.db` →
  `sqlite` driver + `SQLiteDialect` + normalized `file:` DSN; `postgres://…` and
  `mysql://…` → specific "dialect not yet available" errors (not panics); garbage
  DSN → usage error (exit 2).
- **Exit-code tests.** A seed dir with a FK-missing entry (forces a FAILED entry →
  `go-lib` file rollback) yields exit `1` and the failure in output; an
  unreachable/garbage DSN yields exit `2`; a clean apply yields `0`.
- **`--format json` stability.** Assert the JSON for a known apply matches a fixed
  shape (files→entries with `outcome` strings, `success`/`skipped`, error text on
  FAILED) so scripts can depend on it.
- **Thinness audit.** Grep `cmd/sprout` for any change-detection, checksum, FK,
  ordering, or transaction logic; confirm none exists — every engine concern goes
  through a `go-lib` call. (Primary guard for the thinness acceptance criterion.)
- **Dry-run gating.** Confirm `plan`/`--dry-run` either calls a real `go-lib`
  plan mode (once available) or emits the "requires go-lib plan support" message
  and a non-zero usage exit — never a faked, CLI-computed preview.

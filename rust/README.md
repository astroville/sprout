# sprout (Rust)

The native Rust Sprout seeding engine (Tier 1). Implements the corrected
apply-semantics from [`/spec/format.md`](../spec/format.md) and certifies
**18/18 green** against the shared [`/conformance`](../conformance) corpus on
in-memory SQLite. It is a peer of the Java reference engine and the Go port:
same behavior, idiomatic Rust.

## Usage

```rust
use sprout::Sprout;

let mut conn = rusqlite::Connection::open("app.db")?;
let report = Sprout::new()
    .with_base_path("db/seed")   // directory containing seeds.list
    .apply(&mut conn)?;          // unchanged files are checksum-skipped

for file in &report.files {
    println!("{}: success={}", file.name, file.success);
}
```

The caller owns the connection lifecycle. Seeding runs each seed file in its own
transaction (begin → process entries → commit, or roll back on the first FAILED
entry, per `format.md` §10).

## DB backend

The `rust-lib` design recommends `sqlx` (async, multi-DB) for the eventual
Postgres/MySQL future. The Tier-1 gating requirement is **18/18 conformance
green on in-memory SQLite** (Postgres/MySQL is the separate `dialect-pg-mysql`
spec), so this crate uses the synchronous **`rusqlite`** driver: it reaches green
reliably without an async runtime. The engine logic is written against a narrow
DB surface behind the abstract `Dialect` seam, so a future `sqlx`/async backend
slots in without touching the apply semantics. See the `rust-lib` spec's
delivered-notes for the rationale.

## Layout

```
rust/
  Cargo.toml
  build.rs              # generates one #[test] per conformance case dir
  src/
    lib.rs              # public API: Sprout, apply_*, Outcome, ApplyReport, Error
    value.rs            # the Value enum + §6 value comparator
    record_key.rs       # canonical-JSON record_key (§11)
    loader.rs           # discovery, manifest, LF-normalized MD5, topo-sort
    executor.rs         # actions, outcomes, FK resolution, change detection, txn
    error.rs            # thiserror Error
    dialect/
      mod.rs            # the Dialect trait
      sqlite.rs         # SqliteDialect (the conformance reference)
  tests/
    conformance.rs      # the RUNNER.md harness over ../conformance/cases
    backports.rs        # targeted tests for the 5 corrected behaviors
```

## Feature flags

- `sqlite` (default) — the SQLite backend + `SqliteDialect`. At least one DB
  feature must be enabled (a `compile_error!` guards the no-feature build).

## Testing

```sh
cargo test          # 16 unit + 14 backport + 18 conformance + 1 doc-test
```

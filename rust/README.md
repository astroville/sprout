# sprout (Rust)

The native Rust Sprout seeding engine. Implements the corrected apply-semantics
from [`/spec/format.md`](../spec/format.md) and certifies **18/18 green** against
the shared [`/conformance`](../conformance) corpus on **SQLite, Postgres, and
MySQL**. It is a peer of the Java reference engine and the Go port: same
behavior, idiomatic Rust.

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

## DB backends

The engine logic is written once against a small synchronous `Backend` / `Conn`
trait (`src/db/`) and the `Dialect` seam, then implemented for three mature sync
drivers:

| Backend | Driver | Dialect | Paramstyle |
|---|---|---|---|
| SQLite (default) | `rusqlite` | `SqliteDialect` | `?` |
| Postgres | `postgres` (sync) | `PostgresDialect` | `$N` |
| MySQL | `mysql` (sync) | `MySqlDialect` | `?` |

The `rust-lib` design floated `sqlx` (async) + a blocking wrapper. For the
`dialect-pg-mysql` deliverable a **small synchronous backend trait over the sync
`postgres`/`mysql` crates** was chosen instead: it certifies the same 18 cases on
real Postgres and MySQL while keeping the already-green `rusqlite` SQLite path
byte-for-byte unchanged, with no Tokio runtime and no `sqlx`-offline/macro
friction. The dialect selects `$N` vs `?` and the per-engine DDL/quoting; the
backend only moves bytes. NUMERIC/DECIMAL columns read back as an exact
`rust_decimal::Decimal` on both servers (case 13), and identity columns are
`BIGINT GENERATED ALWAYS AS IDENTITY` (PG) / `BIGINT AUTO_INCREMENT` (MySQL).

Each backend lives behind its Cargo feature, so the host app compiles only the
driver it uses; the host owns the connection and its transaction lifecycle.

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
    db/
      mod.rs            # the Backend / Conn / TxOutcome trait surface
      sqlite.rs         # rusqlite backend
      postgres.rs       # sync `postgres` backend (feature = "postgres")
      mysql.rs          # sync `mysql` backend (feature = "mysql")
    dialect/
      mod.rs            # the Dialect trait
      sqlite.rs         # SqliteDialect (the conformance reference)
      postgres.rs       # PostgresDialect ($N, GENERATED-AS-IDENTITY, ANSI quote)
      mysql.rs          # MySqlDialect (?, AUTO_INCREMENT, backtick quote)
  tests/
    conformance.rs            # the RUNNER.md harness over ../conformance/cases (SQLite)
    conformance_postgres.rs   # live Postgres harness (one #[test] per case)
    conformance_mysql.rs      # live MySQL harness (one #[test] per case)
    common/live_common.rs     # shared four-surface comparator for the live harnesses
    backports.rs              # targeted tests for the 5 corrected behaviors
```

## Feature flags

- `sqlite` (default) — the SQLite backend + `SqliteDialect`.
- `postgres` — the Postgres backend + `PostgresDialect` (pulls the sync `postgres`
  crate and `rust_decimal/db-postgres`).
- `mysql` — the MySQL backend + `MySqlDialect` (pulls the sync `mysql` crate).

At least one DB feature must be enabled (a `compile_error!` guards the no-feature
build). The live Postgres/MySQL conformance harnesses are gated behind their
features, so the default `cargo test` runs only the fast SQLite suite.

## Testing

```sh
cargo test                  # fast loop: 16 unit + 14 backport + 18 SQLite conformance
cargo test --all-features   # + 18 live Postgres + 18 live MySQL conformance
```

The live harnesses connect to a real local server (`SPROUT_PG_DSN` /
`SPROUT_MYSQL_DSN`, defaulting to a local `sprout_conformance_rust` database) and
isolate each case in its own fresh schema (Postgres) / database (MySQL). If a
server is unreachable, that backend's cases SKIP cleanly rather than failing.

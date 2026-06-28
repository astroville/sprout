//! The synchronous database-backend abstraction.
//!
//! The executor is written once against the narrow [`Backend`] / [`Conn`] surface
//! below — execute a statement, query a single row, run a unit of work in a
//! transaction — so the same apply semantics drive SQLite (`rusqlite`), Postgres
//! (the sync `postgres` crate), and MySQL (the `mysql` crate). Each backend lives
//! behind its Cargo feature; the engine logic in [`crate::executor`] never names a
//! concrete driver type.
//!
//! ## Why a sync trait (not `sqlx`)
//!
//! The `rust-lib` design floated `sqlx` (async) + a blocking wrapper. For the
//! `dialect-pg-mysql` deliverable the gating requirement is the *same 18
//! conformance cases* green on real Postgres **and** MySQL while the existing
//! synchronous `rusqlite` SQLite path stays byte-for-byte unchanged. A small sync
//! `Backend`/`Conn` trait over the mature sync drivers (`rusqlite`, `postgres`,
//! `mysql`) reaches that with no Tokio runtime, no `sqlx`-offline/macro friction,
//! and no churn to the already-certified SQLite engine. The dialect seam still
//! selects `$N` vs `?` and the per-dialect DDL/quoting; the backend only moves
//! bytes. See the spec's delivered-notes.

use crate::error::Result;
use crate::value::Value;
use indexmap::IndexMap;

#[cfg(feature = "mysql")]
pub mod mysql;
#[cfg(feature = "postgres")]
pub mod postgres;
#[cfg(feature = "sqlite")]
pub mod sqlite;

/// A row read from the database: lowercased column name -> normalized [`Value`].
pub type Row = IndexMap<String, Value>;

/// The unit of work run inside a [`Backend::transaction`]: it receives the
/// transaction-scoped [`Conn`] and returns a [`TxOutcome`] plus a carried value.
pub type TxFn<'a, T> = dyn FnMut(&mut dyn Conn) -> Result<(TxOutcome, T)> + 'a;

/// A database backend the executor can run a seeding pass against.
///
/// A backend owns a single connection (the caller's, by reference) and hands the
/// executor a [`Conn`] for the duration of one transaction via [`Backend::transaction`].
/// The transaction boundary is the backend's responsibility: it begins on entry,
/// commits if the closure returns `Ok(Commit)`, and rolls back on `Ok(Rollback)`
/// or any `Err`.
pub trait Backend {
    /// Run `f` inside a single database transaction.
    ///
    /// `f` receives a `&mut dyn Conn` scoped to the transaction. It returns a
    /// [`TxOutcome`]: `Commit` to commit, `Rollback` to roll back (e.g. an entry
    /// FAILED, `format.md` §10). The carried value `T` is returned either way. A
    /// propagated `Err` also rolls back.
    fn transaction<T>(&mut self, f: &mut TxFn<'_, T>) -> Result<T>;
}

/// What to do with a transaction when its unit of work finishes.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum TxOutcome {
    /// Commit the transaction.
    Commit,
    /// Roll the transaction back (a file FAILED — `format.md` §10).
    Rollback,
}

/// A connection scoped to a single transaction. The executor issues all of its
/// SQL — DDL, find, insert, update, delete, metadata writes — through this.
pub trait Conn {
    /// Execute a statement that returns no rows (DDL or DML), binding `params`
    /// positionally. Returns the affected-row count where the driver reports it.
    fn execute(&mut self, sql: &str, params: &[Value]) -> Result<u64>;

    /// Run a query expected to return at most one row; return its columns as a
    /// case-folded (lowercased column names) [`Row`], or `None` for no row.
    ///
    /// `column_count_hint` is `None` for `SELECT *` (the implementation discovers
    /// the columns from the result metadata). Backends that cannot enumerate
    /// columns from `SELECT *` metadata rely on the driver's row API.
    fn query_opt(&mut self, sql: &str, params: &[Value]) -> Result<Option<Row>>;
}

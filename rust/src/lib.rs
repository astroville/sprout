//! Sprout — a YAML database-seeding engine (native Rust port).
//!
//! This crate implements the corrected apply-semantics defined by
//! [`/spec/format.md`](../../spec/format.md) and is certified against the shared
//! [`/conformance`](../../conformance) corpus on SQLite. It is a peer of the Java
//! reference engine: same behavior, idiomatic Rust.
//!
//! # DB backend (Tier-1 decision)
//!
//! The `rust-lib` design recommends `sqlx` (async, multi-DB) for the eventual
//! Postgres/MySQL future. The gating requirement for this deliverable, however,
//! is **18/18 conformance green on in-memory SQLite** (Postgres/MySQL is the
//! separate `dialect-pg-mysql` spec). For that SQLite-only scope, this crate uses
//! the synchronous **`rusqlite`** driver: it reaches green reliably without an
//! async runtime, and the engine logic is written against a narrow DB surface
//! (find / insert / update / delete / read-existing / metadata writes) behind the
//! abstract [`Dialect`] seam, so a future `sqlx`/async backend slots in without
//! touching the apply semantics. See the spec's delivered-notes for the rationale.
//!
//! # Usage
//!
//! ```no_run
//! use sprout::Sprout;
//! # fn main() -> sprout::Result<()> {
//! let mut conn = rusqlite::Connection::open("app.db")
//!     .map_err(|e| sprout::Error::Database(e.to_string()))?;
//! let report = Sprout::new().with_base_path("db/seed").apply(&mut conn)?;
//! for file in &report.files {
//!     println!("{}: success={}", file.name, file.success);
//! }
//! # Ok(())
//! # }
//! ```

#![cfg_attr(docsrs, feature(doc_cfg))]

#[cfg(not(feature = "sqlite"))]
compile_error!("At least one database feature must be enabled (currently: `sqlite`).");

mod dialect;
mod error;
mod executor;
mod loader;
mod record_key;
mod value;

use indexmap::IndexMap;
use std::path::PathBuf;
use std::sync::Arc;

pub use dialect::{Dialect, SqliteDialect};
pub use error::{Error, Result};
pub use loader::{checksum, Action, Loader, SeedEntry, SeedFile};
pub use value::Value;

/// The outcome of executing one seed entry (`format.md` §5.1).
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Outcome {
    /// A new row was inserted.
    Inserted,
    /// An existing row was updated (one or more fields changed).
    Updated,
    /// An existing row was deleted.
    Deleted,
    /// No database change was made (no-op).
    Skipped,
    /// The entry raised an error; the file rolls back (§10).
    Failed,
}

impl Outcome {
    /// The lowercase outcome name written into `sprout_history.action` (§11).
    pub fn as_lowercase(&self) -> &'static str {
        match self {
            Outcome::Inserted => "inserted",
            Outcome::Updated => "updated",
            Outcome::Deleted => "deleted",
            Outcome::Skipped => "skipped",
            Outcome::Failed => "failed",
        }
    }

    /// The uppercase enum name (matches the conformance `outcomes` surface).
    pub fn as_uppercase(&self) -> &'static str {
        match self {
            Outcome::Inserted => "INSERTED",
            Outcome::Updated => "UPDATED",
            Outcome::Deleted => "DELETED",
            Outcome::Skipped => "SKIPPED",
            Outcome::Failed => "FAILED",
        }
    }
}

/// The result of executing a single seed entry.
#[derive(Debug, Clone)]
pub struct EntryResult {
    /// The target table.
    pub table: String,
    /// The case-folded identity map (key/match columns -> values), declaration order.
    pub key: IndexMap<String, Value>,
    /// The entry's outcome.
    pub outcome: Outcome,
}

/// The result of executing a single seed file.
#[derive(Debug, Clone)]
pub struct FileResult {
    /// The file's name (extension stripped).
    pub name: String,
    /// True iff every entry succeeded and the file committed.
    pub success: bool,
    /// Per-entry results in apply (document) order.
    pub entries: Vec<EntryResult>,
}

/// The result of an `apply`, across all processed files.
#[derive(Debug, Clone)]
pub struct ApplyReport {
    /// Per-file results in execution order (checksum-skipped files are omitted).
    pub files: Vec<FileResult>,
}

/// The Sprout engine. Configure the base path, history flag, and dialect, then
/// `apply` against the caller's `rusqlite` connection.
pub struct Sprout {
    base_path: PathBuf,
    record_history: bool,
    dialect: Arc<dyn Dialect>,
}

impl Default for Sprout {
    fn default() -> Self {
        Self {
            base_path: PathBuf::from("db/seed"),
            record_history: true,
            dialect: Arc::new(SqliteDialect),
        }
    }
}

impl Sprout {
    /// A new engine with defaults: base path `db/seed`, history on, SQLite dialect.
    pub fn new() -> Self {
        Self::default()
    }

    /// Set the seed-file base path (the directory containing `seeds.list`).
    pub fn with_base_path(mut self, path: impl Into<PathBuf>) -> Self {
        self.base_path = path.into();
        self
    }

    /// Disable `sprout_history` recording (transaction/rollback/checksum unchanged).
    pub fn with_history(mut self, record_history: bool) -> Self {
        self.record_history = record_history;
        self
    }

    /// Override the dialect (default: [`SqliteDialect`]).
    pub fn with_dialect(mut self, dialect: Arc<dyn Dialect>) -> Self {
        self.dialect = dialect;
        self
    }

    /// Load seed files from the configured base path and apply them on the
    /// caller's connection: unchanged files are checksum-skipped, the rest run
    /// each in their own transaction. The caller owns the connection lifecycle.
    pub fn apply(&self, conn: &mut rusqlite::Connection) -> Result<ApplyReport> {
        let files = Loader::new(&self.base_path).load()?;
        self.apply_files(conn, &files)
    }

    /// Apply a pre-loaded, already-ordered set of seed files. The conformance
    /// harness uses this so it controls discovery.
    pub fn apply_files(
        &self,
        conn: &mut rusqlite::Connection,
        files: &[SeedFile],
    ) -> Result<ApplyReport> {
        let mut executor =
            executor::Executor::new(conn, Arc::clone(&self.dialect), self.record_history);
        executor.apply(files)
    }

    /// Force-apply files, bypassing the checksum file-skip. Used to test
    /// entry-level idempotency (`second_apply: entries`).
    pub fn force_apply_files(
        &self,
        conn: &mut rusqlite::Connection,
        files: &[SeedFile],
    ) -> Result<ApplyReport> {
        let mut executor =
            executor::Executor::new(conn, Arc::clone(&self.dialect), self.record_history);
        executor.force_apply(files)
    }
}

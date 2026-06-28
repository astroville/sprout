//! The dialect seam (`/spec/dialect-seam.md`) realized as a Rust trait.
//!
//! The seam isolates the small set of SQL fragments that vary by database
//! engine: metadata-table DDL, identifier quoting, and the bind placeholder
//! token. Everything else in the engine is portable. Tier 1 ships the SQLite
//! reference dialect; Postgres/MySQL are additive later behind the same trait.

mod sqlite;

pub use sqlite::SqliteDialect;

/// A database-engine-specific set of SQL behaviors (`dialect-seam.md` §4).
pub trait Dialect: Send + Sync {
    /// Ordered, idempotent `CREATE TABLE IF NOT EXISTS` statements for
    /// `sprout_checksum` then `sprout_history`, in execution order (§4.1).
    fn metadata_ddl(&self) -> Vec<String>;

    /// Always-quote one identifier (already case-folded), escaping an embedded
    /// quote character by doubling (§4.2). No reserved-word list.
    fn quote(&self, identifier: &str) -> String;

    /// Render the bind token for the 1-based `index`-th parameter (§4.3).
    fn placeholder(&self, index: usize) -> String;

    /// A stable, lowercase dialect identifier (e.g. `"sqlite"`) (§4.5).
    fn name(&self) -> &str;
}

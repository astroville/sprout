//! The dialect seam (`/spec/dialect-seam.md`) realized as a Rust trait.
//!
//! The seam isolates the small set of SQL fragments that vary by database
//! engine: metadata-table DDL, identifier quoting, and the bind placeholder
//! token. Everything else in the engine is portable. SQLite is the reference
//! dialect; Postgres and MySQL are additive implementations of the same trait,
//! each behind its Cargo feature.

#[cfg(feature = "mysql")]
mod mysql;
#[cfg(feature = "postgres")]
mod postgres;
#[cfg(feature = "sqlite")]
mod sqlite;

#[cfg(feature = "mysql")]
pub use mysql::MySqlDialect;
#[cfg(feature = "postgres")]
pub use postgres::PostgresDialect;
#[cfg(feature = "sqlite")]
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

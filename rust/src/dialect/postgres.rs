//! The Postgres dialect (`dialect-seam.md` §7.1, `dialect-pg-mysql`).
//!
//! Postgres uses ANSI double-quote identifiers (shared rule with SQLite) and the
//! positional-**numbered** paramstyle (`$1`, `$2`, …), so `placeholder(i)` renders
//! `$i`. The metadata DDL spells `sprout_history.id` as
//! `BIGINT GENERATED ALWAYS AS IDENTITY`, `applied_at` as `TIMESTAMPTZ DEFAULT now()`,
//! and `record_key` as `VARCHAR(1024)` (opaque canonical-JSON text, never `jsonb`).

use super::Dialect;

/// The Postgres dialect.
#[derive(Debug, Clone, Copy, Default)]
pub struct PostgresDialect;

impl Dialect for PostgresDialect {
    fn name(&self) -> &str {
        "postgres"
    }

    /// ANSI double-quote with doubling escape; always quote (identical rule to
    /// SQLite — `dialect-seam.md` §7.1).
    fn quote(&self, identifier: &str) -> String {
        format!("\"{}\"", identifier.replace('"', "\"\""))
    }

    /// Postgres positional-numbered paramstyle: the i-th (1-based) token is `$i`.
    fn placeholder(&self, index: usize) -> String {
        format!("${index}")
    }

    /// The two `sprout_*` tables spelled for Postgres: `BIGINT GENERATED ALWAYS AS
    /// IDENTITY`, `TIMESTAMPTZ DEFAULT now()`, `record_key VARCHAR(1024)`.
    fn metadata_ddl(&self) -> Vec<String> {
        vec![
            "CREATE TABLE IF NOT EXISTS sprout_checksum (\n\
             \x20   file_name VARCHAR(255) PRIMARY KEY,\n\
             \x20   checksum VARCHAR(32) NOT NULL,\n\
             \x20   applied_at TIMESTAMPTZ DEFAULT now()\n\
             )"
            .to_string(),
            "CREATE TABLE IF NOT EXISTS sprout_history (\n\
             \x20   id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,\n\
             \x20   file_name VARCHAR(255) NOT NULL,\n\
             \x20   table_name VARCHAR(255) NOT NULL,\n\
             \x20   record_key VARCHAR(1024) NOT NULL,\n\
             \x20   action VARCHAR(32) NOT NULL,\n\
             \x20   applied_at TIMESTAMPTZ DEFAULT now()\n\
             )"
            .to_string(),
        ]
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn quote_always_and_escapes() {
        let d = PostgresDialect;
        assert_eq!(d.quote("order"), "\"order\"");
        assert_eq!(d.quote("category_id"), "\"category_id\"");
        assert_eq!(d.quote("weird\"name"), "\"weird\"\"name\"");
    }

    #[test]
    fn placeholder_is_numbered() {
        let d = PostgresDialect;
        assert_eq!(d.placeholder(1), "$1");
        assert_eq!(d.placeholder(7), "$7");
    }

    #[test]
    fn metadata_ddl_identity_and_order() {
        let ddl = PostgresDialect.metadata_ddl();
        assert_eq!(ddl.len(), 2);
        assert!(ddl[0].contains("sprout_checksum"));
        assert!(ddl[1].contains("sprout_history"));
        assert!(ddl[1].contains("BIGINT GENERATED ALWAYS AS IDENTITY"));
        assert!(ddl[1].contains("record_key VARCHAR(1024)"));
    }
}

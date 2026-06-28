//! The SQLite reference dialect (`dialect-seam.md` §6). A SQLite dialect in any
//! language MUST match this emitted SQL byte-for-byte.

use super::Dialect;

/// The SQLite dialect — the conformance target.
#[derive(Debug, Clone, Copy, Default)]
pub struct SqliteDialect;

impl Dialect for SqliteDialect {
    fn name(&self) -> &str {
        "sqlite"
    }

    /// ANSI double-quote with doubling escape; always quote (§6.2).
    fn quote(&self, identifier: &str) -> String {
        format!("\"{}\"", identifier.replace('"', "\"\""))
    }

    /// SQLite uses positional-anonymous `?`; the index is ignored (§6.3).
    fn placeholder(&self, _index: usize) -> String {
        "?".to_string()
    }

    /// The two exact CREATE statements from §6.4. `sprout_history.id` MUST be
    /// `INTEGER` (not `BIGINT`) for `AUTOINCREMENT` to attach.
    fn metadata_ddl(&self) -> Vec<String> {
        vec![
            "CREATE TABLE IF NOT EXISTS sprout_checksum (\n\
             \x20   file_name TEXT PRIMARY KEY,\n\
             \x20   checksum TEXT NOT NULL,\n\
             \x20   applied_at TEXT DEFAULT CURRENT_TIMESTAMP\n\
             )"
            .to_string(),
            "CREATE TABLE IF NOT EXISTS sprout_history (\n\
             \x20   id INTEGER PRIMARY KEY AUTOINCREMENT,\n\
             \x20   file_name TEXT NOT NULL,\n\
             \x20   table_name TEXT NOT NULL,\n\
             \x20   record_key TEXT NOT NULL,\n\
             \x20   action TEXT NOT NULL,\n\
             \x20   applied_at TEXT DEFAULT CURRENT_TIMESTAMP\n\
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
        let d = SqliteDialect;
        assert_eq!(d.quote("order"), "\"order\"");
        assert_eq!(d.quote("category_id"), "\"category_id\"");
        assert_eq!(d.quote("weird\"name"), "\"weird\"\"name\"");
    }

    #[test]
    fn placeholder_is_anonymous() {
        let d = SqliteDialect;
        assert_eq!(d.placeholder(1), "?");
        assert_eq!(d.placeholder(7), "?");
    }

    #[test]
    fn metadata_ddl_order_and_autoincrement() {
        let ddl = SqliteDialect.metadata_ddl();
        assert_eq!(ddl.len(), 2);
        assert!(ddl[0].contains("sprout_checksum"));
        assert!(ddl[1].contains("sprout_history"));
        assert!(ddl[1].contains("INTEGER PRIMARY KEY AUTOINCREMENT"));
    }
}

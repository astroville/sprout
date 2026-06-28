//! The MySQL dialect (`dialect-seam.md` §7.2, `dialect-pg-mysql`).
//!
//! MySQL is the only target dialect needing a non-`"` quote character: backtick
//! (`` ` ``) with backtick-doubling escape. Its paramstyle is positional-anonymous
//! `?` (the index is ignored), exactly like SQLite. The metadata DDL spells
//! `sprout_history.id` as `BIGINT AUTO_INCREMENT`, `applied_at` as
//! `DATETIME`/`TIMESTAMP DEFAULT CURRENT_TIMESTAMP`, and `record_key` as
//! `VARCHAR(1024)` (plain text — never a MySQL `JSON` column, which would
//! re-order/normalize and break the byte-for-byte comparison).

use super::Dialect;

/// The MySQL dialect.
#[derive(Debug, Clone, Copy, Default)]
pub struct MySqlDialect;

impl Dialect for MySqlDialect {
    fn name(&self) -> &str {
        "mysql"
    }

    /// Backtick quote with backtick-doubling escape; always quote
    /// (`dialect-seam.md` §7.2 — the only dialect with a non-`"` quote char).
    fn quote(&self, identifier: &str) -> String {
        format!("`{}`", identifier.replace('`', "``"))
    }

    /// MySQL positional-anonymous paramstyle: `?` for every index.
    fn placeholder(&self, _index: usize) -> String {
        "?".to_string()
    }

    /// The two `sprout_*` tables spelled for MySQL: `BIGINT AUTO_INCREMENT`,
    /// timestamp defaults, `record_key VARCHAR(1024)` (not `JSON`). `sprout_history`
    /// uses `DATETIME` for `applied_at` to avoid the implicit `TIMESTAMP ON UPDATE`
    /// trap (`dialect-pg-mysql` risk).
    fn metadata_ddl(&self) -> Vec<String> {
        vec![
            "CREATE TABLE IF NOT EXISTS sprout_checksum (\n\
             \x20   file_name VARCHAR(255) PRIMARY KEY,\n\
             \x20   checksum VARCHAR(32) NOT NULL,\n\
             \x20   applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP\n\
             )"
            .to_string(),
            "CREATE TABLE IF NOT EXISTS sprout_history (\n\
             \x20   id BIGINT AUTO_INCREMENT PRIMARY KEY,\n\
             \x20   file_name VARCHAR(255) NOT NULL,\n\
             \x20   table_name VARCHAR(255) NOT NULL,\n\
             \x20   record_key VARCHAR(1024) NOT NULL,\n\
             \x20   action VARCHAR(32) NOT NULL,\n\
             \x20   applied_at DATETIME DEFAULT CURRENT_TIMESTAMP\n\
             )"
            .to_string(),
        ]
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn quote_uses_backtick_and_doubles() {
        let d = MySqlDialect;
        assert_eq!(d.quote("order"), "`order`");
        assert_eq!(d.quote("category_id"), "`category_id`");
        assert_eq!(d.quote("weird`name"), "`weird``name`");
    }

    #[test]
    fn placeholder_is_anonymous() {
        let d = MySqlDialect;
        assert_eq!(d.placeholder(1), "?");
        assert_eq!(d.placeholder(7), "?");
    }

    #[test]
    fn metadata_ddl_autoincrement_and_order() {
        let ddl = MySqlDialect.metadata_ddl();
        assert_eq!(ddl.len(), 2);
        assert!(ddl[0].contains("sprout_checksum"));
        assert!(ddl[1].contains("sprout_history"));
        assert!(ddl[1].contains("BIGINT AUTO_INCREMENT"));
        assert!(ddl[1].contains("record_key VARCHAR(1024)"));
        assert!(ddl[1].contains("DATETIME"));
    }
}

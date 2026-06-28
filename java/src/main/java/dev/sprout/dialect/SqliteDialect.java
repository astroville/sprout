package dev.sprout.dialect;

import java.util.List;

/**
 * The SQLite dialect — the conformance target. Emits SQL exactly per the SQLite reference
 * implementation in {@code /spec/dialect-seam.md} §6; a SQLite dialect in any language MUST
 * match this byte-for-byte.
 */
public final class SqliteDialect implements Dialect {

    public static final SqliteDialect INSTANCE = new SqliteDialect();

    @Override
    public String name() {
        return "sqlite";
    }

    @Override
    public String quote(String identifier) {
        // ANSI double-quote with doubling escape, always quote (dialect-seam §6.2).
        return "\"" + identifier.replace("\"", "\"\"") + "\"";
    }

    @Override
    public String placeholder(int index) {
        // SQLite uses positional-anonymous '?'; the index is ignored (dialect-seam §6.3).
        return "?";
    }

    @Override
    public List<String> metadataDdl() {
        // Exact SQLite DDL from dialect-seam §6.4. sprout_history.id MUST be declared
        // INTEGER (not BIGINT) for AUTOINCREMENT to attach; all string columns are TEXT;
        // applied_at is TEXT DEFAULT CURRENT_TIMESTAMP.
        return List.of(
                """
                CREATE TABLE IF NOT EXISTS sprout_checksum (
                    file_name TEXT PRIMARY KEY,
                    checksum TEXT NOT NULL,
                    applied_at TEXT DEFAULT CURRENT_TIMESTAMP
                )""",
                """
                CREATE TABLE IF NOT EXISTS sprout_history (
                    id INTEGER PRIMARY KEY AUTOINCREMENT,
                    file_name TEXT NOT NULL,
                    table_name TEXT NOT NULL,
                    record_key TEXT NOT NULL,
                    action TEXT NOT NULL,
                    applied_at TEXT DEFAULT CURRENT_TIMESTAMP
                )""");
    }
}

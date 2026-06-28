package dev.sprout.dialect;

import java.util.List;

/**
 * The retained Postgres dialect — preserves the engine's current PG/H2-flavored DDL and
 * ANSI double-quote identifier behavior so existing callers and the H2-backed unit tests
 * keep working. This is the default dialect for unknown/Postgres/H2 JDBC products.
 * <p>
 * This is intentionally <b>not</b> the full {@code dialect-pg-mysql} deliverable — it is the
 * minimum Postgres dialect needed to preserve current behavior across the seam refactor.
 */
public final class PostgresDialect implements Dialect {

    public static final PostgresDialect INSTANCE = new PostgresDialect();

    @Override
    public String name() {
        return "postgres";
    }

    @Override
    public String quote(String identifier) {
        // ANSI double-quote with doubling escape — same rule as SQLite. Now always-quote
        // (a change from the old reserved-word-only quoting), which H2/Postgres accept for
        // quoted lowercase identifiers.
        return "\"" + identifier.replace("\"", "\"\"") + "\"";
    }

    @Override
    public String placeholder(int index) {
        // JDBC positional-anonymous '?'. The native-protocol "$N" form is left additive
        // for the dialect-pg-mysql spec.
        return "?";
    }

    @Override
    public List<String> metadataDdl() {
        // The current PG/H2-flavored DDL verbatim (BIGINT GENERATED ALWAYS AS IDENTITY,
        // TIMESTAMP DEFAULT CURRENT_TIMESTAMP, VARCHAR(n)).
        return List.of(
                """
                CREATE TABLE IF NOT EXISTS sprout_checksum (
                    file_name VARCHAR(255) PRIMARY KEY,
                    checksum VARCHAR(64) NOT NULL,
                    applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
                )""",
                """
                CREATE TABLE IF NOT EXISTS sprout_history (
                    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
                    file_name VARCHAR(255) NOT NULL,
                    table_name VARCHAR(255) NOT NULL,
                    record_key VARCHAR(1024) NOT NULL,
                    action VARCHAR(32) NOT NULL,
                    applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
                )""");
    }
}

package dev.sprout.dialect;

import java.util.List;

/**
 * The MySQL dialect — the second concrete dialect of {@code dialect-pg-mysql}, realizing
 * the language-neutral seam ({@code /spec/dialect-seam.md} §7.2) over JDBC.
 * <p>
 * MySQL is the <b>only</b> target dialect needing a non-{@code "} identifier quote
 * character: it uses the backtick (`` ` ``) with backtick-doubling escape. Over JDBC the
 * bind token is positional-anonymous {@code ?} (the connector translates to the wire
 * protocol below the seam), so {@link #placeholder(int)} returns {@code "?"} for every
 * index — matching the Java realization note in {@link Dialect}.
 * <p>
 * Metadata DDL uses the MySQL idioms: {@code BIGINT AUTO_INCREMENT} for the identity
 * column and {@code DATETIME DEFAULT CURRENT_TIMESTAMP} for {@code sprout_history.applied_at}
 * (a bare {@code TIMESTAMP} can carry an implicit {@code ON UPDATE CURRENT_TIMESTAMP},
 * churning the column on every row change — {@code DATETIME} avoids that trap). The
 * {@code record_key} column is {@code VARCHAR(1024)} plain text, never a {@code JSON}
 * column, so the canonical-JSON identity string is stored and read back byte-for-byte.
 */
public final class MySqlDialect implements Dialect {

    public static final MySqlDialect INSTANCE = new MySqlDialect();

    @Override
    public String name() {
        return "mysql";
    }

    @Override
    public String quote(String identifier) {
        // Backtick quote with backtick-doubling escape, always quote (dialect-seam §7.2).
        return "`" + identifier.replace("`", "``") + "`";
    }

    @Override
    public String placeholder(int index) {
        // JDBC positional-anonymous '?'; the index is ignored. The MySQL connector
        // translates '?' to the wire protocol below the seam (paramStyle POSITIONAL_ANONYMOUS).
        return "?";
    }

    @Override
    public List<String> metadataDdl() {
        // MySQL-typed sprout_* tables: BIGINT AUTO_INCREMENT identity, VARCHAR(1024)
        // record_key (plain text, NOT JSON), and DATETIME DEFAULT CURRENT_TIMESTAMP for
        // sprout_history.applied_at to avoid the implicit ON UPDATE trap. applied_at is
        // opaque/never-asserted by conformance regardless.
        return List.of(
                """
                CREATE TABLE IF NOT EXISTS sprout_checksum (
                    file_name VARCHAR(255) PRIMARY KEY,
                    checksum VARCHAR(32) NOT NULL,
                    applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
                )""",
                """
                CREATE TABLE IF NOT EXISTS sprout_history (
                    id BIGINT AUTO_INCREMENT PRIMARY KEY,
                    file_name VARCHAR(255) NOT NULL,
                    table_name VARCHAR(255) NOT NULL,
                    record_key VARCHAR(1024) NOT NULL,
                    action VARCHAR(32) NOT NULL,
                    applied_at DATETIME DEFAULT CURRENT_TIMESTAMP
                )""");
    }
}

package dev.sprout.dialect;

import org.junit.jupiter.api.Test;

import java.sql.DriverManager;

import static org.assertj.core.api.Assertions.assertThat;

/** Unit tests for the dialect seam (format.md §11/§14, dialect-seam.md §6). */
class DialectTest {

    @Test
    void sqliteQuoteAlwaysWrapsAndDoublesEmbeddedQuote() {
        var d = SqliteDialect.INSTANCE;
        assertThat(d.quote("order")).isEqualTo("\"order\"");
        assertThat(d.quote("category_id")).isEqualTo("\"category_id\"");
        assertThat(d.quote("weird\"name")).isEqualTo("\"weird\"\"name\"");
    }

    @Test
    void sqlitePlaceholderIsAnonymous() {
        assertThat(SqliteDialect.INSTANCE.placeholder(1)).isEqualTo("?");
        assertThat(SqliteDialect.INSTANCE.placeholder(7)).isEqualTo("?");
    }

    @Test
    void sqliteName() {
        assertThat(SqliteDialect.INSTANCE.name()).isEqualTo("sqlite");
        assertThat(PostgresDialect.INSTANCE.name()).isEqualTo("postgres");
    }

    @Test
    void sqliteMetadataDdlIsIdempotentAndAutoIncrements() throws Exception {
        try (var conn = DriverManager.getConnection("jdbc:sqlite::memory:")) {
            try (var stmt = conn.createStatement()) {
                for (var ddl : SqliteDialect.INSTANCE.metadataDdl()) stmt.execute(ddl);
                // Second run is a clean no-op (CREATE TABLE IF NOT EXISTS).
                for (var ddl : SqliteDialect.INSTANCE.metadataDdl()) stmt.execute(ddl);

                stmt.execute("INSERT INTO sprout_history (file_name, table_name, record_key, action) "
                        + "VALUES ('f','t','{\"k\":\"v\"}','inserted')");
                stmt.execute("INSERT INTO sprout_history (file_name, table_name, record_key, action) "
                        + "VALUES ('f','t','{\"k\":\"w\"}','inserted')");
                var rs = stmt.executeQuery("SELECT id FROM sprout_history ORDER BY id");
                rs.next();
                long first = rs.getLong(1);
                rs.next();
                long second = rs.getLong(1);
                // AUTOINCREMENT attached: ids are distinct and increasing.
                assertThat(second).isGreaterThan(first);
            }
        }
    }

    @Test
    void postgresDdlRetainsIdentityClause() {
        var ddl = String.join("\n", PostgresDialect.INSTANCE.metadataDdl());
        assertThat(ddl).contains("BIGINT GENERATED ALWAYS AS IDENTITY");
        assertThat(ddl).contains("VARCHAR(1024)");
    }

    @Test
    void mysqlQuoteUsesBacktickWithDoublingEscape() {
        var d = MySqlDialect.INSTANCE;
        assertThat(d.quote("order")).isEqualTo("`order`");
        assertThat(d.quote("category_id")).isEqualTo("`category_id`");
        // Always-quote (no reserved-word list); embedded backtick doubled.
        assertThat(d.quote("weird`name")).isEqualTo("`weird``name`");
    }

    @Test
    void mysqlPlaceholderIsAnonymous() {
        // JDBC normalizes MySQL binds to positional-anonymous '?'.
        assertThat(MySqlDialect.INSTANCE.placeholder(1)).isEqualTo("?");
        assertThat(MySqlDialect.INSTANCE.placeholder(9)).isEqualTo("?");
    }

    @Test
    void mysqlName() {
        assertThat(MySqlDialect.INSTANCE.name()).isEqualTo("mysql");
    }

    @Test
    void mysqlDdlUsesAutoIncrementDatetimeAndVarcharRecordKey() {
        var ddl = String.join("\n", MySqlDialect.INSTANCE.metadataDdl());
        assertThat(ddl).contains("BIGINT AUTO_INCREMENT");
        assertThat(ddl).contains("record_key VARCHAR(1024)");
        // DATETIME (not bare TIMESTAMP) for history.applied_at avoids the implicit ON UPDATE.
        assertThat(ddl).contains("applied_at DATETIME DEFAULT CURRENT_TIMESTAMP");
        // record_key must NOT be a JSON column (byte-for-byte canonical-JSON text).
        assertThat(ddl).doesNotContain("JSON");
    }
}

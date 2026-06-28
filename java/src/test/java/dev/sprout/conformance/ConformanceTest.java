package dev.sprout.conformance;

import dev.sprout.dialect.SqliteDialect;
import org.junit.jupiter.api.DynamicTest;
import org.junit.jupiter.api.TestFactory;

import java.sql.Connection;
import java.sql.DriverManager;
import java.util.Arrays;
import java.util.List;
import java.util.stream.Collectors;

/**
 * The Java SQLite conformance harness — drives the {@link ConformanceRunner} against
 * in-memory SQLite (the reference dialect). Each case under {@code ../conformance/cases/}
 * becomes a distinct reported JUnit 5 dynamic test.
 * <p>
 * SQLite opens a brand-new {@code :memory:} connection per case (so "reset" is just running
 * {@code schema.sql} on the fresh DB); the live Postgres/MySQL harnesses reuse one
 * connection and drop+reload between cases (see {@code PostgresConformanceTest} /
 * {@code MySqlConformanceTest}).
 */
class ConformanceTest {

    @TestFactory
    List<DynamicTest> conformanceCases() throws Exception {
        var schemaSql = ConformanceRunner.readSchema("schema.sql");

        // SQLite: fresh in-memory connection per case; reset = execute schema.sql on it.
        var runner = new ConformanceRunner(
                SqliteDialect.INSTANCE,
                schemaSql,
                () -> DriverManager.getConnection("jdbc:sqlite::memory:"),
                ConformanceTest::executeSchema,
                /* reuseConnection */ false);

        return runner.dynamicTests();
    }

    /** Strip line comments first (they may contain ';'), then split into statements. */
    private static void executeSchema(Connection conn, String schemaSql) throws Exception {
        var stripped = stripSqlComments(schemaSql);
        try (var stmt = conn.createStatement()) {
            for (var raw : stripped.split(";")) {
                var ddl = raw.trim();
                if (!ddl.isEmpty()) {
                    stmt.execute(ddl);
                }
            }
        }
    }

    private static String stripSqlComments(String sql) {
        return Arrays.stream(sql.split("\n"))
                .map(line -> {
                    int idx = line.indexOf("--");
                    return idx >= 0 ? line.substring(0, idx) : line;
                })
                .collect(Collectors.joining("\n"));
    }
}

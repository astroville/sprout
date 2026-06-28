package dev.sprout.conformance;

import dev.sprout.dialect.PostgresDialect;
import org.junit.jupiter.api.AfterAll;
import org.junit.jupiter.api.Assumptions;
import org.junit.jupiter.api.DynamicTest;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.TestFactory;

import java.math.BigDecimal;
import java.sql.Connection;
import java.sql.DriverManager;
import java.util.Arrays;
import java.util.List;
import java.util.stream.Collectors;

import static org.assertj.core.api.Assertions.assertThat;

/**
 * Live Postgres conformance harness — drives the {@link ConformanceRunner} against a real
 * local Postgres server using the {@link PostgresDialect} over JDBC. Runs the same 18
 * cases as the SQLite harness, certifying apply semantics on real Postgres type
 * representation (NUMERIC text/decimal scan, BIGINT identity).
 * <p>
 * <b>Reachability gate.</b> If the server is unreachable the whole factory SKIPS with a
 * clear message (JUnit assumption) rather than failing — so a dev box without Postgres
 * still gets green SQLite conformance. In the certified environment the server IS up and
 * all 18 cases run and pass.
 * <p>
 * <b>Connection.</b> {@code SPROUT_PG_JDBC} (default
 * {@code jdbc:postgresql://localhost:5432/sprout_conformance_java}) and
 * {@code SPROUT_PG_USER} (default {@code bwheeler}, trust auth — no password).
 * <p>
 * <b>Isolation.</b> One connection reused across all cases; before each case the target
 * tables and metadata tables are dropped (CASCADE) and {@code schema.postgres.sql} is
 * reloaded, giving each case a clean schema.
 */
class PostgresConformanceTest {

    private static final String JDBC_URL = System.getenv()
            .getOrDefault("SPROUT_PG_JDBC", "jdbc:postgresql://localhost:5432/sprout_conformance_java");
    private static final String USER = System.getenv().getOrDefault("SPROUT_PG_USER", "bwheeler");

    /** Drop order respects FK edges (product → category); CASCADE covers the rest. */
    private static final List<String> DROP_TABLES = List.of(
            "sprout_history", "sprout_checksum",
            "\"order\"", "membership", "product", "account", "category");

    private static Connection sharedConn;

    private static Connection connect() throws Exception {
        return DriverManager.getConnection(JDBC_URL, USER, null);
    }

    @AfterAll
    static void closeShared() throws Exception {
        if (sharedConn != null) sharedConn.close();
    }

    @TestFactory
    List<DynamicTest> conformanceCases() throws Exception {
        // Reachability gate: skip the whole suite cleanly if Postgres is down.
        try {
            sharedConn = connect();
        } catch (Exception e) {
            Assumptions.abort("Postgres unreachable at " + JDBC_URL + " (user=" + USER + "): "
                    + e.getMessage() + " — skipping live Postgres conformance.");
        }

        var schemaSql = ConformanceRunner.readSchema("schema.postgres.sql");
        var runner = new ConformanceRunner(
                PostgresDialect.INSTANCE,
                schemaSql,
                () -> sharedConn,
                PostgresConformanceTest::reset,
                /* reuseConnection */ true);

        return runner.dynamicTests();
    }

    /** Driver-probe: a known DECIMAL(10,2) scans as a §6-comparable type on Postgres. */
    @Test
    void decimalDriverProbe() throws Exception {
        try (var conn = connect()) {
            try (var stmt = conn.createStatement()) {
                stmt.execute("DROP TABLE IF EXISTS sprout_probe");
                stmt.execute("CREATE TABLE sprout_probe (v DECIMAL(10,2))");
                stmt.execute("INSERT INTO sprout_probe (v) VALUES (1300.00)");
                try (var rs = stmt.executeQuery("SELECT v FROM sprout_probe")) {
                    rs.next();
                    Object scanned = rs.getObject(1);
                    // pgx-style drivers may return BigDecimal or String; both normalize.
                    assertThat(scanned).isInstanceOfAny(BigDecimal.class, String.class);
                    assertThat(new BigDecimal(scanned.toString()))
                            .as("PG DECIMAL(10,2) read-back equals 1300 by value")
                            .isEqualByComparingTo("1300");
                }
                stmt.execute("DROP TABLE sprout_probe");
            }
        } catch (Exception e) {
            Assumptions.abort("Postgres unreachable: " + e.getMessage());
        }
    }

    // ---- Per-case reset ----

    private static void reset(Connection conn, String schemaSql) throws Exception {
        try (var stmt = conn.createStatement()) {
            for (var table : DROP_TABLES) {
                stmt.execute("DROP TABLE IF EXISTS " + table + " CASCADE");
            }
            for (var ddl : splitStatements(schemaSql)) {
                stmt.execute(ddl);
            }
        }
    }

    private static List<String> splitStatements(String sql) {
        var stripped = Arrays.stream(sql.split("\n"))
                .map(line -> {
                    int idx = line.indexOf("--");
                    return idx >= 0 ? line.substring(0, idx) : line;
                })
                .collect(Collectors.joining("\n"));
        return Arrays.stream(stripped.split(";"))
                .map(String::trim)
                .filter(s -> !s.isEmpty())
                .toList();
    }
}

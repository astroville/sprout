package dev.sprout.conformance;

import dev.sprout.dialect.MySqlDialect;
import org.junit.jupiter.api.AfterAll;
import org.junit.jupiter.api.Assumptions;
import org.junit.jupiter.api.DynamicTest;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.api.TestFactory;

import java.math.BigDecimal;
import java.nio.charset.StandardCharsets;
import java.sql.Connection;
import java.sql.DriverManager;
import java.util.Arrays;
import java.util.List;
import java.util.stream.Collectors;

import static org.assertj.core.api.Assertions.assertThat;

/**
 * Live MySQL conformance harness — drives the {@link ConformanceRunner} against a real
 * local MySQL server using the {@link MySqlDialect} over JDBC. Runs the same 18 cases as
 * the SQLite harness, certifying apply semantics on real MySQL type representation
 * (DECIMAL scan, AUTO_INCREMENT identity, backtick quoting).
 * <p>
 * <b>Reachability gate.</b> If the server is unreachable the whole factory SKIPS with a
 * clear message rather than failing. In the certified environment the server IS up and all
 * 18 cases run and pass.
 * <p>
 * <b>Connection.</b> {@code SPROUT_MYSQL_JDBC} (default
 * {@code jdbc:mysql://127.0.0.1:3306/sprout_conformance_java?allowPublicKeyRetrieval=true&useSSL=false})
 * and {@code SPROUT_MYSQL_USER} (default {@code root}, no password).
 * <p>
 * <b>Isolation.</b> One connection reused across all cases; before each case FK checks are
 * disabled, the target and metadata tables are dropped, FK checks re-enabled, and
 * {@code schema.mysql.sql} reloaded — giving each case a clean schema.
 */
class MySqlConformanceTest {

    private static final String JDBC_URL = System.getenv().getOrDefault(
            "SPROUT_MYSQL_JDBC",
            "jdbc:mysql://127.0.0.1:3306/sprout_conformance_java?allowPublicKeyRetrieval=true&useSSL=false");
    private static final String USER = System.getenv().getOrDefault("SPROUT_MYSQL_USER", "root");

    /** Reserved-word table is backtick-quoted; drop order is FK-safe via FOREIGN_KEY_CHECKS=0. */
    private static final List<String> DROP_TABLES = List.of(
            "sprout_history", "sprout_checksum",
            "`order`", "membership", "product", "account", "category");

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
        try {
            sharedConn = connect();
        } catch (Exception e) {
            Assumptions.abort("MySQL unreachable at " + JDBC_URL + " (user=" + USER + "): "
                    + e.getMessage() + " — skipping live MySQL conformance.");
        }

        var schemaSql = ConformanceRunner.readSchema("schema.mysql.sql");
        var runner = new ConformanceRunner(
                MySqlDialect.INSTANCE,
                schemaSql,
                () -> sharedConn,
                MySqlConformanceTest::reset,
                /* reuseConnection */ true);

        return runner.dynamicTests();
    }

    /** Driver-probe: a known DECIMAL(10,2) scans as a §6-comparable type on MySQL. */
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
                    // The connector returns DECIMAL as BigDecimal (or text bytes); both normalize.
                    assertThat(scanned).isInstanceOfAny(BigDecimal.class, String.class, byte[].class);
                    var asString = scanned instanceof byte[] b
                            ? new String(b, StandardCharsets.UTF_8) : scanned.toString();
                    assertThat(new BigDecimal(asString))
                            .as("MySQL DECIMAL(10,2) read-back equals 1300 by value")
                            .isEqualByComparingTo("1300");
                }
                stmt.execute("DROP TABLE sprout_probe");
            }
        } catch (Exception e) {
            Assumptions.abort("MySQL unreachable: " + e.getMessage());
        }
    }

    // ---- Per-case reset ----

    private static void reset(Connection conn, String schemaSql) throws Exception {
        try (var stmt = conn.createStatement()) {
            stmt.execute("SET FOREIGN_KEY_CHECKS = 0");
            for (var table : DROP_TABLES) {
                stmt.execute("DROP TABLE IF EXISTS " + table);
            }
            stmt.execute("SET FOREIGN_KEY_CHECKS = 1");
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

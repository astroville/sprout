package dev.sprout;

import org.junit.jupiter.api.*;

import java.sql.*;
import java.util.List;
import java.util.Map;

import static org.assertj.core.api.Assertions.*;

class SproutTest {

    private Connection conn;

    @BeforeEach
    void setup() throws Exception {
        // CASE_INSENSITIVE_IDENTIFIERS=TRUE so H2 matches the engine's always-quoted
        // lowercase identifiers (e.g. "code") against its default UPPERCASE-stored columns.
        conn = DriverManager.getConnection(
                "jdbc:h2:mem:" + System.nanoTime()
                        + ";DB_CLOSE_DELAY=-1;CASE_INSENSITIVE_IDENTIFIERS=TRUE");
        try (var stmt = conn.createStatement()) {
            stmt.execute("""
                    CREATE TABLE category (
                        id BIGINT AUTO_INCREMENT PRIMARY KEY,
                        code VARCHAR(100) UNIQUE NOT NULL,
                        name VARCHAR(255) NOT NULL
                    )""");
            stmt.execute("""
                    CREATE TABLE product (
                        id BIGINT AUTO_INCREMENT PRIMARY KEY,
                        code VARCHAR(100) UNIQUE NOT NULL,
                        name VARCHAR(255) NOT NULL,
                        price DECIMAL(10,2),
                        category_id BIGINT REFERENCES category(id)
                    )""");
        }
    }

    @AfterEach
    void teardown() throws Exception {
        if (conn != null) conn.close();
    }

    @Test
    void loadsAndParsesManifest() throws Exception {
        var loader = new SeedLoader();
        var files = loader.load();

        assertThat(files).hasSize(3);
        assertThat(files.get(0).name()).isEqualTo("V01_categories");
    }

    @Test
    void dependencyOrderIsCorrect() throws Exception {
        var loader = new SeedLoader();
        var files = loader.load();

        var names = files.stream().map(SeedFile::name).toList();
        assertThat(names.indexOf("V01_categories")).isLessThan(names.indexOf("V02_products"));
        assertThat(names.indexOf("V01_categories")).isLessThan(names.indexOf("V03_cleanup"));
    }

    @Test
    void applySeedsEndToEnd() throws Exception {
        var results = Sprout.apply(conn);

        // V01: 3 categories inserted
        var v01 = results.stream().filter(r -> r.fileName().equals("V01_categories")).findFirst().orElseThrow();
        assertThat(v01.success()).isTrue();
        assertThat(v01.count(SeedExecutor.EntryResult.Outcome.INSERTED)).isEqualTo(3);

        // V02: 2 products inserted (with FK resolution)
        var v02 = results.stream().filter(r -> r.fileName().equals("V02_products")).findFirst().orElseThrow();
        assertThat(v02.success()).isTrue();
        assertThat(v02.count(SeedExecutor.EntryResult.Outcome.INSERTED)).isEqualTo(2);

        // V03: 1 category deleted
        var v03 = results.stream().filter(r -> r.fileName().equals("V03_cleanup")).findFirst().orElseThrow();
        assertThat(v03.success()).isTrue();
        assertThat(v03.count(SeedExecutor.EntryResult.Outcome.DELETED)).isEqualTo(1);

        // Verify database state
        try (var stmt = conn.createStatement()) {
            var rs = stmt.executeQuery("SELECT COUNT(*) FROM category");
            rs.next();
            assertThat(rs.getInt(1)).isEqualTo(2);

            rs = stmt.executeQuery("SELECT COUNT(*) FROM product");
            rs.next();
            assertThat(rs.getInt(1)).isEqualTo(2);

            rs = stmt.executeQuery(
                    "SELECT p.name, c.code FROM product p JOIN category c ON p.category_id = c.id ORDER BY p.code");
            assertThat(rs.next()).isTrue();
            assertThat(rs.getString("name")).isEqualTo("Effective Java");
            assertThat(rs.getString("code")).isEqualTo("books");
            assertThat(rs.next()).isTrue();
            assertThat(rs.getString("name")).isEqualTo("Gaming Laptop");
            assertThat(rs.getString("code")).isEqualTo("electronics");
        }
    }

    @Test
    void idempotentOnSecondRun() throws Exception {
        Sprout.forceApply(conn);
        var results = Sprout.forceApply(conn);

        // V01: "obsolete" was deleted by V03 on first run, so it gets re-inserted
        var v01 = results.stream().filter(r -> r.fileName().equals("V01_categories")).findFirst().orElseThrow();
        assertThat(v01.success()).isTrue();
        assertThat(v01.count(SeedExecutor.EntryResult.Outcome.INSERTED)).isEqualTo(1);
        assertThat(v01.count(SeedExecutor.EntryResult.Outcome.SKIPPED)).isEqualTo(2);

        var v02 = results.stream().filter(r -> r.fileName().equals("V02_products")).findFirst().orElseThrow();
        assertThat(v02.success()).isTrue();
        assertThat(v02.count(SeedExecutor.EntryResult.Outcome.INSERTED)).isZero();

        // V03 delete: the "obsolete" category was deleted on first run.
        // On second run, V01 re-inserts it (since it's gone), then V03 re-deletes it.
        // So V03 should still show 1 delete.
        var v03 = results.stream().filter(r -> r.fileName().equals("V03_cleanup")).findFirst().orElseThrow();
        assertThat(v03.success()).isTrue();
        assertThat(v03.count(SeedExecutor.EntryResult.Outcome.DELETED)).isEqualTo(1);
    }

    @Test
    void checksumSkipsUnchangedFiles() throws Exception {
        Sprout.forceApply(conn);

        var results = Sprout.apply(conn);
        assertThat(results).isEmpty();
    }

    @Test
    void upsertUpdatesChangedValues() throws Exception {
        Sprout.forceApply(conn);

        try (var stmt = conn.prepareStatement("UPDATE category SET name = 'Old Name' WHERE code = 'electronics'")) {
            stmt.executeUpdate();
        }

        var loader = new SeedLoader();
        var yaml = """
                seed:
                  category:
                    - key: code
                      data:
                        code: electronics
                        name: Electronics
                """.getBytes();
        var seedFile = loader.parse("test_update", SeedLoader.checksum(yaml), yaml);

        var results = Sprout.apply(conn, List.of(seedFile));
        assertThat(results).hasSize(1);
        assertThat(results.get(0).count(SeedExecutor.EntryResult.Outcome.UPDATED)).isEqualTo(1);

        try (var stmt = conn.createStatement()) {
            var rs = stmt.executeQuery("SELECT name FROM category WHERE code = 'electronics'");
            rs.next();
            assertThat(rs.getString("name")).isEqualTo("Electronics");
        }
    }

    @Test
    void createActionSkipsExistingRecord() throws Exception {
        Sprout.forceApply(conn);

        var loader = new SeedLoader();
        var yaml = """
                dependsOn: []
                seed:
                  product:
                    - key: code
                      action: create
                      data:
                        code: laptop-1
                        name: Different Name
                        price: 999.99
                        category:
                          code: electronics
                """.getBytes();
        var seedFile = loader.parse("test_create_skip", SeedLoader.checksum(yaml), yaml);

        var results = Sprout.apply(conn, List.of(seedFile));
        assertThat(results.get(0).count(SeedExecutor.EntryResult.Outcome.SKIPPED)).isEqualTo(1);

        try (var stmt = conn.createStatement()) {
            var rs = stmt.executeQuery("SELECT name FROM product WHERE code = 'laptop-1'");
            rs.next();
            assertThat(rs.getString("name")).isEqualTo("Gaming Laptop");
        }
    }

    @Test
    void historyIsRecorded() throws Exception {
        Sprout.forceApply(conn);

        try (var stmt = conn.createStatement()) {
            var rs = stmt.executeQuery("SELECT COUNT(*) FROM sprout_history");
            rs.next();
            assertThat(rs.getInt(1)).isGreaterThan(0);
        }
    }

    @Test
    void circularDependencyThrows() throws Exception {
        var loader = new SeedLoader();
        var yamlA = """
                dependsOn: [B]
                seed:
                  category:
                    - key: code
                      data:
                        code: a
                        name: A
                """.getBytes();
        var yamlB = """
                dependsOn: [A]
                seed:
                  category:
                    - key: code
                      data:
                        code: b
                        name: B
                """.getBytes();

        assertThatThrownBy(() -> loader.load(List.of("A.yaml", "B.yaml"),
                Map.of("A.yaml", yamlA, "B.yaml", yamlB)))
                .isInstanceOf(IllegalStateException.class)
                .hasMessageContaining("Circular dependency");
    }

    // --- Regression tests for the corrected behaviors (format spec deviations from legacy Java) ---

    @Test
    void mixedCaseFieldDoesNotCauseSpuriousUpdate() throws Exception {
        try (var stmt = conn.createStatement()) {
            stmt.execute("""
                    CREATE TABLE account (
                        id BIGINT AUTO_INCREMENT PRIMARY KEY,
                        code VARCHAR(100) UNIQUE NOT NULL,
                        userName VARCHAR(255)
                    )""");
        }
        var yaml = """
                seed:
                  account:
                    - key: code
                      data:
                        code: acct-1
                        userName: alice
                """.getBytes();
        var loader = new SeedLoader();
        var seedFile = loader.parse("acct", SeedLoader.checksum(yaml), yaml);

        var executor = new SeedExecutor(conn);
        executor.ensureSproutTables();

        var first = executor.execute(seedFile);
        assertThat(first.count(SeedExecutor.EntryResult.Outcome.INSERTED)).isEqualTo(1);

        // Re-applying identical data must be a no-op, not a spurious UPDATE on the
        // mixed-case column (legacy Java compared original-case keys against
        // lowercased result columns and never matched).
        var second = executor.execute(seedFile);
        assertThat(second.count(SeedExecutor.EntryResult.Outcome.SKIPPED)).isEqualTo(1);
        assertThat(second.count(SeedExecutor.EntryResult.Outcome.UPDATED)).isZero();
    }

    @Test
    void decimalScaleDifferenceIsNotAChange() throws Exception {
        var yaml = """
                seed:
                  product:
                    - key: code
                      data:
                        code: widget
                        name: Widget
                        price: 19.9
                """.getBytes();
        var loader = new SeedLoader();
        var seedFile = loader.parse("p", SeedLoader.checksum(yaml), yaml);

        var executor = new SeedExecutor(conn);
        executor.ensureSproutTables();

        assertThat(executor.execute(seedFile).count(SeedExecutor.EntryResult.Outcome.INSERTED)).isEqualTo(1);

        // Stored as 19.90 (DECIMAL(10,2)). Re-applying 19.9 must compare equal by
        // value, not trigger an update on a scale difference.
        var second = executor.execute(seedFile);
        assertThat(second.count(SeedExecutor.EntryResult.Outcome.SKIPPED)).isEqualTo(1);
        assertThat(second.count(SeedExecutor.EntryResult.Outcome.UPDATED)).isZero();
    }

    @Test
    void recordKeyIsCanonicalJson() throws Exception {
        Sprout.forceApply(conn);

        try (var stmt = conn.createStatement()) {
            var rs = stmt.executeQuery(
                    "SELECT record_key FROM sprout_history WHERE table_name = 'category' ORDER BY id");
            rs.next();
            // Canonical JSON in key-declaration order, not Java Map.toString() ("{code=...}").
            assertThat(rs.getString("record_key")).startsWith("{\"code\":\"");
        }
    }

    @Test
    void checksumIsLineEndingInsensitive() {
        var lf = "seed:\n  category:\n    - key: code\n".getBytes();
        var crlf = "seed:\r\n  category:\r\n    - key: code\r\n".getBytes();
        assertThat(SeedLoader.checksum(crlf)).isEqualTo(SeedLoader.checksum(lf));
    }

    @Test
    void reservedWordTableAndColumnAreAlwaysQuoted() throws Exception {
        // fix #4: a reserved-word table ("order") with a reserved-word column ("select")
        // must seed successfully because the engine always quotes identifiers via the
        // dialect seam. An engine that emits bare reserved words fails to parse.
        try (var stmt = conn.createStatement()) {
            stmt.execute("""
                    CREATE TABLE "order" (
                        id BIGINT AUTO_INCREMENT PRIMARY KEY,
                        code VARCHAR(100) UNIQUE NOT NULL,
                        "select" VARCHAR(255)
                    )""");
        }
        var yaml = """
                seed:
                  order:
                    - key: code
                      data:
                        code: ord-1
                        select: chosen
                """.getBytes();
        var loader = new SeedLoader();
        var seedFile = loader.parse("ord", SeedLoader.checksum(yaml), yaml);

        var results = Sprout.apply(conn, List.of(seedFile));
        assertThat(results.get(0).count(SeedExecutor.EntryResult.Outcome.INSERTED)).isEqualTo(1);

        try (var stmt = conn.createStatement()) {
            var rs = stmt.executeQuery("SELECT \"select\" FROM \"order\" WHERE code = 'ord-1'");
            rs.next();
            assertThat(rs.getString(1)).isEqualTo("chosen");
        }
    }
}

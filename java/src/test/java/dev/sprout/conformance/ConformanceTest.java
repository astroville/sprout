package dev.sprout.conformance;

import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.dataformat.yaml.YAMLFactory;
import dev.sprout.SeedExecutor;
import dev.sprout.SeedFile;
import dev.sprout.SeedLoader;
import dev.sprout.Sprout;
import dev.sprout.dialect.SqliteDialect;
import org.junit.jupiter.api.DynamicTest;
import org.junit.jupiter.api.TestFactory;

import java.io.File;
import java.math.BigDecimal;
import java.nio.file.Files;
import java.sql.Connection;
import java.sql.DriverManager;
import java.sql.ResultSet;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Comparator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.TreeMap;
import java.util.stream.Collectors;

import static org.assertj.core.api.Assertions.assertThat;
import static org.assertj.core.api.Assertions.fail;

/**
 * The Java conformance harness — implements the language-neutral runner contract in
 * {@code /conformance/RUNNER.md} against in-memory SQLite. Each case under
 * {@code ../conformance/cases/} becomes a distinct reported JUnit 5 dynamic test.
 * <p>
 * For each case: open a fresh in-memory SQLite connection, execute {@code schema.sql},
 * optionally preload rows, apply the seeds via the {@link SqliteDialect}, diff the four
 * surfaces (outcomes / tables / sprout_checksum / sprout_history) against
 * {@code expected.yaml}, then re-apply asserting idempotency per the case's mode.
 */
class ConformanceTest {

    private static final ObjectMapper YAML = new ObjectMapper(new YAMLFactory());

    private static final File CORPUS_ROOT = new File("../conformance");
    private static final File CASES_ROOT = new File(CORPUS_ROOT, "cases");

    @TestFactory
    List<DynamicTest> conformanceCases() throws Exception {
        if (!CASES_ROOT.isDirectory()) {
            // Fail loudly: a mis-wired path must not masquerade as "0 cases, all green".
            throw new IllegalStateException(
                    "Conformance corpus not found at " + CASES_ROOT.getAbsolutePath()
                            + " (resolved from " + new File(".").getAbsolutePath() + ")");
        }
        var schemaSql = Files.readString(new File(CORPUS_ROOT, "schema.sql").toPath());

        var caseDirs = Arrays.stream(CASES_ROOT.listFiles(File::isDirectory))
                .sorted(Comparator.comparing(File::getName))
                .toList();

        if (caseDirs.isEmpty()) {
            throw new IllegalStateException("Conformance corpus has no cases under " + CASES_ROOT.getAbsolutePath());
        }

        var tests = new ArrayList<DynamicTest>();
        for (var caseDir : caseDirs) {
            tests.add(DynamicTest.dynamicTest(caseDir.getName(), () -> runCase(caseDir, schemaSql)));
        }
        return tests;
    }

    // ---- Per-case runner ----

    @SuppressWarnings("unchecked")
    private void runCase(File caseDir, String schemaSql) throws Exception {
        var expected = YAML.readValue(new File(caseDir, "expected.yaml"), Map.class);
        var fileNames = readManifest(new File(caseDir, "seeds.list"));
        var contentByName = new LinkedHashMap<String, byte[]>();
        for (var fileName : fileNames) {
            contentByName.put(fileName, Files.readAllBytes(new File(caseDir, fileName).toPath()));
        }

        try (var conn = DriverManager.getConnection("jdbc:sqlite::memory:")) {
            // 3.1 Fresh DB
            executeSchema(conn, schemaSql);

            // 3.2 Preload (bypassing the engine)
            var preload = (Map<String, Object>) expected.get("preload");
            if (preload != null) {
                applyPreload(conn, preload);
            }

            // 3.3 First apply, explicit SQLite dialect
            var seedFiles = new SeedLoader().load(new ArrayList<>(fileNames), contentByName);
            var firstResults = Sprout.apply(conn, seedFiles, SqliteDialect.INSTANCE);

            // 3.4 Diff the four surfaces
            assertOutcomes(firstResults, (List<Map<String, Object>>) expected.get("outcomes"));
            assertTables(conn, (Map<String, Object>) expected.get("tables"));
            assertSproutTablesExist(conn);
            assertChecksum(conn, (List<Map<String, Object>>) expected.get("checksum"));
            assertHistory(conn, (List<Map<String, Object>>) expected.get("history"));

            // Snapshot post-first-apply state for the idempotency assertion.
            var tablesAfterFirst = snapshotTables(conn, (Map<String, Object>) expected.get("tables"));
            var checksumAfterFirst = snapshotMetaTable(conn, "sprout_checksum");
            var historyAfterFirst = snapshotMetaTable(conn, "sprout_history");

            // 3.5 Second apply (idempotency)
            var mode = (String) expected.getOrDefault("second_apply", "checksum");
            secondApply(conn, seedFiles, contentByName, fileNames, mode);

            // 3.5 No state change
            assertThat(snapshotTables(conn, (Map<String, Object>) expected.get("tables")))
                    .as("target tables unchanged after second apply (" + mode + ")")
                    .isEqualTo(tablesAfterFirst);
            assertThat(snapshotMetaTable(conn, "sprout_checksum"))
                    .as("sprout_checksum unchanged after second apply")
                    .isEqualTo(checksumAfterFirst);
            assertThat(snapshotMetaTable(conn, "sprout_history"))
                    .as("sprout_history unchanged after second apply (no new history rows)")
                    .isEqualTo(historyAfterFirst);
        }
    }

    @SuppressWarnings("unchecked")
    private void secondApply(Connection conn, List<SeedFile> seedFiles, Map<String, byte[]> contentByName,
                             List<String> fileNames, String mode) throws Exception {
        if ("entries".equals(mode)) {
            // Entry-level idempotency: bypass the checksum file-skip (the force-apply path).
            // Every entry must converge to SKIPPED.
            var executor = new SeedExecutor(conn, SqliteDialect.INSTANCE);
            executor.ensureSproutTables();
            for (var seedFile : seedFiles) {
                var result = executor.execute(seedFile);
                for (var entry : result.entries()) {
                    assertThat(entry.outcome())
                            .as("second apply (entries) — entry " + entry.table() + " " + entry.key()
                                    + " must be SKIPPED")
                            .isEqualTo(SeedExecutor.EntryResult.Outcome.SKIPPED);
                }
            }
        } else {
            // Default checksum mode: re-run with the checksum consulted. A file whose bytes
            // are unchanged AND whose checksum committed is SKIPPED at the file level (no
            // results). A file that FAILED on first apply never wrote a checksum, so it
            // legitimately re-runs; the real idempotency contract is "no state change",
            // asserted by the caller after this returns. We therefore require only that any
            // file that DID commit a checksum is now checksum-skipped.
            var reloaded = new SeedLoader().load(new ArrayList<>(fileNames), contentByName);
            var results = Sprout.apply(conn, reloaded, SqliteDialect.INSTANCE);
            for (var fileResult : results) {
                // A re-run file must not have succeeded (which would mean it had been
                // skippable but wasn't) — it may only reappear because it previously FAILED.
                assertThat(fileResult.success())
                        .as("second apply (checksum) — file " + fileResult.fileName()
                                + " re-ran; it may only do so because it previously FAILED (no committed checksum)")
                        .isFalse();
            }
        }
    }

    // ---- Surface 1: outcomes ----

    private void assertOutcomes(List<SeedExecutor.FileResult> results, List<Map<String, Object>> expected) {
        var actual = new ArrayList<Map<String, Object>>();
        for (var fileResult : results) {
            for (var entry : fileResult.entries()) {
                var row = new LinkedHashMap<String, Object>();
                row.put("file", fileResult.fileName());
                row.put("table", entry.table());
                row.put("key", lowercaseKeys(entry.key()));
                row.put("outcome", entry.outcome().name());
                actual.add(row);
            }
        }

        var expectedNorm = new ArrayList<Map<String, Object>>();
        for (var e : expected) {
            var row = new LinkedHashMap<String, Object>();
            row.put("file", str(e.get("file")));
            row.put("table", str(e.get("table")));
            row.put("key", lowercaseKeys(asMap(e.get("key"))));
            row.put("outcome", str(e.get("outcome")));
            expectedNorm.add(row);
        }

        assertThat(actual)
                .as("surface=outcomes (exact ordered sequence)")
                .isEqualTo(expectedNorm);
    }

    // ---- Surface 2: tables ----

    @SuppressWarnings("unchecked")
    private void assertTables(Connection conn, Map<String, Object> expectedTables) throws Exception {
        if (expectedTables == null) return;
        for (var tableEntry : expectedTables.entrySet()) {
            var table = tableEntry.getKey();
            var expectedRows = (List<Map<String, Object>>) tableEntry.getValue();
            if (expectedRows == null) expectedRows = List.of();
            var dbRows = readTable(conn, table);
            matchRows("table=" + table, expectedRows, dbRows);
        }
    }

    // ---- Surface 3: checksum ----

    private void assertChecksum(Connection conn, List<Map<String, Object>> expected) throws Exception {
        if (expected == null) return;
        var rows = readMetaRows(conn, "SELECT file_name, checksum FROM sprout_checksum");
        var byName = new LinkedHashMap<String, String>();
        for (var r : rows) {
            byName.put(str(r.get("file_name")), str(r.get("checksum")));
        }
        for (var e : expected) {
            var fileName = str(e.get("file_name"));
            var expectedChecksum = str(e.get("checksum"));
            if ("$absent".equals(expectedChecksum)) {
                assertThat(byName)
                        .as("checksum surface — $absent for " + fileName)
                        .doesNotContainKey(fileName);
            } else if ("$present".equals(expectedChecksum)) {
                assertThat(byName)
                        .as("checksum surface — $present for " + fileName)
                        .containsKey(fileName);
                assertThat(byName.get(fileName))
                        .as("checksum surface — 32-char lowercase hex for " + fileName)
                        .matches("[0-9a-f]{32}");
            } else {
                assertThat(byName.get(fileName))
                        .as("checksum surface — exact digest for " + fileName)
                        .isEqualTo(expectedChecksum);
            }
        }
    }

    // ---- Surface 4: history ----

    private void assertHistory(Connection conn, List<Map<String, Object>> expected) throws Exception {
        if (expected == null) expected = List.of();
        var dbRows = readMetaRows(conn,
                "SELECT file_name, table_name, record_key, action FROM sprout_history");
        // Compare order-independently on (file_name, table_name, record_key, action).
        var expectedSorted = expected.stream()
                .map(this::normHistory)
                .sorted(historyComparator())
                .toList();
        var actualSorted = dbRows.stream()
                .map(this::normHistory)
                .sorted(historyComparator())
                .toList();
        assertThat(actualSorted)
                .as("surface=history (order-independent)")
                .isEqualTo(expectedSorted);
    }

    private Map<String, Object> normHistory(Map<String, Object> row) {
        var m = new LinkedHashMap<String, Object>();
        m.put("file_name", str(row.get("file_name")));
        m.put("table_name", str(row.get("table_name")));
        m.put("record_key", str(row.get("record_key")));
        m.put("action", str(row.get("action")));
        return m;
    }

    private Comparator<Map<String, Object>> historyComparator() {
        return Comparator
                .comparing((Map<String, Object> m) -> str(m.get("file_name")))
                .thenComparing(m -> str(m.get("table_name")))
                .thenComparing(m -> str(m.get("record_key")))
                .thenComparing(m -> str(m.get("action")));
    }

    // ---- Row matching (order-independent: tables) ----

    private void matchRows(String surface, List<Map<String, Object>> expectedRows,
                           List<Map<String, Object>> dbRows) {
        if (expectedRows.size() != dbRows.size()) {
            fail(surface + " — expected " + expectedRows.size() + " rows, got " + dbRows.size()
                    + "\n  expected: " + expectedRows + "\n  actual:   " + dbRows);
        }
        // Sort both sides by the asserted columns whose expected values are concrete
        // (not $auto/$present/$absent sentinels), so an auto-increment id never drives the
        // ordering on the DB side while the expected side has only "$auto" for it.
        var sortCols = expectedRows.stream()
                .flatMap(r -> r.entrySet().stream())
                .filter(e -> !isSentinel(e.getValue()))
                .map(Map.Entry::getKey)
                .distinct()
                .toList();
        var sortedExpected = sortRowsByCols(expectedRows, sortCols);
        var sortedActual = sortRowsByCols(dbRows, sortCols);

        for (int i = 0; i < sortedExpected.size(); i++) {
            var exp = sortedExpected.get(i);
            var act = sortedActual.get(i);
            for (var col : exp.keySet()) {
                var expVal = exp.get(col);
                var actVal = lookupColumn(act, col);
                if (!valueMatches(expVal, actVal, col, sortedExpected, sortedActual)) {
                    fail(surface + " — row " + i + " column '" + col + "' mismatch"
                            + "\n  expected: " + expVal + " (" + typeOf(expVal) + ")"
                            + "\n  actual:   " + actVal + " (" + typeOf(actVal) + ")"
                            + "\n  expected row: " + exp + "\n  actual row:   " + act);
                }
            }
        }
    }

    /** Sort rows by the given (concrete, non-sentinel) columns, looked up case-insensitively. */
    private List<Map<String, Object>> sortRowsByCols(List<Map<String, Object>> rows, List<String> cols) {
        var sorted = new ArrayList<>(rows);
        sorted.sort((a, b) -> {
            for (var col : cols) {
                int c = compareSortKey(lookupColumn(a, col), lookupColumn(b, col));
                if (c != 0) return c;
            }
            return 0;
        });
        return sorted;
    }

    /** Stable, type-tolerant ordering key for sorting; never used for equality. */
    private int compareSortKey(Object a, Object b) {
        var sa = sortString(a);
        var sb = sortString(b);
        return sa.compareTo(sb);
    }

    private String sortString(Object v) {
        if (v == null) return " "; // nulls first, deterministic
        if (isSentinel(v)) return "￿"; // sentinels sort last but deterministically
        if (v instanceof Number n) {
            return new BigDecimal(n.toString()).toPlainString();
        }
        var s = v.toString();
        // A numeric-looking string sorts by numeric value for stability.
        try {
            return new BigDecimal(s).toPlainString();
        } catch (NumberFormatException ignored) {
            return s;
        }
    }

    // ---- Value comparison (§4.2) ----

    private boolean valueMatches(Object expected, Object actual, String col,
                                 List<Map<String, Object>> expRows, List<Map<String, Object>> actRows) {
        if ("$auto".equals(expected)) {
            // present + non-null; uniqueness across matched rows checked once below.
            return actual != null && autoColumnDistinct(col, actRows);
        }
        if (expected == null) {
            return actual == null;
        }
        if (actual == null) {
            return false;
        }
        // Numeric comparison by value (decimals quoted as scale-preserving strings).
        var expNum = asBigDecimal(expected);
        var actNum = asBigDecimal(actual);
        if (expNum != null && actNum != null) {
            return expNum.compareTo(actNum) == 0;
        }
        // Strings exact (and record_key-style literals).
        return str(expected).equals(str(actual));
    }

    /** A $auto column's actual values across the matched rows must be present and distinct. */
    private boolean autoColumnDistinct(String col, List<Map<String, Object>> actRows) {
        var seen = new ArrayList<String>();
        for (var row : actRows) {
            var v = lookupColumn(row, col);
            if (v == null) return false;
            var key = str(v);
            if (seen.contains(key)) return false;
            seen.add(key);
        }
        return true;
    }

    // ---- Preload (§3.2) ----

    @SuppressWarnings("unchecked")
    private void applyPreload(Connection conn, Map<String, Object> preload) throws Exception {
        for (var tableEntry : preload.entrySet()) {
            var table = tableEntry.getKey();
            var rows = (List<Map<String, Object>>) tableEntry.getValue();
            if (rows == null) continue;
            for (var row : rows) {
                var cols = new ArrayList<>(row.keySet());
                var sql = "INSERT INTO " + SqliteDialect.INSTANCE.quote(table.toLowerCase()) + " ("
                        + cols.stream().map(c -> SqliteDialect.INSTANCE.quote(c.toLowerCase()))
                                .collect(Collectors.joining(", "))
                        + ") VALUES (" + cols.stream().map(c -> "?").collect(Collectors.joining(", ")) + ")";
                try (var stmt = conn.prepareStatement(sql)) {
                    int i = 1;
                    for (var col : cols) {
                        var v = row.get(col);
                        // Decimal preload values are quoted scale-preserving strings; bind as a
                        // numeric SQL literal so SQLite's NUMERIC affinity stores a real number
                        // (RUNNER.md §3.2 — never decided by storage accident).
                        var num = asBigDecimal(v);
                        if (v != null && num != null && v instanceof String) {
                            stmt.setBigDecimal(i++, num);
                        } else {
                            stmt.setObject(i++, v);
                        }
                    }
                    stmt.executeUpdate();
                }
            }
        }
    }

    // ---- DB reads ----

    private List<Map<String, Object>> readTable(Connection conn, String table) throws Exception {
        var rows = new ArrayList<Map<String, Object>>();
        var sql = "SELECT * FROM " + SqliteDialect.INSTANCE.quote(table.toLowerCase());
        try (var stmt = conn.createStatement(); var rs = stmt.executeQuery(sql)) {
            var meta = rs.getMetaData();
            while (rs.next()) {
                var row = new LinkedHashMap<String, Object>();
                for (int c = 1; c <= meta.getColumnCount(); c++) {
                    row.put(meta.getColumnName(c), rs.getObject(c));
                }
                rows.add(row);
            }
        }
        return rows;
    }

    private List<Map<String, Object>> readMetaRows(Connection conn, String sql) throws Exception {
        var rows = new ArrayList<Map<String, Object>>();
        try (var stmt = conn.createStatement(); var rs = stmt.executeQuery(sql)) {
            var meta = rs.getMetaData();
            while (rs.next()) {
                var row = new LinkedHashMap<String, Object>();
                for (int c = 1; c <= meta.getColumnCount(); c++) {
                    row.put(meta.getColumnName(c).toLowerCase(), rs.getObject(c));
                }
                rows.add(row);
            }
        }
        return rows;
    }

    private void assertSproutTablesExist(Connection conn) throws Exception {
        try (var stmt = conn.createStatement()) {
            stmt.executeQuery("SELECT 1 FROM sprout_checksum").close();
            stmt.executeQuery("SELECT 1 FROM sprout_history").close();
        }
    }

    // ---- Idempotency snapshots ----

    @SuppressWarnings("unchecked")
    private Map<String, Object> snapshotTables(Connection conn, Map<String, Object> expectedTables) throws Exception {
        var snapshot = new TreeMap<String, Object>();
        if (expectedTables == null) return snapshot;
        for (var table : expectedTables.keySet()) {
            var rows = readTable(conn, table).stream()
                    .map(r -> {
                        Map<String, String> m = new TreeMap<>();
                        r.forEach((k, v) -> m.put(k.toLowerCase(), normalizeSnapshotValue(v)));
                        return m;
                    })
                    .sorted(Comparator.comparing(Object::toString))
                    .toList();
            snapshot.put(table, rows);
        }
        return snapshot;
    }

    private List<Map<String, String>> snapshotMetaTable(Connection conn, String table) throws Exception {
        var sql = "SELECT file_name, "
                + (table.equals("sprout_history") ? "table_name, record_key, action" : "checksum")
                + " FROM " + table;
        return readMetaRows(conn, sql).stream()
                .map(r -> {
                    Map<String, String> m = new TreeMap<>();
                    r.forEach((k, v) -> m.put(k, normalizeSnapshotValue(v)));
                    return m;
                })
                .sorted(Comparator.comparing(Object::toString))
                .toList();
    }

    private String normalizeSnapshotValue(Object v) {
        if (v == null) return " NULL";
        var num = asBigDecimal(v);
        if (num != null) return num.stripTrailingZeros().toPlainString();
        return v.toString();
    }

    // ---- Helpers ----

    private List<String> readManifest(File manifest) throws Exception {
        var result = new ArrayList<String>();
        for (var line : Files.readAllLines(manifest.toPath())) {
            var trimmed = line.trim();
            if (!trimmed.isEmpty() && !trimmed.startsWith("#")) {
                result.add(trimmed);
            }
        }
        return result;
    }

    private void executeSchema(Connection conn, String schemaSql) throws Exception {
        // Strip line comments FIRST (they may contain ';'), then split into statements.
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

    private String stripSqlComments(String sql) {
        return Arrays.stream(sql.split("\n"))
                .map(line -> {
                    int idx = line.indexOf("--");
                    return idx >= 0 ? line.substring(0, idx) : line;
                })
                .collect(Collectors.joining("\n"));
    }

    /** Case-insensitive column lookup so expected `userName` matches SQLite's `userName`/`username`. */
    private Object lookupColumn(Map<String, Object> row, String col) {
        if (row.containsKey(col)) return row.get(col);
        for (var e : row.entrySet()) {
            if (e.getKey().equalsIgnoreCase(col)) return e.getValue();
        }
        return null;
    }

    private Map<String, Object> lowercaseKeys(Map<String, Object> map) {
        var out = new LinkedHashMap<String, Object>();
        if (map != null) {
            map.forEach((k, v) -> out.put(k.toLowerCase(), v == null ? null : str(v)));
        }
        return out;
    }

    @SuppressWarnings("unchecked")
    private Map<String, Object> asMap(Object o) {
        return o == null ? Map.of() : (Map<String, Object>) o;
    }

    private boolean isSentinel(Object v) {
        return "$auto".equals(v) || "$present".equals(v) || "$absent".equals(v);
    }

    private BigDecimal asBigDecimal(Object v) {
        if (v == null || isSentinel(v)) return null;
        if (v instanceof Number n) return new BigDecimal(n.toString());
        if (v instanceof String s) {
            try {
                return new BigDecimal(s.trim());
            } catch (NumberFormatException e) {
                return null;
            }
        }
        return null;
    }

    private String str(Object v) {
        return v == null ? null : v.toString();
    }

    private String typeOf(Object v) {
        return v == null ? "null" : v.getClass().getSimpleName();
    }
}

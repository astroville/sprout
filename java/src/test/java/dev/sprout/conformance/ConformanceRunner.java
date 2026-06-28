package dev.sprout.conformance;

import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.dataformat.yaml.YAMLFactory;
import dev.sprout.SeedExecutor;
import dev.sprout.SeedFile;
import dev.sprout.SeedLoader;
import dev.sprout.Sprout;
import dev.sprout.dialect.Dialect;
import org.junit.jupiter.api.DynamicTest;

import java.io.File;
import java.math.BigDecimal;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.sql.Connection;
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
 * The dialect-agnostic conformance runner — the language-neutral runner contract in
 * {@code /conformance/RUNNER.md}, parameterized by a {@link Dialect}, a per-dialect schema
 * variant, and a per-case database reset strategy so the same 18 cases certify against
 * SQLite (in-memory), real Postgres, and real MySQL with one body of logic.
 * <p>
 * The original SQLite {@code ConformanceTest} hardcoded {@code jdbc:sqlite::memory:} and
 * {@link dev.sprout.dialect.SqliteDialect}; this runner lifts that into a reusable shape.
 * Each backend supplies:
 * <ul>
 *   <li>a {@link Connection} (the live harnesses reuse one connection per run, resetting
 *       state per case; SQLite opens a fresh in-memory DB per case);</li>
 *   <li>the {@link Dialect} under test;</li>
 *   <li>a schema variant ({@code schema.sql} / {@code schema.postgres.sql} /
 *       {@code schema.mysql.sql});</li>
 *   <li>a {@link Reset} hook run before each case to give it a clean schema.</li>
 * </ul>
 * The four-surface diff, idempotency, and §6 value comparison are identical across
 * backends. The comparator normalizes the varied driver scan types (PG {@code NUMERIC} →
 * {@code BigDecimal}/{@code String}, MySQL {@code DECIMAL} → {@code BigDecimal}/{@code byte[]},
 * identity → {@code long}) into value-comparable decimals so case 13 and {@code $auto} ids
 * hold on every backend.
 */
final class ConformanceRunner {

    /** Per-case reset: drop the case's tables + metadata tables, then reload the schema. */
    interface Reset {
        void reset(Connection conn, String schemaSql) throws Exception;
    }

    /** Supplies the JDBC connection used for a case (fresh per case, or a shared reused one). */
    interface ConnectionSupplier {
        Connection get() throws Exception;
    }

    private static final ObjectMapper YAML = new ObjectMapper(new YAMLFactory());

    static final File CORPUS_ROOT = new File("../conformance");
    static final File CASES_ROOT = new File(CORPUS_ROOT, "cases");

    private final Dialect dialect;
    private final String schemaSql;
    private final ConnectionSupplier connectionSupplier;
    private final Reset reset;
    /** When true, the connection is reused across cases and must NOT be closed per case. */
    private final boolean reuseConnection;

    ConformanceRunner(Dialect dialect, String schemaSql, ConnectionSupplier connectionSupplier,
                      Reset reset, boolean reuseConnection) {
        this.dialect = dialect;
        this.schemaSql = schemaSql;
        this.connectionSupplier = connectionSupplier;
        this.reset = reset;
        this.reuseConnection = reuseConnection;
    }

    // ---- Corpus discovery ----

    static List<File> caseDirs() {
        if (!CASES_ROOT.isDirectory()) {
            // Fail loudly: a mis-wired path must not masquerade as "0 cases, all green".
            throw new IllegalStateException(
                    "Conformance corpus not found at " + CASES_ROOT.getAbsolutePath()
                            + " (resolved from " + new File(".").getAbsolutePath() + ")");
        }
        var dirs = Arrays.stream(CASES_ROOT.listFiles(File::isDirectory))
                .sorted(Comparator.comparing(File::getName))
                .toList();
        if (dirs.isEmpty()) {
            throw new IllegalStateException("Conformance corpus has no cases under " + CASES_ROOT.getAbsolutePath());
        }
        return dirs;
    }

    static String readSchema(String fileName) throws Exception {
        return Files.readString(new File(CORPUS_ROOT, fileName).toPath());
    }

    /** One reported dynamic test per case, all sharing this runner's dialect/schema/reset. */
    List<DynamicTest> dynamicTests() {
        var tests = new ArrayList<DynamicTest>();
        for (var caseDir : caseDirs()) {
            tests.add(DynamicTest.dynamicTest(caseDir.getName(), () -> runCase(caseDir)));
        }
        return tests;
    }

    // ---- Per-case runner (RUNNER.md §3) ----

    @SuppressWarnings("unchecked")
    void runCase(File caseDir) throws Exception {
        var expected = YAML.readValue(new File(caseDir, "expected.yaml"), Map.class);
        var fileNames = readManifest(new File(caseDir, "seeds.list"));
        var contentByName = new LinkedHashMap<String, byte[]>();
        for (var fileName : fileNames) {
            contentByName.put(fileName, Files.readAllBytes(new File(caseDir, fileName).toPath()));
        }

        Connection conn = connectionSupplier.get();
        try {
            // 3.1 Fresh DB (reset = drop case tables + metadata + reload schema variant)
            reset.reset(conn, schemaSql);

            // 3.2 Preload (bypassing the engine)
            var preload = (Map<String, Object>) expected.get("preload");
            if (preload != null) {
                applyPreload(conn, preload);
            }

            // 3.3 First apply, explicit dialect under test
            var seedFiles = new SeedLoader().load(new ArrayList<>(fileNames), contentByName);
            var firstResults = Sprout.apply(conn, seedFiles, dialect);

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
        } finally {
            if (!reuseConnection) {
                conn.close();
            }
        }
    }

    @SuppressWarnings("unchecked")
    private void secondApply(Connection conn, List<SeedFile> seedFiles, Map<String, byte[]> contentByName,
                             List<String> fileNames, String mode) throws Exception {
        if ("entries".equals(mode)) {
            // Entry-level idempotency: bypass the checksum file-skip (the force-apply path).
            // Every entry must converge to SKIPPED.
            var executor = new SeedExecutor(conn, dialect);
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
            // legitimately re-runs; the real idempotency contract is "no state change".
            var reloaded = new SeedLoader().load(new ArrayList<>(fileNames), contentByName);
            var results = Sprout.apply(conn, reloaded, dialect);
            for (var fileResult : results) {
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
                if (!valueMatches(expVal, actVal, col, sortedActual)) {
                    fail(surface + " — row " + i + " column '" + col + "' mismatch"
                            + "\n  expected: " + expVal + " (" + typeOf(expVal) + ")"
                            + "\n  actual:   " + actVal + " (" + typeOf(actVal) + ")"
                            + "\n  expected row: " + exp + "\n  actual row:   " + act);
                }
            }
        }
    }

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

    private int compareSortKey(Object a, Object b) {
        return sortString(a).compareTo(sortString(b));
    }

    private String sortString(Object v) {
        if (v == null) return " ";
        if (isSentinel(v)) return "￿";
        var num = asBigDecimal(v);
        if (num != null) return num.toPlainString();
        return scalarString(v);
    }

    // ---- Value comparison (RUNNER.md §4.2) ----

    private boolean valueMatches(Object expected, Object actual, String col,
                                 List<Map<String, Object>> actRows) {
        if ("$auto".equals(expected)) {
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
        return scalarString(expected).equals(scalarString(actual));
    }

    private boolean autoColumnDistinct(String col, List<Map<String, Object>> actRows) {
        var seen = new ArrayList<String>();
        for (var row : actRows) {
            var v = lookupColumn(row, col);
            if (v == null) return false;
            var key = scalarString(v);
            if (seen.contains(key)) return false;
            seen.add(key);
        }
        return true;
    }

    // ---- Preload (RUNNER.md §3.2) ----

    @SuppressWarnings("unchecked")
    private void applyPreload(Connection conn, Map<String, Object> preload) throws Exception {
        for (var tableEntry : preload.entrySet()) {
            var table = tableEntry.getKey();
            var rows = (List<Map<String, Object>>) tableEntry.getValue();
            if (rows == null) continue;
            for (var row : rows) {
                var cols = new ArrayList<>(row.keySet());
                var sql = "INSERT INTO " + dialect.quote(table.toLowerCase()) + " ("
                        + cols.stream().map(c -> dialect.quote(c.toLowerCase()))
                                .collect(Collectors.joining(", "))
                        + ") VALUES (" + cols.stream().map(c -> "?").collect(Collectors.joining(", ")) + ")";
                try (var stmt = conn.prepareStatement(sql)) {
                    int i = 1;
                    for (var col : cols) {
                        var v = row.get(col);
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
        var sql = "SELECT * FROM " + dialect.quote(table.toLowerCase());
        try (var stmt = conn.createStatement(); var rs = stmt.executeQuery(sql)) {
            var meta = rs.getMetaData();
            while (rs.next()) {
                var row = new LinkedHashMap<String, Object>();
                for (int c = 1; c <= meta.getColumnCount(); c++) {
                    row.put(meta.getColumnLabel(c), rs.getObject(c));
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
                    row.put(meta.getColumnLabel(c).toLowerCase(), rs.getObject(c));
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
        if (v == null) return " NULL";
        var num = asBigDecimal(v);
        if (num != null) return num.stripTrailingZeros().toPlainString();
        return scalarString(v);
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

    /** Case-insensitive column lookup so expected `userName` matches a `username` column. */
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
            map.forEach((k, v) -> out.put(k.toLowerCase(), v == null ? null : scalarString(v)));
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

    /**
     * Parses a value into an arbitrary-precision decimal for §6 value-equality, normalizing
     * the varied driver scan types: {@link Number} (PG identity {@code Long}, MySQL
     * {@code BigInteger}/{@code Long}, PG {@code numeric} {@code BigDecimal}), {@link String}
     * (PG {@code NUMERIC} text form), and {@code byte[]} (MySQL {@code DECIMAL} returned as a
     * UTF-8 byte array). Returns {@code null} for non-numeric values (plain strings,
     * sentinels, nulls).
     */
    private BigDecimal asBigDecimal(Object v) {
        if (v == null || isSentinel(v)) return null;
        if (v instanceof BigDecimal bd) return bd;
        if (v instanceof Number n) return new BigDecimal(n.toString());
        String s;
        if (v instanceof byte[] bytes) {
            s = new String(bytes, StandardCharsets.UTF_8);
        } else if (v instanceof String str) {
            s = str;
        } else {
            return null;
        }
        try {
            return new BigDecimal(s.trim());
        } catch (NumberFormatException e) {
            return null;
        }
    }

    /**
     * Renders a scalar to its canonical string, decoding {@code byte[]} (MySQL VARCHAR/text
     * returned as bytes on some configurations) as UTF-8 so a record_key or username read
     * back as bytes compares equal to the manifest string.
     */
    private String scalarString(Object v) {
        if (v == null) return null;
        if (v instanceof byte[] bytes) return new String(bytes, StandardCharsets.UTF_8);
        return v.toString();
    }

    private String str(Object v) {
        return v == null ? null : v.toString();
    }

    private String typeOf(Object v) {
        return v == null ? "null" : v.getClass().getSimpleName();
    }
}

package dev.sprout;

import java.sql.*;
import java.util.*;
import java.util.stream.Collectors;

/**
 * Executes {@link SeedFile} entries against a JDBC {@link Connection}.
 * <p>
 * Handles three operations:
 * <ul>
 *   <li><b>UPSERT</b> — find by key, update if exists, insert if not</li>
 *   <li><b>CREATE</b> — insert only, skip if record already exists</li>
 *   <li><b>DELETE</b> — delete by match criteria if record exists</li>
 * </ul>
 * <p>
 * Foreign key references are expressed as maps in the YAML data. When a field value is a
 * {@code Map<String, Object>}, it is treated as a lookup: a SELECT is issued against the
 * table named by the field, matching on the map's key/value pairs, and the resulting {@code id}
 * is used as the column value.
 * <p>
 * Example: {@code cloud_type: {code: vmware}} resolves to
 * {@code SELECT id FROM cloud_type WHERE code = 'vmware'} and assigns the id to
 * {@code cloud_type_id}.
 */
public class SeedExecutor {

    /**
     * Result of executing a single seed entry.
     */
    public record EntryResult(
            String table,
            SeedFile.SeedEntry.Action action,
            Outcome outcome,
            Map<String, Object> key
    ) {
        public enum Outcome {
            INSERTED,
            UPDATED,
            DELETED,
            SKIPPED,
            FAILED
        }
    }

    /**
     * Result of executing an entire seed file.
     */
    public record FileResult(
            String fileName,
            List<EntryResult> entries,
            boolean success
    ) {
        public long count(EntryResult.Outcome outcome) {
            return entries.stream().filter(e -> e.outcome() == outcome).count();
        }
    }

    private final Connection connection;
    private final boolean recordHistory;

    public SeedExecutor(Connection connection) {
        this(connection, true);
    }

    public SeedExecutor(Connection connection, boolean recordHistory) {
        this.connection = connection;
        this.recordHistory = recordHistory;
    }

    /**
     * Executes all entries in a seed file within a single transaction.
     * Rolls back on any failure.
     */
    public FileResult execute(SeedFile seedFile) throws SQLException {
        var results = new ArrayList<EntryResult>();
        var originalAutoCommit = connection.getAutoCommit();
        connection.setAutoCommit(false);

        try {
            for (var entry : seedFile.entries()) {
                var result = executeEntry(entry);
                results.add(result);
                if (result.outcome() == EntryResult.Outcome.FAILED) {
                    connection.rollback();
                    return new FileResult(seedFile.name(), results, false);
                }
                if (recordHistory && result.outcome() != EntryResult.Outcome.SKIPPED) {
                    recordHistory(seedFile.name(), result);
                }
            }

            updateChecksum(seedFile.name(), seedFile.checksum());
            connection.commit();
            return new FileResult(seedFile.name(), results, true);

        } catch (SQLException e) {
            connection.rollback();
            throw e;
        } finally {
            connection.setAutoCommit(originalAutoCommit);
        }
    }

    /**
     * Checks if a seed file has already been applied with the same checksum.
     */
    public boolean isAlreadyApplied(SeedFile seedFile) throws SQLException {
        ensureSproutTables();
        try (var stmt = connection.prepareStatement(
                "SELECT checksum FROM sprout_checksum WHERE file_name = ?")) {
            stmt.setString(1, seedFile.name());
            var rs = stmt.executeQuery();
            if (rs.next()) {
                return rs.getString("checksum").equals(seedFile.checksum());
            }
        }
        return false;
    }

    /**
     * Ensures the sprout metadata tables exist.
     */
    public void ensureSproutTables() throws SQLException {
        try (var stmt = connection.createStatement()) {
            stmt.execute("""
                    CREATE TABLE IF NOT EXISTS sprout_checksum (
                        file_name VARCHAR(255) PRIMARY KEY,
                        checksum VARCHAR(64) NOT NULL,
                        applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
                    )""");
            stmt.execute("""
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

    private EntryResult executeEntry(SeedFile.SeedEntry entry) {
        try {
            return switch (entry.action()) {
                case UPSERT -> executeUpsert(entry);
                case CREATE -> executeCreate(entry);
                case DELETE -> executeDelete(entry);
            };
        } catch (Exception e) {
            return new EntryResult(entry.table(), entry.action(),
                    EntryResult.Outcome.FAILED, safeKeyMap(entry));
        }
    }

    private EntryResult executeUpsert(SeedFile.SeedEntry entry) throws SQLException {
        var lookupValues = entry.lookupValues();
        var resolvedData = resolveReferences(entry.data());
        var existing = findRecord(entry.table(), lookupValues);

        if (existing != null) {
            // Check if anything actually changed
            var changes = detectChanges(existing, resolvedData);
            if (changes.isEmpty()) {
                return new EntryResult(entry.table(), entry.action(),
                        EntryResult.Outcome.SKIPPED, lookupValues);
            }
            updateRecord(entry.table(), lookupValues, changes);
            return new EntryResult(entry.table(), entry.action(),
                    EntryResult.Outcome.UPDATED, lookupValues);
        } else {
            insertRecord(entry.table(), resolvedData);
            return new EntryResult(entry.table(), entry.action(),
                    EntryResult.Outcome.INSERTED, lookupValues);
        }
    }

    private EntryResult executeCreate(SeedFile.SeedEntry entry) throws SQLException {
        var lookupValues = entry.lookupValues();
        var existing = findRecord(entry.table(), lookupValues);

        if (existing != null) {
            return new EntryResult(entry.table(), entry.action(),
                    EntryResult.Outcome.SKIPPED, lookupValues);
        }

        var resolvedData = resolveReferences(entry.data());
        insertRecord(entry.table(), resolvedData);
        return new EntryResult(entry.table(), entry.action(),
                EntryResult.Outcome.INSERTED, lookupValues);
    }

    private EntryResult executeDelete(SeedFile.SeedEntry entry) throws SQLException {
        var matchValues = entry.lookupValues();
        if (matchValues.isEmpty()) {
            return new EntryResult(entry.table(), entry.action(),
                    EntryResult.Outcome.SKIPPED, matchValues);
        }

        var existing = findRecord(entry.table(), matchValues);
        if (existing == null) {
            return new EntryResult(entry.table(), entry.action(),
                    EntryResult.Outcome.SKIPPED, matchValues);
        }

        deleteRecord(entry.table(), matchValues);
        return new EntryResult(entry.table(), entry.action(),
                EntryResult.Outcome.DELETED, matchValues);
    }

    // ---- SQL operations ----

    private Map<String, Object> findRecord(String table, Map<String, Object> where) throws SQLException {
        var cols = new ArrayList<>(where.keySet());
        var sql = "SELECT * FROM " + quoteIdentifier(table) + " WHERE " +
                cols.stream().map(c -> quoteIdentifier(c) + " = ?").collect(Collectors.joining(" AND "));

        try (var stmt = connection.prepareStatement(sql)) {
            int i = 1;
            for (var col : cols) {
                stmt.setObject(i++, where.get(col));
            }
            var rs = stmt.executeQuery();
            if (!rs.next()) return null;

            var result = new LinkedHashMap<String, Object>();
            var meta = rs.getMetaData();
            for (int c = 1; c <= meta.getColumnCount(); c++) {
                result.put(meta.getColumnName(c).toLowerCase(), rs.getObject(c));
            }
            return result;
        }
    }

    private void insertRecord(String table, Map<String, Object> data) throws SQLException {
        var cols = new ArrayList<>(data.keySet());
        var sql = "INSERT INTO " + quoteIdentifier(table) + " (" +
                cols.stream().map(this::quoteIdentifier).collect(Collectors.joining(", ")) +
                ") VALUES (" +
                cols.stream().map(c -> "?").collect(Collectors.joining(", ")) + ")";

        try (var stmt = connection.prepareStatement(sql)) {
            int i = 1;
            for (var col : cols) {
                stmt.setObject(i++, data.get(col));
            }
            stmt.executeUpdate();
        }
    }

    private void updateRecord(String table, Map<String, Object> where, Map<String, Object> changes) throws SQLException {
        var setCols = new ArrayList<>(changes.keySet());
        var whereCols = new ArrayList<>(where.keySet());

        var sql = "UPDATE " + quoteIdentifier(table) + " SET " +
                setCols.stream().map(c -> quoteIdentifier(c) + " = ?").collect(Collectors.joining(", ")) +
                " WHERE " +
                whereCols.stream().map(c -> quoteIdentifier(c) + " = ?").collect(Collectors.joining(" AND "));

        try (var stmt = connection.prepareStatement(sql)) {
            int i = 1;
            for (var col : setCols) stmt.setObject(i++, changes.get(col));
            for (var col : whereCols) stmt.setObject(i++, where.get(col));
            stmt.executeUpdate();
        }
    }

    private void deleteRecord(String table, Map<String, Object> where) throws SQLException {
        var cols = new ArrayList<>(where.keySet());
        var sql = "DELETE FROM " + quoteIdentifier(table) + " WHERE " +
                cols.stream().map(c -> quoteIdentifier(c) + " = ?").collect(Collectors.joining(" AND "));

        try (var stmt = connection.prepareStatement(sql)) {
            int i = 1;
            for (var col : cols) stmt.setObject(i++, where.get(col));
            stmt.executeUpdate();
        }
    }

    // ---- Reference resolution ----

    /**
     * Resolves foreign key references in data values.
     * A Map value like {@code {code: vmware}} on field {@code cloud_type} is resolved to
     * the {@code id} of the matching record in the {@code cloud_type} table, and the
     * field name becomes {@code cloud_type_id}.
     */
    @SuppressWarnings("unchecked")
    private Map<String, Object> resolveReferences(Map<String, Object> data) throws SQLException {
        var resolved = new LinkedHashMap<String, Object>();

        for (var entry : data.entrySet()) {
            var field = entry.getKey();
            var value = entry.getValue();

            if (value instanceof Map<?, ?> refMap) {
                // Foreign key reference — look up the id
                var lookupTable = field;
                var lookupCriteria = (Map<String, Object>) refMap;
                var referenced = findRecord(lookupTable, lookupCriteria);
                if (referenced == null) {
                    throw new IllegalStateException(
                            "Referenced record not found: " + lookupTable + " " + lookupCriteria);
                }
                resolved.put((field + "_id").toLowerCase(), referenced.get("id"));
            } else {
                resolved.put(field.toLowerCase(), value);
            }
        }

        return resolved;
    }

    /**
     * Compares resolved data against existing record, returns only changed fields.
     */
    private Map<String, Object> detectChanges(Map<String, Object> existing, Map<String, Object> resolved) {
        var changes = new LinkedHashMap<String, Object>();
        for (var entry : resolved.entrySet()) {
            var field = entry.getKey();
            var newValue = entry.getValue();
            var oldValue = existing.get(field);

            if (!valuesEqual(oldValue, newValue)) {
                changes.put(field, newValue);
            }
        }
        return changes;
    }

    /**
     * Value-based equality for change detection (see format spec §6).
     * Numbers compare by value regardless of scale ({@code 1300} equals {@code 1300.00});
     * null equals only null; a number never equals a string.
     */
    private boolean valuesEqual(Object oldValue, Object newValue) {
        if (oldValue == null || newValue == null) {
            return oldValue == newValue;
        }
        if (oldValue instanceof Number oldNum && newValue instanceof Number newNum) {
            return new java.math.BigDecimal(oldNum.toString())
                    .compareTo(new java.math.BigDecimal(newNum.toString())) == 0;
        }
        return Objects.equals(oldValue, newValue);
    }

    // ---- History tracking ----

    private void recordHistory(String fileName, EntryResult result) throws SQLException {
        try (var stmt = connection.prepareStatement(
                "INSERT INTO sprout_history (file_name, table_name, record_key, action) VALUES (?, ?, ?, ?)")) {
            stmt.setString(1, fileName);
            stmt.setString(2, result.table());
            stmt.setString(3, toCanonicalJson(result.key()));
            stmt.setString(4, result.outcome().name().toLowerCase());
            stmt.executeUpdate();
        }
    }

    private static final com.fasterxml.jackson.databind.ObjectMapper JSON =
            new com.fasterxml.jackson.databind.ObjectMapper();

    /**
     * Serializes a record key to canonical JSON in key-declaration order (see format spec §11).
     */
    private String toCanonicalJson(Map<String, Object> key) {
        try {
            return JSON.writeValueAsString(key);
        } catch (com.fasterxml.jackson.core.JsonProcessingException e) {
            throw new IllegalStateException("Failed to serialize record key: " + key, e);
        }
    }

    private void updateChecksum(String fileName, String checksum) throws SQLException {
        // Upsert the checksum record
        try (var stmt = connection.prepareStatement(
                "SELECT 1 FROM sprout_checksum WHERE file_name = ?")) {
            stmt.setString(1, fileName);
            if (stmt.executeQuery().next()) {
                try (var update = connection.prepareStatement(
                        "UPDATE sprout_checksum SET checksum = ?, applied_at = CURRENT_TIMESTAMP WHERE file_name = ?")) {
                    update.setString(1, checksum);
                    update.setString(2, fileName);
                    update.executeUpdate();
                }
            } else {
                try (var insert = connection.prepareStatement(
                        "INSERT INTO sprout_checksum (file_name, checksum) VALUES (?, ?)")) {
                    insert.setString(1, fileName);
                    insert.setString(2, checksum);
                    insert.executeUpdate();
                }
            }
        }
    }

    private String quoteIdentifier(String name) {
        // Only quote SQL reserved words; most identifiers work unquoted
        return RESERVED_WORDS.contains(name.toUpperCase()) ? "\"" + name + "\"" : name;
    }

    private static final java.util.Set<String> RESERVED_WORDS = java.util.Set.of(
            "USER", "GROUP", "ORDER", "TABLE", "SELECT", "INSERT", "UPDATE", "DELETE",
            "FROM", "WHERE", "SET", "INTO", "VALUES", "CREATE", "DROP", "ALTER",
            "INDEX", "KEY", "PRIMARY", "FOREIGN", "REFERENCES", "CHECK", "DEFAULT",
            "NULL", "NOT", "AND", "OR", "IN", "LIKE", "BETWEEN", "IS", "AS",
            "ON", "JOIN", "LEFT", "RIGHT", "INNER", "OUTER", "CROSS", "HAVING",
            "BY", "ASC", "DESC", "LIMIT", "OFFSET", "UNION", "ALL", "DISTINCT",
            "EXISTS", "CASE", "WHEN", "THEN", "ELSE", "END", "COLUMN", "CONSTRAINT",
            "GRANT", "REVOKE", "TO", "WITH", "ROLE", "SESSION", "SYSTEM"
    );

    private Map<String, Object> safeKeyMap(SeedFile.SeedEntry entry) {
        try {
            return entry.lookupValues();
        } catch (Exception e) {
            return Map.of("_error", e.getMessage());
        }
    }
}

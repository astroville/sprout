package dev.sprout;

import java.util.List;
import java.util.Map;

/**
 * Parsed representation of a single YAML seed file.
 */
public record SeedFile(
        String name,
        String checksum,
        List<String> dependsOn,
        List<SeedEntry> entries
) {

    /**
     * A single seed action against one table row.
     */
    public record SeedEntry(
            String table,
            Action action,
            Object key,
            Map<String, Object> data,
            Map<String, Object> match
    ) {

        public enum Action {
            UPSERT,
            CREATE,
            DELETE
        }

        /**
         * Returns the key fields as a list, normalizing from string or list form.
         */
        @SuppressWarnings("unchecked")
        public List<String> keyFields() {
            if (key instanceof String s) return List.of(s);
            if (key instanceof List<?> l) return (List<String>) l;
            throw new IllegalStateException("key must be a string or list of strings, got: " + key);
        }

        /**
         * Returns the lookup values for finding an existing record.
         * For upsert/create, extracts key fields from data.
         * For delete, uses the match block.
         */
        public Map<String, Object> lookupValues() {
            // Identity column names are case-folded to lowercase (see format spec §7),
            // matching the lowercased columns used for change detection.
            var lookup = new java.util.LinkedHashMap<String, Object>();
            if (action == Action.DELETE) {
                if (match != null) {
                    for (var e : match.entrySet()) {
                        lookup.put(e.getKey().toLowerCase(), e.getValue());
                    }
                }
                return lookup;
            }
            for (var k : keyFields()) {
                if (data == null || !data.containsKey(k)) {
                    throw new IllegalStateException(
                            "Key field '" + k + "' not found in data for table '" + table + "'");
                }
                lookup.put(k.toLowerCase(), data.get(k));
            }
            return lookup;
        }
    }
}

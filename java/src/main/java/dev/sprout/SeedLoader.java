package dev.sprout;

import com.fasterxml.jackson.databind.ObjectMapper;
import com.fasterxml.jackson.dataformat.yaml.YAMLFactory;

import java.io.*;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.security.MessageDigest;
import java.util.*;

/**
 * Discovers, parses, and dependency-orders YAML seed files.
 * <p>
 * Seed files are loaded from the classpath under a configurable base path (default: {@code db/seed/}).
 * A {@code seeds.list} manifest file lists the seed files to process. Each line is a filename
 * relative to the base path. Blank lines and lines starting with {@code #} are ignored.
 * <p>
 * If no manifest is found, seed files can be loaded explicitly via {@link #load(List)}.
 */
public class SeedLoader {

    private static final ObjectMapper YAML = new ObjectMapper(new YAMLFactory());

    private final String basePath;
    private final ClassLoader classLoader;

    public SeedLoader() {
        this("db/seed/", Thread.currentThread().getContextClassLoader());
    }

    public SeedLoader(String basePath, ClassLoader classLoader) {
        this.basePath = basePath.endsWith("/") ? basePath : basePath + "/";
        this.classLoader = classLoader;
    }

    /**
     * Loads seed files listed in the {@code seeds.list} manifest, resolves dependencies,
     * and returns them in execution order.
     */
    public List<SeedFile> load() throws IOException {
        var manifest = loadManifest();
        if (manifest.isEmpty()) {
            return List.of();
        }
        return load(manifest);
    }

    /**
     * Loads the specified seed files by name, resolves dependencies, returns in execution order.
     */
    public List<SeedFile> load(List<String> fileNames) throws IOException {
        var filesByName = new LinkedHashMap<String, SeedFile>();
        for (var fileName : fileNames) {
            var content = readResource(fileName);
            var name = fileName.replaceFirst("\\.ya?ml$", "");
            var checksum = checksum(content);
            var seedFile = parse(name, checksum, content);
            filesByName.put(seedFile.name(), seedFile);
        }
        return resolveDependencyOrder(filesByName);
    }

    /**
     * Loads seed files from provided raw content (useful for testing).
     */
    public List<SeedFile> load(List<String> fileNames, Map<String, byte[]> contentByName) throws IOException {
        var filesByName = new LinkedHashMap<String, SeedFile>();
        for (var fileName : fileNames) {
            var content = contentByName.get(fileName);
            if (content == null) throw new IOException("Content not provided for: " + fileName);
            var name = fileName.replaceFirst("\\.ya?ml$", "");
            var checksum = checksum(content);
            var seedFile = parse(name, checksum, content);
            filesByName.put(seedFile.name(), seedFile);
        }
        return resolveDependencyOrder(filesByName);
    }

    /**
     * Parses a single seed file from raw YAML content.
     */
    @SuppressWarnings("unchecked")
    public SeedFile parse(String name, String checksum, byte[] content) throws IOException {
        var root = YAML.readValue(content, Map.class);

        var dependsOn = new ArrayList<String>();
        if (root.containsKey("dependsOn")) {
            var deps = root.get("dependsOn");
            if (deps instanceof List<?> list) {
                for (var d : list) dependsOn.add(d.toString());
            }
        }

        var entries = new ArrayList<SeedFile.SeedEntry>();
        var seedMap = (Map<String, Object>) root.get("seed");
        if (seedMap != null) {
            for (var tableEntry : seedMap.entrySet()) {
                var table = tableEntry.getKey();
                var records = (List<Map<String, Object>>) tableEntry.getValue();
                for (var record : records) {
                    entries.add(parseEntry(table, record));
                }
            }
        }

        return new SeedFile(name, checksum, dependsOn, entries);
    }

    /**
     * Reads the seeds.list manifest and returns the list of filenames.
     */
    private List<String> loadManifest() throws IOException {
        var url = classLoader.getResource(basePath + "seeds.list");
        if (url == null) return List.of();

        var result = new ArrayList<String>();
        try (var reader = new BufferedReader(new InputStreamReader(url.openStream(), StandardCharsets.UTF_8))) {
            String line;
            while ((line = reader.readLine()) != null) {
                var trimmed = line.trim();
                if (!trimmed.isEmpty() && !trimmed.startsWith("#")) {
                    result.add(trimmed);
                }
            }
        }
        return result;
    }

    private byte[] readResource(String fileName) throws IOException {
        var url = classLoader.getResource(basePath + fileName);
        if (url == null) {
            throw new IOException("Seed file not found on classpath: " + basePath + fileName);
        }
        try (var is = url.openStream()) {
            return is.readAllBytes();
        }
    }

    @SuppressWarnings("unchecked")
    private SeedFile.SeedEntry parseEntry(String table, Map<String, Object> record) {
        var key = record.get("key");
        var actionStr = (String) record.getOrDefault("action", "upsert");
        var action = switch (actionStr.toLowerCase()) {
            case "upsert" -> SeedFile.SeedEntry.Action.UPSERT;
            case "create" -> SeedFile.SeedEntry.Action.CREATE;
            case "delete", "ensure_absent" -> SeedFile.SeedEntry.Action.DELETE;
            default -> throw new IllegalArgumentException("Unknown seed action: " + actionStr + " in table " + table);
        };

        var data = (Map<String, Object>) record.getOrDefault("data", Map.of());
        var match = (Map<String, Object>) record.getOrDefault("match", Map.of());

        return new SeedFile.SeedEntry(table, action, key, data, match);
    }

    /**
     * Topological sort by dependsOn. Throws on cycles.
     */
    private List<SeedFile> resolveDependencyOrder(Map<String, SeedFile> filesByName) {
        var result = new ArrayList<SeedFile>();
        var visited = new HashSet<String>();
        var visiting = new HashSet<String>();

        for (var name : filesByName.keySet()) {
            visit(name, filesByName, visited, visiting, result);
        }
        return result;
    }

    private void visit(String name, Map<String, SeedFile> filesByName,
                       Set<String> visited, Set<String> visiting, List<SeedFile> result) {
        if (visited.contains(name)) return;
        if (visiting.contains(name)) {
            throw new IllegalStateException("Circular dependency in seed files involving: " + name);
        }
        var file = filesByName.get(name);
        if (file == null) {
            throw new IllegalStateException("Seed file dependency not found: " + name);
        }
        visiting.add(name);
        for (var dep : file.dependsOn()) {
            visit(dep, filesByName, visited, visiting, result);
        }
        visiting.remove(name);
        visited.add(name);
        result.add(file);
    }

    /**
     * Computes MD5 checksum of content, returned as hex string.
     */
    public static String checksum(byte[] content) {
        try {
            var md = MessageDigest.getInstance("MD5");
            var digest = md.digest(normalizeLineEndings(content));
            var sb = new StringBuilder(32);
            for (byte b : digest) sb.append(String.format("%02x", b));
            return sb.toString();
        } catch (Exception e) {
            throw new RuntimeException("MD5 not available", e);
        }
    }

    /**
     * Normalizes line endings to LF (CRLF and lone CR become LF) so a seed file's
     * checksum is stable across platforms (see format spec §12).
     */
    private static byte[] normalizeLineEndings(byte[] content) {
        var out = new ByteArrayOutputStream(content.length);
        for (int i = 0; i < content.length; i++) {
            byte b = content[i];
            if (b == '\r') {
                out.write('\n');
                if (i + 1 < content.length && content[i + 1] == '\n') {
                    i++; // consume the LF of a CRLF pair
                }
            } else {
                out.write(b);
            }
        }
        return out.toByteArray();
    }
}

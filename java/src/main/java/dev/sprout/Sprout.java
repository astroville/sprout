package dev.sprout;

import dev.sprout.dialect.Dialect;
import dev.sprout.dialect.PostgresDialect;
import dev.sprout.dialect.SqliteDialect;

import java.io.IOException;
import java.sql.Connection;
import java.sql.SQLException;
import java.util.ArrayList;
import java.util.List;

/**
 * Main entry point for Sprout database seeding.
 * <p>
 * Usage:
 * <pre>{@code
 * try (var conn = dataSource.getConnection()) {
 *     var results = Sprout.apply(conn);
 *     results.forEach(r -> System.out.println(r.fileName() + ": " +
 *         r.count(INSERTED) + " inserted, " +
 *         r.count(UPDATED) + " updated, " +
 *         r.count(DELETED) + " deleted"));
 * }
 * }</pre>
 */
public final class Sprout {

    private Sprout() {}

    /**
     * Loads all seed files from the default classpath location ({@code db/seed/}),
     * skips unchanged files, and executes the rest in dependency order.
     *
     * @param connection JDBC connection (caller manages lifecycle)
     * @return results for each processed seed file
     */
    public static List<SeedExecutor.FileResult> apply(Connection connection) throws IOException, SQLException {
        return apply(connection, new SeedLoader());
    }

    /**
     * Loads seed files using the provided loader, skips unchanged files, and executes.
     * The dialect is auto-detected from connection metadata (see {@link #detectDialect}).
     */
    public static List<SeedExecutor.FileResult> apply(Connection connection, SeedLoader loader)
            throws IOException, SQLException {
        return apply(connection, loader.load(), detectDialect(connection));
    }

    /**
     * Applies specific seed files with the dialect auto-detected from connection metadata.
     */
    public static List<SeedExecutor.FileResult> apply(Connection connection, List<SeedFile> seedFiles)
            throws SQLException {
        return apply(connection, seedFiles, detectDialect(connection));
    }

    /**
     * Applies specific seed files using an explicit {@link Dialect}. The conformance harness
     * uses this overload so case behavior is never at the mercy of metadata detection.
     */
    public static List<SeedExecutor.FileResult> apply(Connection connection, List<SeedFile> seedFiles, Dialect dialect)
            throws SQLException {
        var executor = new SeedExecutor(connection, dialect);
        executor.ensureSproutTables();

        var results = new ArrayList<SeedExecutor.FileResult>();
        for (var seedFile : seedFiles) {
            if (executor.isAlreadyApplied(seedFile)) {
                continue;
            }
            results.add(executor.execute(seedFile));
        }
        return results;
    }

    /**
     * Forces re-application of all seed files, ignoring checksums.
     */
    public static List<SeedExecutor.FileResult> forceApply(Connection connection) throws IOException, SQLException {
        var executor = new SeedExecutor(connection, detectDialect(connection));
        executor.ensureSproutTables();

        var seedFiles = new SeedLoader().load();
        var results = new ArrayList<SeedExecutor.FileResult>();
        for (var seedFile : seedFiles) {
            results.add(executor.execute(seedFile));
        }
        return results;
    }

    /**
     * Selects a {@link Dialect} from the connection's database product name:
     * a name containing {@code "SQLite"} maps to {@link SqliteDialect}; everything else
     * (PostgreSQL, H2, unknown) falls back to {@link PostgresDialect} to preserve the
     * engine's historical behavior. Detection is a convenience over the explicit seam, not
     * a replacement — callers needing determinism pass a {@code Dialect} explicitly.
     */
    public static Dialect detectDialect(Connection connection) throws SQLException {
        var product = connection.getMetaData().getDatabaseProductName();
        if (product != null && product.toLowerCase().contains("sqlite")) {
            return SqliteDialect.INSTANCE;
        }
        return PostgresDialect.INSTANCE;
    }
}

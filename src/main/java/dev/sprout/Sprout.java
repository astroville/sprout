package dev.sprout;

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
     */
    public static List<SeedExecutor.FileResult> apply(Connection connection, SeedLoader loader)
            throws IOException, SQLException {
        var executor = new SeedExecutor(connection);
        executor.ensureSproutTables();

        var seedFiles = loader.load();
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
     * Applies specific seed files (useful for testing or selective seeding).
     */
    public static List<SeedExecutor.FileResult> apply(Connection connection, List<SeedFile> seedFiles)
            throws SQLException {
        var executor = new SeedExecutor(connection);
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
        var executor = new SeedExecutor(connection);
        executor.ensureSproutTables();

        var seedFiles = new SeedLoader().load();
        var results = new ArrayList<SeedExecutor.FileResult>();
        for (var seedFile : seedFiles) {
            results.add(executor.execute(seedFile));
        }
        return results;
    }
}

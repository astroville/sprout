package dev.sprout.groovy

import dev.sprout.SeedExecutor.FileResult
import dev.sprout.Sprout
import groovy.sql.Sql

import javax.sql.DataSource
import java.sql.Connection

/**
 * Thin idiomatic-Groovy convenience over the certified Java {@link Sprout} engine.
 *
 * <p>This class adds <strong>no seeding behavior</strong>. Every method is a one-line
 * delegate to the corresponding {@code Sprout} static method, handing the engine exactly
 * the {@link java.sql.Connection} a Java caller would pass. The only value it adds is
 * ergonomic: it unwraps a {@link groovy.sql.Sql} or borrows-and-returns a pooled
 * {@link javax.sql.DataSource} connection so Groovy callers don't have to remember
 * {@code sql.connection} or {@code ds.connection.withCloseable { ... }}.
 *
 * <p>The Java result type ({@code List<FileResult>}) is returned unchanged so callers
 * iterate it with normal Groovy idioms ({@code .each}, {@code .findAll}).
 *
 * <p>Correctness is inherited from the Java conformance run — this layer certifies nothing
 * beyond a smoke test proving it calls through without perturbing values.
 *
 * <p>The no-facade path is fully supported and equally idiomatic:
 * <pre>{@code
 *     Sprout.apply(sql.connection)
 * }</pre>
 *
 * <h3>Connection ownership</h3>
 * The engine never opens or closes the {@code Connection} (it restores the caller's
 * autocommit mode). For the {@code Sql} and {@code Connection} overloads the caller owns
 * the lifecycle and must keep it alive across the call. The {@code DataSource} overloads
 * are the one exception: they borrow a connection and return it to the pool for you.
 */
class SproutGroovy {

    private SproutGroovy() {}

    /**
     * Applies the default manifest-driven seeds (from {@code db/seed/}) against the
     * connection backing the given {@link Sql}. The caller owns {@code sql} and must
     * close it.
     */
    static List<FileResult> apply(Sql sql) {
        Sprout.apply(sql.connection)
    }

    /**
     * Applies the default manifest-driven seeds against a connection borrowed from the
     * pool. The connection is returned to the pool before this method returns.
     */
    static List<FileResult> apply(DataSource dataSource) {
        dataSource.connection.withCloseable { Connection c -> Sprout.apply(c) }
    }

    /**
     * Pass-through for parity and discoverability. The caller owns {@code connection}.
     */
    static List<FileResult> apply(Connection connection) {
        Sprout.apply(connection)
    }

    /**
     * Force-applies all seeds, bypassing the checksum skip, against the connection
     * backing the given {@link Sql}. The caller owns {@code sql} and must close it.
     */
    static List<FileResult> forceApply(Sql sql) {
        Sprout.forceApply(sql.connection)
    }

    /**
     * Force-applies all seeds against a connection borrowed from the pool and returned.
     */
    static List<FileResult> forceApply(DataSource dataSource) {
        dataSource.connection.withCloseable { Connection c -> Sprout.forceApply(c) }
    }

    /**
     * Force-applies all seeds against the given connection. The caller owns it.
     */
    static List<FileResult> forceApply(Connection connection) {
        Sprout.forceApply(connection)
    }
}

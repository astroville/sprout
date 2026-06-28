package dev.sprout.dialect;

import java.util.List;

/**
 * The database-dialect seam: the small interface through which engine-specific SQL
 * behavior is supplied to the Sprout engine. Companion to the normative contract in
 * {@code /spec/dialect-seam.md} and the format spec's §11 (metadata tables) and §14
 * (identifier quoting).
 * <p>
 * The language-neutral seam defines <b>five</b> operations: {@code metadataDdl()},
 * {@code quote()}, {@code placeholder()}, {@code paramStyle()}, and {@code name()}.
 * This Java realization deliberately implements <b>four</b> of them and omits
 * {@code paramStyle()}.
 * <p>
 * <b>Why {@code paramStyle()} is omitted.</b> JDBC normalizes <i>all</i> placeholders
 * to positional-anonymous {@code ?}. For every JDBC-backed dialect this engine ships —
 * SQLite, the retained Postgres dialect, and any future JDBC dialect — the paramstyle is
 * a constant ({@code POSITIONAL_ANONYMOUS}); nothing in the apply path branches on it.
 * The seam's {@code paramStyle()} operation exists for <i>non-JDBC</i> ports (e.g. a
 * Postgres-native {@code $N} binding or a Python driver configured for a named
 * paramstyle). The Java reference, being uniformly positional-anonymous over JDBC, needs
 * only {@link #placeholder(int)} (which returns {@code "?"}), so {@code paramStyle()}
 * here would be dead surface. This is an explicit, documented Java-specific realization
 * of the five-operation seam — not a drift from it.
 */
public interface Dialect {

    /**
     * The ordered, idempotent {@code CREATE TABLE IF NOT EXISTS} statements that create
     * {@code sprout_checksum} first and {@code sprout_history} second, in execution order.
     * The engine runs them before any checksum or history access (format.md §11).
     */
    List<String> metadataDdl();

    /**
     * Always-quotes one identifier (table or column, already case-folded to lowercase per
     * format.md §7) with the dialect's quote character, escaping any embedded quote
     * character by doubling. Realizes format.md §14's always-quote rule. Never consults a
     * reserved-word list.
     */
    String quote(String identifier);

    /**
     * Renders the bind token for the {@code index}-th (1-based) parameter in this dialect's
     * paramstyle. The single SQL-render point for binds. For JDBC dialects this returns
     * {@code "?"} for every index.
     */
    String placeholder(int index);

    /**
     * A stable, lowercase dialect identifier (e.g. {@code "sqlite"}, {@code "postgres"}).
     * Not SQL-bearing; used for diagnostics and conformance fixture selection.
     */
    String name();
}

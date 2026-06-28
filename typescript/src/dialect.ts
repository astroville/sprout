// The dialect seam (spec/dialect-seam.md). It isolates the small set of SQL
// fragments that vary by database engine so the portable engine never spells
// dialect-specific SQL: metadata DDL, identifier quoting, and the bind token.

/** Declarative paramstyle descriptor (dialect-seam §5). Describes; never renders. */
export type ParamStyle = 'POSITIONAL_ANONYMOUS' | 'POSITIONAL_NUMBERED' | 'NAMED';

export interface Dialect {
  /**
   * Ordered, idempotent CREATE TABLE IF NOT EXISTS statements for
   * sprout_checksum then sprout_history, in execution order (format.md §11).
   */
  metadataDdl(): string[];
  /**
   * Always-quote one identifier (already case-folded to lowercase per
   * format.md §7) with the dialect quote char, doubling an embedded quote.
   * No reserved-word list (format.md §14).
   */
  quote(identifier: string): string;
  /** Render the bind token for the 1-based index-th parameter (dialect-seam §4.3). */
  placeholder(index: number): string;
  /** The declarative paramstyle (dialect-seam §4.4). Describes; never renders. */
  paramStyle(): ParamStyle;
  /** Stable lowercase dialect identifier, e.g. "sqlite". */
  name(): string;
}

/**
 * SQLite reference dialect, specified exactly in dialect-seam §6. A SQLite
 * dialect in any language MUST emit this SQL byte-for-byte.
 */
export class SqliteDialect implements Dialect {
  name(): string {
    return 'sqlite';
  }

  /** ANSI double-quote with an embedded `"` doubled (dialect-seam §6.2). */
  quote(identifier: string): string {
    return '"' + identifier.replace(/"/g, '""') + '"';
  }

  /** "?" for every index — SQLite uses positional-anonymous binds (dialect-seam §6.3). */
  placeholder(_index: number): string {
    return '?';
  }

  paramStyle(): ParamStyle {
    return 'POSITIONAL_ANONYMOUS';
  }

  /**
   * The exact SQLite DDL from dialect-seam §6.4. sprout_history.id MUST be
   * INTEGER (not BIGINT) for AUTOINCREMENT to attach.
   */
  metadataDdl(): string[] {
    return [
      `CREATE TABLE IF NOT EXISTS sprout_checksum (
    file_name TEXT PRIMARY KEY,
    checksum TEXT NOT NULL,
    applied_at TEXT DEFAULT CURRENT_TIMESTAMP
)`,
      `CREATE TABLE IF NOT EXISTS sprout_history (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    file_name TEXT NOT NULL,
    table_name TEXT NOT NULL,
    record_key TEXT NOT NULL,
    action TEXT NOT NULL,
    applied_at TEXT DEFAULT CURRENT_TIMESTAMP
)`,
    ];
  }
}

/**
 * PostgreSQL dialect (dialect-seam §7.1, mirroring the Go PostgresDialect). An
 * additive implementation of the same Dialect interface — no signature change.
 *
 *   - quote: ANSI double-quote with "" doubling (identical rule to SQLite).
 *   - placeholder: positional-NUMBERED "$N" (1-based). node-postgres binds
 *     $1..$N positionally to params[0..N-1], so the rendered index MUST equal
 *     the 1-based ordinal of the value in the args array (the engine guarantees
 *     this via its ordered-param walk).
 *   - metadataDdl: BIGINT GENERATED ALWAYS AS IDENTITY, TIMESTAMPTZ applied_at,
 *     record_key VARCHAR(1024).
 */
export class PostgresDialect implements Dialect {
  name(): string {
    return 'postgres';
  }

  /** ANSI double-quote with an embedded `"` doubled — identical to SQLite. */
  quote(identifier: string): string {
    return '"' + identifier.replace(/"/g, '""') + '"';
  }

  /** "$N" for the 1-based index — Postgres positional-numbered binds. */
  placeholder(index: number): string {
    return '$' + index;
  }

  paramStyle(): ParamStyle {
    return 'POSITIONAL_NUMBERED';
  }

  metadataDdl(): string[] {
    return [
      `CREATE TABLE IF NOT EXISTS sprout_checksum (
    file_name VARCHAR(255) PRIMARY KEY,
    checksum VARCHAR(32) NOT NULL,
    applied_at TIMESTAMPTZ DEFAULT now()
)`,
      `CREATE TABLE IF NOT EXISTS sprout_history (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    file_name VARCHAR(255) NOT NULL,
    table_name VARCHAR(255) NOT NULL,
    record_key VARCHAR(1024) NOT NULL,
    action VARCHAR(32) NOT NULL,
    applied_at TIMESTAMPTZ DEFAULT now()
)`,
    ];
  }
}

/**
 * MySQL dialect (dialect-seam §7.2, mirroring the Go MySQLDialect). Additive
 * implementation of the same Dialect interface.
 *
 *   - quote: backtick with backtick-doubling escape — the ONLY target dialect
 *     needing a non-`"` quote char, exactly the divergence the seam isolates.
 *   - placeholder: positional-ANONYMOUS "?" (index ignored); mysql2 uses "?".
 *   - metadataDdl: BIGINT AUTO_INCREMENT, DATETIME applied_at on sprout_history
 *     (avoids the bare-TIMESTAMP implicit ON UPDATE trap), record_key
 *     VARCHAR(1024) (plain text, NOT a JSON column).
 */
export class MySqlDialect implements Dialect {
  name(): string {
    return 'mysql';
  }

  /** Backtick with an embedded backtick doubled. */
  quote(identifier: string): string {
    return '`' + identifier.replace(/`/g, '``') + '`';
  }

  /** "?" for every index — MySQL uses positional-anonymous binds. */
  placeholder(_index: number): string {
    return '?';
  }

  paramStyle(): ParamStyle {
    return 'POSITIONAL_ANONYMOUS';
  }

  metadataDdl(): string[] {
    return [
      `CREATE TABLE IF NOT EXISTS sprout_checksum (
    file_name VARCHAR(255) PRIMARY KEY,
    checksum VARCHAR(32) NOT NULL,
    applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
)`,
      `CREATE TABLE IF NOT EXISTS sprout_history (
    id BIGINT AUTO_INCREMENT PRIMARY KEY,
    file_name VARCHAR(255) NOT NULL,
    table_name VARCHAR(255) NOT NULL,
    record_key VARCHAR(1024) NOT NULL,
    action VARCHAR(32) NOT NULL,
    applied_at DATETIME DEFAULT CURRENT_TIMESTAMP
)`,
    ];
  }
}

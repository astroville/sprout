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

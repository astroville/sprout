// Default adapter over better-sqlite3 (sync), wrapped to satisfy the async
// DatabaseAdapter (ts-lib-spec "Sync vs async decision"). The conformance harness
// runs on this path, so passing the corpus also validates the async-wrap.
//
// Precision boundary (ts-lib-spec adapter rules): SQLite has no true DECIMAL type;
// DECIMAL/NUMERIC columns carry REAL/INTEGER affinity, so the driver returns them
// as JS number/bigint. We enable safe-integers so 64-bit integers arrive as
// `bigint` (precision-safe beyond 2^53). The engine's value-equality canonicalizes
// number/bigint via decimal.js, so this is precision-safe for change detection.

import type { Database as BetterSqlite3Database } from 'better-sqlite3';
import type { DatabaseAdapter, QueryResult } from '../adapter.js';
import { SqliteDialect, type Dialect } from '../dialect.js';
import { isSproutNumber } from '../sprout-number.js';

type BindValue = number | bigint | string | Buffer | null;

/** Coerce an engine value into a better-sqlite3-acceptable bind value. */
function toBindValue(v: unknown): BindValue {
  if (v === null || v === undefined) return null;
  if (isSproutNumber(v)) {
    // Bind the EXACT text so SQLite parses it at full precision. A pure integer
    // binds as a JS number (SQLite stores it as INTEGER); a decimal binds as a
    // number too (SQLite has only REAL for non-integers) but never rounds through
    // an intermediate — the string→Number happens once at the bind edge.
    const raw = v.raw;
    if (/^[-+]?\d+$/.test(raw)) {
      const n = Number(raw);
      if (Number.isSafeInteger(n)) return n;
      return BigInt(raw);
    }
    return Number(raw);
  }
  if (typeof v === 'number' || typeof v === 'bigint' || typeof v === 'string') return v;
  if (typeof v === 'boolean') return v ? 1 : 0;
  if (v instanceof Uint8Array) return Buffer.from(v);
  return String(v);
}

/**
 * Wrap a caller-owned better-sqlite3 Database. The engine borrows it; this
 * adapter never opens or closes the handle. Enables safe-integers on the handle
 * so BIGINT columns arrive as `bigint`.
 */
export function sqliteAdapter(db: BetterSqlite3Database, dialect: Dialect = new SqliteDialect()): DatabaseAdapter {
  db.defaultSafeIntegers(true);
  return new SqliteAdapter(db, dialect);
}

class SqliteAdapter implements DatabaseAdapter {
  constructor(
    private readonly db: BetterSqlite3Database,
    readonly dialect: Dialect,
  ) {}

  async query(sql: string, params: readonly unknown[]): Promise<QueryResult> {
    const bound = params.map(toBindValue);
    const stmt = this.db.prepare(sql);
    if (stmt.reader) {
      const rows = stmt.all(...bound) as Array<Record<string, unknown>>;
      return { rows, rowCount: rows.length };
    }
    const info = stmt.run(...bound);
    // info.changes is a bigint under safe-integers; normalize to number.
    return { rows: [], rowCount: Number(info.changes) };
  }

  async begin(): Promise<void> {
    this.db.prepare('BEGIN').run();
  }

  async commit(): Promise<void> {
    this.db.prepare('COMMIT').run();
  }

  async rollback(): Promise<void> {
    this.db.prepare('ROLLBACK').run();
  }
}

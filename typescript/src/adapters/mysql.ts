// Adapter over mysql2 (the promise API, async), satisfying the async
// DatabaseAdapter. This is the adapter the original ts-lib-spec deferred; it is
// imported only by callers/harnesses, never by the engine's core import path.
//
// Precision boundary (ts-lib-spec "The numeric-precision rule", format.md §6):
// mysql2 must be configured so DECIMAL and BIGINT come back as STRINGS, not lossy
// JS numbers. The caller's pool/connection MUST be created with:
//
//     decimalNumbers: false        // DECIMAL/NUMERIC returned as string "1300.00"
//     supportBigNumbers: true
//     bigNumberStrings: true       // BIGINT returned as string, exact beyond 2^53
//
// The engine's value-equality canonicalizes those strings via decimal.js, so
// `1300` == `1300.00` on MySQL exactly as on SQLite. assertPrecisionConfig()
// documents the requirement; mysqlAdapter() does not silently re-open the caller's
// connection. The harness/factory below builds a correctly-configured pool.

import type { Pool, PoolConnection } from 'mysql2/promise';
import type { DatabaseAdapter, QueryResult } from '../adapter.js';
import { MySqlDialect, type Dialect } from '../dialect.js';
import { isSproutNumber } from '../sprout-number.js';

type BindValue = string | number | bigint | boolean | null | Uint8Array;

/** Coerce an engine value into a mysql2-acceptable bind value, preserving precision. */
function toBindValue(v: unknown): BindValue {
  if (v === null || v === undefined) return null;
  // A YAML numeric scalar: bind the EXACT text so MySQL parses it at full
  // precision into the target column (DECIMAL/BIGINT), never through JS number.
  if (isSproutNumber(v)) return v.raw;
  if (
    typeof v === 'string' ||
    typeof v === 'number' ||
    typeof v === 'bigint' ||
    typeof v === 'boolean'
  ) {
    return v;
  }
  if (v instanceof Uint8Array) return v;
  return String(v);
}

/**
 * The mysql2 connection options that make DECIMAL and BIGINT precision-safe.
 * Spread these into the caller's createPool/createConnection options.
 */
export const MYSQL_PRECISION_OPTIONS = {
  decimalNumbers: false,
  supportBigNumbers: true,
  bigNumberStrings: true,
} as const;

/**
 * Wrap a caller-owned mysql2 Pool (promise API). The pool MUST be created with
 * MYSQL_PRECISION_OPTIONS so DECIMAL/BIGINT arrive as strings. The engine borrows
 * the pool; this adapter never creates or ends it. Transactions run on a single
 * dedicated connection checked out for the apply pass.
 */
export function mysqlAdapter(pool: Pool, dialect: Dialect = new MySqlDialect()): DatabaseAdapter {
  return new MySqlAdapter(pool, dialect);
}

class MySqlAdapter implements DatabaseAdapter {
  private conn: PoolConnection | null = null;

  constructor(
    private readonly pool: Pool,
    readonly dialect: Dialect,
  ) {}

  async query(sql: string, params: readonly unknown[]): Promise<QueryResult> {
    const values = params.map(toBindValue);
    const runner = this.conn ?? this.pool;
    const [result] = await runner.query(sql, values as unknown[]);
    // SELECT returns an array of RowDataPacket; DML returns a ResultSetHeader.
    if (Array.isArray(result)) {
      const rows = result as Array<Record<string, unknown>>;
      return { rows, rowCount: rows.length };
    }
    const header = result as { affectedRows?: number };
    return { rows: [], rowCount: header.affectedRows ?? 0 };
  }

  async begin(): Promise<void> {
    // Pin one connection for the transaction so BEGIN and the following DML share
    // a session; a pool-level query could otherwise run on a different connection.
    this.conn = await this.pool.getConnection();
    await this.conn.query('START TRANSACTION');
  }

  async commit(): Promise<void> {
    if (!this.conn) return;
    try {
      await this.conn.query('COMMIT');
    } finally {
      this.conn.release();
      this.conn = null;
    }
  }

  async rollback(): Promise<void> {
    if (!this.conn) return;
    try {
      await this.conn.query('ROLLBACK');
    } finally {
      this.conn.release();
      this.conn = null;
    }
  }
}

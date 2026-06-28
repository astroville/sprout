// Adapter over node-postgres (`pg`, async), satisfying the async DatabaseAdapter.
// This is the adapter the original ts-lib-spec deferred; it is imported only by
// callers/harnesses, never by the engine's core import path.
//
// Precision boundary (ts-lib-spec "The numeric-precision rule", format.md §6):
// node-postgres by default parses NUMERIC and BIGINT through JS `number`, which
// silently rounds DECIMAL scale and integers beyond 2^53. We override the pg
// type parsers for the precision-bearing OIDs so they arrive as STRINGS verbatim
// (e.g. "1300.00", "9007199254740993"). The engine's value-equality canonicalizes
// those strings via decimal.js, so `1300` == `1300.00` holds on Postgres exactly
// as on SQLite. The override is applied to a private type-parser instance scoped
// to this adapter's queries, so it does not mutate global pg parsing for the
// caller's other connections.

import type { Pool, PoolClient, QueryResultRow } from 'pg';
import pg from 'pg';
import type { DatabaseAdapter, QueryResult } from '../adapter.js';
import { PostgresDialect, type Dialect } from '../dialect.js';
import { isSproutNumber } from '../sprout-number.js';

// Postgres type OIDs for the precision-bearing types we must NOT route through
// JS number. Stable, documented OIDs from pg_type.
const OID_INT8 = 20; // BIGINT
const OID_NUMERIC = 1700; // NUMERIC / DECIMAL
const OID_FLOAT4 = 700;
const OID_FLOAT8 = 701;

/**
 * A query-scoped type-parser map: NUMERIC and BIGINT (and floats, for scale
 * safety) come back as their exact text. Everything else falls through to pg's
 * default parsing. Passing this as `query.types` keeps the override local to
 * this adapter — the caller's other pg usage is untouched.
 */
function makeTypeParser(): { getTypeParser: (oid: number, format?: unknown) => (raw: string) => unknown } {
  const asText = (raw: string): string => raw;
  return {
    getTypeParser(oid: number, format?: unknown): (raw: string) => unknown {
      if (oid === OID_INT8 || oid === OID_NUMERIC || oid === OID_FLOAT4 || oid === OID_FLOAT8) {
        return asText;
      }
      return pg.types.getTypeParser(oid, format as never) as (raw: string) => unknown;
    },
  };
}

type BindValue = string | number | bigint | boolean | null | Uint8Array;

/** Coerce an engine value into a pg-acceptable bind value, preserving precision. */
function toBindValue(v: unknown): BindValue {
  if (v === null || v === undefined) return null;
  // A YAML numeric scalar: bind the EXACT text so Postgres parses it at full
  // precision into the target column (NUMERIC/BIGINT), never through JS number.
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
 * Wrap a caller-owned `pg` Pool. The engine borrows it; this adapter never
 * creates or ends the pool. Transactions run on a single dedicated client
 * checked out for the apply pass so BEGIN/COMMIT/ROLLBACK and the DML in between
 * share one session.
 */
export function postgresAdapter(pool: Pool, dialect: Dialect = new PostgresDialect()): DatabaseAdapter {
  return new PostgresAdapter(pool, dialect);
}

class PostgresAdapter implements DatabaseAdapter {
  private readonly typeParser = makeTypeParser();
  private client: PoolClient | null = null;

  constructor(
    private readonly pool: Pool,
    readonly dialect: Dialect,
  ) {}

  async query(sql: string, params: readonly unknown[]): Promise<QueryResult> {
    const values = params.map(toBindValue);
    const runner = this.client ?? this.pool;
    const res = await runner.query<QueryResultRow>({
      text: sql,
      values: values as unknown[],
      types: this.typeParser as never,
    });
    return { rows: res.rows as Array<Record<string, unknown>>, rowCount: res.rowCount ?? 0 };
  }

  async begin(): Promise<void> {
    // Pin one client for the transaction so BEGIN and the following DML share a
    // session; a pool-level query could otherwise run on a different backend.
    this.client = await this.pool.connect();
    await this.client.query('BEGIN');
  }

  async commit(): Promise<void> {
    if (!this.client) return;
    try {
      await this.client.query('COMMIT');
    } finally {
      this.client.release();
      this.client = null;
    }
  }

  async rollback(): Promise<void> {
    if (!this.client) return;
    try {
      await this.client.query('ROLLBACK');
    } finally {
      this.client.release();
      this.client = null;
    }
  }
}

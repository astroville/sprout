// The driver adapter seam (ts-lib-spec "The driver adapter"). Node has no single
// DB-API standard, so this small ASYNC interface normalizes better-sqlite3 (sync),
// pg (async), and mysql2 (async) over execution model, result-row shape, and
// rowcount. The engine programs against it; one concrete adapter ships per driver.
//
// Sync vs async (ts-lib-spec "Sync vs async decision"): the engine is async so it
// can drive all three drivers. A sync driver (better-sqlite3) is trivially wrapped
// to satisfy the async interface; the reverse (driving async drivers from a sync
// engine) is impossible without blocking the event loop.

import type { Dialect } from './dialect.js';

export interface QueryResult {
  /** Column-name → value, names AS THE DRIVER RETURNS them (engine lowercases). */
  rows: Array<Record<string, unknown>>;
  /** Affected/returned row count. */
  rowCount: number;
}

export interface DatabaseAdapter {
  /**
   * Execute a query with positional params already rendered against this
   * adapter's placeholder style by the engine via dialect.placeholder().
   */
  query(sql: string, params: readonly unknown[]): Promise<QueryResult>;

  /** Begin a transaction (format.md §10). */
  begin(): Promise<void>;
  /** Commit the current transaction. */
  commit(): Promise<void>;
  /** Roll back the current transaction. */
  rollback(): Promise<void>;

  /** The dialect this adapter binds to (quoting + placeholder + DDL). */
  readonly dialect: Dialect;
}

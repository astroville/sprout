// Live Postgres conformance harness — runs the SAME 18 cases under
// ../../conformance/cases/ against a REAL local Postgres, over the pg-backed
// DatabaseAdapter and the PostgresDialect. Mirrors the Go postgres_test.go.
//
// Guarded: if the Postgres DSN is not reachable the suite SKIPS with a clear
// message. In an environment with a live Postgres it runs and MUST pass 18/18 on
// first and second apply, identical to the SQLite result.
//
// Per case: get a clean schema in the _typescript DB (DROP the case tables +
// sprout_checksum + sprout_history, then load schema.postgres.sql), apply the
// seeds via the engine with PostgresDialect over a pg Pool, diff the four
// surfaces against the SAME dialect-agnostic expected.yaml, then assert
// second-apply idempotency.
//
// Postgres precision (ts-lib-spec numeric rule, format.md §6): the postgresAdapter
// overrides pg's NUMERIC/BIGINT type parsers so DECIMAL comes back as "1300.00"
// and BIGINT identity as a string, never through lossy JS number. The shared
// comparator canonicalizes those via decimal.js. A driver-probe test pins the
// concrete scan types so a future pg change that breaks case 13 fails loudly.

import { describe, it, expect, beforeAll, afterAll } from 'vitest';
import pg from 'pg';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import yaml from 'js-yaml';
import { apply, postgresAdapter, PostgresDialect } from '../src/index.js';
import {
  caseDirs,
  corpusRoot,
  loadExpected,
  assertOutcomes,
  matchRows,
  assertChecksumRows,
  assertHistoryRows,
  snapshotRows,
  type Row,
} from './conformance-shared.js';

const { Pool } = pg;

const dialect = new PostgresDialect();
const schemaSQL = readFileSync(join(corpusRoot, 'schema.postgres.sql'), 'utf8');

function dsn(): string {
  return (
    process.env.SPROUT_PG_DSN ??
    'postgres://bwheeler@localhost:5432/sprout_conformance_typescript'
  );
}

// User (target) tables from schema.postgres.sql, plus the two engine-created
// metadata tables. Dropped before each case (children first for FK order).
const pgTargetTables = [
  'sprout_history',
  'sprout_checksum',
  '"order"',
  'membership',
  'account',
  'product',
  'category',
];

let pool: pg.Pool | null = null;
let reachable = false;

beforeAll(async () => {
  const p = new Pool({ connectionString: dsn(), max: 4 });
  try {
    const c = await p.connect();
    c.release();
    pool = p;
    reachable = true;
  } catch (e) {
    await p.end().catch(() => {});
    // eslint-disable-next-line no-console
    console.warn(`SKIP postgres conformance: cannot reach ${dsn()}: ${(e as Error).message}`);
  }
});

afterAll(async () => {
  if (pool) await pool.end();
});

describe('conformance corpus (live Postgres)', () => {
  const dirs = caseDirs();
  expect(dirs.length).toBeGreaterThan(0);

  for (const name of dirs) {
    it(name, async () => {
      if (!reachable || !pool) {
        // Skip cleanly when the server is unreachable.
        return;
      }
      await runCase(pool, join(corpusRoot, 'cases', name));
    });
  }
});

async function resetSchema(client: pg.PoolClient): Promise<void> {
  for (const tbl of pgTargetTables) {
    await client.query(`DROP TABLE IF EXISTS ${tbl} CASCADE`);
  }
  await client.query(schemaSQL);
}

async function applyPreload(
  client: pg.PoolClient,
  preload: Record<string, Row[]>,
): Promise<void> {
  for (const table of Object.keys(preload)) {
    for (const row of preload[table]!) {
      const cols = Object.keys(row).sort();
      const colSQL = cols.map((c) => dialect.quote(c.toLowerCase()));
      const phSQL = cols.map((_, i) => dialect.placeholder(i + 1));
      // DECIMAL preload values are scale-preserving strings; bind verbatim so
      // Postgres parses them into NUMERIC exactly (no float rounding).
      const args = cols.map((c) => row[c]);
      const q = `INSERT INTO ${dialect.quote(table.toLowerCase())} (${colSQL.join(', ')}) VALUES (${phSQL.join(', ')})`;
      await client.query(q, args as unknown[]);
    }
  }
}

async function readTable(client: pg.PoolClient, table: string): Promise<Row[]> {
  const r = await client.query(`SELECT * FROM ${dialect.quote(table.toLowerCase())}`);
  return r.rows as Row[];
}

async function runCase(p: pg.Pool, caseDir: string): Promise<void> {
  const expected = loadExpected(caseDir);

  const setup = await p.connect();
  try {
    await resetSchema(setup);
    const preload = expected['preload'] as Record<string, Row[]> | undefined;
    if (preload) await applyPreload(setup, preload);
  } finally {
    setup.release();
  }

  const adapter = postgresAdapter(p, dialect);

  // First apply.
  const first = await apply(adapter, { basePath: caseDir, dialect });

  // Diff the four surfaces against the SAME expected.yaml.
  assertOutcomes(first, (expected['outcomes'] as Row[]) ?? []);

  const reader = await p.connect();
  try {
    const expectedTables = (expected['tables'] as Record<string, Row[]>) ?? {};
    for (const table of Object.keys(expectedTables)) {
      const dbRows = await readTable(reader, table);
      matchRows(`table=${table}`, expectedTables[table]!, dbRows);
    }
    await assertSproutTablesExist(reader);
    const checksumRows = await readMeta(reader, 'SELECT file_name, checksum FROM sprout_checksum');
    assertChecksumRows(checksumRows, (expected['checksum'] as Row[]) ?? []);
    const historyRows = await readMeta(
      reader,
      'SELECT file_name, table_name, record_key, action FROM sprout_history',
    );
    assertHistoryRows(historyRows, (expected['history'] as Row[]) ?? []);

    // Snapshot post-first-apply state for the idempotency assertion.
    const tablesAfter = await snapshotTables(reader, expectedTables);
    const checksumAfter = snapshotRows(checksumRows, ['file_name', 'checksum']);
    const historyAfter = snapshotRows(historyRows, [
      'file_name',
      'table_name',
      'record_key',
      'action',
    ]);

    // Second apply (idempotency).
    const mode = (expected['second_apply'] as string) ?? 'checksum';
    await secondApply(adapter, caseDir, mode);

    expect(await snapshotTables(reader, expectedTables)).toEqual(tablesAfter);
    const checksum2 = await readMeta(reader, 'SELECT file_name, checksum FROM sprout_checksum');
    const history2 = await readMeta(
      reader,
      'SELECT file_name, table_name, record_key, action FROM sprout_history',
    );
    expect(snapshotRows(checksum2, ['file_name', 'checksum'])).toEqual(checksumAfter);
    expect(
      snapshotRows(history2, ['file_name', 'table_name', 'record_key', 'action']),
    ).toEqual(historyAfter);
  } finally {
    reader.release();
  }
}

async function secondApply(
  adapter: ReturnType<typeof postgresAdapter>,
  caseDir: string,
  mode: string,
): Promise<void> {
  if (mode === 'entries') {
    const res = await apply(adapter, { basePath: caseDir, dialect, force: true });
    for (const fr of res.files) {
      for (const e of fr.results) {
        expect(e.outcome, `entry ${e.table} ${JSON.stringify(e.key)} must be SKIPPED`).toBe(
          'SKIPPED',
        );
      }
    }
    return;
  }
  const res = await apply(adapter, { basePath: caseDir, dialect });
  for (const fr of res.files) {
    if (!fr.skipped && fr.success) {
      throw new Error(
        `second apply (checksum): file ${fr.name} re-ran and succeeded; expected checksum-skip`,
      );
    }
  }
}

async function readMeta(client: pg.PoolClient, q: string): Promise<Row[]> {
  const r = await client.query(q);
  return (r.rows as Row[]).map((row) => {
    const out: Row = {};
    for (const k of Object.keys(row)) out[k.toLowerCase()] = row[k];
    return out;
  });
}

async function assertSproutTablesExist(client: pg.PoolClient): Promise<void> {
  for (const tbl of ['sprout_checksum', 'sprout_history']) {
    await expect(client.query(`SELECT 1 FROM ${tbl}`)).resolves.toBeDefined();
  }
}

async function snapshotTables(
  client: pg.PoolClient,
  expectedTables: Record<string, Row[]>,
): Promise<Record<string, string[]>> {
  const snap: Record<string, string[]> = {};
  for (const table of Object.keys(expectedTables)) {
    const rows = await readTable(client, table);
    snap[table] = snapshotRows(rows);
  }
  return snap;
}

// Driver-probe: pin the concrete pg scan types for NUMERIC and BIGINT so a future
// pg change that breaks case 13 / the $auto id path fails loudly.
describe('postgres driver precision probe', () => {
  it('NUMERIC and BIGINT scan as precision-safe strings', async () => {
    if (!reachable || !pool) return;
    const adapter = postgresAdapter(pool, dialect);
    const num = await adapter.query("SELECT CAST('1300.00' AS DECIMAL(10,2)) AS v", []);
    const numVal = num.rows[0]!['v'];
    expect(typeof numVal, `NUMERIC should scan as string, got ${typeof numVal}`).toBe('string');
    expect(numVal).toBe('1300.00');

    const big = await adapter.query("SELECT CAST(9007199254740993 AS BIGINT) AS v", []);
    const bigVal = big.rows[0]!['v'];
    expect(typeof bigVal, `BIGINT should scan as string, got ${typeof bigVal}`).toBe('string');
    expect(bigVal).toBe('9007199254740993');
  });
});

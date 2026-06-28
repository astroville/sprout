// Live MySQL conformance harness — runs the SAME 18 cases under
// ../../conformance/cases/ against a REAL local MySQL, over the mysql2-backed
// DatabaseAdapter and the MySqlDialect. Mirrors the Go mysql_test.go.
//
// Guarded: if the MySQL DSN is not reachable the suite SKIPS with a clear
// message. In an environment with a live MySQL it runs and MUST pass 18/18 on
// first and second apply, identical to the SQLite/Postgres result.
//
// Per case: get a clean schema in the _typescript DB (disable FK checks, DROP the
// case tables + sprout_checksum + sprout_history, re-enable, then load
// schema.mysql.sql statement-by-statement), apply the seeds via the engine with
// MySqlDialect over a mysql2 pool, diff the four surfaces against the SAME
// dialect-agnostic expected.yaml, then assert second-apply idempotency.
//
// MySQL precision (ts-lib-spec numeric rule, format.md §6): the pool is created
// with MYSQL_PRECISION_OPTIONS (decimalNumbers:false, bigNumberStrings:true) so
// DECIMAL comes back as "1300.00" and BIGINT as a string, never through lossy JS
// number. The shared comparator canonicalizes those via decimal.js. A driver-probe
// test pins the concrete scan types so a future driver change fails loudly.

import { describe, it, expect, beforeAll, afterAll } from 'vitest';
import mysql from 'mysql2/promise';
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { apply, mysqlAdapter, MySqlDialect, MYSQL_PRECISION_OPTIONS } from '../src/index.js';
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

const dialect = new MySqlDialect();
const schemaSQL = readFileSync(join(corpusRoot, 'schema.mysql.sql'), 'utf8');

interface MysqlConn {
  host: string;
  port: number;
  user: string;
  password: string | undefined;
  database: string;
}

function parseDSN(): MysqlConn {
  const raw = process.env.SPROUT_MYSQL_DSN;
  if (!raw) {
    return {
      host: '127.0.0.1',
      port: 3306,
      user: 'root',
      password: undefined,
      database: 'sprout_conformance_typescript',
    };
  }
  // Accept a URL form mysql://user:pass@host:port/db.
  const u = new URL(raw);
  return {
    host: u.hostname || '127.0.0.1',
    port: u.port ? Number(u.port) : 3306,
    user: decodeURIComponent(u.username) || 'root',
    password: u.password ? decodeURIComponent(u.password) : undefined,
    database: u.pathname.replace(/^\//, '') || 'sprout_conformance_typescript',
  };
}

// User (target) tables from schema.mysql.sql, plus the two engine-created
// metadata tables. Dropped before each case (children first; FK checks off).
const mysqlTargetTables = [
  'sprout_history',
  'sprout_checksum',
  '`order`',
  'membership',
  'account',
  'product',
  'category',
];

let pool: mysql.Pool | null = null;
let reachable = false;

beforeAll(async () => {
  const conn = parseDSN();
  const p = mysql.createPool({
    host: conn.host,
    port: conn.port,
    user: conn.user,
    password: conn.password,
    database: conn.database,
    connectionLimit: 4,
    ...MYSQL_PRECISION_OPTIONS,
  });
  try {
    const c = await p.getConnection();
    c.release();
    pool = p;
    reachable = true;
  } catch (e) {
    await p.end().catch(() => {});
    // eslint-disable-next-line no-console
    console.warn(`SKIP mysql conformance: cannot reach ${conn.host}:${conn.port}: ${(e as Error).message}`);
  }
});

afterAll(async () => {
  if (pool) await pool.end();
});

describe('conformance corpus (live MySQL)', () => {
  const dirs = caseDirs();
  expect(dirs.length).toBeGreaterThan(0);

  for (const name of dirs) {
    it(name, async () => {
      if (!reachable || !pool) return;
      await runCase(pool, join(corpusRoot, 'cases', name));
    });
  }
});

// Split the schema file into statements (no multiStatements on the pool). Strip
// `--` line comments FIRST, then split on `;` — the header comment block contains
// a literal `;` in prose ("...install is broken; live conformance..."), so a naive
// split-then-strip breaks mid-comment.
function schemaStatements(): string[] {
  const stripped = schemaSQL
    .split('\n')
    .filter((line) => !line.trim().startsWith('--'))
    .join('\n');
  return stripped
    .split(';')
    .map((s) => s.trim())
    .filter((s) => s.length > 0);
}

async function resetSchema(conn: mysql.PoolConnection): Promise<void> {
  await conn.query('SET FOREIGN_KEY_CHECKS=0');
  for (const tbl of mysqlTargetTables) {
    await conn.query(`DROP TABLE IF EXISTS ${tbl}`);
  }
  await conn.query('SET FOREIGN_KEY_CHECKS=1');
  for (const stmt of schemaStatements()) {
    await conn.query(stmt);
  }
}

async function applyPreload(
  conn: mysql.PoolConnection,
  preload: Record<string, Row[]>,
): Promise<void> {
  for (const table of Object.keys(preload)) {
    for (const row of preload[table]!) {
      const cols = Object.keys(row).sort();
      const colSQL = cols.map((c) => dialect.quote(c.toLowerCase()));
      const phSQL = cols.map((_, i) => dialect.placeholder(i + 1));
      // DECIMAL preload values are scale-preserving strings; bind verbatim so
      // MySQL parses them into exact DECIMAL (no float rounding).
      const args = cols.map((c) => row[c]);
      const q = `INSERT INTO ${dialect.quote(table.toLowerCase())} (${colSQL.join(', ')}) VALUES (${phSQL.join(', ')})`;
      await conn.query(q, args as unknown[]);
    }
  }
}

async function readTable(conn: mysql.PoolConnection, table: string): Promise<Row[]> {
  const [rows] = await conn.query(`SELECT * FROM ${dialect.quote(table.toLowerCase())}`);
  return rows as Row[];
}

async function readMeta(conn: mysql.PoolConnection, q: string): Promise<Row[]> {
  const [rows] = await conn.query(q);
  return (rows as Row[]).map((row) => {
    const out: Row = {};
    for (const k of Object.keys(row)) out[k.toLowerCase()] = row[k];
    return out;
  });
}

async function runCase(p: mysql.Pool, caseDir: string): Promise<void> {
  const expected = loadExpected(caseDir);

  const setup = await p.getConnection();
  try {
    await resetSchema(setup);
    const preload = expected['preload'] as Record<string, Row[]> | undefined;
    if (preload) await applyPreload(setup, preload);
  } finally {
    setup.release();
  }

  const adapter = mysqlAdapter(p, dialect);

  // First apply.
  const first = await apply(adapter, { basePath: caseDir, dialect });
  assertOutcomes(first, (expected['outcomes'] as Row[]) ?? []);

  const reader = await p.getConnection();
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

    const tablesAfter = await snapshotTables(reader, expectedTables);
    const checksumAfter = snapshotRows(checksumRows, ['file_name', 'checksum']);
    const historyAfter = snapshotRows(historyRows, [
      'file_name',
      'table_name',
      'record_key',
      'action',
    ]);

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
  adapter: ReturnType<typeof mysqlAdapter>,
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

async function assertSproutTablesExist(conn: mysql.PoolConnection): Promise<void> {
  for (const tbl of ['sprout_checksum', 'sprout_history']) {
    await expect(conn.query(`SELECT 1 FROM ${tbl}`)).resolves.toBeDefined();
  }
}

async function snapshotTables(
  conn: mysql.PoolConnection,
  expectedTables: Record<string, Row[]>,
): Promise<Record<string, string[]>> {
  const snap: Record<string, string[]> = {};
  for (const table of Object.keys(expectedTables)) {
    const rows = await readTable(conn, table);
    snap[table] = snapshotRows(rows);
  }
  return snap;
}

// Driver-probe: pin the concrete mysql2 scan types for DECIMAL and BIGINT.
describe('mysql driver precision probe', () => {
  it('DECIMAL and BIGINT scan as precision-safe strings', async () => {
    if (!reachable || !pool) return;
    const adapter = mysqlAdapter(pool, dialect);
    const num = await adapter.query("SELECT CAST('1300.00' AS DECIMAL(10,2)) AS v", []);
    const numVal = num.rows[0]!['v'];
    expect(typeof numVal, `DECIMAL should scan as string, got ${typeof numVal}`).toBe('string');
    expect(numVal).toBe('1300.00');

    const big = await adapter.query('SELECT CAST(9007199254740993 AS UNSIGNED) AS v', []);
    const bigVal = big.rows[0]!['v'];
    expect(typeof bigVal, `BIGINT should scan as string, got ${typeof bigVal}`).toBe('string');
    expect(bigVal).toBe('9007199254740993');
  });
});

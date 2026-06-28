// Node conformance harness implementing the /conformance/RUNNER.md contract
// against in-memory better-sqlite3. Each case under ../../conformance/cases/ runs
// as its own test: fresh in-memory DB, exec schema.sql, optional preload, apply
// the seeds via the SQLite dialect, diff the four surfaces vs expected.yaml, then
// re-apply asserting second-apply idempotency per the case's mode.
//
// Running on better-sqlite3 (sync) deliberately exercises the "sync driver wrapped
// in the async adapter" path, so passing the corpus also validates the async-wrap.

import { describe, it, expect } from 'vitest';
import Database from 'better-sqlite3';
import { readdirSync, readFileSync, statSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import yaml from 'js-yaml';
import { apply, sqliteAdapter, SqliteDialect, toCanonicalDecimal } from '../src/index.js';
import type { ApplyResult } from '../src/index.js';

const here = resolve(fileURLToPath(import.meta.url), '..');
const corpusRoot = resolve(here, '../../conformance');
const casesRoot = join(corpusRoot, 'cases');
const schemaSQL = readFileSync(join(corpusRoot, 'schema.sql'), 'utf8');

const dialect = new SqliteDialect();

function caseDirs(): string[] {
  return readdirSync(casesRoot)
    .filter((n) => statSync(join(casesRoot, n)).isDirectory())
    .sort();
}

type Row = Record<string, unknown>;

describe('conformance corpus', () => {
  const dirs = caseDirs();
  expect(dirs.length).toBeGreaterThan(0);

  for (const name of dirs) {
    it(name, async () => {
      await runCase(join(casesRoot, name));
    });
  }
});

async function runCase(caseDir: string): Promise<void> {
  const expected = yaml.load(readFileSync(join(caseDir, 'expected.yaml'), 'utf8')) as Record<
    string,
    unknown
  >;

  const db = new Database(':memory:');
  try {
    execSchema(db);

    const preload = expected['preload'] as Record<string, Row[]> | undefined;
    if (preload) applyPreload(db, preload);

    const adapter = sqliteAdapter(db, dialect);

    // 3.3 First apply.
    const first = await apply(adapter, { basePath: caseDir, dialect });

    // 3.4 Diff the four surfaces.
    assertOutcomes(first, (expected['outcomes'] as Row[]) ?? []);
    assertTables(db, (expected['tables'] as Record<string, Row[]>) ?? {});
    assertSproutTablesExist(db);
    assertChecksum(db, (expected['checksum'] as Row[]) ?? []);
    assertHistory(db, (expected['history'] as Row[]) ?? []);

    // Snapshot post-first-apply state for the idempotency assertion.
    const tablesAfter = snapshotTables(db, expected['tables'] as Record<string, Row[]>);
    const checksumAfter = snapshotMeta(db, 'sprout_checksum');
    const historyAfter = snapshotMeta(db, 'sprout_history');

    // 3.5 Second apply.
    const mode = (expected['second_apply'] as string) ?? 'checksum';
    await secondApply(adapter, caseDir, mode);

    // 3.5 No state change.
    expect(snapshotTables(db, expected['tables'] as Record<string, Row[]>)).toEqual(tablesAfter);
    expect(snapshotMeta(db, 'sprout_checksum')).toEqual(checksumAfter);
    expect(snapshotMeta(db, 'sprout_history')).toEqual(historyAfter);
  } finally {
    db.close();
  }
}

async function secondApply(
  adapter: ReturnType<typeof sqliteAdapter>,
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

// ---- Surface 1: outcomes ----

function assertOutcomes(result: ApplyResult, expected: Row[]): void {
  const actual: Row[] = [];
  for (const fr of result.files) {
    for (const e of fr.results) {
      actual.push({
        file: fr.name,
        table: e.table,
        key: lowercaseKeys(e.key),
        outcome: e.outcome,
      });
    }
  }
  const exp = expected.map((e) => ({
    file: str(e['file']),
    table: str(e['table']),
    key: lowercaseKeys((e['key'] as Row) ?? {}),
    outcome: str(e['outcome']),
  }));
  expect(actual.length, 'surface=outcomes: count').toBe(exp.length);
  for (let i = 0; i < exp.length; i++) {
    expect(actual[i], `surface=outcomes: entry ${i}`).toEqual(exp[i]);
  }
}

function lowercaseKeys(m: Row): Record<string, string> {
  const out: Record<string, string> = {};
  for (const k of Object.keys(m)) out[k.toLowerCase()] = str(m[k]);
  return out;
}

// ---- Surface 2: tables ----

function assertTables(db: Database.Database, expectedTables: Record<string, Row[]>): void {
  for (const table of Object.keys(expectedTables)) {
    const expectedRows = expectedTables[table]!;
    const dbRows = readTable(db, table);
    matchRows(`table=${table}`, expectedRows, dbRows);
  }
}

function matchRows(surface: string, expectedRows: Row[], dbRows: Row[]): void {
  expect(dbRows.length, `${surface}: row count`).toBe(expectedRows.length);
  const sortCols = concreteCols(expectedRows);
  const exp = sortRowsByCols(expectedRows, sortCols);
  const act = sortRowsByCols(dbRows, sortCols);

  for (let i = 0; i < exp.length; i++) {
    for (const col of Object.keys(exp[i]!)) {
      const expVal = exp[i]![col];
      const actVal = lookupCol(act[i]!, col);
      expect(
        valueMatches(expVal, actVal, col, act),
        `${surface}: row ${i} column "${col}": expected ${str(expVal)}, got ${str(actVal)}`,
      ).toBe(true);
    }
  }
}

function concreteCols(rows: Row[]): string[] {
  const seen = new Set<string>();
  for (const r of rows) {
    for (const k of Object.keys(r)) {
      if (!isSentinel(r[k])) seen.add(k);
    }
  }
  return [...seen].sort();
}

function sortRowsByCols(rows: Row[], cols: string[]): Row[] {
  return [...rows].sort((a, b) => {
    for (const c of cols) {
      const si = sortString(lookupCol(a, c));
      const sj = sortString(lookupCol(b, c));
      if (si !== sj) return si < sj ? -1 : 1;
    }
    return 0;
  });
}

function sortString(v: unknown): string {
  if (v === null || v === undefined) return ' ';
  if (isSentinel(v)) return '￿';
  const dec = toCanonicalDecimal(v);
  if (dec !== null) return dec;
  return str(v);
}

// ---- Surface 3: checksum ----

function assertChecksum(db: Database.Database, expected: Row[]): void {
  const rows = readMeta(db, 'SELECT file_name, checksum FROM sprout_checksum');
  const byName = new Map<string, string>();
  for (const r of rows) byName.set(str(r['file_name']), str(r['checksum']));
  for (const e of expected) {
    const fileName = str(e['file_name']);
    const want = str(e['checksum']);
    if (want === '$absent') {
      expect(byName.has(fileName), `checksum: expected $absent for ${fileName}`).toBe(false);
    } else if (want === '$present') {
      const got = byName.get(fileName);
      expect(got, `checksum: expected $present for ${fileName}`).toBeDefined();
      expect(isLowerHex32(got!), `checksum: ${fileName} not 32-char lowercase hex: ${got}`).toBe(
        true,
      );
    } else {
      expect(byName.get(fileName)).toBe(want);
    }
  }
}

function isLowerHex32(s: string): boolean {
  return /^[0-9a-f]{32}$/.test(s);
}

// ---- Surface 4: history ----

function assertHistory(db: Database.Database, expected: Row[]): void {
  const dbRows = readMeta(db, 'SELECT file_name, table_name, record_key, action FROM sprout_history');
  const exp = normHistory(expected);
  const act = normHistory(dbRows);
  exp.sort(histCompare);
  act.sort(histCompare);
  expect(act.length, 'surface=history: count').toBe(exp.length);
  for (let i = 0; i < exp.length; i++) {
    expect(act[i], `surface=history: row ${i}`).toEqual(exp[i]);
  }
}

interface HistKey {
  file: string;
  table: string;
  record: string;
  action: string;
}

function normHistory(rows: Row[]): HistKey[] {
  return rows.map((r) => ({
    file: str(r['file_name']),
    table: str(r['table_name']),
    record: str(r['record_key']),
    action: str(r['action']),
  }));
}

function histCompare(a: HistKey, b: HistKey): number {
  if (a.file !== b.file) return a.file < b.file ? -1 : 1;
  if (a.table !== b.table) return a.table < b.table ? -1 : 1;
  if (a.record !== b.record) return a.record < b.record ? -1 : 1;
  if (a.action !== b.action) return a.action < b.action ? -1 : 1;
  return 0;
}

// ---- Value comparison (§4.2) ----

function valueMatches(expected: unknown, actual: unknown, col: string, actRows: Row[]): boolean {
  if (expected === '$auto') {
    return actual !== null && actual !== undefined && autoColumnDistinct(col, actRows);
  }
  if (expected === null || expected === undefined) {
    return actual === null || actual === undefined;
  }
  if (actual === null || actual === undefined) return false;
  const expNum = toCanonicalDecimal(expected);
  const actNum = toCanonicalDecimal(actual);
  if (expNum !== null && actNum !== null) return expNum === actNum;
  return str(expected) === str(actual);
}

function autoColumnDistinct(col: string, actRows: Row[]): boolean {
  const seen = new Set<string>();
  for (const r of actRows) {
    const v = lookupCol(r, col);
    if (v === null || v === undefined) return false;
    const k = str(v);
    if (seen.has(k)) return false;
    seen.add(k);
  }
  return true;
}

// ---- Preload (§3.2) ----

function applyPreload(db: Database.Database, preload: Record<string, Row[]>): void {
  for (const table of Object.keys(preload)) {
    for (const row of preload[table]!) {
      const cols = Object.keys(row).sort();
      const colSQL = cols.map((c) => dialect.quote(c.toLowerCase()));
      const phSQL = cols.map(() => '?');
      const args = cols.map((c) => {
        const v = row[c];
        // Decimal preload values are quoted scale-preserving strings; bind as a
        // real number so SQLite's NUMERIC affinity stores a number, not text
        // (RUNNER.md §3.2 — never decided by storage accident).
        if (typeof v === 'string' && looksNumeric(v)) {
          return Number(v);
        }
        return v;
      });
      const q = `INSERT INTO ${dialect.quote(table.toLowerCase())} (${colSQL.join(', ')}) VALUES (${phSQL.join(', ')})`;
      db.prepare(q).run(...(args as unknown[]));
    }
  }
}

function looksNumeric(s: string): boolean {
  const t = s.trim();
  if (t === '') return false;
  return /^[-+]?(\d+\.?\d*|\.\d+)([eE][-+]?\d+)?$/.test(t);
}

// ---- DB reads ----

function execSchema(db: Database.Database): void {
  db.exec(schemaSQL);
}

function readTable(db: Database.Database, table: string): Row[] {
  const q = `SELECT * FROM ${dialect.quote(table.toLowerCase())}`;
  return normalizeRows(db.prepare(q).all() as Row[]);
}

function readMeta(db: Database.Database, q: string): Row[] {
  return normalizeRows(db.prepare(q).all() as Row[]).map((r) => {
    const out: Row = {};
    for (const k of Object.keys(r)) out[k.toLowerCase()] = r[k];
    return out;
  });
}

function normalizeRows(rows: Row[]): Row[] {
  return rows.map((r) => {
    const out: Row = {};
    for (const k of Object.keys(r)) {
      const v = r[k];
      out[k] = v instanceof Uint8Array ? Buffer.from(v).toString('utf8') : v;
    }
    return out;
  });
}

function assertSproutTablesExist(db: Database.Database): void {
  for (const tbl of ['sprout_checksum', 'sprout_history']) {
    expect(() => db.prepare(`SELECT 1 FROM ${tbl}`).all(), `metadata table ${tbl} missing`).not.toThrow();
  }
}

// ---- Idempotency snapshots ----

function snapshotTables(
  db: Database.Database,
  expectedTables: Record<string, Row[]>,
): Record<string, string[]> {
  const snap: Record<string, string[]> = {};
  for (const table of Object.keys(expectedTables)) {
    const rows: string[] = [];
    for (const r of readTable(db, table)) {
      const keys = Object.keys(r).sort();
      rows.push(keys.map((k) => `${k.toLowerCase()}=${normalizeSnapshotValue(r[k])}`).join('|'));
    }
    rows.sort();
    snap[table] = rows;
  }
  return snap;
}

function snapshotMeta(db: Database.Database, table: string): string[] {
  const cols = table === 'sprout_history' ? 'table_name, record_key, action' : 'checksum';
  const q = `SELECT file_name, ${cols} FROM ${table}`;
  const rows: string[] = [];
  for (const r of readMeta(db, q)) {
    const keys = Object.keys(r).sort();
    rows.push(keys.map((k) => `${k}=${normalizeSnapshotValue(r[k])}`).join('|'));
  }
  rows.sort();
  return rows;
}

function normalizeSnapshotValue(v: unknown): string {
  if (v === null || v === undefined) return ' NULL';
  const dec = toCanonicalDecimal(v);
  if (dec !== null) return dec;
  return str(v);
}

// ---- helpers ----

function lookupCol(row: Row, col: string): unknown {
  if (col in row) return row[col];
  for (const k of Object.keys(row)) {
    if (k.toLowerCase() === col.toLowerCase()) return row[k];
  }
  return null;
}

function isSentinel(v: unknown): boolean {
  return typeof v === 'string' && (v === '$auto' || v === '$present' || v === '$absent');
}

function str(v: unknown): string {
  if (v === null || v === undefined) return '';
  if (v instanceof Uint8Array) return Buffer.from(v).toString('utf8');
  return String(v);
}

// Shared conformance comparator for the live PG/MySQL harnesses. Mirrors the
// SQLite harness's surface diffing (conformance.test.ts) but operates on plain
// Row[] read through the async adapter, so it is driver-agnostic. Value
// comparison reuses the engine's decimal.js canonicalization (toCanonicalDecimal),
// exactly as the SQLite harness does, so `1300` == `1300.00` across servers.

import { expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { readdirSync, statSync } from 'node:fs';
import yaml from 'js-yaml';
import { toCanonicalDecimal } from '../src/index.js';
import type { ApplyResult } from '../src/index.js';

export type Row = Record<string, unknown>;

const here = resolve(fileURLToPath(import.meta.url), '..');
export const corpusRoot = resolve(here, '../../conformance');
const casesRoot = join(corpusRoot, 'cases');

export function caseDirs(): string[] {
  return readdirSync(casesRoot)
    .filter((n) => statSync(join(casesRoot, n)).isDirectory())
    .sort();
}

export function loadExpected(caseDir: string): Record<string, unknown> {
  return yaml.load(readFileSync(join(caseDir, 'expected.yaml'), 'utf8')) as Record<string, unknown>;
}

// ---- Surface 1: outcomes ----

export function assertOutcomes(result: ApplyResult, expected: Row[]): void {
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

export function matchRows(surface: string, expectedRows: Row[], dbRows: Row[]): void {
  const normalized = dbRows.map(normalizeRow);
  expect(normalized.length, `${surface}: row count`).toBe(expectedRows.length);
  const sortCols = concreteCols(expectedRows);
  const exp = sortRowsByCols(expectedRows, sortCols);
  const act = sortRowsByCols(normalized, sortCols);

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

export function assertChecksumRows(rows: Row[], expected: Row[]): void {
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

interface HistKey {
  file: string;
  table: string;
  record: string;
  action: string;
}

export function assertHistoryRows(rows: Row[], expected: Row[]): void {
  const exp = normHistory(expected);
  const act = normHistory(rows);
  exp.sort(histCompare);
  act.sort(histCompare);
  expect(act.length, 'surface=history: count').toBe(exp.length);
  for (let i = 0; i < exp.length; i++) {
    expect(act[i], `surface=history: row ${i}`).toEqual(exp[i]);
  }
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

// ---- Idempotency snapshots ----

/**
 * Snapshot a set of rows into stable, sorted `col=value` strings for the
 * second-apply no-change assertion. When `cols` is given only those columns are
 * snapshotted (used for the metadata tables); otherwise every column is.
 */
export function snapshotRows(rows: Row[], cols?: string[]): string[] {
  const out: string[] = [];
  for (const r of rows) {
    const row = normalizeRow(r);
    const keys = (cols ?? Object.keys(row)).slice().sort();
    out.push(keys.map((k) => `${k.toLowerCase()}=${normalizeSnapshotValue(lookupCol(row, k))}`).join('|'));
  }
  out.sort();
  return out;
}

function normalizeSnapshotValue(v: unknown): string {
  if (v === null || v === undefined) return ' NULL';
  const dec = toCanonicalDecimal(v);
  if (dec !== null) return dec;
  return str(v);
}

// ---- helpers ----

/** Normalize a driver row: Buffers/Uint8Arrays → utf8 string, keys preserved. */
function normalizeRow(r: Row): Row {
  const out: Row = {};
  for (const k of Object.keys(r)) {
    const v = r[k];
    out[k] = v instanceof Uint8Array ? Buffer.from(v).toString('utf8') : v;
  }
  return out;
}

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

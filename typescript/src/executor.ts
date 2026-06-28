// The portable apply engine: the three action state machines, FK resolution,
// case-folding, change detection, payload construction (INSERT full / UPDATE
// changed-only), and history writing. All dialect-specific SQL is routed through
// the Dialect seam; no placeholder or quote char is spelled here. Mirrors
// format.md §5–§11 and the Go reference executor.go.

import type { DatabaseAdapter } from './adapter.js';
import type { Dialect } from './dialect.js';
import type { SeedEntry, SeedFile } from './loader.js';
import type { EntryResult, Outcome } from './types.js';
import { OrderedMap } from './ordered-map.js';
import { valueEqual } from './value-equality.js';
import { recordKeyJSON } from './record-key.js';
import {
  EntryFailure,
  FkNotFoundError,
  MissingKeyFieldError,
  NonScalarCriterionError,
} from './errors.js';

export class Executor {
  constructor(
    private readonly dialect: Dialect,
    private readonly recordHistory: boolean,
  ) {}

  /** Idempotent metadata DDL (format.md §11). */
  async ensureMetadata(db: DatabaseAdapter): Promise<void> {
    for (const ddl of this.dialect.metadataDdl()) {
      await db.query(ddl, []);
    }
  }

  /**
   * Run a file's entries in document order, writing history for non-SKIPPED
   * outcomes. Returns the per-entry results and whether the file succeeded
   * (false on the first FAILED entry, at which point processing stops). Does NOT
   * manage the transaction boundary — the caller commits/rolls back around this.
   */
  async executeEntries(
    db: DatabaseAdapter,
    sf: SeedFile,
  ): Promise<{ results: EntryResult[]; ok: boolean }> {
    const results: EntryResult[] = [];
    for (const entry of sf.entries) {
      const res = await this.executeEntry(db, entry);
      results.push(res);
      if (res.outcome === 'FAILED') {
        return { results, ok: false };
      }
      if (this.recordHistory && res.outcome !== 'SKIPPED') {
        await this.writeHistory(db, sf.name, entry, res);
      }
    }
    return { results, ok: true };
  }

  private async executeEntry(db: DatabaseAdapter, entry: SeedEntry): Promise<EntryResult> {
    switch (entry.action) {
      case 'upsert':
        return this.executeUpsert(db, entry);
      case 'create':
        return this.executeCreate(db, entry);
      case 'delete':
        return this.executeDelete(db, entry);
    }
  }

  private async executeUpsert(db: DatabaseAdapter, entry: SeedEntry): Promise<EntryResult> {
    let identity: OrderedMap;
    try {
      identity = this.lookupValues(entry);
    } catch (e) {
      return this.failed(entry, e as Error);
    }
    try {
      const resolved = await this.resolveReferences(db, entry.data);
      const existing = await this.findRecord(db, entry.table, identity);
      if (existing !== null) {
        const changes = detectChanges(existing, resolved);
        if (changes.isEmpty) return this.outcome(entry, identity, 'SKIPPED');
        await this.updateRecord(db, entry.table, identity, changes);
        return this.outcome(entry, identity, 'UPDATED');
      }
      await this.insertRecord(db, entry.table, resolved);
      return this.outcome(entry, identity, 'INSERTED');
    } catch (e) {
      return this.failedWithKey(entry, identity, e as Error);
    }
  }

  private async executeCreate(db: DatabaseAdapter, entry: SeedEntry): Promise<EntryResult> {
    let identity: OrderedMap;
    try {
      identity = this.lookupValues(entry);
    } catch (e) {
      return this.failed(entry, e as Error);
    }
    try {
      // CREATE checks existence BEFORE resolving FK directives (format.md §5.2).
      const existing = await this.findRecord(db, entry.table, identity);
      if (existing !== null) return this.outcome(entry, identity, 'SKIPPED');
      const resolved = await this.resolveReferences(db, entry.data);
      await this.insertRecord(db, entry.table, resolved);
      return this.outcome(entry, identity, 'INSERTED');
    } catch (e) {
      return this.failedWithKey(entry, identity, e as Error);
    }
  }

  private async executeDelete(db: DatabaseAdapter, entry: SeedEntry): Promise<EntryResult> {
    // DELETE identity is the match map; key is ignored (format.md §5.2).
    const identity = lowercaseOrdered(entry.match);
    if (identity.isEmpty) {
      // Empty/absent match -> SKIPPED; never delete all rows (format.md §5.2).
      return this.outcome(entry, identity, 'SKIPPED');
    }
    try {
      const existing = await this.findRecord(db, entry.table, identity);
      if (existing === null) return this.outcome(entry, identity, 'SKIPPED');
      await this.deleteRecord(db, entry.table, identity);
      return this.outcome(entry, identity, 'DELETED');
    } catch (e) {
      return this.failedWithKey(entry, identity, e as Error);
    }
  }

  /**
   * Build the identity (key→value) map for an upsert/create entry, reading key
   * fields from data with names case-folded to lowercase (format.md §7). A
   * missing key field is an entry-level hard failure (§4.1.2).
   */
  private lookupValues(entry: SeedEntry): OrderedMap {
    const identity = new OrderedMap();
    for (const k of entry.keyFields) {
      if (!entry.data.has(k)) {
        throw new MissingKeyFieldError(entry.table, k);
      }
      identity.put(k.toLowerCase(), entry.data.get(k));
    }
    return identity;
  }

  /**
   * FK resolution (format.md §8) plus key case-folding (§7). A field whose value
   * is a plain object is an FK directive: look up the referenced row's id and
   * emit <field>_id; otherwise pass the value through with its key lowercased.
   */
  private async resolveReferences(db: DatabaseAdapter, data: OrderedMap): Promise<OrderedMap> {
    const resolved = new OrderedMap();
    for (const field of data.keys) {
      const value = data.get(field);
      if (isFkDirective(value)) {
        const id = await this.resolveFK(db, field, value as Record<string, unknown>);
        resolved.put((field + '_id').toLowerCase(), id);
      } else {
        resolved.put(field.toLowerCase(), value);
      }
    }
    return resolved;
  }

  private async resolveFK(
    db: DatabaseAdapter,
    field: string,
    criteria: Record<string, unknown>,
  ): Promise<unknown> {
    const crit = new OrderedMap();
    for (const k of Object.keys(criteria)) {
      const v = criteria[k];
      if (isFkDirective(v) || Array.isArray(v)) {
        throw new NonScalarCriterionError(field, k);
      }
      crit.put(k.toLowerCase(), v);
    }
    const row = await this.findColumn(db, field, crit, 'id');
    if (!row.found) {
      throw new FkNotFoundError(field, criteria);
    }
    return row.value;
  }

  /** SELECT * matching the identity WHERE, with lowercased column names, or null. */
  private async findRecord(
    db: DatabaseAdapter,
    table: string,
    where: OrderedMap,
  ): Promise<OrderedMap | null> {
    const { sql, args } = this.selectSQL(table, '*', where);
    const result = await db.query(sql, args);
    if (result.rows.length === 0) return null;
    const row = result.rows[0]!;
    const out = new OrderedMap();
    for (const col of Object.keys(row)) {
      out.put(col.toLowerCase(), row[col]);
    }
    return out;
  }

  private async findColumn(
    db: DatabaseAdapter,
    table: string,
    where: OrderedMap,
    column: string,
  ): Promise<{ found: boolean; value: unknown }> {
    const { sql, args } = this.selectSQL(table, this.dialect.quote(column.toLowerCase()), where);
    const result = await db.query(sql, args);
    if (result.rows.length === 0) return { found: false, value: undefined };
    const row = result.rows[0]!;
    // The selected column may come back under its original case; take the first value.
    const keys = Object.keys(row);
    return { found: true, value: keys.length > 0 ? row[keys[0]!] : undefined };
  }

  private selectSQL(
    table: string,
    cols: string,
    where: OrderedMap,
  ): { sql: string; args: unknown[] } {
    let sql = `SELECT ${cols} FROM ${this.dialect.quote(table.toLowerCase())}`;
    const args: unknown[] = [];
    if (!where.isEmpty) {
      const parts: string[] = [];
      where.keys.forEach((c, i) => {
        parts.push(`${this.dialect.quote(c)} = ${this.dialect.placeholder(i + 1)}`);
        args.push(where.get(c));
      });
      sql += ` WHERE ${parts.join(' AND ')}`;
    }
    return { sql, args };
  }

  /** INSERT the full resolved set in declaration order (format.md §9). */
  private async insertRecord(db: DatabaseAdapter, table: string, data: OrderedMap): Promise<void> {
    const cols = data.keys.map((c) => this.dialect.quote(c));
    const placeholders: string[] = [];
    const args: unknown[] = [];
    data.keys.forEach((c, i) => {
      placeholders.push(this.dialect.placeholder(i + 1));
      args.push(data.get(c));
    });
    const sql = `INSERT INTO ${this.dialect.quote(table.toLowerCase())} (${cols.join(', ')}) VALUES (${placeholders.join(', ')})`;
    await db.query(sql, args);
  }

  /** UPDATE only the changed fields; WHERE on identity (format.md §9). */
  private async updateRecord(
    db: DatabaseAdapter,
    table: string,
    where: OrderedMap,
    changes: OrderedMap,
  ): Promise<void> {
    const args: unknown[] = [];
    let p = 0;
    const setParts: string[] = [];
    for (const c of changes.keys) {
      p++;
      setParts.push(`${this.dialect.quote(c)} = ${this.dialect.placeholder(p)}`);
      args.push(changes.get(c));
    }
    const whereParts: string[] = [];
    for (const c of where.keys) {
      p++;
      whereParts.push(`${this.dialect.quote(c)} = ${this.dialect.placeholder(p)}`);
      args.push(where.get(c));
    }
    const sql = `UPDATE ${this.dialect.quote(table.toLowerCase())} SET ${setParts.join(', ')} WHERE ${whereParts.join(' AND ')}`;
    await db.query(sql, args);
  }

  private async deleteRecord(db: DatabaseAdapter, table: string, where: OrderedMap): Promise<void> {
    const parts: string[] = [];
    const args: unknown[] = [];
    where.keys.forEach((c, i) => {
      parts.push(`${this.dialect.quote(c)} = ${this.dialect.placeholder(i + 1)}`);
      args.push(where.get(c));
    });
    const sql = `DELETE FROM ${this.dialect.quote(table.toLowerCase())} WHERE ${parts.join(' AND ')}`;
    await db.query(sql, args);
  }

  /** One sprout_history row per non-SKIPPED entry; record_key in declaration order. */
  private async writeHistory(
    db: DatabaseAdapter,
    fileName: string,
    entry: SeedEntry,
    res: EntryResult,
  ): Promise<void> {
    const identity = new OrderedMap();
    for (const k of res.keyOrder) identity.put(k, res.key[k]);
    const recordKey = recordKeyJSON(identity);
    const d = this.dialect;
    const sql =
      `INSERT INTO sprout_history (file_name, table_name, record_key, action) VALUES (` +
      `${d.placeholder(1)}, ${d.placeholder(2)}, ${d.placeholder(3)}, ${d.placeholder(4)})`;
    await db.query(sql, [fileName, entry.table, recordKey, res.outcome.toLowerCase()]);
  }

  /** Read the committed checksum for fileName, or null if absent. */
  async storedChecksum(db: DatabaseAdapter, fileName: string): Promise<string | null> {
    const sql = `SELECT checksum FROM sprout_checksum WHERE file_name = ${this.dialect.placeholder(1)}`;
    const result = await db.query(sql, [fileName]);
    if (result.rows.length === 0) return null;
    const v = result.rows[0]!['checksum'];
    return v === null || v === undefined ? null : String(v);
  }

  /** Write (or update) the sprout_checksum row for a fully-applied file (§12). */
  async upsertChecksum(db: DatabaseAdapter, fileName: string, sum: string): Promise<void> {
    const d = this.dialect;
    const existing = await db.query(
      `SELECT 1 FROM sprout_checksum WHERE file_name = ${d.placeholder(1)}`,
      [fileName],
    );
    if (existing.rows.length > 0) {
      await db.query(
        `UPDATE sprout_checksum SET checksum = ${d.placeholder(1)}, applied_at = CURRENT_TIMESTAMP WHERE file_name = ${d.placeholder(2)}`,
        [sum, fileName],
      );
    } else {
      await db.query(
        `INSERT INTO sprout_checksum (file_name, checksum) VALUES (${d.placeholder(1)}, ${d.placeholder(2)})`,
        [fileName, sum],
      );
    }
  }

  // --- EntryResult construction helpers ---

  private outcome(entry: SeedEntry, identity: OrderedMap, outcome: Outcome): EntryResult {
    return {
      table: entry.table,
      key: identity.toObject(),
      keyOrder: identity.keys,
      outcome,
    };
  }

  private failed(entry: SeedEntry, error: Error): EntryResult {
    return this.failedWithKey(entry, this.safeIdentity(entry), error);
  }

  private failedWithKey(entry: SeedEntry, identity: OrderedMap, error: Error): EntryResult {
    return {
      table: entry.table,
      key: identity.toObject(),
      keyOrder: identity.keys,
      outcome: 'FAILED',
      error,
    };
  }

  /** Best-effort identity for a FAILED entry's reporting (never used for SQL). */
  private safeIdentity(entry: SeedEntry): OrderedMap {
    if (entry.action === 'delete') return lowercaseOrdered(entry.match);
    const identity = new OrderedMap();
    for (const k of entry.keyFields) {
      identity.put(k.toLowerCase(), entry.data.get(k));
    }
    return identity;
  }
}

/** A field is an FK directive iff its value is a non-null, non-array plain object. */
function isFkDirective(value: unknown): boolean {
  return (
    value !== null &&
    typeof value === 'object' &&
    !Array.isArray(value) &&
    Object.getPrototypeOf(value) === Object.prototype
  );
}

/** Resolved fields whose value differs from the existing row, in declaration order. */
function detectChanges(existing: OrderedMap, resolved: OrderedMap): OrderedMap {
  const changes = new OrderedMap();
  for (const field of resolved.keys) {
    const newVal = resolved.get(field);
    const oldVal = existing.get(field);
    if (!valueEqual(oldVal, newVal)) {
      changes.put(field, newVal);
    }
  }
  return changes;
}

/** Copy of m with all keys lowercased (format.md §7). */
function lowercaseOrdered(m: OrderedMap): OrderedMap {
  const out = new OrderedMap();
  for (const k of m.keys) out.put(k.toLowerCase(), m.get(k));
  return out;
}

export { EntryFailure };

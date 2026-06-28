// The public apply() entry point and the per-file transaction driver. apply()
// mirrors Java's Sprout.apply(connection): the application owns its DB handle
// (wrapped in a DatabaseAdapter); Sprout borrows it, runs the seed pass at
// startup, and returns a structured result. The engine never opens or closes the
// connection. Each seed file runs in its own transaction (format.md §10).

import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import type { DatabaseAdapter } from './adapter.js';
import type { ApplyResult, FileResult, SproutOptions } from './types.js';
import { Executor } from './executor.js';
import { loadFromContent, readManifest, type SeedFile } from './loader.js';

const DEFAULT_BASE_PATH = 'db/seed';

/**
 * Discover, order, and apply seeds against the caller-owned handle wrapped by db.
 * Async so the same engine drives sync (better-sqlite3) and async (pg/mysql2)
 * drivers. Returns per-file, per-entry outcomes in apply order.
 */
export async function apply(db: DatabaseAdapter, options: SproutOptions = {}): Promise<ApplyResult> {
  const basePath = options.basePath ?? DEFAULT_BASE_PATH;
  const force = options.force ?? false;
  const recordHistory = options.recordHistory ?? true;
  const dialect = options.dialect ?? db.dialect;

  const files = loadSeeds(basePath);
  const exec = new Executor(dialect, recordHistory);

  // Create the metadata tables once, outside any per-file transaction, so a file
  // that rolls back (§10) does not also drop the metadata DDL (format.md §11).
  await exec.ensureMetadata(db);

  const result: ApplyResult = { files: [] };
  for (const sf of files) {
    result.files.push(await applyFile(db, exec, sf, force));
  }
  return result;
}

/** Load the manifest and seed files from basePath on the filesystem (Node fs). */
function loadSeeds(basePath: string): SeedFile[] {
  const manifestBytes = tryRead(join(basePath, 'seeds.list'));
  if (manifestBytes === null) return []; // missing manifest is a no-op (§13.1)
  const fileNames = readManifest(manifestBytes);
  if (fileNames.length === 0) return [];
  const contentByName = new Map<string, Buffer>();
  for (const fileName of fileNames) {
    const content = tryRead(join(basePath, fileName));
    if (content === null) {
      throw new Error(`sprout: seed file not found: ${fileName}`);
    }
    contentByName.set(fileName, content);
  }
  return loadFromContent(fileNames, contentByName);
}

function tryRead(path: string): Buffer | null {
  try {
    return readFileSync(path);
  } catch (e) {
    if ((e as NodeJS.ErrnoException).code === 'ENOENT') return null;
    throw e;
  }
}

/**
 * Run one file in its own transaction. On the first FAILED entry the file rolls
 * back without writing the checksum. The checksum skip (§12) is bypassed under
 * force.
 */
async function applyFile(
  db: DatabaseAdapter,
  exec: Executor,
  sf: SeedFile,
  force: boolean,
): Promise<FileResult> {
  await db.begin();
  let committed = false;
  try {
    if (!force) {
      const stored = await exec.storedChecksum(db, sf.name);
      if (stored !== null && stored === sf.checksum) {
        await db.commit();
        committed = true;
        return { name: sf.name, success: true, skipped: true, results: [] };
      }
    }

    const { results, ok } = await exec.executeEntries(db, sf);
    if (!ok) {
      // First FAILED entry: roll back, do not write checksum.
      await db.rollback();
      committed = true; // boundary resolved
      return { name: sf.name, success: false, skipped: false, results };
    }

    await exec.upsertChecksum(db, sf.name, sf.checksum);
    await db.commit();
    committed = true;
    return { name: sf.name, success: true, skipped: false, results };
  } finally {
    if (!committed) {
      await db.rollback();
    }
  }
}

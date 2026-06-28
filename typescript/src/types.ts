// Public result and option types for the Sprout TS engine. The shapes mirror the
// Java/Go reference reports so a caller can inspect per-file, per-entry outcomes
// without reading the database (format.md §5, conformance RUNNER.md §3.3).

import type { Dialect } from './dialect.js';
import type { DatabaseAdapter } from './adapter.js';

/** The five outcomes of executing one entry (format.md §5.1). */
export type Outcome = 'INSERTED' | 'UPDATED' | 'DELETED' | 'SKIPPED' | 'FAILED';

/** One entry's outcome, in apply order. */
export interface EntryResult {
  /** Target table name as declared in the seed file. */
  table: string;
  /** Identity map (case-folded lowercase keys → values). */
  key: Record<string, unknown>;
  /** Identity column names in declaration order (record_key / WHERE order). */
  keyOrder: string[];
  outcome: Outcome;
  /** Set only when outcome === 'FAILED'. */
  error?: Error;
}

/** One seed file's apply report. */
export interface FileResult {
  /** Seed file name, extension stripped (format.md §13.2). */
  name: string;
  /** false when a FAILED entry rolled the file back (format.md §10). */
  success: boolean;
  /** true when the whole file was checksum-skipped (format.md §12). */
  skipped: boolean;
  /** Empty when skipped; per-entry results in document order otherwise. */
  results: EntryResult[];
}

/** The full apply report, files in apply (topo) order. */
export interface ApplyResult {
  files: FileResult[];
}

/** Options for one apply() call. */
export interface SproutOptions {
  /** Base path the engine reads seeds.list + seed files from. Default "db/seed". */
  basePath?: string;
  /** Bypass the §12 checksum skip and re-run every file's entries. */
  force?: boolean;
  /** Record sprout_history rows for non-SKIPPED entries. Default true. */
  recordHistory?: boolean;
  /** Override the dialect; defaults to the adapter's native dialect. */
  dialect?: Dialect;
}

export type { Dialect, DatabaseAdapter };

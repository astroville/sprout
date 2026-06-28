// Seed loading: discovery (seeds.list manifest), name derivation, LF-normalized
// MD5 checksum, YAML parsing into ordered structures (numeric scalars carried as
// SproutNumber), optional ajv schema validation, and the dependsOn topo-sort.
// All rules are format.md §3, §4, §12, §13.

import { createHash } from 'node:crypto';
import yaml from 'js-yaml';
import { OrderedMap } from './ordered-map.js';
import { SPROUT_SCHEMA } from './yaml-schema.js';
import { validateSeedStructure } from './schema-validate.js';
import {
  BadKeyTypeError,
  DependencyCycleError,
  LoadError,
  MissingDependencyError,
  UnknownActionError,
} from './errors.js';

export type Action = 'upsert' | 'create' | 'delete';

export interface SeedEntry {
  table: string;
  action: Action;
  /** Identity column names in declaration order (empty for delete). */
  keyFields: string[];
  data: OrderedMap;
  match: OrderedMap;
}

export interface SeedFile {
  name: string;
  checksum: string;
  dependsOn: string[];
  entries: SeedEntry[];
}

const YAML_EXT = /\.ya?ml$/;

/** Strip a trailing .yaml/.yml extension (format.md §13.2). */
export function deriveName(fileName: string): string {
  return fileName.replace(YAML_EXT, '');
}

/** MD5 over LF-normalized bytes, lowercase hex (format.md §12). */
export function checksum(content: Buffer): string {
  return createHash('md5').update(normalizeLineEndings(content)).digest('hex');
}

/** Convert CRLF and lone CR to LF on the byte stream before hashing (format.md §12). */
export function normalizeLineEndings(content: Buffer): Buffer {
  const out: number[] = [];
  for (let i = 0; i < content.length; i++) {
    const b = content[i]!;
    if (b === 0x0d) {
      // \r or \r\n -> \n
      out.push(0x0a);
      if (i + 1 < content.length && content[i + 1] === 0x0a) i++;
    } else {
      out.push(b);
    }
  }
  return Buffer.from(out);
}

/** Parse seeds.list as UTF-8 lines: trim, skip blank and #-comment lines (§13.1). */
export function readManifest(content: Buffer): string[] {
  const result: string[] = [];
  for (const line of content.toString('utf8').split(/\r\n|\r|\n/)) {
    const trimmed = line.trim();
    if (trimmed === '' || trimmed.startsWith('#')) continue;
    result.push(trimmed);
  }
  return result;
}

/**
 * Load seed files from raw bytes keyed by manifest filename, then topo-order them.
 * fileNames gives manifest order for the independent-file tie-break.
 */
export function loadFromContent(
  fileNames: string[],
  contentByName: Map<string, Buffer>,
): SeedFile[] {
  const filesByName = new Map<string, SeedFile>();
  const order: string[] = [];
  for (const fileName of fileNames) {
    const content = contentByName.get(fileName);
    if (content === undefined) {
      throw new LoadError(`content not provided for "${fileName}"`);
    }
    const name = deriveName(fileName);
    const sf = parseSeedFile(name, checksum(content), content);
    if (!filesByName.has(name)) order.push(name);
    filesByName.set(name, sf);
  }
  return resolveDependencyOrder(order, filesByName);
}

function parseSeedFile(name: string, sum: string, content: Buffer): SeedFile {
  let doc: unknown;
  try {
    doc = yaml.load(content.toString('utf8'), { schema: SPROUT_SCHEMA });
  } catch (e) {
    throw new LoadError(`parsing ${name}: ${(e as Error).message}`);
  }
  if (doc === null || doc === undefined) {
    throw new LoadError(`${name}: empty document`);
  }
  if (typeof doc !== 'object' || Array.isArray(doc)) {
    throw new LoadError(`${name}: root must be a mapping`);
  }

  // ajv structural pre-validation against /spec/seed-file.schema.json.
  validateSeedStructure(name, doc as Record<string, unknown>);

  const sf: SeedFile = { name, checksum: sum, dependsOn: [], entries: [] };
  const root = doc as Record<string, unknown>;

  // Walk in document (insertion) order; unknown top-level keys are ignored (§3.1).
  for (const key of Object.keys(root)) {
    if (key === 'dependsOn') {
      sf.dependsOn = parseDependsOn(name, root[key]);
    } else if (key === 'seed') {
      parseSeed(name, root[key], sf);
    }
  }
  return sf;
}

function parseDependsOn(name: string, value: unknown): string[] {
  if (!Array.isArray(value)) {
    throw new LoadError(`${name}: dependsOn must be a list of strings`);
  }
  return value.map((v) => String(v));
}

function parseSeed(name: string, value: unknown, sf: SeedFile): void {
  if (value === null || typeof value !== 'object' || Array.isArray(value)) {
    throw new LoadError(`${name}: seed must be a mapping`);
  }
  const seed = value as Record<string, unknown>;
  for (const table of Object.keys(seed)) {
    const entries = seed[table];
    if (!Array.isArray(entries)) {
      throw new LoadError(`${name}: seed table "${table}" must be a list of entries`);
    }
    for (const entry of entries) {
      sf.entries.push(parseEntry(name, table, entry));
    }
  }
}

function parseEntry(name: string, table: string, raw: unknown): SeedEntry {
  if (raw === null || typeof raw !== 'object' || Array.isArray(raw)) {
    throw new LoadError(`${name}: entry in table "${table}" must be a mapping`);
  }
  const entryObj = raw as Record<string, unknown>;

  const actionStr = entryObj['action'] === undefined ? 'upsert' : String(entryObj['action']);
  let action: Action;
  switch (actionStr.toLowerCase()) {
    case 'upsert':
      action = 'upsert';
      break;
    case 'create':
      action = 'create';
      break;
    case 'delete':
    case 'ensure_absent':
      action = 'delete';
      break;
    default:
      throw new UnknownActionError(`unknown action "${actionStr}" in table "${table}"`);
  }

  const data = toOrderedMap(entryObj['data']);
  const match = toOrderedMap(entryObj['match']);

  let keyFields: string[] = [];
  if (action !== 'delete') {
    keyFields = parseKey(table, entryObj['key']);
  }

  return { table, action, keyFields, data, match };
}

/** key MUST be a string or a list of strings; else a load-time hard error (§4.1.1). */
function parseKey(table: string, key: unknown): string[] {
  if (typeof key === 'string') return [key];
  if (Array.isArray(key)) {
    const fields: string[] = [];
    for (const item of key) {
      if (typeof item !== 'string') {
        throw new BadKeyTypeError(`key (table "${table}") list contains a non-string`);
      }
      fields.push(item);
    }
    return fields;
  }
  throw new BadKeyTypeError(`key (table "${table}") must be a string or list of strings`);
}

/** Convert a parsed mapping value into an OrderedMap; non-mapping → empty map. */
function toOrderedMap(value: unknown): OrderedMap {
  const m = new OrderedMap();
  if (value === null || value === undefined) return m;
  if (typeof value !== 'object' || Array.isArray(value)) return m;
  for (const k of Object.keys(value as Record<string, unknown>)) {
    m.put(k, (value as Record<string, unknown>)[k]);
  }
  return m;
}

/**
 * Depth-first topological sort over dependsOn, seeded in manifest order so
 * independent files keep manifest order (format.md §13.4). Cycles and missing
 * dependencies are hard errors (§13.5).
 */
function resolveDependencyOrder(
  order: string[],
  filesByName: Map<string, SeedFile>,
): SeedFile[] {
  const result: SeedFile[] = [];
  const visited = new Set<string>();
  const visiting = new Set<string>();

  const visit = (name: string): void => {
    if (visited.has(name)) return;
    if (visiting.has(name)) {
      throw new DependencyCycleError(`dependency cycle at: ${name}`);
    }
    const file = filesByName.get(name);
    if (file === undefined) {
      throw new MissingDependencyError(`missing dependency: ${name}`);
    }
    visiting.add(name);
    for (const dep of file.dependsOn) visit(dep);
    visiting.delete(name);
    visited.add(name);
    result.push(file);
  };

  for (const name of order) visit(name);
  return result;
}

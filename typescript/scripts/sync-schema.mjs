// Sync the authoritative /spec/seed-file.schema.json into the package so it can be
// imported as a module (works in ESM + CJS, no filesystem-layout dependency).
// /spec is upstream and authoritative; this only COPIES it — it never edits it.
import { readFileSync, writeFileSync, mkdirSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));
const src = resolve(here, '../../spec/seed-file.schema.json');
const dest = resolve(here, '../src/generated/seed-file.schema.json');

mkdirSync(dirname(dest), { recursive: true });
const text = readFileSync(src, 'utf8');
// Validate it parses before vendoring.
JSON.parse(text);
writeFileSync(dest, text);
console.log(`synced ${src} -> ${dest}`);

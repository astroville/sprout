# @sprout/seed

Native TypeScript/Node implementation of the [Sprout](../spec/format.md) YAML
database-seeding engine. An in-process library a Node application calls at
startup, handing it **its own** database connection — exactly as the Java/Go
reference engines take a caller-owned handle.

Conformant to the normative [`/spec/format.md`](../spec/format.md) and certified
against the shared [`/conformance`](../conformance) corpus (18/18 cases pass on
in-memory `better-sqlite3`).

## Install

```sh
npm install @sprout/seed
# plus the driver your app already uses (peer dependency):
npm install better-sqlite3   # or: pg / mysql2
```

## Usage

```ts
import { apply, sqliteAdapter } from '@sprout/seed';
import Database from 'better-sqlite3';

const db = new Database('app.db');     // your app owns the handle
await apply(sqliteAdapter(db), { basePath: 'db/seed' });
// your app keeps using `db` afterward — Sprout never opens or closes it
```

`apply(db, options?)` is **async** and returns a `Promise<ApplyResult>` with
per-file, per-entry outcomes in apply order. See `SproutOptions`:

| option | default | meaning |
|---|---|---|
| `basePath` | `"db/seed"` | dir holding `seeds.list` + seed files |
| `force` | `false` | bypass the checksum skip; re-run every file's entries |
| `recordHistory` | `true` | write `sprout_history` rows for non-SKIPPED entries |
| `dialect` | adapter's native | override the SQL dialect seam |

## Why async, and the driver adapter

Node has no single DB-API standard. `apply()` programs against a small async
`DatabaseAdapter` that normalizes execution model, result-row shape, and rowcount
across drivers. The engine is async so it can drive all three common drivers:
`pg`/`mysql2` (async) pass their Promises through, and sync `better-sqlite3` is
trivially wrapped (`sqliteAdapter`). An app with an exotic driver can implement
`DatabaseAdapter` itself.

## The numeric-precision rule (the headline hazard)

JavaScript's `number` is an IEEE-754 double and cannot exactly represent many
decimals (`1300.05`) or integers beyond 2^53. Routing a value through `number`
for change-detection would mis-detect changes — spurious UPDATEs, or silently
*missed* ones. So this engine **never** compares via `number`:

- YAML numeric scalars are read as their **exact raw text** (a custom `js-yaml`
  schema → `SproutNumber`), not coerced to `number` at the parser boundary.
- Value-equality canonicalizes via `decimal.js` from the string/`bigint` source.
  `1300`, `1300.00`, and `1.3e3` all canonicalize to `"1300"` and compare equal;
  a `bigint` `9007199254740993n` stays exact.
- The `better-sqlite3` adapter enables safe-integers so 64-bit columns arrive as
  `bigint`. (`pg`/`mysql2` adapters, when added, must return NUMERIC/BIGINT as
  string/`bigint` per the spec.)

## Develop

```sh
npm install
npm test          # vitest: 18 conformance cases + unit tests
npm run build     # tsup: dual ESM + CJS + .d.ts
npm run typecheck
```

The conformance harness (`test/conformance.test.ts`) opens a fresh in-memory
`better-sqlite3` per case, loads `/conformance/schema.sql`, applies the seeds,
diffs the four surfaces against `expected.yaml`, and re-applies to assert
second-apply idempotency.

// ajv structural pre-validation against /spec/seed-file.schema.json (ts-lib-spec
// "JSON-Schema pre-validation"). Validates SHAPE only — keys, types,
// required-ness, allowed value forms — as a load-time gate, before the engine
// processes the file. Semantic rules (FK resolvability, key-in-data, numeric
// equality) are the engine's job, not the schema's.
//
// The schema is vendored at src/generated/seed-file.schema.json (synced from the
// authoritative /spec/seed-file.schema.json by `npm run sync-schema`) and imported
// as a module so resolution works identically in ESM and CJS builds — no
// import.meta / __dirname / filesystem-layout dependency at runtime.
//
// Known coupling (ts-lib-spec Risks "ajv ↔ string-carriage"): the engine carries
// numeric scalars as SproutNumber to preserve precision, but the schema's value
// positions expect JSON scalars. We reconcile exactly as the spec recommends —
// ajv validates structure/required/enums on a representation where SproutNumber is
// mapped back to a plain number; the engine owns value-type classification.

import { Ajv2020 } from 'ajv/dist/2020.js';
import schema from './generated/seed-file.schema.json' with { type: 'json' };
import { isSproutNumber } from './sprout-number.js';
import { SchemaValidationError } from './errors.js';
import type { ValidateFunction } from 'ajv';

let validator: ValidateFunction | null = null;

function loadValidator(): ValidateFunction {
  if (validator) return validator;
  const ajv = new Ajv2020({ allErrors: true, strict: false });
  validator = ajv.compile(schema);
  return validator;
}

/** Map SproutNumber → plain number so the structural schema sees a JSON scalar. */
function toValidationShape(v: unknown): unknown {
  if (isSproutNumber(v)) {
    const n = Number(v.raw);
    return Number.isFinite(n) ? n : v.raw;
  }
  if (Array.isArray(v)) return v.map(toValidationShape);
  if (v !== null && typeof v === 'object') {
    const out: Record<string, unknown> = {};
    for (const k of Object.keys(v as Record<string, unknown>)) {
      out[k] = toValidationShape((v as Record<string, unknown>)[k]);
    }
    return out;
  }
  return v;
}

/** Validate one parsed seed file's structure; throw on the first failure path. */
export function validateSeedStructure(name: string, doc: Record<string, unknown>): void {
  const validate = loadValidator();
  const shape = toValidationShape(doc);
  if (!validate(shape)) {
    const first = validate.errors?.[0];
    const path = first?.instancePath || '(root)';
    const msg = first?.message ?? 'schema validation failed';
    throw new SchemaValidationError(`${name}: schema validation failed at ${path}: ${msg}`);
  }
}

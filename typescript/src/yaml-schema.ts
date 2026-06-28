// js-yaml schema tuned so numeric scalars are carried as their EXACT raw text
// (SproutNumber), not as a lossy JS `number` (ts-lib-spec "YAML parsing").
//
// js-yaml's default schema types every numeric scalar as a `number`, destroying
// decimal and large-integer precision before the engine ever sees the value. We
// replace the core int/float Types with custom Types whose construct() returns a
// SproutNumber wrapping the original scalar text, so precision survives to
// decimal.js. Bool, null, str, and the structural map/seq Types are kept from
// the core schema, and key order is preserved by js-yaml as object insertion
// order — the engine relies on that for §9/§11/§13 ordering.

import yaml from 'js-yaml';
import { SproutNumber } from './sprout-number.js';

// YAML 1.1 int: optional sign, decimal/hex/octal/binary, with optional `_`
// digit separators. We accept the forms js-yaml's core resolver accepts and hand
// the raw text to SproutNumber after stripping separators for a clean literal.
const INT_RE = /^[-+]?(0b[0-1_]+|0x[0-9a-fA-F_]+|0o?[0-7_]+|(0|[1-9][0-9_]*))$/;

// YAML 1.1 float, including scientific notation and .inf/.nan (which we leave to
// the core schema by not resolving them here).
const FLOAT_RE = /^[-+]?(\.[0-9]+|[0-9][0-9_]*(\.[0-9_]*)?)([eE][-+]?[0-9]+)?$/;

const sproutInt = new yaml.Type('tag:yaml.org,2002:int', {
  kind: 'scalar',
  resolve(data: unknown): boolean {
    if (typeof data !== 'string') return false;
    return INT_RE.test(data);
  },
  construct(data: string): SproutNumber {
    // Normalize via the parsed integer so 0x10 / 0o17 / 1_000 reduce to a clean
    // base-10 literal that decimal.js and the DB bind accept. The value is
    // small-enough integer territory for these radix forms; safe-int range holds
    // for the conformance corpus and typical seed ids.
    const cleaned = data.replace(/_/g, '');
    let n: number;
    if (/^[-+]?0b/i.test(cleaned)) n = parseInt(cleaned.replace(/0b/i, ''), 2);
    else if (/^[-+]?0x/i.test(cleaned)) n = parseInt(cleaned.replace(/0x/i, ''), 16);
    else if (/^[-+]?0o/i.test(cleaned)) n = parseInt(cleaned.replace(/0o/i, ''), 8);
    else if (/^[-+]?0[0-7]+$/.test(cleaned)) n = parseInt(cleaned, 8);
    else return new SproutNumber(cleaned); // plain base-10: keep exact text
    return new SproutNumber(String(n));
  },
  // Not used for serialization in this engine.
  predicate: (object: unknown): object is SproutNumber => object instanceof SproutNumber,
  represent: (object: unknown): string => (object as SproutNumber).raw,
});

const sproutFloat = new yaml.Type('tag:yaml.org,2002:float', {
  kind: 'scalar',
  resolve(data: unknown): boolean {
    if (typeof data !== 'string') return false;
    if (data === '') return false;
    // Defer .inf/.nan to the default float handling (rare in seeds); only take
    // ordinary decimal/scientific literals so we keep their exact text.
    return FLOAT_RE.test(data) && /[0-9]/.test(data);
  },
  construct(data: string): SproutNumber {
    return new SproutNumber(data.replace(/_/g, ''));
  },
  predicate: (object: unknown): object is SproutNumber => object instanceof SproutNumber,
  represent: (object: unknown): string => (object as SproutNumber).raw,
});

/**
 * The schema the engine parses seed files with: the core schema with int/float
 * replaced by the precision-preserving SproutNumber Types.
 */
export const SPROUT_SCHEMA = yaml.DEFAULT_SCHEMA.extend({
  implicit: [sproutFloat, sproutInt],
});

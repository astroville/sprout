// record_key canonical JSON (format.md §11.2, fix #3): a JSON object, no
// insignificant whitespace, keys in DECLARATION ORDER (not sorted), string values
// double-quoted with JSON escaping, numerics in JSON numeric form.
//
// We assemble the object by hand in declaration order (the OrderedMap carries it)
// and JSON-encode each value individually. A numeric-origin scalar (SproutNumber)
// is emitted in JSON numeric form; a genuine string is JSON-quoted — matching the
// Go/Java reference output exactly.

import { OrderedMap } from './ordered-map.js';
import { isSproutNumber } from './sprout-number.js';

export function recordKeyJSON(identity: OrderedMap): string {
  const parts: string[] = [];
  for (const k of identity.keys) {
    const v = identity.get(k);
    parts.push(`${JSON.stringify(k)}:${encodeValue(v)}`);
  }
  return `{${parts.join(',')}}`;
}

function encodeValue(v: unknown): string {
  if (v === null || v === undefined) return 'null';
  if (typeof v === 'boolean') return v ? 'true' : 'false';
  if (typeof v === 'bigint') return v.toString();
  if (typeof v === 'number') return JSON.stringify(v);
  if (isSproutNumber(v)) return v.raw; // numeric-origin scalar → JSON numeric form
  // A genuine string scalar (e.g. an identity code) is JSON-quoted.
  return JSON.stringify(v);
}

// THE headline hazard of the TS port (ts-lib-spec "The numeric-precision rule",
// format.md §6). JavaScript's `number` is an IEEE-754 double and cannot exactly
// represent many decimals or integers beyond 2^53. Value-equality is therefore
// computed via decimal.js from the value's STRING/BIGINT source — never by routing
// a precision-bearing value through `number` for comparison.

import Decimal from 'decimal.js';
import { isSproutNumber } from './sprout-number.js';

// A wide-enough precision that no real DECIMAL/BIGINT value is rounded during
// canonicalization. decimal.js defaults to 20 significant digits, which would
// silently truncate a 30-digit integer; pin it explicitly.
Decimal.set({ precision: 100, toExpNeg: -9e15, toExpPos: 9e15 });

/**
 * Interpret v as a numeric value and return its canonical decimal string
 * (scale- and representation-independent), or null when v is not numeric.
 *
 * The numeric class is decided by ORIGIN type, per format.md §6 rule 4:
 *   - SproutNumber  → a YAML numeric scalar, carried as exact text (loader);
 *   - bigint        → a 64-bit DB integer (id beyond 2^53 stays exact);
 *   - number        → a JS number from the driver (safe-integer / REAL columns);
 *   - string        → a DECIMAL/NUMERIC column value the driver returned as text
 *                     (parsed if it is a numeric literal; otherwise a real string).
 *
 * A genuine YAML string scalar is NOT a SproutNumber and is never coerced here.
 * A DB-side string is the only ambiguous case; SQLite returns DECIMAL as a JS
 * number, so in practice the string branch handles pg/mysql2 NUMERIC text and is
 * parsed by value to match the §6 numeric rule the reference comparator uses.
 */
export function toCanonicalDecimal(v: unknown): string | null {
  if (v === null || v === undefined) return null;

  if (isSproutNumber(v)) {
    return canon(v.raw);
  }

  if (typeof v === 'bigint') {
    return new Decimal(v.toString()).toFixed();
  }

  if (typeof v === 'number') {
    if (!Number.isFinite(v)) return null;
    return new Decimal(v.toString()).toFixed();
  }

  if (typeof v === 'string') {
    // A DB-returned text value for a NUMERIC/DECIMAL column. Parse it by value if
    // it is a numeric literal; otherwise it is a genuine string (compare as text).
    return canon(v);
  }

  return null;
}

function canon(raw: string): string | null {
  const trimmed = raw.trim();
  if (trimmed === '') return null;
  try {
    const d = new Decimal(trimmed);
    if (!d.isFinite()) return null;
    return d.toFixed();
  } catch {
    return null;
  }
}

/** True when v is the SQL/JS NULL (both null and undefined treated as NULL). */
function isNull(v: unknown): boolean {
  return v === null || v === undefined;
}

/**
 * format.md §6 value-based equality for change detection:
 *   1. both null                  -> equal
 *   2. exactly one null           -> change
 *   3. both numeric               -> compare by canonical decimal value
 *   4. exactly one numeric        -> never equal (no numeric/string coercion)
 *   5. both non-numeric strings   -> exact string equality
 *   6. other scalars (boolean)    -> equality by value
 */
export function valueEqual(oldVal: unknown, newVal: unknown): boolean {
  const oldNull = isNull(oldVal);
  const newNull = isNull(newVal);
  if (oldNull && newNull) return true;
  if (oldNull !== newNull) return false;

  const oldDec = toCanonicalDecimal(oldVal);
  const newDec = toCanonicalDecimal(newVal);
  if (oldDec !== null && newDec !== null) {
    return oldDec === newDec;
  }
  if ((oldDec !== null) !== (newDec !== null)) {
    // exactly one side is numeric -> never equal (§6 rule 4).
    return false;
  }

  // Neither side is numeric.
  const oldStr = asString(oldVal);
  const newStr = asString(newVal);
  if (oldStr !== null && newStr !== null) {
    return oldStr === newStr;
  }

  if (typeof oldVal === 'boolean' && typeof newVal === 'boolean') {
    return oldVal === newVal;
  }

  return oldVal === newVal;
}

/** Normalize the string-ish types (Buffer/Uint8Array and string) to a string. */
function asString(v: unknown): string | null {
  if (typeof v === 'string') return v;
  if (v instanceof Uint8Array) return Buffer.from(v).toString('utf8');
  return null;
}

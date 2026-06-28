// Unit tests for the numeric-precision rule (ts-lib-spec headline hazard,
// format.md §6). Built BEFORE the engine per the spec's Kickoff: the §6 table,
// plus large-bigint and inexact-decimal cases.

import { describe, it, expect } from 'vitest';
import { valueEqual, toCanonicalDecimal } from '../src/value-equality.js';
import { SproutNumber } from '../src/sprout-number.js';

describe('toCanonicalDecimal', () => {
  it('canonicalizes scale-equivalent forms to one string', () => {
    expect(toCanonicalDecimal(new SproutNumber('1300'))).toBe('1300');
    expect(toCanonicalDecimal(new SproutNumber('1300.00'))).toBe('1300');
    expect(toCanonicalDecimal(new SproutNumber('1.3e3'))).toBe('1300');
    expect(toCanonicalDecimal('1300.00')).toBe('1300');
    expect(toCanonicalDecimal(1300)).toBe('1300');
  });

  it('preserves fractional precision exactly (no float artifact)', () => {
    expect(toCanonicalDecimal(new SproutNumber('1300.05'))).toBe('1300.05');
    expect(toCanonicalDecimal('0.1')).toBe('0.1');
    // 0.1 + 0.2 !== 0.3 in IEEE-754; the string source is exact.
    expect(toCanonicalDecimal(new SproutNumber('0.3'))).toBe('0.3');
  });

  it('handles bigint beyond Number.MAX_SAFE_INTEGER without loss', () => {
    expect(toCanonicalDecimal(9007199254740993n)).toBe('9007199254740993');
    expect(toCanonicalDecimal(new SproutNumber('9007199254740993'))).toBe('9007199254740993');
    // A bigint and the same DB integer-string compare equal.
    expect(valueEqual(9007199254740993n, new SproutNumber('9007199254740993'))).toBe(true);
  });

  it('returns null for non-numeric strings', () => {
    expect(toCanonicalDecimal('alice')).toBeNull();
    expect(toCanonicalDecimal('')).toBeNull();
    expect(toCanonicalDecimal(null)).toBeNull();
  });
});

describe('valueEqual (§6 rules)', () => {
  it('rule 1: both null -> equal', () => {
    expect(valueEqual(null, null)).toBe(true);
    expect(valueEqual(undefined, null)).toBe(true);
  });

  it('rule 2: exactly one null -> change', () => {
    expect(valueEqual(null, 'bob')).toBe(false);
    expect(valueEqual('bob', null)).toBe(false);
  });

  it('rule 3: both numeric -> by value', () => {
    expect(valueEqual(1300, new SproutNumber('1300'))).toBe(true);
    expect(valueEqual(1300, '1300.00')).toBe(true); // DB string vs YAML number
    expect(valueEqual(new SproutNumber('1.3e3'), '1300.00')).toBe(true);
    expect(valueEqual(1300, 1301)).toBe(false);
  });

  it('rule 4: numeric vs genuine string -> never equal', () => {
    // A genuine YAML string scalar "1300" is NOT numeric-origin.
    expect(valueEqual('alice', new SproutNumber('1300'))).toBe(false);
    // A non-numeric DB text vs a numeric.
    expect(valueEqual('1300abc', new SproutNumber('1300'))).toBe(false);
  });

  it('rule 5: both strings -> exact', () => {
    expect(valueEqual('alice', 'alice')).toBe(true);
    expect(valueEqual('alice', 'Alice')).toBe(false);
  });

  it('rule 6: booleans by value', () => {
    expect(valueEqual(true, true)).toBe(true);
    expect(valueEqual(true, false)).toBe(false);
  });
});

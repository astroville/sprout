// Unit tests for canonical-JSON record_key (format.md §11.2, fix #3).

import { describe, it, expect } from 'vitest';
import { recordKeyJSON } from '../src/record-key.js';
import { OrderedMap } from '../src/ordered-map.js';
import { SproutNumber } from '../src/sprout-number.js';

function om(pairs: Array<[string, unknown]>): OrderedMap {
  const m = new OrderedMap();
  for (const [k, v] of pairs) m.put(k, v);
  return m;
}

describe('recordKeyJSON', () => {
  it('single key', () => {
    expect(recordKeyJSON(om([['code', 'electronics']]))).toBe('{"code":"electronics"}');
  });

  it('composite key in declaration order, not sorted', () => {
    expect(recordKeyJSON(om([['tenant_id', 'acme'], ['code', 'x']]))).toBe(
      '{"tenant_id":"acme","code":"x"}',
    );
    // Declaration order is preserved even when it differs from sorted order.
    expect(recordKeyJSON(om([['z', '1'], ['a', '2']]))).toBe('{"z":"1","a":"2"}');
  });

  it('numeric-origin scalar emits JSON numeric form, genuine string is quoted', () => {
    expect(recordKeyJSON(om([['id', new SproutNumber('42')]]))).toBe('{"id":42}');
    expect(recordKeyJSON(om([['code', '42']]))).toBe('{"code":"42"}');
  });

  it('escapes embedded quotes', () => {
    expect(recordKeyJSON(om([['code', 'a"b']]))).toBe('{"code":"a\\"b"}');
  });
});

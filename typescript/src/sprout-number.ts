// A numeric scalar carried by its EXACT raw text, never as a lossy JS `number`
// (ts-lib-spec "parser-boundary requirement", format.md §6). js-yaml types every
// numeric scalar as a `number`, which would destroy decimal/large-integer
// precision before the engine compares it. The loader instead reads numeric
// scalars as their raw source text and wraps them in SproutNumber, so:
//
//   - value-equality canonicalizes from the exact string (no float artifact);
//   - the SQL bind binds the exact string (the DB parses it at full precision);
//   - record_key emits it in JSON numeric form;
//   - it is classified as numeric by ORIGIN, distinct from a genuine YAML string
//     (format.md §6 rule 4: numeric-vs-string never coerces).
export class SproutNumber {
  constructor(public readonly raw: string) {}

  toString(): string {
    return this.raw;
  }
}

export function isSproutNumber(v: unknown): v is SproutNumber {
  return v instanceof SproutNumber;
}

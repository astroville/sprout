// An insertion-ordered key/value structure. JS objects preserve string-key
// insertion order (ES2015+), but a Map gives an explicit, sort-proof carrier for
// the places format.md requires document/declaration order: the WHERE/SET/INSERT
// column lists (§9), the record_key canonical-JSON key order (§11), and the
// identity key order (§4.1). Nothing in the engine ever sorts or re-keys these.
export class OrderedMap {
  private readonly map = new Map<string, unknown>();

  put(key: string, value: unknown): void {
    this.map.set(key, value);
  }

  get(key: string): unknown {
    return this.map.get(key);
  }

  has(key: string): boolean {
    return this.map.has(key);
  }

  get keys(): string[] {
    return [...this.map.keys()];
  }

  get size(): number {
    return this.map.size;
  }

  get isEmpty(): boolean {
    return this.map.size === 0;
  }

  /** Plain object copy for the API edge (EntryResult.key). Order not relied on here. */
  toObject(): Record<string, unknown> {
    const out: Record<string, unknown> = {};
    for (const [k, v] of this.map) out[k] = v;
    return out;
  }
}

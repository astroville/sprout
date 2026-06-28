# conformance

Shared conformance corpus — fixtures, SQLite schema, expected-state files, and
the language-neutral runner contract. Authored by the `conformance-suite` spec.

Every engine runs this identical suite to prove it implements the format spec
correctly. Fixtures are LF-normalized (see `.gitattributes`) so the seed-file
checksums are byte-stable across platforms.

## Start here

- **[`RUNNER.md`](RUNNER.md)** — the language-neutral runner contract. Build a
  runner from this document alone, point it at this directory, and get a
  deterministic per-case pass/fail.
- **[`/spec/format.md`](../spec/format.md)** — the normative behavior spec. Every
  expected value in every `expected.yaml` traces to a `format.md` §. The corpus
  asserts the **corrected** semantics defined there, not any legacy bug.

## Layout

```
schema.sql                 SQLite target tables (the engine creates metadata tables)
.gitattributes             forces *.yaml/*.yml/*.list/*.sql to LF
RUNNER.md                  the runner contract
cases/<NN-name>/           one self-contained case per directory:
  seeds.list                 the manifest
  <V..>.yaml                 seed file(s)
  expected.yaml              the expected-final-state manifest
```

Cases 12, 13, and 14 are **bug-catchers**: they PASS against the corrected spec
and FAIL against unpatched legacy Java (spurious `userName` UPDATE, spurious
`1300` vs `1300.00` UPDATE, and `Map.toString()` `record_key`).

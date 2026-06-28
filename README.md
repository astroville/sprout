# Sprout

Declarative YAML database seeding — a canned set of data that rides with an
application and runs in-process at startup to insert, update, and track seed
records idempotently. Sprout is **polyglot**: one seed-file format, one shared
conformance suite, and native in-process engines per language.

## Layout

```
spec/          Normative seed-file format spec + JSON-Schema (the source of truth)
conformance/   Shared fixtures + expected state every engine runs identically
java/          Reference engine — buildable Gradle project (`cd java && ./gradlew test`)
go/            Go engine (Tier 1 — placeholder)
rust/          Rust engine (Tier 1 — placeholder)
.hero/         Hero spec-driven planning workspace
```

## Shared assets

- **`/spec`** — the normative format specification and JSON-Schema. The single
  source of truth for seed-file semantics. Every engine conforms to it.
- **`/conformance`** — the shared corpus of fixtures, SQLite schema, and
  expected-state files. Every engine runs this identical suite to certify
  correctness.

## Engines

`/java` is the reference engine and certifies the conformance suite first; the
other engines mirror its behavior. `/go` and `/rust` are Tier-1 placeholders
until their specs are delivered.

## Conventions

Each language engine lives in its own top-level directory and references the
shared assets by **relative path from its sibling directory** — `../spec/` and
`../conformance/`. Engines never vendor or copy these assets; there is exactly
one normative spec and one conformance corpus for all languages.

> **Note:** moving the Gradle root means an IDE re-import is required — open the
> Gradle project rooted at `/java`.

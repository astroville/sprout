---
title: "Sprout Polyglot — Multi-Language, Multi-Database Seeding"
slug: sprout-polyglot
type: initiative
status: planning
size: giant
tags: [polyglot, migration, conformance, dialect, seeding, program]
child:
  - sprout-foundation
  - sprout-tier1
  - sprout-tier2
  - sprout-tier3
---
# Sprout Polyglot — Multi-Language, Multi-Database Seeding

## Vision

Sprout today is a single Java library (`dev.sprout`, JDBC + Jackson YAML) that
applies declarative YAML seed files to a database with upsert/create/delete
semantics, FK resolution, checksum-based skip, and per-file transactional
rollback. This **program** turns that one implementation into a language- and
database-agnostic seeding standard: a normative spec, a shared conformance
suite, native engines, multi-database dialects, and design specs + cheap
wrappers for the long tail of languages.

"Done" for the program means: a developer can pick Java, Go, or Rust, point the
engine at their database (SQLite, Postgres, or MySQL), apply the same seed YAML,
and get the **same rows, the same checksums, and the same per-entry outcomes** —
verified by a single shared conformance corpus that every engine runs in its own
test build — with a proven, reusable path to extend the standard to further
languages (Python, TS, Ruby, C#) and JVM wrappers (Groovy, Kotlin).

The hard part is not writing engines. It is **pinning down what the Java engine
actually does in its underspecified corners** (numeric normalization,
column-name case folding, FK resolution rules, failure/rollback behavior) and
encoding those decisions into a spec + executable conformance suite *before*
anyone ports anything. That work lives in the Foundation initiative and is the
program's critical path.

## Program structure — four initiatives

This program is organized as four sub-initiatives under this umbrella. Each is
its own initiative with its own children, sequencing, and risks; this rollup
owns the cross-cutting concerns and the overall delivery order.

| # | Sub-initiative | Role | Depends on | Children | Status |
|---|----------------|------|------------|----------|--------|
| 1 | `sprout-foundation` | The keystone — format-as-product: monorepo, audit, spec, schema, conformance, dialect seam, Java recertified. | — | repo-restructure, java-behavior-audit, spec-format-doc, seed-json-schema, conformance-suite, dialect-seam, java-conformance-wiring (7) | planning |
| 2 | `sprout-tier1` | Native ports that deliver now — Go + Rust engines, the CLI, PG/MySQL dialects. | Foundation exit gate (`java-conformance-wiring`) | go-lib, go-cli, rust-lib, dialect-pg-mysql (4) | planning |
| 3 | `sprout-tier2` | Design-only port specs (no code) for Python, TS, Ruby, C#. | Foundation design artifacts (spec-format-doc, seed-json-schema, conformance-suite) | python-lib-spec, ts-lib-spec, ruby-lib-spec, csharp-lib-spec (4) | planning |
| 4 | `sprout-tier3` | Cheap JVM wrappers over the Java engine — Groovy, Kotlin. Not fresh ports. | Foundation exit gate (`java-conformance-wiring`) | groovy-wrapper-spec, kotlin-wrapper-spec (2) | planning |

Seventeen leaf specs total across the four initiatives.

## Delivery order — Foundation → Tier 1 → Tier 2/3

The Foundation gates everything. Two distinct Foundation milestones release the
later tiers:

- **Foundation design artifacts** (`spec-format-doc` + `seed-json-schema` +
  `conformance-suite`) release **Tier 2** — the design-only specs reference the
  normative format, schema, and conformance contract but no engine, so they can
  start mid-Foundation, in parallel with the rest of Foundation and with Tier 1.
- **Foundation exit gate** (`java-conformance-wiring`) — the relocated Java
  engine certified green on the dialect seam against the corpus — releases both
  **Tier 1** (native ports need a trustworthy oracle) and **Tier 3** (the JVM
  wrappers ride the certified Java engine).

```
sprout-foundation
   ├─ (design artifacts land) ──────────────> sprout-tier2  (design-only, parallel)
   └─ (exit gate: java-conformance-wiring) ──┬─> sprout-tier1  (native ports + CLI + PG/MySQL)
                                             └─> sprout-tier3  (Groovy/Kotlin wrappers)
```

Tier 1 and Tier 3 both fan out off the exit gate and can run in parallel with
each other and with Tier 2. Within Tier 1, `go-cli` follows `go-lib` and
`dialect-pg-mysql` follows both engines. Within each tier, the intra-tier
sequencing lives in that initiative's `spec.md`.

## Cross-cutting concerns and shared risks

These risks span multiple sub-initiatives and must be owned at the program
level, not rediscovered per-port:

1. **The audit is the critical path, not the prose.** The riskiest work is
   characterizing what Java *actually* does (`SeedExecutor.java` corners), not
   writing the spec document. If `spec-format-doc` is authored before
   `java-behavior-audit` completes, it will codify guesses. Hard-order the
   audit first. (Lives in `sprout-foundation`.)

2. **Numeric equality is a cross-language landmine.** Java's change-detection
   normalizes every `Number` to `BigDecimal` via `new BigDecimal(n.toString())`
   before comparison (`SeedExecutor.java:335-338`). This means `1` vs `1.0` vs
   `1.00` compare equal, and the "did anything change?" decision (skip vs
   update) hinges on it. Go's `database/sql` scan types, Rust's numeric typing,
   JS `number`/`bigint`, Python's `Decimal`, Ruby's `BigDecimal`, and .NET's
   `System.Decimal` will each disagree by default. Every engine needs a
   dedicated numeric-equality conformance fixture, and the spec must state the
   BigDecimal rule normatively.

3. **Column-name case folding.** `findRecord` lowercases every result-set
   column name (`SeedExecutor.java:230`, `meta.getColumnName(c).toLowerCase()`)
   before building the existing-row map, and `detectChanges` keys off those
   names. Databases return column case differently (PG lowercases, others fold
   or preserve). Without a matched case-folding rule, an engine can compute
   spurious changes (perpetual updates) or miss real ones. Dedicated fixture +
   normative rule required.

4. **Checksum byte-identity is fragile to line endings.** The checksum is MD5
   over the **raw file bytes** (`SeedLoader.java:193-203`), lowercase hex. A
   CRLF/LF difference or a trailing-newline difference changes the digest, so
   the "already applied → skip" decision diverges across platforms and across
   `git` checkouts with different `autocrlf` settings. `/conformance/**/*.yaml`
   line-ending normalization (LF, explicit trailing-newline policy) must be an
   **explicit acceptance criterion** in `conformance-suite`, backed by
   `.gitattributes`.

5. **Keep `dialect-pg-mysql` out of Foundation.** Foundation ships exactly one
   dialect (SQLite) so the seam is validated by a real second implementation
   *without* dragging multi-DB integration testing (Testcontainers, server
   processes) onto the critical path. PG/MySQL is a Tier 1 epic after the
   engines exist.

6. **`go-cli` is the only hard intra-phase serialization.** Everything else in
   Tier 1 can fan out wide off the exit gate; only `go-cli` must wait for
   `go-lib`. Plan staffing accordingly — don't block a Go engineer waiting on
   the CLI, and don't start the CLI early.

7. **FK resolution rules are a porting hotspot.** Java hardcodes the referenced
   PK as `id` and the local column as `field + "_id"` (`SeedExecutor.java:289-313`,
   esp. 306). A nested-map value triggers a lookup; a missing referenced row
   throws → entry FAILED → file rollback. Rust's static typing and Go's
   `interface{}` scanning make the nested-map detection and the change-detection
   path the most error-prone parts of those ports. Conformance must cover
   FK-resolution and missing-FK-failure-with-rollback explicitly.

8. **Tier 3 wrappers are not ports — protect the distinction.** Groovy and
   Kotlin reuse the certified Java engine; they have no engine to certify and
   inherit conformance from the Java run. Treating either as a from-scratch port
   is scope inflation. Their value is reach at near-zero engine cost.

## Kickoff

A four-initiative program that turns the single Java Sprout seeder into a
multi-language, multi-DB seeding standard: a Foundation keystone (spec +
conformance + dialect seam + recertified Java), then native Go/Rust engines and
PG/MySQL dialects (Tier 1), design-only port specs for Python/TS/Ruby/C#
(Tier 2), and cheap Groovy/Kotlin JVM wrappers (Tier 3).

**Status:** planning — program restructured into 4 sub-initiatives + 17 leaf
specs; no design or code yet.

**Pick up at:** start with `sprout-foundation`. Run `/design repo-restructure`
first (no deps), then `/design java-behavior-audit` — the audit is the program
critical path and must finish before `spec-format-doc` is written. Tier 2 can
begin once the Foundation design artifacts land; Tier 1 and Tier 3 wait for the
`java-conformance-wiring` exit gate.

→ `.hero/planning/initiatives/sprout-polyglot/spec.md`

**Files:** `.hero/planning/initiatives/sprout-foundation/spec.md`, `src/main/java/dev/sprout/SeedExecutor.java:230,289-313,335-338`, `src/main/java/dev/sprout/SeedLoader.java:140-203`
**Skip:** authoring `spec-format-doc` before the audit lands (codifies guesses); pulling Postgres/MySQL into Foundation (it's a Tier 1 epic); treating Groovy/Kotlin as fresh ports (they wrap the Java engine).

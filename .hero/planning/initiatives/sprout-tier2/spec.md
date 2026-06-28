---
title: "Sprout Tier 2 — design-only port specs for later delivery"
slug: sprout-tier2
type: initiative
status: planning
size: large
parent: sprout-polyglot
tags: [tier2, design-only, python, typescript, ruby, csharp, port-spec]
child:
  - python-lib-spec
  - ts-lib-spec
  - ruby-lib-spec
  - csharp-lib-spec
---
# Sprout Tier 2 — design-only port specs for later delivery

## Summary

The design-only tier. Tier 2 produces **specs, not code** — port designs for
Python, TypeScript/Node, Ruby, and C#/.NET that a later `/design`/`/deliver`
pass can execute. Its purpose is to prove the porting harness (normative spec +
JSON-Schema + conformance contract) is portable to non-JVM, non-systems language
families *before* implementation budget is committed to any of them. Each spec
is held to the same concreteness bar as an implementation spec so a later
delivery pass never has to re-decide design questions.

## Goals

1. **Python port spec** — `apply(connection)` over PEP 249, `Decimal` numeric
   mapping, PyPI packaging, Python conformance-runner contract.
2. **TS/Node port spec** — `apply(connection)` over a Node DB driver, the
   number/bigint equality strategy (the sharpest hazard), npm packaging, Node
   conformance-runner contract.
3. **Ruby port spec** — `apply(connection)` over a Ruby DB driver, `BigDecimal`
   mapping, gem packaging, positioned as cross-language consistency +
   upsert/track/`dependsOn` semantics beyond Rails `seeds.rb`/fixtures.
4. **C#/.NET port spec** — `apply` over ADO.NET `IDbConnection`/`IDbTransaction`,
   `System.Decimal` numeric mapping, NuGet packaging, .NET conformance-runner
   contract — the largest enterprise audience.

## Children

| # | Slug | Priority | Depends on | Status | What it delivers |
|---|------|----------|------------|--------|------------------|
| 1 | `python-lib-spec` | P3 | spec-format-doc, seed-json-schema, conformance-suite | planning | **Design-only** spec for a Python port. No implementation. |
| 2 | `ts-lib-spec` | P3 | spec-format-doc, seed-json-schema, conformance-suite | planning | **Design-only** spec for a TS/Node port. No implementation. |
| 3 | `ruby-lib-spec` | P3 | spec-format-doc, seed-json-schema, conformance-suite | planning | **Design-only** spec for a Ruby port. No implementation. |
| 4 | `csharp-lib-spec` | P3 | spec-format-doc, seed-json-schema, conformance-suite | planning | **Design-only** spec for a C#/.NET port. No implementation. |

## Sequencing / dependency order

```
spec-format-doc + seed-json-schema + conformance-suite   (all in Foundation)
   ├─> python-lib-spec
   ├─> ts-lib-spec
   ├─> ruby-lib-spec
   └─> csharp-lib-spec
```

All four specs depend only on the three Foundation design artifacts —
**not** on any engine port. They can all start in parallel as soon as
`spec-format-doc`, `seed-json-schema`, and `conformance-suite` land, overlapping
Tier 1 implementation. There is no intra-tier ordering between the four; they
are mutually independent design exercises. Sensible authoring order is
Python/TS first (they prove the template) then Ruby/C# (they extend it), but
nothing forces it.

## Tier-specific risks

1. **Under-specification is the headline risk.** These are specs, not code. A
   spec that can't be delivered without re-deciding design questions has failed.
   Hold each to implementation-spec concreteness.
2. **Raw-bytes checksum is the easiest thing to get wrong in every port.** All
   four must hash raw file bytes, not parsed/re-serialized YAML, to keep
   checksums byte-identical with the engines (`SeedLoader.java:193-203`). Each
   spec must call this out explicitly.
3. **Numeric equality mapping per language.** Python `Decimal` and Ruby
   `BigDecimal` map cleanly to Java's BigDecimal rule (`SeedExecutor.java:335-338`)
   but must be stated normatively. **JS is the worst-matched** — single IEEE-754
   `number` plus `bigint`; the TS spec must commit to a decimal library or
   canonical-string compare. **C# `System.Decimal`** preserves scale but YAML
   scalars may parse as `double`; the C# spec must define a canonical compare
   that avoids `double` precision leaking in.
4. **Positioning (Ruby).** A Ruby spec that reads as "another `seeds.rb`" misses
   the point — frame upsert/track/`dependsOn` semantics and cross-language
   checksum identity as the differentiators.

## Kickoff

The design-only tier — port *specs* (no code) for Python, TS/Node, Ruby, and
C#/.NET, each executable by a later `/deliver` pass. Proves the harness ports to
non-JVM, non-systems language families before spending implementation budget.

**Status:** planning — 4 child stubs scaffolded (python/ts pre-existing, ruby/c#
new); blocked on the three Foundation design artifacts, no specs authored yet.

**Pick up at:** once `spec-format-doc`, `seed-json-schema`, and
`conformance-suite` land, run `/design python-lib-spec` and `/design ts-lib-spec`
first (they prove the template), then `ruby-lib-spec` and `csharp-lib-spec`.

→ `.hero/planning/initiatives/sprout-tier2/spec.md`

**Files:** `src/main/java/dev/sprout/SeedExecutor.java:335-338`, `src/main/java/dev/sprout/SeedLoader.java:193-203`
**Skip:** writing any Tier 2 spec before the Foundation design artifacts land (nothing normative to reference); producing implementation code (this tier is design-only).

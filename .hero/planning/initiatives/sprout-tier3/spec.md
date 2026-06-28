---
title: "Sprout Tier 3 — cheap JVM wrappers over the Java engine"
slug: sprout-tier3
type: initiative
status: planning
size: medium
parent: sprout-polyglot
tags: [tier3, jvm, wrapper, groovy, kotlin, design-only]
child:
  - groovy-wrapper-spec
  - kotlin-wrapper-spec
---
# Sprout Tier 3 — cheap JVM wrappers over the Java engine

## Summary

The cheap-win tier. Tier 3 ships **idiomatic JVM-language facades over the
existing certified Java engine** — Groovy and Kotlin — that reuse `dev.sprout`
directly. These are explicitly **NOT fresh ports**: there is no second seeding
engine to build or certify, no loader, no executor, no dialect seam, no separate
conformance runner. Each wrapper rides the exact Java engine certified by
`java-conformance-wiring`, so the spec shape is much smaller than a Tier 1 port
or a Tier 2 port design. The value is reach into Groovy/Grails and Kotlin
ecosystems at near-zero engine cost.

## Goals

1. **Groovy wrapper spec** — an idiomatic Groovy facade over the Java
   `apply`/`forceApply` surface, Gradle + Grape packaging, conformance inherited
   from the Java run.
2. **Kotlin wrapper spec** — an idiomatic Kotlin API (extension functions,
   nullable-aware), optional coroutine-friendly note, Maven + Gradle packaging,
   conformance inherited from the Java run.

## Children

| # | Slug | Priority | Depends on | Status | What it delivers |
|---|------|----------|------------|--------|------------------|
| 1 | `groovy-wrapper-spec` | P3 | java-conformance-wiring | planning | Thin Groovy facade over the Java engine + Gradle/Grape packaging + docs. Reuses Java conformance. **Not a port.** |
| 2 | `kotlin-wrapper-spec` | P3 | java-conformance-wiring | planning | Idiomatic Kotlin API over the Java engine + Maven/Gradle packaging + docs. Reuses Java conformance. **Not a port.** |

## Sequencing / dependency order

```
java-conformance-wiring (Foundation exit gate)
   ├─> groovy-wrapper-spec
   └─> kotlin-wrapper-spec
```

Both wrappers depend only on `java-conformance-wiring` — they ride the certified
Java engine, not any native port. They are mutually independent and can be
authored in parallel as soon as the Foundation gate is green. They do **not**
wait on Tier 1 or Tier 2.

## Tier-specific risks

1. **Scope inflation is the defining risk.** The temptation is to treat a
   wrapper like a port and rebuild the engine in Groovy/Kotlin. Both must stay
   facades — any behavior not already in the Java engine is a signal to push it
   into the Java engine, not the wrapper.
2. **Type-marshaling drift.** Groovy dynamic types (GString, `BigDecimal`
   literals, `Map` coercions) and Kotlin nullability over Java platform types
   must hand the engine the *same values* a Java caller would. A GString or an
   inferred non-null reaching the checksum or change-detection path could
   perturb behavior (`SeedExecutor.java:230,335-338`).
3. **Coroutines are ergonomic, not behavioral (Kotlin).** The JDBC engine stays
   blocking and per-file transactional; a `Dispatchers.IO` wrapper is about not
   blocking the caller's dispatcher, not making the engine concurrent. The spec
   must not present it as a behavioral change.
4. **Coordinate drift.** Grape/Gradle/Maven coordinates must pin the transitive
   Java engine version so the wrapper and engine never diverge.

## Kickoff

The cheap-win tier — idiomatic Groovy and Kotlin facades over the existing
certified Java engine. Not fresh ports: they reuse `dev.sprout` and inherit its
conformance run, so the spec shape is small.

**Status:** planning — 2 child stubs scaffolded (both new); blocked on the
Foundation gate (`java-conformance-wiring`), no specs authored yet.

**Pick up at:** once `java-conformance-wiring` is green, run
`/design groovy-wrapper-spec` and `/design kotlin-wrapper-spec` in parallel.
Keep each a thin facade — no re-implemented engine.

→ `.hero/planning/initiatives/sprout-tier3/spec.md`

**Files:** `src/main/java/dev/sprout/SeedExecutor.java:230,335-338`, `build.gradle.kts`
**Skip:** rebuilding the engine in Groovy/Kotlin (these are wrappers); waiting on Tier 1 native ports (the wrappers ride the Java engine, not Go/Rust).

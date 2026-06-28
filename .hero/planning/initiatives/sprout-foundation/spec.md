---
title: "Sprout Foundation — the format-as-product keystone"
slug: sprout-foundation
type: initiative
status: planning
size: x-large
parent: sprout-polyglot
tags: [foundation, keystone, audit, spec, conformance, dialect]
child:
  - repo-restructure
  - java-behavior-audit
  - spec-format-doc
  - seed-json-schema
  - conformance-suite
  - dialect-seam
  - java-conformance-wiring
---
# Sprout Foundation — the format-as-product keystone

## Summary

The keystone sub-initiative of the Sprout Polyglot program. Before any second
engine exists, Sprout's *behavior* must become a product: a relocated monorepo,
an audit of what the Java engine actually does in its underspecified corners, a
normative format spec, a machine-validatable schema, a shared conformance
corpus, a dialect seam (SQLite first), and the Java engine rewired onto that
seam running the corpus green. Everything in Tier 1, Tier 2, and Tier 3 inherits
the decisions made here. If the foundation is wrong, every downstream port and
wrapper is wrong.

## Goals

1. **Relocate** the existing Gradle project into a polyglot monorepo layout
   (`/spec /conformance /java /go /rust`) with no behavior change.
2. **Audit** the Java engine's underspecified corners (numeric normalization,
   column case folding, FK resolution, failure/rollback) with executable
   evidence — this is the program's single critical path.
3. **Author** a normative `/spec/format.md` that encodes the audit's decisions
   as explicit MUST-level rules.
4. **Formalize** the seed-file structure as a JSON-Schema for the CLI `validate`
   path and the conformance runner's structural gate.
5. **Build** the shared conformance corpus (fixtures + SQLite schema +
   expected-state format + language-neutral runner contract), with line-ending
   normalization treated as a first-class acceptance criterion.
6. **Define** the dialect seam and deliver exactly one concrete dialect (SQLite),
   moving the Postgres-only identity DDL out of the apply path.
7. **Certify** the relocated Java engine green on the seam against the corpus —
   the program-wide exit gate that unblocks every native port.

## Children

| # | Slug | Priority | Depends on | Status | What it delivers |
|---|------|----------|------------|--------|------------------|
| 1 | `repo-restructure` | P0 | — | planning | `/spec /conformance /java /go /rust` layout; Java moved into `/java` intact, builds green; root README + shared-asset conventions. No behavior change. |
| 2 | `java-behavior-audit` | P0 | repo-restructure | planning | Behavior catalog of Java's underspecified corners. **Critical path.** |
| 3 | `spec-format-doc` | P0 | java-behavior-audit | planning | Normative `/spec/format.md` encoding the audit's decisions. |
| 4 | `seed-json-schema` | P0 | spec-format-doc | planning | Machine-validatable JSON-Schema for a single seed YAML. |
| 5 | `conformance-suite` | P0 | spec-format-doc, java-behavior-audit | planning | Shared fixture corpus + SQLite schema + expected-state format + runner contract. |
| 6 | `dialect-seam` | P0 | spec-format-doc | planning | Dialect abstraction + one concrete impl (SQLite). PG/MySQL out of scope. |
| 7 | `java-conformance-wiring` | P0 | conformance-suite, dialect-seam, java-behavior-audit | planning | Java engine implements the seam and runs the shared suite green. **Program exit gate.** |

## Sequencing / dependency order

Intra-tier order (edges declared in each child's frontmatter):

```
repo-restructure
   └─> java-behavior-audit            ← critical path; do before any prose
          ├─> spec-format-doc
          │      ├─> seed-json-schema
          │      ├─> dialect-seam
          │      └─> conformance-suite ──┐ (also needs java-behavior-audit)
          └─> conformance-suite ─────────┘
conformance-suite + dialect-seam + java-behavior-audit
   └─> java-conformance-wiring        ← PROGRAM EXIT GATE
```

Practical order: `1 → 2 → {3, then 5/6 partly parallel} → 4 (overlaps 5/6) → 7`.
`spec-format-doc` (3) gates both `dialect-seam` (6) and `conformance-suite` (5);
`seed-json-schema` (4) can overlap 5/6 once 3 lands. `java-conformance-wiring`
(7) is the last item and the gate that releases Tier 1 and Tier 3.

## Tier-specific risks

1. **The audit is the critical path, not the prose.** Characterizing what Java
   *actually* does (`SeedExecutor.java` corners) is the riskiest work. If
   `spec-format-doc` is authored before `java-behavior-audit` completes, it
   codifies guesses. Hard-order the audit first, bias toward executable probes.
2. **Numeric equality is a cross-language landmine seeded here.** Java normalizes
   every `Number` to `BigDecimal` via `new BigDecimal(n.toString())`
   (`SeedExecutor.java:335-338`). The spec and a dedicated conformance fixture
   must pin `1`==`1.0`==`1.00` normatively, because every downstream port
   inherits this rule.
3. **Column-name case folding.** `findRecord` lowercases result-set column names
   (`SeedExecutor.java:230`); the spec and a fixture must state the normalization
   so engines don't compute spurious or missed changes.
4. **Checksum byte-identity is fragile to line endings.** MD5 over raw file bytes
   (`SeedLoader.java:193-203`) means CRLF/LF or trailing-newline differences
   change the digest. `/conformance/**/*.yaml` LF normalization via root
   `.gitattributes` is an explicit acceptance criterion of `conformance-suite`.
5. **Seam too wide or too narrow.** The SQLite dialect is the forcing function:
   if SQLite needs something the seam can't express cleanly, the seam is wrong.
   Validate specifically against the SQLite identity/autoincrement difference vs.
   the Postgres-only `BIGINT GENERATED ALWAYS AS IDENTITY` DDL.
6. **A red exit gate is a signal, not a nuisance.** If `java-conformance-wiring`
   fails, the spec/conformance/seam disagree with Java's real behavior — fix the
   spec or audit upstream, do not paper over it in the Java runner.

## Kickoff

The keystone tier — turns Sprout's Java behavior into a product: monorepo,
behavior audit, normative spec, JSON-Schema, conformance corpus, dialect seam,
and the Java engine recertified on the seam. Everything else in the program
waits on this.

**Status:** planning — 7 child stubs scaffolded; no design or code yet.

**Pick up at:** run `/design repo-restructure` first (no deps), then
`/design java-behavior-audit` — the audit is the critical path and must finish
before `spec-format-doc` is written.

→ `.hero/planning/initiatives/sprout-foundation/spec.md`

**Files:** `src/main/java/dev/sprout/SeedExecutor.java:230,289-313,335-338`, `src/main/java/dev/sprout/SeedLoader.java:140-203`, `build.gradle.kts`
**Skip:** authoring `spec-format-doc` before the audit lands (codifies guesses).

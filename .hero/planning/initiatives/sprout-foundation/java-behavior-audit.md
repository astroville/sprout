---
title: "Java behavior audit — characterize the underspecified corners"
slug: java-behavior-audit
type: feature
status: planning
size: large
parent: sprout-foundation
depends-on: [repo-restructure]
tags: [audit, critical-path, behavior-catalog]
---
# Java behavior audit — characterize the underspecified corners

## Scope

Produce a **behavior catalog** that documents what the Java engine *actually*
does in every corner that the current code leaves implicit. This is the
critical-path item: the spec, the conformance expected-states, and every
language port inherit these decisions, so they must be pinned by reading and
exercising the real code — not by reasoning about what it "should" do. Output is
a catalog (markdown + worked examples) feeding `spec-format-doc` and the
expected-state fixtures in `conformance-suite`. No code change to the engine
beyond throwaway probes.

Corners to characterize, each with concrete code anchors:

- **Numeric normalization in `detectChanges`** — `normalize()` wraps every
  `Number` as `new BigDecimal(n.toString())` (`SeedExecutor.java:335-338`), so
  `1`/`1.0`/`1.00` compare equal in the change-detection that decides
  skip-vs-update. Document the exact equality semantics, including how scale and
  trailing zeros behave.
- **Result-set column-name lowercasing** in `findRecord`
  (`SeedExecutor.java:230`, `meta.getColumnName(c).toLowerCase()`) and how
  `detectChanges` keys off the lowercased map vs. the resolved-data keys.
- **`key` (single vs list) → `lookupValues`** for upsert/create vs. the
  explicit `match` block for deletes (`SeedFile.java:48-62`); what happens when
  a key field is absent from `data` (throws), and delete with empty match
  (skipped, `SeedExecutor.java:195-199`).
- **FK resolution** — hardcoded referenced PK `id` and local column
  `field + "_id"` (`SeedExecutor.java:289-313`, esp. line 306); nested-map
  detection (`value instanceof Map`), and the missing-referenced-row path.
- **Missing-FK → FAILED → file rollback** — `resolveReferences` throws
  `IllegalStateException`, `executeEntry` catches → `FAILED`
  (`SeedExecutor.java:144-155`), `execute` rolls back the whole file
  (`SeedExecutor.java:84-87`).
- **Null / missing-field handling** in data, key extraction, and change
  detection.
- **`create` skip-if-exists vs. `upsert` change-detection** divergence
  (`executeCreate` vs `executeUpsert`).
- **`ensure_absent` alias** for delete (`SeedLoader.java:147`).
- **Reserved-word quoting set** — the exact `RESERVED_WORDS` set and the
  `quoteIdentifier` "quote only reserved words, double-quote style" rule
  (`SeedExecutor.java:376-390`).

## Dependencies

- `repo-restructure` — the Java project must be in its new `/java` home so the
  audit references stable paths.

## Key risks

- **This is the highest-risk item in the initiative.** A wrong or incomplete
  audit silently corrupts the spec and every port. Bias toward exhaustiveness
  and toward *executable* evidence (probe tests against H2/SQLite) over reading
  alone.
- Some behavior is database-dependent (column case folding, numeric scan
  types). The audit must distinguish "Java engine logic" from "underlying JDBC
  driver behavior" so the spec can normalize the former and tolerate the latter.

## Acceptance criteria sketch

- THE SYSTEM SHALL document each listed corner with the governing code location
  and a worked input→output example.
- THE SYSTEM SHALL state, for numeric equality and column case folding, the
  normative decision (not just the observed behavior) ready to lift into the
  spec.
- THE SYSTEM SHALL enumerate every outcome (inserted/updated/deleted/
  skipped/failed) and the exact condition that produces it.
- THE SYSTEM SHALL back each non-obvious claim with an executable probe, not
  prose reasoning.

---
title: "JSON-Schema for a single seed YAML"
slug: seed-json-schema
type: feature
status: planning
size: medium
parent: sprout-foundation
depends-on: [spec-format-doc]
tags: [json-schema, validation, spec]
---
# JSON-Schema for a single seed YAML

## Context

Sprout is a YAML database-seeding engine, today only in Java
(`src/main/java/dev/sprout/`). The **Sprout Foundation** initiative
(`.hero/planning/initiatives/sprout-foundation/spec.md`) makes the *behavior* —
not the Java code — the product, so engines in Go, Rust, Python, TypeScript, and
C# can be interchangeable. The single normative document is `/spec/format.md`,
designed in `spec-format-doc`; its §3 (file structure) and §4 (entry shape) are
deliberately written so a JSON-Schema can be derived from them mechanically.

This spec is that derivation. It produces **one JSON-Schema document** —
`/spec/seed-file.schema.json` — that structurally validates a single seed YAML
file *after* it has been parsed to a JSON-equivalent document (YAML is a JSON
superset for the value shapes Sprout uses: maps, arrays, strings, numbers,
booleans, null).

The schema is a **structural gate**, not a behavioral oracle. The conformance
harness (`conformance-suite`) runs it *before* any behavioral check; each
language loader MAY run it as an optional pre-validation step before touching a
database. It encodes only what JSON-Schema can express about *shape*: which keys
exist, their types, required-ness, and the allowed value forms. Everything
semantic — FK resolution, change detection, ordering, "key fields must appear in
data" — stays in `format.md` and the engine. This boundary is stated explicitly
below and must be restated in the schema's `description` fields so no consumer
mistakes "schema-valid" for "semantically valid."

## Goal

A single draft-2020-12 JSON-Schema at `/spec/seed-file.schema.json` that, given a
seed file parsed to JSON, **accepts every structurally well-formed seed document
and rejects every structurally malformed one**, where "structural" is precisely
the subset of `format.md` §3–§4 that JSON-Schema can express. "Done" = the
drafted skeleton in this spec validates the hand-written accept/reject fixture
matrix (also below), the schema declares draft 2020-12, and the spec states —
and the schema's descriptions restate — exactly which rules are schema-enforced
versus engine-enforced.

## Kickoff

A draft-2020-12 JSON-Schema (`/spec/seed-file.schema.json`) that structurally
validates one parsed seed YAML file — the gate the conformance harness and each
language loader run before any behavioral/DB check. Encodes `format.md` §3–§4:
`dependsOn`, the `seed` table→entries map, entry `key`/`action`/`data`/`match`,
and the scalar-or-scalar-map FK value shape. Structural only; semantics stay in
`format.md`.

**Status:** planning — design complete; the full annotated schema skeleton and an
accept/reject fixture matrix live in this spec, so delivery is mechanical.

**Pick up at:** `/deliver seed-json-schema` — write
`/spec/seed-file.schema.json` from the "Drafted schema skeleton" section verbatim,
then run the fixture matrix in "Validation" against it with any draft-2020-12
validator (e.g. `ajv` with `--spec=draft2020`). `/spec/` is created by
`repo-restructure`; do not create it here.

→ `.hero/planning/initiatives/sprout-foundation/seed-json-schema.md`

**Files:** `.hero/planning/initiatives/sprout-foundation/spec-format-doc.md` (the
§3/§4 contract this encodes), `.hero/knowledge/java-behavior-catalog.md` (§3–§5
ground truth)
**Skip:** trying to validate FK resolvability, "key in data", numeric equality, or
ordering in the schema — JSON-Schema can't, and those are engine-level checks
listed explicitly below.

## Approach

### Dialect: JSON-Schema draft 2020-12

Declare `"$schema": "https://json-schema.org/draft/2020-12/schema"`. Rationale:

- Mature validators exist in every target language: `networknt/json-schema-validator`
  (Java), `santhosh-tekuri/jsonschema` (Go), `jsonschema`/`boon` (Rust),
  `jsonschema` (Python), `ajv` (Node/TS), and `JsonSchema.Net` (C#) all support
  2020-12.
- 2020-12 is the current IETF-track dialect and gives clean `prefixItems`,
  `$defs`, and unified `items` semantics. The schema here does not actually need
  2020-12-only features (it would also express in draft-07), but standardizing on
  the latest well-supported dialect avoids a later migration and matches an
  acceptance criterion that one dialect is declared for all five languages.

**Tradeoff / compatibility note.** If a target ecosystem's validator lags on
2020-12, the fallback is draft-07 — the schema body is written to be
draft-07-portable (no 2020-12-exclusive keywords in the structural core). This is
called out so a port is never blocked: changing only the `$schema` URI and
`$defs`→`definitions` is a mechanical down-port. We commit to 2020-12 as the
contract; draft-07 is the documented escape hatch, not a second supported dialect.

### The two awkward shapes, and how they're modeled

**1. `key` is string OR list-of-strings.** Modeled as `oneOf: [ {type: string},
{type: array, items: {type: string}} ]`. JSON-Schema expresses this cleanly.
(Empty array is structurally allowed by the schema; "a key list must be
non-empty and its fields present in data" is an engine check — see boundary.)

**2. FK directive value shape.** Inside `data`, a value is either a **scalar**
(string / number / boolean / null) or a **nested map whose values are all
scalars** (the FK directive, `format.md` §8). Modeled as a reusable `$def`
`dataValue`:

```
dataValue = oneOf:
  - scalar            (string | number | boolean | null)
  - object with additionalProperties: scalar   (the FK directive)
```

The schema enforces *one level* of nesting only — an FK directive's inner values
must be scalars, which matches §8's "FK criteria values MUST be scalars; no
nested-map recursion." A value that is an array, or an object-of-objects, is
structurally rejected. This is the one place the schema usefully catches a
semantic-adjacent error (non-scalar FK criteria) at the structural layer.

### `action`: lowercase enum, case-normalization is the engine's job

`format.md` §4 says `action` matching is **case-insensitive** and `ensure_absent`
is an alias of `delete`. JSON-Schema `enum` is **case-sensitive**. Two options
were considered:

- **(A) Lowercase canonical enum** — `enum: ["upsert","create","delete","ensure_absent"]`
  plus a `description` stating that the engine lowercases `action` before
  matching, so `Upsert`/`DELETE` are valid at runtime even though the schema's
  enum lists only lowercase forms.
- **(B) Case-insensitive `pattern`** — e.g.
  `pattern: "^(?i)(upsert|create|delete|ensure_absent)$"`.

**Decision: (A), the lowercase enum.** Reasons: (1) the enum is
self-documenting — a reader sees the exact canonical set, which a regex obscures;
(2) `(?i)` inline-flag support is **not portable** across JSON-Schema regex
engines (ECMA-262 `RegExp` used by `ajv` does not honor inline `(?i)`; some
validators reject it), so a case-insensitive pattern would behave differently per
language — exactly the divergence this contract exists to prevent; (3) the
schema is a *structural* gate, and "accept `DELETE` as well as `delete`" is a
*normalization* rule that already lives in the engine (§4). Listing only the
canonical lowercase values and documenting that the engine normalizes case keeps
the schema honest about what it checks.

**Consequence (stated in the schema description and here):** a seed file using
`action: Upsert` is **valid to the engine but will FAIL this schema's enum**. The
schema therefore validates the *canonical* form. The conformance corpus MUST
author fixtures in canonical lowercase; if a loader wants to pre-validate
real-world mixed-case files, it normalizes `action` to lowercase *before*
schema validation, or treats an enum failure on `action` as advisory. This is the
deliberate, documented seam between case-sensitive schema and case-insensitive
engine.

### Conditional requirements (if/then on `action`)

JSON-Schema *can* express some of `format.md`'s conditional structure:

- **`data` is required for upsert/create.** The default action is `upsert`
  (§4), so the conditional must cover both "`action` absent" and
  "`action ∈ {upsert, create}`". Expressed as: `if` the entry has **no**
  `action` **or** `action` is one of the create-ish values, `then` `data` is
  required. Because "absent OR in set" is awkward in a single `if`, the cleanest
  portable encoding is **two `allOf` branches**:
  - branch 1: `if {required:[action], properties:{action:{enum:[delete,ensure_absent]}}}` → (no extra requirement on data)
  - branch 2: `if {not:{required:[action]}}` OR `action ∈ {upsert,create}` → `then {required:[data]}`

  In practice this reduces to: **`then: {required: [data]}`** whenever the action
  is not a delete-form. The skeleton below implements it with an `allOf` of two
  `if/then` clauses keyed on the delete-forms, which is the portable shape.

- **`match` meaningful for delete.** The schema can *permit* `match` and note it
  is only consumed by delete actions, but it MUST NOT *require* `match` for
  delete: §5 says an empty/absent `match` on delete is a valid no-op (→ SKIPPED),
  not an error. So `match` stays optional for all actions. The schema's job here
  is limited to "`match`, if present, is an object of scalars."

What the schema **deliberately does not** conditionalize (engine-level, see
boundary): "every `key` field appears in `data`", "FK referenced row exists",
"key list non-empty", numeric/decimal equality, case-folding, ordering. These
are semantic and JSON-Schema cannot reach them.

### Top-level shape

```
root (object)
├─ dependsOn   : optional, array of strings
├─ seed        : required, object (table-name → array of entry)
│                 additionalProperties: { type: array, items: entry }
└─ (unknown top-level keys: allowed — §3 mandates "ignore unknown top-level keys",
    so additionalProperties is NOT false at the root)
```

`format.md` §3 mandates **ignoring** unknown top-level keys for
forward-compatibility. The schema honors that by **not** setting
`additionalProperties: false` at the root, and by **not** setting it on the
entry object either (a future field must not be a hard schema rejection). This is
a forward-compatibility decision: the schema validates the *known* structure and
is permissive about additions, mirroring the engine's "ignore unknown" rule.
(Stated as a risk below: permissiveness means a typo'd top-level key like
`dependson` passes — the engine ignores it too, so schema and engine agree, but a
linter layer could later warn. Out of scope here.)

## Changes

The single build artifact is `/spec/seed-file.schema.json`. Delivery writes that
one file from the "Drafted schema skeleton" section below, then validates it
against the fixture matrix. `/spec/` is created by `repo-restructure`; do **not**
create it as part of this spec.

1. **Author `/spec/seed-file.schema.json`** from the drafted skeleton verbatim.
   - Declare `$schema` draft 2020-12 and a stable `$id`
     (`https://sprout.dev/spec/seed-file.schema.json`).
   - Root: `type: object`, `required: [seed]`, `dependsOn` + `seed` properties,
     `additionalProperties` left permissive (ignore-unknown).
   - `$defs`: `entry`, `key`, `scalar`, `dataValue`, `scalarMap`.
   - Embed `description` strings that restate the schema-vs-engine boundary on the
     root, on `action`, on `dataValue`, and on `match`.
2. **Cross-check** the schema against `format.md` §3–§4 field-by-field
   (the table in "Validation").
3. **Run the accept/reject fixture matrix** (in "Validation") with a
   draft-2020-12 validator; every row must produce the expected verdict.

## Drafted schema skeleton

Delivery transcribes this into `/spec/seed-file.schema.json`. It is complete and
load-bearing; fill nothing in beyond it.

```json
{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "$id": "https://sprout.dev/spec/seed-file.schema.json",
  "title": "Sprout seed file",
  "description": "STRUCTURAL schema for a single Sprout seed file parsed to JSON. Validates shape only (keys, types, required-ness, allowed value forms) per /spec/format.md §3-§4. It does NOT validate semantic rules - FK resolvability, 'key fields must appear in data', numeric/decimal equality, case-folding, or ordering - which are engine-level checks. Schema-valid does NOT mean semantically valid.",
  "type": "object",
  "required": ["seed"],
  "properties": {
    "dependsOn": {
      "description": "Optional list of seed-file names (extension-stripped) this file depends on. format.md §3/§13. Cycle detection and 'target must exist' are engine checks, not schema checks.",
      "type": "array",
      "items": { "type": "string" }
    },
    "seed": {
      "description": "Required map of table-name -> array of entries. Table order is significant (document order) but JSON object key order is not expressible in JSON-Schema; ordering is an engine concern (format.md §13).",
      "type": "object",
      "additionalProperties": {
        "type": "array",
        "items": { "$ref": "#/$defs/entry" }
      }
    }
  },
  "additionalProperties": true,
  "$defs": {
    "scalar": {
      "description": "A leaf value: string, number, boolean, or null.",
      "type": ["string", "number", "boolean", "null"]
    },
    "scalarMap": {
      "description": "An object whose values are all scalars. Used for FK directives (format.md §8) and for match (format.md §4/§5).",
      "type": "object",
      "additionalProperties": { "$ref": "#/$defs/scalar" }
    },
    "key": {
      "description": "Identity columns sourced from data (upsert/create). A single column name or an ordered list of column names. Key-list non-emptiness and 'each key field present in data' are ENGINE checks, not schema checks (format.md §4).",
      "oneOf": [
        { "type": "string" },
        { "type": "array", "items": { "type": "string" } }
      ]
    },
    "dataValue": {
      "description": "A value inside data. Either a scalar, OR an FK directive: a nested map whose values are all scalars (format.md §8). One level of nesting only - the engine treats a map value as an FK lookup and forbids non-scalar FK criteria. Arrays and objects-of-objects are rejected structurally.",
      "oneOf": [
        { "$ref": "#/$defs/scalar" },
        { "$ref": "#/$defs/scalarMap" }
      ]
    },
    "entry": {
      "description": "One seed entry. action defaults to 'upsert' (format.md §4). data is required for upsert/create (enforced below). match is consumed only by delete/ensure_absent and is always optional.",
      "type": "object",
      "properties": {
        "key": { "$ref": "#/$defs/key" },
        "action": {
          "description": "Canonical lowercase action. The engine matches action case-insensitively, so 'Upsert'/'DELETE' are valid at runtime but are NOT listed here - JSON-Schema enums are case-sensitive. Validate canonical (lowercase) form; normalize to lowercase before schema validation if pre-validating mixed-case files. ensure_absent is an alias of delete.",
          "type": "string",
          "enum": ["upsert", "create", "delete", "ensure_absent"]
        },
        "data": {
          "description": "Column-to-value map. A scalar value is written directly; a map value is an FK directive (format.md §8).",
          "type": "object",
          "additionalProperties": { "$ref": "#/$defs/dataValue" }
        },
        "match": {
          "description": "Identity columns for delete (format.md §5). Object of scalars. Optional for all actions; an empty/absent match on delete is a valid no-op (SKIPPED), so it is never required.",
          "$ref": "#/$defs/scalarMap"
        }
      },
      "additionalProperties": true,
      "allOf": [
        {
          "description": "data is required unless the action is a delete-form. Default action is upsert, so an entry with no action also requires data.",
          "if": {
            "not": {
              "properties": {
                "action": { "enum": ["delete", "ensure_absent"] }
              },
              "required": ["action"]
            }
          },
          "then": { "required": ["data"] }
        }
      ]
    }
  }
}
```

Note on the `allOf`/`if` shape: the `if` matches "this is **not** a delete-form
entry" (no `action` key, or `action` is `upsert`/`create`). For those, `data` is
required. Delete-forms (`delete`/`ensure_absent`) carry no `data` requirement.
This is the portable encoding of §4's "data required for upsert/create" using
only draft-07-compatible keywords (`if`/`then`/`not`/`required`/`enum`).

## What the schema validates vs. what it deliberately doesn't

**Schema-enforced (structural):**

- `seed` is present and is an object of `table → array`.
- `dependsOn`, if present, is an array of strings.
- Each entry is an object; `key` (if present) is a string or array of strings;
  `action` (if present) is one of the four canonical lowercase values; `data`
  (if present) is an object; `match` (if present) is an object of scalars.
- Each `data` value is a scalar **or** a one-level map of scalars (the FK
  directive shape) — arrays and deeper nesting are rejected.
- `data` is required when the entry is not a delete-form (covers the
  default-upsert case).

**Engine-enforced (out of schema scope — restate in `format.md`, not here):**

- Every `key` field is present in `data` (§4) — schema cannot cross-reference
  `key` values against `data` keys.
- Key list is non-empty / `key` required at all for upsert/create — §4 makes
  `key` *required* semantically, but the schema keeps it optional so a delete-only
  entry (no `key`) is structurally valid; "key required for upsert/create" is the
  engine's check.
- FK referenced row exists; FK lookup table = field name; PK defaults to `id`
  (§8).
- Case-insensitive `action` matching and `ensure_absent`→`delete` aliasing (§4) —
  the schema validates canonical lowercase only.
- Numeric/decimal value equality, null/missing, string-vs-numeric (§6).
- Column/field case-folding (§7).
- `record_key` serialization, metadata tables, checksum (§11–§12).
- Discovery, manifest parsing, topological ordering, cycle/missing-dependency
  errors (§13) — `dependsOn` *shape* is checked; *resolvability* is not.
- Identifier quoting and the dialect seam (§14).
- Within-`seed` table ordering and within-table entry ordering — JSON object key
  order is not expressible in JSON-Schema; ordering is engine/document-order
  (§13).

The boundary is a hard line: **this schema is the structural pre-gate the
conformance harness runs before behavioral checks; all semantic behavior lives in
`format.md` and the engine.** Each `description` field above restates the
relevant slice of this boundary so a consumer reading only the schema cannot
mistake structural validity for semantic validity.

## How conformance and each language loader consume it

- **Conformance suite (`conformance-suite`).** The harness runs this schema as
  **stage 0** against every fixture's seed file(s) *before* loading them into the
  SQLite reference DB and comparing expected state. A fixture that is meant to
  test *structural rejection* (e.g. `key` is a number, unknown `action` form,
  `data` value is an array) asserts the schema **rejects** it; a fixture meant to
  test *behavior* must first **pass** the schema. The corpus authors fixtures in
  canonical lowercase `action` so the case-sensitive enum holds.
- **Language loaders (Java, Go, Rust, Python, TS, C#).** Schema pre-validation is
  **optional** for engines — `format.md`'s hard-failure rules (unknown action →
  load error, bad `key` type → error) are the *normative* gate, and an engine MAY
  rely solely on those. A loader MAY additionally run this schema as a fast,
  language-native structural check to produce a friendlier "malformed seed file"
  error before any DB access. Because the schema is permissive about unknown keys
  (matching §3's ignore-unknown rule) and validates canonical `action` only, an
  engine that pre-validates must lowercase `action` first or treat an `action`
  enum miss as advisory rather than fatal. The schema is a **convenience and a
  conformance gate, not a replacement for the engine's normative load-time
  checks.**

## Acceptance Criteria

- THE SYSTEM SHALL declare JSON-Schema dialect draft 2020-12 via `$schema`, a
  dialect with mature validators in Java, Go, Rust, Python, and Node/TS (and C#).
- WHEN a structurally well-formed seed document (after YAML→JSON) is validated
  THE SYSTEM SHALL accept it.
- IF a seed document omits the required `seed` key, or `seed` is not an object of
  `table → array`, THEN THE SYSTEM SHALL reject it.
- THE SYSTEM SHALL accept both the string form and the array-of-strings form of
  `key`.
- IF `key` is any type other than string or array-of-strings THEN THE SYSTEM
  SHALL reject the entry.
- THE SYSTEM SHALL accept `upsert`, `create`, `delete`, and `ensure_absent` as
  `action` values and SHALL reject any other `action` string.
- THE SYSTEM SHALL accept a `data` value that is a scalar (string/number/boolean/
  null) or a one-level map whose values are all scalars (the FK directive shape).
- IF a `data` value is an array, or a map containing a non-scalar value, THEN THE
  SYSTEM SHALL reject the entry.
- IF an entry is not a delete-form (action absent, `upsert`, or `create`) and has
  no `data` THEN THE SYSTEM SHALL reject the entry.
- THE SYSTEM SHALL permit unknown top-level keys and unknown entry keys (the
  ignore-unknown forward-compatibility rule of format.md §3).
- THE SYSTEM SHALL state, in the spec and in the schema's `description` fields,
  which rules are schema-enforced (structural) and which are engine-enforced
  (semantic), so a consumer cannot mistake schema-valid for semantically valid.
- THE SYSTEM SHALL NOT attempt to validate FK resolvability, "key fields present
  in data", numeric equality, case-folding, or ordering — these are explicitly
  engine-level.

## Boundaries

- **Not** authoring `/spec/format.md` — that is `spec-format-doc`. This schema
  *follows* §3–§4; if the format changes, the format leads and the schema is
  re-derived.
- **Not** creating the `/spec/` directory — `repo-restructure` does that. This
  schema file is the *delivery* artifact written into it.
- **Not** validating semantic rules (FK resolution, change detection, ordering,
  "key in data") — engine-level, enumerated above.
- **Not** building the conformance fixtures, the SQLite reference schema, the
  expected-state format, or the runner — that is `conformance-suite`. This spec
  only defines how that harness *consumes* the schema (stage 0).
- **Not** wiring the schema into the Java engine or any loader as a mandatory
  step — pre-validation is optional; the normative gate is `format.md`'s
  load-time checks.
- **Not** introducing a second supported dialect — draft-07 is documented only as
  a mechanical down-port escape hatch, not a maintained alternative.
- **Not** validating `seeds.list` or the manifest — that is a separate text
  format, not a seed YAML document.

## Risks

- **`if`/`then`/`not` portability.** The conditional `data`-required encoding uses
  `if`/`then`/`not` with `enum`. These are draft-07+ and broadly supported, but
  the *exact* semantics of `not` around `required` must be tested on each target
  validator. Mitigation: the fixture matrix below exercises every conditional
  branch; run it on at least `ajv` (Node) and one JVM validator at delivery.
- **Case-sensitive enum vs case-insensitive engine.** A real-world file with
  `action: Upsert` is engine-valid but schema-invalid. If a loader makes schema
  pre-validation *fatal* without lowercasing first, it would wrongly reject a
  valid file. Mitigated by (a) the explicit `action` description, (b) the
  "normalize-first or treat-as-advisory" rule in the consumption section, and (c)
  the corpus authoring fixtures in lowercase. This is the single sharpest
  schema-vs-engine seam — keep it documented.
- **Permissive `additionalProperties` hides typos.** Ignoring unknown keys means
  `dependson` (lowercase 'o') or a misspelled entry field passes the schema *and*
  is ignored by the engine — consistent, but silent. Accepted deliberately to
  honor §3's ignore-unknown rule; a future opt-in "strict lint" mode could set
  `additionalProperties: false`, but that is out of scope and would not be the
  conformance schema.
- **FK shape under-constraint.** The schema allows an FK directive's inner map to
  be empty (`category: {}`). §8 makes empty criteria a semantic concern (the
  engine's lookup behavior); the schema only guarantees inner values are scalars.
  Documented as engine-level.
- **Schema drift from `format.md`.** If §3/§4 change after this schema ships, the
  two can silently diverge. Mitigation: `conformance-suite` runs the schema as
  stage 0, so a format change that breaks a fixture surfaces immediately; treat
  the schema as a derived artifact and re-run the field-by-field cross-check on
  any §3/§4 edit.

## Validation

**Field-by-field cross-check against `format.md` §3–§4.** Confirm each row:

| format.md rule | Schema encoding |
|---|---|
| `dependsOn` optional, list of strings | `dependsOn: {type: array, items: {type: string}}`, not in `required` |
| `seed` required, table → list of entries | `required: [seed]`; `seed.additionalProperties: {type: array, items: entry}` |
| unknown top-level keys ignored | root `additionalProperties: true` |
| `key` string or list of strings | `$defs.key.oneOf` |
| `action` optional, default upsert, canonical set | `action.enum` (lowercase 4); optional; description notes default + case |
| `ensure_absent` alias | present in enum; aliasing is engine, noted in description |
| `data` map; FK directive = map value | `data.additionalProperties: dataValue` |
| FK criteria values scalar-only | `dataValue` = scalar OR `scalarMap` (no deeper nesting) |
| `match` map of scalars, delete-only, optional | `match: scalarMap`, optional |
| data required for upsert/create | `allOf` `if`(not delete-form)`then` required `data` |

**Accept/reject fixture matrix.** Run each with a draft-2020-12 validator; the
verdict column is the assertion.

| # | Document (YAML shown; validate as JSON) | Verdict |
|---|---|---|
| 1 | `seed: {category: [{key: code, data: {code: x}}]}` | accept |
| 2 | `seed: {p: [{key: [t, code], data: {t: 1, code: x}}]}` | accept (composite key) |
| 3 | `dependsOn: [V01]` + valid seed | accept |
| 4 | `{category: [...]}` (no `seed`) | reject (missing seed) |
| 5 | `seed: {category: {key: code}}` (table value not array) | reject |
| 6 | entry `key: 7` | reject (key not string/array) |
| 7 | entry `key: [1, 2]` (array of numbers) | reject |
| 8 | entry `action: Upsert` | reject (case-sensitive enum — documented seam) |
| 9 | entry `action: merge` | reject (unknown action) |
| 10 | entry `action: ensure_absent, match: {code: x}` | accept |
| 11 | upsert entry with no `data` | reject (data required) |
| 12 | entry no `action`, no `data` | reject (default upsert ⇒ data required) |
| 13 | `action: delete, match: {code: x}` no `data` | accept (delete needs no data) |
| 14 | `action: delete` no `match`, no `data` | accept (empty match is engine no-op) |
| 15 | `data: {category: {code: electronics}}` (FK directive) | accept |
| 16 | `data: {tags: [a, b]}` (array value) | reject (not scalar / not scalar-map) |
| 17 | `data: {ref: {inner: {deep: 1}}}` (object-of-objects) | reject (FK criteria not scalar) |
| 18 | `data: {price: 1300, name: x, flag: true, note: null}` (scalars) | accept |
| 19 | `dependsOn: "V01"` (string not array) | reject |
| 20 | extra top-level key `meta: {}` alongside valid seed | accept (ignore-unknown) |

Delivery passes when all 20 rows produce the listed verdict and the field-by-field
table matches. Recommended: `ajv-cli` (`ajv validate --spec=draft2020 -s
seed-file.schema.json -d <fixture>.json`) plus one JVM validator to de-risk the
`if`/`then`/`not` portability concern.

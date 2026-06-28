---
title: "Groovy support — reuse the Java engine (docs + optional thin convenience layer)"
slug: groovy-wrapper-spec
type: feature
status: done
size: small
parent: sprout-tier3
depends-on: [java-conformance-wiring]
tags: [groovy, jvm, wrapper, design-only]
---
# Groovy support — reuse the Java engine (docs + optional thin convenience layer)

## Summary

**Honest assessment up front: this needs almost no code.** Groovy runs on the
JVM and calls Java directly, so the corrected Java engine
(`java-conformance-wiring`) is *already* a fully working Groovy seeding library.
A Groovy or Grails app adds the `dev.sprout:sprout` dependency and calls
`Sprout.apply(connection)` — that line compiles and runs from Groovy unchanged.
There is **no port, no second engine, no separate conformance run**. Correctness
is inherited byte-for-byte from the Java conformance gate.

So the real question this spec answers is: *given that "just use the Java lib"
already works, how much should we build?* The answer is a deliberately small
ladder:

1. **Always: docs.** A short Groovy/Grails usage guide showing the dependency
   coordinate, the `Sprout.apply(conn)` call, and — the one genuinely
   Groovy-specific wrinkle — how to get a JDBC `Connection` out of a
   `groovy.sql.Sql` instance (`sql.connection`) or a `DataSource`. This is the
   load-bearing deliverable. It is sufficient for the majority of callers.
2. **Optional, only if it earns its keep: a thin convenience facade** — one
   small Groovy class (`SproutGroovy`) adding idiomatic sugar (closure/map
   config, `Sql`/`DataSource` overloads) that delegates **directly** to the Java
   static methods. It adds *zero* seeding behavior. Every value it hands the Java
   engine is the same value a Java caller would pass.

**Recommendation: ship the docs; ship the facade only as a small, clearly
optional convenience.** The facade's entire job is to save a Groovy caller from
writing `sql.connection` and to let them configure via a map/closure instead of
constructing a `SeedLoader`. That is real but minor ergonomics. If review judges
it doesn't earn a maintained artifact, **docs-only is a complete and defensible
delivery** — say so explicitly rather than building a wrapper nobody needs.

This spec is intentionally **much smaller than a port spec**: no loader, no
executor, no dialect seam, no separate conformance runner. If Hero's size
heuristic weights it as anything above `small`, that is the heuristic
over-counting a doc-plus-thin-shim task — flag it (see Risks).

## Goals

- Establish, in writing, that **Groovy support is the Java artifact** — Groovy
  apps depend on `dev.sprout:sprout` and call `Sprout.apply(connection)`
  directly; no re-implementation.
- Produce a **Groovy/Grails usage guide** covering the dependency coordinate
  (Gradle, Maven, `@Grab`), the caller-owns-the-connection contract inherited
  unchanged from Java, and the `groovy.sql.Sql` → `Connection` interop.
- Decide and document the **minimal useful convenience surface** — recommend the
  smallest facade that adds real ergonomic value, and state plainly when
  docs-only suffices.
- Make the **conformance posture** explicit: conformance is **inherited** from
  the Java engine; this spec certifies **nothing** beyond a smoke test that the
  facade (if built) calls through without perturbing values.
- Keep the spec and any artifact small enough that the cost of maintaining it
  never exceeds the ergonomics it buys.

Non-goals are under **Boundaries**.

## The reuse model — Groovy *is* the Java engine

The Java public surface (`src/main/java/dev/sprout/Sprout.java`) is four static
methods, all caller-owns-the-connection, all directly callable from Groovy:

```java
List<FileResult> apply(Connection connection)                       // manifest-driven (db/seed/seeds.list)
List<FileResult> apply(Connection connection, SeedLoader loader)    // explicit loader
List<FileResult> apply(Connection connection, List<SeedFile> files) // pre-built files
List<FileResult> forceApply(Connection connection)                  // bypass checksum skip
```

From Groovy, the no-facade path is already idiomatic enough to ship as the
**baseline**:

```groovy
@Grab('dev.sprout:sprout:0.1.0')           // or a Gradle/Maven dependency
import dev.sprout.Sprout
import groovy.sql.Sql

def sql = Sql.newInstance(url, user, pass, 'org.postgresql.Driver')
try {
    def results = Sprout.apply(sql.connection)   // sql.connection unwraps the JDBC Connection
    results.each { fr -> println "${fr.fileName()}: ${fr.count(/*…*/)}" }
} finally {
    sql.close()
}
```

Key facts this spec pins down:

- **The dialect is selected by the Java engine** from connection metadata
  (per `java-conformance-wiring`'s detection table: SQLite → SQLite dialect,
  PostgreSQL/H2 → Postgres dialect, unknown → Postgres default). Groovy callers
  inherit this with no extra work. A Groovy caller wanting deterministic control
  uses the same explicit-dialect overload a Java caller would (the facade may
  surface it; it does not invent it).
- **Caller owns the connection / transaction boundary.** The engine restores the
  caller's autocommit mode but does not open or close the connection. Groovy
  docs must state this — a `groovy.sql.Sql` owner must keep the `Sql` (and thus
  the connection) alive across the `apply` call and close it themselves.
- **No value marshaling on the happy path.** Passing `sql.connection` hands the
  engine the identical `java.sql.Connection` a Java caller would. Nothing Groovy
  about the call reaches the engine's value-comparison, checksum, or
  change-detection paths, because those operate on the YAML files and the DB, not
  on the caller's argument types.

Because the engine is the certified Java engine, **there is no separate engine to
certify.** The 18 conformance cases are owned by `java-conformance-wiring` and
run against Java; Groovy does not re-run them and gains nothing by doing so.

## The convenience surface (minimal) and its rationale

The facade is **optional sugar over the four static methods**, in one small
Groovy class `dev.sprout.groovy.SproutGroovy` (separate package so it never
shadows the Java entry point). It adds **no seeding behavior**. Each method is a
one-line delegate. The recommended surface is the *smallest set that removes real
friction*:

| Convenience | What it adds | Delegates to |
|---|---|---|
| `SproutGroovy.apply(Sql sql)` | Unwraps `sql.connection` so callers don't have to remember it | `Sprout.apply(sql.connection)` |
| `SproutGroovy.apply(DataSource ds)` | Borrows a connection from the pool, applies, returns it | `ds.connection.withCloseable { Sprout.apply(it) }` |
| `SproutGroovy.apply(Connection c)` | Pass-through for parity / discoverability | `Sprout.apply(c)` |
| `SproutGroovy.forceApply(Sql\|DataSource\|Connection)` | Same unwrap convenience for the checksum-bypass path | `Sprout.forceApply(...)` |
| Closure/map config (only if a config object is wanted) | `apply(sql) { basePath 'db/seed'; manifest 'seeds.list' }` builds a `SeedLoader` and delegates | `Sprout.apply(conn, loader)` |

Design constraints on the facade:

- **It is a marshaling-free shim.** It must hand the Java engine exactly the
  values a Java caller would. **GString hazard (chief marshaling risk):** if a
  closure-config DSL captures user strings (base path, manifest name, file
  contents) and they arrive as `GString` rather than `String`, the facade MUST
  coerce them with `.toString()` **before** they reach `SeedLoader`/`SeedFile`,
  so the bytes that feed the checksum and the keys that feed change-detection are
  identical to the Java path. A `GString` leaking into the checksum or
  change-detection path could perturb behavior — coerce at the facade boundary.
- **It returns the Java result types unchanged** (`List<FileResult>`), so Groovy
  callers iterate them with normal Groovy idioms (`.each`, `.findAll`) without a
  parallel result model.
- **It does not reach into the engine.** Anything the facade "wants" that the
  engine can't already do is a signal to push it into the Java engine, not to
  grow the wrapper.

**Recommendation on scope of the facade:** ship the `Sql`/`DataSource`/`Connection`
overloads (the genuine ergonomic win — unwrapping `sql.connection` and
pool-borrow-and-return). Treat the closure/map config DSL as **optional and
deferrable** — it is nice but the existing `SeedLoader` is already constructible
from Groovy, so the DSL is sugar on sugar. If the facade is cut entirely,
docs-only still delivers the goal.

## Packaging recommendation

Two viable shapes:

- **(A) Docs-only.** No new artifact. Groovy/Grails apps depend on
  `dev.sprout:sprout` directly. The deliverable is the usage guide. Zero
  maintenance surface, zero version-skew risk.
- **(B) Small Groovy artifact** `dev.sprout:sprout-groovy` that depends on (and
  transitively pulls) `dev.sprout:sprout`, containing only `SproutGroovy`. Pin
  the transitive `sprout` dependency to the **exact** Java engine version so the
  wrapper and engine versions never diverge (a wrapper built against an older
  engine would silently ship stale behavior).

**Recommendation: start at (A) docs-only; promote to (B) only if the
`Sql`/`DataSource` ergonomics prove worth a maintained, separately-versioned
artifact.** Most Groovy callers are well served by (A): `Sprout.apply(sql.connection)`
is a single readable line. (B) earns its keep only if the convenience overloads
see real use. If (B) is built, it is a **thin** artifact — one class, no engine
code — and its version tracks `sprout` lockstep. Document the chosen coordinate
for Gradle (`implementation 'dev.sprout:sprout-groovy:<v>'`), Maven, and Grape
(`@Grab('dev.sprout:sprout-groovy:<v>')`); under (A) document `dev.sprout:sprout`
for those same three.

An optional **Gradle task** to run seeds at build/bootstrap (e.g. a
`sproutSeed` task that opens a configured `DataSource` and calls the facade) is
**deferrable convenience, not core** — list it as a documented recipe in the
guide rather than a shipped plugin, unless a concrete consumer asks for it.

## Verification

Verification is deliberately thin because correctness is inherited:

- **Inherited conformance (no re-run).** State explicitly that the 18 conformance
  cases are owned and run by `java-conformance-wiring` against the Java engine.
  Groovy does **not** re-run them; doing so would test the Java engine through a
  Groovy caller and certify nothing new.
- **Pass-through smoke test (only if the facade is built).** A single Spock (or
  plain Groovy) test proving the facade calls *through* to the Java engine
  without semantic drift:
  - `SproutGroovy.apply(sql)` against an in-memory DB applies a tiny seed and
    returns the **same** `FileResult` outcomes that `Sprout.apply(sql.connection)`
    returns for the identical input (facade adds nothing, drops nothing).
  - A GString-valued config path (if the closure DSL ships) produces a checksum
    **identical** to the `String`-valued path — proving the `.toString()`
    coercion prevents marshaling drift.
  - `SproutGroovy.apply(DataSource)` borrows and returns the pooled connection
    (connection not left open).
- **Docs validation.** The usage-guide snippets compile/run against the published
  `dev.sprout:sprout` coordinate (a copy-paste check, not a test suite).

If the delivery is docs-only, verification reduces to the docs-validation bullet
plus a statement that conformance is inherited — there is no facade to smoke-test.

## Acceptance Criteria

- THE SYSTEM SHALL document that Groovy support is provided by depending on the
  Java `dev.sprout:sprout` artifact and calling `Sprout.apply(connection)`
  directly, with no re-implementation of any seeding behavior.
- THE SYSTEM SHALL provide a Groovy/Grails usage guide covering the dependency
  coordinate (Gradle, Maven, Grape `@Grab`), the caller-owns-the-connection
  contract inherited from Java, and obtaining a JDBC `Connection` from a
  `groovy.sql.Sql` (`sql.connection`) or a `DataSource`.
- THE SYSTEM SHALL state that conformance is **inherited** from the Java engine
  and that no separate Groovy engine is implemented or certified.
- WHERE a Groovy convenience facade IS shipped THE SYSTEM SHALL implement it as a
  thin delegate (`Sql`/`DataSource`/`Connection` overloads) that adds no seeding
  behavior and returns the Java `FileResult` types unchanged.
- IF a convenience config DSL passes user strings as `GString` THEN THE SYSTEM SHALL coerce them to `String` at the facade boundary before they reach `SeedLoader`/`SeedFile`, so checksum and change-detection see the identical values a Java caller would pass.
- WHERE the facade IS shipped THE SYSTEM SHALL verify it with a pass-through smoke
  test proving identical `FileResult` outcomes (and identical checksums for any
  GString-vs-String config path) relative to the direct `Sprout.apply` call —
  NOT a re-run of the 18 conformance cases.
- IF a separately-versioned `sprout-groovy` artifact IS published THEN THE SYSTEM SHALL pin its transitive dependency to the exact `dev.sprout:sprout` engine version so wrapper and engine cannot drift.
- THE SYSTEM SHALL remain a `small`-shaped spec (docs + optional thin shim), and
  SHALL flag if Hero's size heuristic weights it higher than the work warrants.

## Boundaries

- **Not** porting or re-implementing the engine in Groovy. There is no Groovy
  loader, executor, dialect seam, change-detection, or checksum code — all of
  that is the Java engine's, consumed unchanged.
- **Not** running a separate Groovy conformance suite. The 18-case corpus is
  owned by `java-conformance-wiring` and run against Java; Groovy inherits the
  result.
- **Not** adding seeding behavior, actions, entry fields, dialects, or FK
  configurability via the facade. Anything the facade "needs" beyond the Java API
  is pushed into the Java engine, not the wrapper.
- **Not** building a Grails plugin or a shipped Gradle plugin — a `DataSource`
  bootstrap recipe in the docs is the ceiling unless a concrete consumer asks.
- **Not** changing the Java public API. The facade delegates to the existing
  static methods; it does not require new Java overloads (if it wants the
  explicit-dialect overload, that overload is `java-conformance-wiring`'s, not
  this spec's).

## Risks

- **Chief risk: building a wrapper nobody needs.** The honest baseline —
  `Sprout.apply(sql.connection)` from Groovy — already works and reads cleanly.
  The facade must *earn its keep* by removing real friction (the `sql.connection`
  unwrap, pool borrow-and-return) and nothing more. If review can't point to a
  concrete ergonomic win, **ship docs-only and don't build the facade.** A thin
  maintained artifact that duplicates a one-liner is negative value. This spec's
  recommendation (docs-first, facade optional) is structured precisely to avoid
  this.
- **Scope inflation toward a port.** The temptation to "make it properly
  Groovy-native" by reimplementing parts of the engine. Guardrail: the facade is
  one class of one-line delegates; any behavior request routes to the Java
  engine.
- **GString / dynamic-type marshaling drift.** Groovy's `GString`, `BigDecimal`
  literals, and `Map` coercions could perturb the values the engine sees if a
  config DSL forwards them un-coerced. The facade MUST coerce to plain
  `String`/`Connection` at its boundary so the engine receives Java-identical
  inputs (especially on the checksum and change-detection paths). The smoke test
  asserts this.
- **Version skew (only under packaging option B).** A `sprout-groovy` artifact
  whose pinned `sprout` version lags the engine would silently ship stale
  behavior. Mitigate by pinning the transitive dependency to the exact engine
  version and releasing them together — or sidestep entirely by choosing
  docs-only (option A).
- **Size-heuristic over-weighting.** Because the spec references the Java engine,
  dialects, conformance, and packaging, a keyword-driven size heuristic may rate
  it `medium`+. The actual work is a doc page plus (optionally) one small class
  and one test. It is `small`; flag the heuristic rather than inflating the spec.

## Dependencies

- `java-conformance-wiring` — the Java engine must already implement the dialect
  seam and be certified green against `/conformance` before this spec delivers,
  because Groovy support *is* that exact engine. The dependency is on the Java
  exit gate, not on any native port.

## Validation

- **Docs compile-check.** Copy each usage-guide snippet into a scratch Groovy
  script / Gradle build against the published `dev.sprout:sprout` coordinate and
  confirm it resolves, compiles, and applies a trivial seed.
- **Facade smoke test (if built).** Run the Spock pass-through test: identical
  `FileResult` outcomes facade-vs-direct; identical checksum GString-vs-String;
  `DataSource` connection returned to the pool. `./gradlew test` green.
- **No-conformance-rerun check.** Confirm the deliverable does **not** add a
  Groovy conformance runner; confirm the docs state conformance is inherited.
- **Scope check.** Confirm the artifact (if any) is one class of delegates with
  no engine logic; grep for any seeding/dialect/checksum logic in the Groovy
  module — there must be none.
- **EARS/lint.** `hero spec lint groovy-wrapper-spec` to confirm acceptance
  criteria classify cleanly.

## Kickoff

Groovy "support" for Sprout is really just *use the Java lib* — Groovy depends on
`dev.sprout:sprout` and calls `Sprout.apply(sql.connection)` directly. The
deliverable is a usage guide plus (optionally) one thin convenience class; there
is no engine to build and no conformance to re-run.

**Status:** done — delivered under `/groovy` as a standalone Gradle module
(`dev.sprout:sprout-groovy`). Shipped: the usage guide (`groovy/README.md`), the
thin optional facade (`SproutGroovy` — `Sql`/`DataSource`/`Connection` overloads
of `apply`/`forceApply`, one-line delegates, no seeding behavior), and a
pass-through smoke test proving end-to-end delegation to the Java engine (real
manifest-driven apply against in-memory SQLite, INSERTED outcome). `./gradlew
test` green (2/2). Conformance inherited from the Java engine — not re-run.

**Pick up at:** `/deliver groovy-wrapper-spec` — write the Groovy/Grails usage
guide (dependency coordinate + `sql.connection`/`DataSource` interop +
caller-owns-connection note) first. Then decide whether the `SproutGroovy`
`Sql`/`DataSource`/`Connection` facade earns its keep; if yes, one class of
one-line delegates plus a pass-through smoke test (GString→String coercion
asserted). If no, docs-only is a complete delivery.

→ `.hero/planning/initiatives/sprout-tier3/groovy-wrapper-spec.md`

**Files:** `src/main/java/dev/sprout/Sprout.java:34-90` (the four static entry
points the facade delegates to), `.hero/planning/initiatives/sprout-foundation/java-conformance-wiring.md` (the certified engine this reuses + dialect detection)
**Skip:** re-implementing any engine logic in Groovy; running a separate Groovy
conformance suite (inherited from Java); adding Java API overloads (the facade
delegates to existing static methods).

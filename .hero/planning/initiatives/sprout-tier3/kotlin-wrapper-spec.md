---
title: "Kotlin ergonomics layer over the Java Sprout engine (JVM-only, thin)"
slug: kotlin-wrapper-spec
type: feature
status: done
size: small
parent: sprout-tier3
depends-on: [java-conformance-wiring]
tags: [kotlin, jvm, wrapper, ergonomics, design-only]
---
# Kotlin ergonomics layer over the Java Sprout engine (JVM-only, thin)

## Summary

**Honest assessment first: this is barely an engineering task, and the spec
should say so loudly.** Kotlin is a JVM language with seamless, zero-glue Java
interop. The corrected Java Sprout engine (delivered by `java-conformance-wiring`)
exposes `Sprout.apply(connection)` / `forceApply` as ordinary public static
methods. A Kotlin project can already call them today with no wrapper at all:

```kotlin
import dev.sprout.Sprout

Sprout.apply(connection)            // already works, verbatim, from Kotlin
Sprout.apply(connection, seedFiles) // already works
```

There is **no second engine to build, port, or certify.** Correctness — all 18
conformance cases, the five corrected behaviors, the dialect seam — is **inherited
wholesale** from the certified Java artifact. Kotlin calls the same bytecode.

So what, if anything, is the deliverable? A **thin idiomatic ergonomics layer**:
a handful of extension functions, a small type-safe config DSL, nullable-aware
return types, and named/default arguments that collapse Java's overload set. This
is *sugar over an already-callable API*, not a wrapper that adds capability. The
realistic size is **one Kotlin file of extension functions plus a build module and
a docs page** — on the order of ~100–200 lines of Kotlin, most of it signatures.

**The most important thing this spec does is resist scope inflation.** A
size-heuristic that counts "new language binding" as large work is **wrong here**
and the spec flags that explicitly: there is no loader, no executor, no dialect
seam, no change-detection, no conformance runner on the Kotlin side. Anything that
looks like engine behavior is a signal to push it into the Java engine, not to
build it in Kotlin.

A legitimate "do nothing" option exists and is taken seriously below: ship
**docs-only** guidance telling Kotlin users to depend on the Java artifact and
call `Sprout.apply(conn)` directly. The recommendation is a **small published
Kotlin/JVM artifact** with the ergonomics extensions, because the ergonomics are
cheap and genuinely pleasant — but the spec is explicit that the artifact is a
*nice-to-have*, not a *need-to-have*, and a reviewer should feel free to
down-scope it to docs-only.

## Goals

- **Reuse, don't reimplement.** A Kotlin project depends on the Java `sprout`
  artifact and calls the certified engine directly. No apply semantics, change
  detection, FK resolution, dialect handling, or conformance logic is written in
  Kotlin.
- **Add idiomatic Kotlin ergonomics, nothing more.** Extension functions on
  `java.sql.Connection`, nullable-aware result types, named + default arguments
  replacing the Java overload set, and a small type-safe config DSL — all of which
  delegate, unchanged, to the Java engine.
- **Inherit correctness.** Conformance is owned by `java-conformance-wiring`. The
  Kotlin layer's only verification obligation is a **smoke test** proving the
  ergonomics call through to the Java engine — *not* a re-run of the conformance
  corpus.
- **Stay JVM-only.** Explicitly not Kotlin Multiplatform; see Platform scope.
- **Keep the spec (and the deliverable) small**, and call out that any pressure to
  treat this like a port is the size heuristic over-weighting "new language."

Non-goals are under **Boundaries**.

## Approach

### The reuse model — Kotlin calls the Java engine directly

The dependency arrow is one-directional and trivial: the Kotlin module
**depends on** the Java `sprout` artifact. On the JVM, Kotlin sees Java public
static methods as callable functions and Java types as Kotlin types (with
platform-type nullability). `dev.sprout.Sprout`, `dev.sprout.SeedFile`,
`dev.sprout.SeedLoader`, and the apply outcomes are all directly usable.

Concretely, with **zero** Kotlin code written, this already compiles and runs:

```kotlin
import dev.sprout.Sprout

fun seed(connection: java.sql.Connection) {
    Sprout.apply(connection)
}
```

The corrected engine, the dialect auto-detection at the `apply()` boundary, the
five backported behaviors — all of it executes exactly as the Java conformance
gate certified. **The Kotlin layer changes none of it.** This is the load-bearing
fact of the entire spec: there is no behavioral surface to design, only an
ergonomic one.

### What a thin idiomatic Kotlin layer adds — and the honest value of each

Each affordance below is *pure sugar*. None changes a single byte of what the
Java engine receives or does. Listed with an honest read on whether it earns its
place.

**1. Extension functions on `Connection` — the headline ergonomic.**
Instead of `Sprout.apply(conn)` (static-call shape), Kotlin callers get a
receiver-style call:

```kotlin
fun Connection.applySprout(): SproutResult = Sprout.apply(this).toKotlin()
fun Connection.applySprout(seeds: List<SeedFile>): SproutResult =
    Sprout.apply(this, seeds).toKotlin()
fun Connection.forceApplySprout(seeds: List<SeedFile>): SproutResult =
    Sprout.forceApply(this, seeds).toKotlin()
```

*Honest value:* moderate. `connection.applySprout()` reads more naturally in
Kotlin than `Sprout.apply(connection)`, and discoverability via IDE
auto-complete on a `Connection` is real. But it is genuinely a cosmetic
reordering of receiver and argument. Worth shipping because it's three lines and
idiomatic; not worth overselling.

**2. Named + default arguments replacing the Java overload set.**
The Java surface is a set of overloads (`apply(conn)`, `apply(conn, seeds)`,
`apply(conn, dialect)`, `apply(conn, seeds, dialect)`, plus `forceApply`
variants). Kotlin collapses these into one function with defaults:

```kotlin
fun Connection.applySprout(
    seeds: List<SeedFile>? = null,   // null => engine discovers from manifest
    dialect: Dialect? = null,        // null => engine auto-detects from metadata
    force: Boolean = false,          // true => route to forceApply
): SproutResult
```

*Honest value:* moderate-to-good. Named arguments at the call site
(`applySprout(dialect = SqliteDialect(), force = true)`) are clearer than picking
the right overload, and one signature with defaults is easier to discover than N
overloads. This is one of the more defensible affordances. The implementation is a
trivial `when`/null-dispatch onto the existing Java overloads — it adds no
behavior, only routes to the right one.

**3. Nullable-aware / typed results.**
Java return values arrive in Kotlin as *platform types* (`SproutResult!`), which
silence Kotlin's null-safety. The layer pins nullability explicitly and, where
useful, re-exposes the result through a small Kotlin-friendly view (a `data class`
or typealias) so callers get exhaustive `when` over outcomes and non-null
guarantees the engine actually honors:

```kotlin
val result: SproutResult = connection.applySprout()  // non-null, not SproutResult!
result.entries.forEach { /* typed outcome */ }
```

*Honest value:* good, and the one place a wrapper earns real safety rather than
just sugar. Platform types are a genuine Kotlin footgun: an inferred non-null
where the Java side can return null produces a `NullPointerException` at a
surprising place. Pinning the nullability at the boundary is the layer's most
defensible correctness contribution. **Critical constraint (see Risks):** the
layer must surface the *exact* values the Java engine returns — it must not
"helpfully" coerce a platform-nullable into a non-null and change what a caller
observes versus calling Java directly.

**4. A small type-safe config DSL — optional, lowest priority.**
If the Java apply surface takes configuration (base path, dialect, history
toggle), a Kotlin builder DSL can make it type-safe and readable:

```kotlin
val result = connection.applySprout {
    basePath = "db/seed/"
    dialect = SqliteDialect()
    history = true
}
```

…lowering to the same Java calls. *Honest value:* marginal *unless* the Java
config surface is wide enough to justify it. With today's small surface
(`apply(conn)` essentially), a DSL is over-engineering — named/default arguments
(#2) already cover it. **Recommendation: design the DSL but ship it only if the
Java config surface grows.** For the initial deliverable, named arguments are
enough; the DSL is a documented future affordance, not a launch requirement.

**5. A coroutine-friendly `suspend` wrapper — mention, do not oversell.**
A coroutine-aware affordance looks attractive but must be framed honestly:

```kotlin
suspend fun Connection.applySproutAsync(
    seeds: List<SeedFile>? = null,
    dispatcher: CoroutineDispatcher = Dispatchers.IO,
): SproutResult = withContext(dispatcher) { applySprout(seeds) }
```

**This is NOT true async.** The Java engine is **blocking JDBC** — synchronous,
per-file transactional, one connection. A `suspend` wrapper is *only*
`withContext(Dispatchers.IO) { ... }` convenience so a caller already inside a
coroutine doesn't block their current dispatcher (e.g. a UI or request-handling
dispatcher). It does not make the engine concurrent, non-blocking, or cancellable
mid-apply; it still occupies an IO thread for the full blocking duration.

*Honest value:* small and conditional. Useful only for callers already in a
coroutine world who want offloading sugar. The danger is a reader mistaking it for
real non-blocking I/O. **Recommendation: include it, but document the
blocking-truth prominently right at the function**, and never present it as making
Sprout "async." See the Risks section's "suspend-isn't-real-async trap."

### What the layer must NOT do

- No re-implementation of apply, change detection, FK resolution, or rollback.
- No Kotlin-side dialect logic — `Dialect` selection stays in the Java engine.
- No second checksum/history scheme.
- No Kotlin conformance runner. Conformance is Java's, full stop.

If any of these feels necessary, the requirement belongs in the Java engine
(`java-conformance-wiring` or a follow-on), not in this layer.

## Platform scope — JVM-only, explicitly NOT Multiplatform

This layer is **Kotlin/JVM only.** It wraps a JVM Java library that uses
`java.sql.Connection` and JDBC; that API does not exist on Kotlin/Native or
Kotlin/JS. The entire value proposition — calling the certified Java bytecode —
**requires the JVM.**

Kotlin Multiplatform (KMP) is **explicitly out of scope** and is a different
project shape entirely: a KMP target would be a **fresh native port** (its own
loader, executor, change detection, dialect seam, and conformance certification),
identical in cost and risk to the `go-lib` / `rust-lib` ports — *not* a wrapper.
That work, if ever desired, is a separate initiative gated on the same conformance
corpus, not an extension of this spec. Treating "make it Multiplatform" as a
stretch goal here would silently convert a one-file ergonomics task into a full
port. The spec draws that line hard.

## Packaging recommendation

Two viable options; the spec recommends the first but treats the second as a
fully acceptable down-scope.

**Option A (recommended) — a small published Kotlin/JVM artifact.**
A separate Gradle module (e.g. `sprout-kotlin`) producing a Kotlin/JVM artifact
that declares an **`api` dependency** on the Java `sprout` artifact, so consumers
get both transitively with one coordinate:

- Gradle (consumer): `implementation("dev.sprout:sprout-kotlin:<version>")`
  transitively pulls `dev.sprout:sprout:<certified-version>`.
- The module uses `api(project(":sprout"))` (or `api("dev.sprout:sprout:…")`) so
  the Java types in the public signatures (`SeedFile`, `Connection`, the result
  type) are visible to consumers without a second declaration.
- Maven publication mirrors the same coordinates for Maven consumers.
- Pin the Java dependency to the **certified** Java engine version (the one that
  passed the 18/18 conformance gate), so the Kotlin artifact can never ride an
  uncertified engine.

*Why recommended:* the ergonomics are cheap to ship and pleasant to use, IDE
discoverability is real, and a single coordinate is a nicer consumer story than
"depend on the Java lib and remember the extension-function snippet."

**Option B (acceptable down-scope) — docs-only.**
No published artifact. A documentation page in the Kotlin/JVM section showing
consumers how to depend on the Java `sprout` artifact and call `Sprout.apply(conn)`
directly, with the extension-function snippets offered as copy-paste they can drop
into their own codebase if they want the sugar.

*Why acceptable:* since the Java API is already directly callable from Kotlin, the
artifact adds **only** sugar. A reviewer who prefers not to maintain and publish a
second artifact for ~150 lines of extensions can choose docs-only with no loss of
capability — only a small loss of convenience. The spec explicitly sanctions this.

**Recommendation: ship Option A, but build the smoke test and docs first so that
collapsing to Option B at review time costs nothing.** Either way, the docs page
is required (it's the same content; only the "and here's the artifact" line
differs).

## Verification

The verification posture follows directly from the reuse model: **the Kotlin layer
does not re-verify behavior the Java engine already certifies.** Specifically:

- **No conformance re-run.** The 18-case conformance corpus is owned and run by
  `java-conformance-wiring`. The Kotlin layer MUST NOT re-implement or re-run it;
  doing so would falsely imply Kotlin owns correctness.
- **Pass-through smoke test (the layer's only real obligation).** A small Kotlin
  test (e.g. with an in-memory SQLite or H2 connection) that:
  1. opens a connection and a trivial schema,
  2. calls `connection.applySprout(...)` (the extension path) for a tiny seed,
  3. asserts the rows landed and the returned `SproutResult` reflects the Java
     engine's outcomes — i.e. proves the extension **delegated** to
     `Sprout.apply` and surfaced the result faithfully.
  This proves the call-through and the nullability/result mapping, nothing more.
- **Named/default-argument dispatch test.** Assert that
  `applySprout(force = true)` routes to `Sprout.forceApply` and that the
  `dialect = …` argument reaches the explicit-dialect Java overload — i.e. the
  defaults map to the correct Java overload. This guards the one place the layer
  has real logic (overload routing).
- **Nullability boundary test.** Assert the layer returns the **exact** value the
  Java engine returns (no coercion that diverges from a direct Java call).
- **(If shipped) coroutine wrapper test.** Assert `applySproutAsync` produces the
  same `SproutResult` as the blocking call — verifying it's a faithful
  `withContext` offload, not an alternate code path.
- **Build commands.** `./gradlew :sprout-kotlin:test` runs the smoke + dispatch
  tests. The Java conformance gate (`./gradlew :sprout:test` or equivalent) stays
  the source of correctness truth and is referenced, not duplicated.

## Acceptance Criteria

- THE SYSTEM SHALL depend on the certified Java `sprout` artifact and SHALL invoke
  `Sprout.apply` / `Sprout.forceApply` directly, adding no seeding, change
  detection, FK resolution, dialect, checksum, or history behavior of its own.
- THE SYSTEM SHALL provide idiomatic Kotlin extension functions on
  `java.sql.Connection` (e.g. `Connection.applySprout(...)`) that delegate
  unchanged to the Java engine.
- THE SYSTEM SHALL replace the Java apply/forceApply overload set with a single
  Kotlin function surface using named and default arguments (seeds, dialect, force)
  that route to the correct underlying Java overload.
- THE SYSTEM SHALL surface results with explicit Kotlin nullability and SHALL
  return the exact value the Java engine returns, never coercing a platform type in
  a way that diverges from calling the Java method directly.
- WHERE a coroutine-friendly `suspend` wrapper IS ENABLED THE SYSTEM SHALL
  implement it as `withContext(Dispatchers.IO) { … }` over the blocking call and
  SHALL document that the engine remains blocking JDBC — it is offload convenience,
  not true asynchronous or non-blocking I/O.
- WHERE the type-safe config DSL IS ENABLED THE SYSTEM SHALL lower it to the same
  Java apply calls with no behavioral difference from the named-argument form.
- THE SYSTEM SHALL target Kotlin/JVM only and SHALL NOT introduce a Kotlin
  Multiplatform target (a native/JS port is out of scope and is separate port-class
  work).
- THE SYSTEM SHALL package as either (a) a Kotlin/JVM artifact declaring an `api`
  dependency on the certified Java artifact so consumers get both via one
  coordinate, or (b) documentation-only guidance to depend on the Java artifact and
  call `Sprout.apply` directly — with (a) recommended and (b) an acceptable
  down-scope.
- WHERE a Kotlin/JVM artifact IS published THE SYSTEM SHALL pin the Java dependency
  to the conformance-certified engine version so the wrapper can never ride an
  uncertified engine.
- THE SYSTEM SHALL inherit conformance from the Java engine and SHALL NOT
  re-implement or re-run the conformance corpus; the only Kotlin verification SHALL
  be a pass-through smoke test plus overload-dispatch and nullability tests.
- THE SYSTEM SHALL remain a small deliverable (an ergonomics layer, not an engine):
  no loader, executor, dialect seam, or conformance runner is written in Kotlin.

## Boundaries

- **Not a port.** No re-implementation of any apply semantics, change detection,
  FK resolution, rollback, checksum, history, or dialect logic in Kotlin. All of
  that stays in the certified Java engine.
- **Not Kotlin Multiplatform.** No Kotlin/Native or Kotlin/JS target. A KMP/native
  Sprout is a separate full port (loader + executor + dialect seam + its own
  conformance run), in the same class as `go-lib` / `rust-lib`, and is out of scope.
- **Not a new conformance run.** Conformance is owned by `java-conformance-wiring`.
  This spec consumes that certification; it does not duplicate it.
- **Not changing the Java engine.** If an ergonomic need exposes a gap, push it into
  the Java engine as separate work — do not implement engine behavior in the Kotlin
  layer.
- **Not a real async engine.** The `suspend` wrapper is `Dispatchers.IO` offload
  only. Making Sprout genuinely non-blocking would require a different engine and is
  out of scope (and not currently desired).
- **Not a mandatory DSL.** The config DSL is optional sugar gated on the Java config
  surface growing; named/default arguments cover today's needs.

## Risks

- **The wrapper nobody needs (the central risk).** Because the Java API is already
  directly callable from Kotlin, the entire layer is sugar. The risk is investing
  artifact-publishing, versioning, and maintenance effort for ~150 lines of
  extensions that a consumer could paste themselves. *Mitigation:* keep it tiny,
  build docs + smoke test first, and treat docs-only (Option B) as a first-class
  acceptable outcome. If the ergonomics don't feel clearly worth it at review, ship
  docs-only.
- **Size-heuristic over-weighting (flagged per the task).** "New language binding"
  reads as large/medium work to a sizing heuristic, but here it is genuinely
  **small** — there is no engine to build. *Mitigation:* the spec is stamped
  `size: small` and the Summary states explicitly that any pressure to treat this
  like a port is the heuristic mis-firing. Reviewers should resist scope inflation.
- **The suspend-isn't-real-async trap.** A `suspend` signature strongly implies
  non-blocking I/O to Kotlin readers. The Java engine is blocking JDBC and
  per-file transactional; the wrapper only moves the blocking call to an IO thread.
  *Mitigation:* document the blocking truth at the function and in the docs page;
  never market Sprout as "async"; the verification asserts the suspend path returns
  the *same* result as the blocking call (proving it's an offload, not an alternate
  engine). Consider shipping it behind the recommendation to include-but-clearly-
  label, or omitting it if the labeling burden outweighs the convenience.
- **Nullability divergence from platform types.** Java returns arrive as platform
  types (`T!`). If the layer pins a value non-null where Java can actually return
  null, Kotlin callers get an NPE that a direct Java caller would not. Conversely,
  over-widening to nullable forces needless null checks. *Mitigation:* mirror the
  Java engine's actual contract exactly; the nullability boundary test asserts the
  Kotlin layer returns precisely what a direct Java call returns.
- **Riding an uncertified engine.** If the Kotlin artifact's Java dependency floats
  to an unpinned/newer version, it could pick up an engine that hasn't passed the
  conformance gate. *Mitigation:* pin to the certified version; the smoke test
  catches gross call-through breakage but is not a conformance substitute.
- **DSL over-engineering.** Building a config DSL over a one-method config surface
  adds indirection for no gain. *Mitigation:* ship named/default arguments first;
  add the DSL only if the Java config surface grows.

## Validation

- **Pass-through smoke test.** In-memory SQLite/H2 connection + trivial schema;
  call `connection.applySprout(...)`; assert rows landed and the returned
  `SproutResult` matches the Java engine's outcomes. Proves delegation.
- **Overload-dispatch test.** Assert `force = true` routes to `Sprout.forceApply`
  and `dialect = …` reaches the explicit-dialect Java overload.
- **Nullability boundary test.** Assert the Kotlin layer returns the exact value a
  direct `Sprout.apply(...)` call returns (no divergent coercion).
- **Coroutine test (if shipped).** Assert `applySproutAsync` yields the same
  `SproutResult` as the blocking call.
- **Packaging check.** From a scratch Kotlin/Gradle consumer project, declare the
  single Kotlin coordinate (Option A) and confirm the Java engine is pulled
  transitively and `connection.applySprout()` compiles and runs; OR (Option B)
  confirm the docs snippet (`Sprout.apply(conn)` against the Java dep) compiles and
  runs from Kotlin.
- **No-conformance-duplication check.** Confirm the Kotlin module contains no copy
  of the conformance corpus or runner — grep for conformance/case discovery in the
  Kotlin sources; there must be none.
- **Build command.** `./gradlew :sprout-kotlin:test` runs the smoke + dispatch +
  nullability tests; the Java conformance gate remains the correctness source and
  is referenced, not re-run here.
- **EARS/lint.** `hero spec lint kotlin-wrapper-spec` to confirm acceptance criteria
  classify cleanly.

## Kickoff

A thin Kotlin/JVM ergonomics layer over the certified Java Sprout engine —
extension functions, named/default args, nullable-aware results, optional config
DSL and `suspend` offload. Not a port: Kotlin calls `Sprout.apply(conn)` directly;
correctness is inherited from Java conformance.

**Status:** done — shipped Option A (a `sprout-kotlin` Kotlin/JVM module under
`/kotlin`) with `api` dep on the certified Java engine. `./gradlew test` is green:
4 pass-through/dispatch/suspend tests prove the Kotlin extensions delegate to the
Java engine end-to-end against in-memory SQLite. Correctness inherited from Java
conformance; no corpus re-run. The honest framing held — it was a ~150-line
ergonomics + docs task, not an engine.

**Pick up at:** `/deliver kotlin-wrapper-spec` — start docs-first: a Kotlin/JVM
module (`sprout-kotlin`) with `api` dep on the certified Java artifact, one file of
`Connection.applySprout(...)` extensions collapsing the Java overloads via
named/default args, nullable-pinned results, then the pass-through smoke test on
in-memory SQLite/H2. Add the `suspend` offload only with the blocking-truth
documented at the function; defer the config DSL unless the Java config surface
grows.

→ `.hero/planning/initiatives/sprout-tier3/kotlin-wrapper-spec.md`

**Files:** `.hero/planning/initiatives/sprout-foundation/java-conformance-wiring.md` (the certified engine this reuses — `Sprout.apply`/`forceApply` surface + dialect selection), `src/main/java/dev/sprout/Sprout.java` (the Java entry points the extensions wrap)
**Skip:** Kotlin Multiplatform / native target (that's a fresh port, not a wrapper); re-running or re-implementing the conformance corpus (owned by Java); a `suspend` engine that's actually non-blocking (it's `Dispatchers.IO` offload only); a config DSL over today's one-method config surface (named args suffice).

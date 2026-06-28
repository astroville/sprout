# Sprout — Kotlin/JVM

A thin idiomatic Kotlin ergonomics layer over the **certified Java Sprout engine**.

## This is not a port

Kotlin is a JVM language with seamless, zero-glue Java interop. The Java Sprout
engine (`dev.sprout:sprout`) is already directly callable from Kotlin with **no
wrapper at all**:

```kotlin
import dev.sprout.Sprout

fun seed(connection: java.sql.Connection) {
    Sprout.apply(connection)   // works verbatim from Kotlin — no Kotlin code required
}
```

There is **no second engine** here. Apply semantics, change detection, foreign-key
resolution, the dialect seam, checksums, and history all live in the Java engine and
execute exactly as the Java conformance gate certified. This module adds *only*
ergonomic sugar: extension functions, named/default arguments collapsing the Java
overload set, pinned non-null return types, and an optional coroutine offload. None
of it changes a single byte of what the engine receives or does.

**Correctness is inherited wholesale from the Java engine.** The 18-case conformance
corpus is owned and run by the Java module; this module does not re-implement or
re-run it. The only Kotlin verification is a pass-through smoke test proving the
extensions delegate to the Java engine end-to-end.

## Scope: JVM only

This layer wraps a JVM Java library built on `java.sql.Connection` and JDBC — APIs
that do not exist on Kotlin/Native or Kotlin/JS. It is **Kotlin/JVM only and
explicitly not Kotlin Multiplatform.** A KMP/native target would be a fresh full
port (its own loader, executor, dialect seam, and conformance run), not a wrapper,
and is out of scope.

## Dependency

The module declares an `api` dependency on the certified Java engine, so a single
coordinate transitively pulls both:

```kotlin
dependencies {
    implementation("dev.sprout:sprout-kotlin:0.1.0-SNAPSHOT")
    // transitively pulls dev.sprout:sprout (the certified Java engine)
}
```

The Java dependency is pinned to the conformance-certified engine version so the
Kotlin artifact can never ride an uncertified engine.

## The Kotlin surface

All of `dev.sprout.kotlin.Sprout.kt`. Every function delegates, unchanged, to
`dev.sprout.Sprout`.

### `Connection.applySprout(...)` — the headline ergonomic

One call site collapses the Java `apply` / `forceApply` overload set via named and
default arguments:

```kotlin
val results = connection.applySprout()                                  // → Sprout.apply(conn)
val results = connection.applySprout(seeds = mySeeds)                    // → Sprout.apply(conn, seeds)
val results = connection.applySprout(seeds = mySeeds, dialect = SqliteDialect.INSTANCE)
                                                                         // → Sprout.apply(conn, seeds, dialect)
val results = connection.applySprout(force = true)                       // → Sprout.forceApply(conn)
```

Dispatch is the only logic this layer owns; it adds no seeding behavior.

### Honest return type

`applySprout` returns `SproutResults` — a typealias for the engine's actual return,
`List<SeedExecutor.FileResult>` (one result per processed seed file). It is pinned
**non-null** because the Java engine always returns a non-null list, and it is the
*exact* value a direct `Sprout.apply(...)` call returns. The layer never coerces a
platform-nullable in a way that diverges from calling Java directly.

Note the engine's file-level checksum gate: re-applying an unchanged file (same name
+ checksum) is skipped wholesale and returns an **empty list**, not a file-result
with skipped entries. The extension surfaces that verbatim.

### `force` + `seeds` is a contradiction (and says so)

The Java engine exposes force only over the classpath manifest — there is no
`forceApply(connection, seeds)` overload. So `applySprout(seeds = ..., force = true)`
throws `IllegalArgumentException` rather than silently dropping one of the two
arguments. Pass `seeds` without `force`, or `force` without `seeds`.

### `applySproutAsync(...)` — coroutine offload, NOT true async

```kotlin
suspend fun load(connection: Connection) {
    connection.applySproutAsync(seeds = mySeeds)   // runs on Dispatchers.IO
}
```

**This is not non-blocking I/O.** The Java engine is blocking JDBC — synchronous,
per-file transactional, one connection. `applySproutAsync` is *only*
`withContext(Dispatchers.IO) { applySprout(...) }`, so a caller already inside a
coroutine doesn't block their current dispatcher (e.g. a UI or request-handling
dispatcher). It does not make the engine concurrent, non-blocking, or cancellable
mid-apply; it still occupies an IO thread for the full blocking duration and returns
the **same** `SproutResults` as the blocking call. Do not market Sprout as "async."

## Build & test

```bash
./gradlew test
```

Runs the pass-through smoke + dispatch + suspend-equivalence tests against an
in-memory SQLite database, proving the Kotlin layer delegates to the Java engine.
The Java conformance gate (in the `java/` module) remains the source of correctness
truth and is referenced, not duplicated here.

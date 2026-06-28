package dev.sprout.kotlin

import dev.sprout.SeedExecutor
import dev.sprout.SeedFile
import dev.sprout.Sprout
import dev.sprout.dialect.Dialect
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import java.sql.Connection

/**
 * The exact result type the Java engine returns from `Sprout.apply` / `Sprout.forceApply`:
 * one [SeedExecutor.FileResult] per processed seed file. Aliased only for readability —
 * the Kotlin layer surfaces these values unchanged, never wrapping or coercing them.
 */
public typealias SproutResults = List<SeedExecutor.FileResult>

/**
 * Idiomatic Kotlin sugar over the certified Java Sprout engine.
 *
 * **This is not a port.** Every function here delegates, unchanged, to `dev.sprout.Sprout`.
 * The Java engine — apply semantics, change detection, FK resolution, dialect seam, history —
 * executes exactly as the Java conformance gate certified. Kotlin sees the Java public static
 * methods as ordinary functions; `Sprout.apply(connection)` already works verbatim from Kotlin
 * with no wrapper at all. These extensions only reorder receiver/argument and collapse the Java
 * overload set behind named/default arguments.
 *
 * Return values are pinned non-null ([SproutResults]) because the Java engine always returns a
 * non-null list. They are the *exact* values a direct `Sprout.apply(...)` call returns — no
 * coercion that diverges from calling Java directly.
 */

/**
 * Applies seed files to this connection, delegating to the Java engine.
 *
 * Collapses the Java `apply` / `forceApply` overload set into one call site via named/default
 * arguments. The dispatch is the only logic this layer owns; it adds no seeding behavior.
 *
 * @param seeds explicit seed files. `null` => the engine discovers them from the classpath
 *   manifest (`db/seed/seeds.list`). Cannot be combined with [force]=true (see below).
 * @param dialect explicit SQL dialect. `null` => the engine auto-detects from connection metadata.
 *   Only consulted when [seeds] is provided; the manifest path always auto-detects (matching the
 *   Java `apply(connection)` surface, which has no explicit-dialect manifest overload).
 * @param force `true` routes to `Sprout.forceApply(connection)`, which re-applies every
 *   manifest-discovered file ignoring checksums. The Java engine exposes force only over the
 *   classpath manifest — there is no `forceApply(connection, seeds)` — so [force]=true with an
 *   explicit [seeds] list is a contradiction and throws [IllegalArgumentException] rather than
 *   silently dropping one of the two.
 * @return the exact list of per-file results the Java engine produced.
 */
public fun Connection.applySprout(
    seeds: List<SeedFile>? = null,
    dialect: Dialect? = null,
    force: Boolean = false,
): SproutResults {
    if (force) {
        require(seeds == null) {
            "force=true re-applies the classpath manifest and cannot take an explicit `seeds` " +
                "list — the Java engine has no forceApply(connection, seeds) overload. " +
                "Pass seeds without force, or force without seeds."
        }
        require(dialect == null) {
            "force=true uses the engine's metadata-detected dialect; pass an explicit `dialect` " +
                "only with an explicit `seeds` list."
        }
        return Sprout.forceApply(this)
    }
    return when {
        seeds == null -> Sprout.apply(this)
        dialect == null -> Sprout.apply(this, seeds)
        else -> Sprout.apply(this, seeds, dialect)
    }
}

/**
 * Re-applies the classpath-manifest seed files ignoring checksums, delegating to
 * `Sprout.forceApply(connection)`. Equivalent to `applySprout(force = true)`; provided as a
 * named extension for discoverability.
 */
public fun Connection.forceApplySprout(): SproutResults = Sprout.forceApply(this)

/**
 * Coroutine-friendly offload of [applySprout].
 *
 * **This is NOT true async.** The Java engine is blocking JDBC — synchronous, per-file
 * transactional, one connection. This wrapper is *only* `withContext(Dispatchers.IO) { ... }`
 * so a caller already inside a coroutine doesn't block their current dispatcher (e.g. a UI or
 * request-handling dispatcher). It does not make the engine concurrent, non-blocking, or
 * cancellable mid-apply; it still occupies an IO thread for the full blocking duration and
 * returns the *same* [SproutResults] as the blocking [applySprout] call.
 */
public suspend fun Connection.applySproutAsync(
    seeds: List<SeedFile>? = null,
    dialect: Dialect? = null,
    force: Boolean = false,
    dispatcher: CoroutineDispatcher = Dispatchers.IO,
): SproutResults = withContext(dispatcher) { applySprout(seeds, dialect, force) }

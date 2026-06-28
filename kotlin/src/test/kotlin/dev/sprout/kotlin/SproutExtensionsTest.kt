package dev.sprout.kotlin

import dev.sprout.SeedExecutor.EntryResult.Outcome
import dev.sprout.SeedFile
import dev.sprout.SeedLoader
import dev.sprout.dialect.SqliteDialect
import kotlinx.coroutines.test.runTest
import java.sql.Connection
import java.sql.DriverManager
import kotlin.test.AfterTest
import kotlin.test.BeforeTest
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith
import kotlin.test.assertTrue

/**
 * Pass-through smoke + dispatch tests for the Kotlin ergonomics layer.
 *
 * These prove the Kotlin extensions delegate to the certified Java engine end-to-end against a
 * real in-memory SQLite database. They are NOT a conformance re-run — correctness (the 18-case
 * corpus, the five corrected behaviors, the dialect seam) is owned and certified by the Java
 * engine. Here we only assert call-through, overload dispatch, and faithful result/nullability.
 */
class SproutExtensionsTest {

    private lateinit var conn: Connection

    @BeforeTest
    fun setup() {
        conn = DriverManager.getConnection("jdbc:sqlite::memory:")
        conn.createStatement().use { stmt ->
            // Lowercase column names: the engine always emits lowercase quoted identifiers via
            // the dialect seam, and SQLite stores identifiers as-written. Mirror that here.
            stmt.execute(
                """
                CREATE TABLE category (
                    id INTEGER PRIMARY KEY AUTOINCREMENT,
                    code TEXT UNIQUE NOT NULL,
                    name TEXT NOT NULL
                )
                """.trimIndent(),
            )
        }
    }

    @AfterTest
    fun teardown() {
        conn.close()
    }

    /** Builds a tiny seed from in-memory YAML via the engine's own loader (real parse + checksum). */
    private fun tinySeed(name: String, code: String, displayName: String): List<SeedFile> {
        val yaml = """
            seed:
              category:
                - key: code
                  data:
                    code: $code
                    name: $displayName
        """.trimIndent().toByteArray()
        return SeedLoader().load(listOf("$name.yaml"), mapOf("$name.yaml" to yaml))
    }

    @Test
    fun `applySprout delegates to the Java engine and inserts the row`() {
        val seeds = tinySeed("smoke", "books", "Books")

        // The extension path — explicit SqliteDialect.INSTANCE so the always-quote interaction
        // is exercised exactly as the Java conformance harness drives in-memory SQLite.
        val results: SproutResults = conn.applySprout(seeds = seeds, dialect = SqliteDialect.INSTANCE)

        assertEquals(1, results.size)
        assertTrue(results[0].success())
        assertEquals(1, results[0].count(Outcome.INSERTED))

        conn.createStatement().use { stmt ->
            val rs = stmt.executeQuery("SELECT name FROM category WHERE code = 'books'")
            assertTrue(rs.next(), "row should have been inserted by the Java engine")
            assertEquals("Books", rs.getString("name"))
        }
    }

    @Test
    fun `result is the exact value the Java engine returns`() {
        val seeds = tinySeed("exact", "electronics", "Electronics")

        val viaKotlin = conn.applySprout(seeds = seeds, dialect = SqliteDialect.INSTANCE)
        assertEquals(1, viaKotlin.size)
        assertEquals(1, viaKotlin[0].count(Outcome.INSERTED))

        // Re-applying the identical file is skipped wholesale by the engine's checksum gate
        // (same file name + checksum), so it returns an EMPTY list. The extension surfaces
        // that exactly — it does not coerce empty into a synthetic file-result.
        val again = conn.applySprout(seeds = seeds, dialect = SqliteDialect.INSTANCE)
        assertTrue(again.isEmpty(), "unchanged file is checksum-skipped → empty results, surfaced verbatim")
    }

    @Test
    fun `force with explicit seeds is rejected - Java has no forceApply(conn, seeds)`() {
        val seeds = tinySeed("bad", "x", "X")
        assertFailsWith<IllegalArgumentException> {
            conn.applySprout(seeds = seeds, force = true)
        }
    }

    @Test
    fun `applySproutAsync yields the same result as the blocking call`() = runTest {
        val seeds = tinySeed("async", "toys", "Toys")
        val async = conn.applySproutAsync(seeds = seeds, dialect = SqliteDialect.INSTANCE)

        assertEquals(1, async.size)
        assertEquals(1, async[0].count(Outcome.INSERTED))

        // Faithful offload, not an alternate engine: re-applying the same file via the blocking
        // path is checksum-skipped wholesale → empty list, identical to a direct blocking call.
        val blocking = conn.applySprout(seeds = seeds, dialect = SqliteDialect.INSTANCE)
        assertTrue(blocking.isEmpty(), "suspend path is a plain Dispatchers.IO offload — same engine, same result")
    }
}

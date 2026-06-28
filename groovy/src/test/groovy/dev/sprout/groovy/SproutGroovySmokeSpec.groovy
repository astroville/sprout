package dev.sprout.groovy

import dev.sprout.SeedExecutor.EntryResult.Outcome
import dev.sprout.SeedExecutor.FileResult
import groovy.sql.Sql
import spock.lang.Specification

import java.sql.Connection
import java.sql.DriverManager

/**
 * Smoke test: proves the Groovy layer delegates to the certified Java engine end-to-end.
 *
 * <p>This is NOT a conformance run. The 18 conformance cases are owned by the Java engine
 * and are not re-run here. This proves only that {@link SproutGroovy} calls <em>through</em>
 * to {@code Sprout} without perturbing values: a real manifest-driven apply against an
 * in-memory SQLite DB discovers {@code db/seed/001-widgets.yml} and inserts the row.
 *
 * <p>The facade calls {@code Sprout.apply(connection)}, which auto-detects the SQLite dialect
 * from connection metadata — exactly what a Groovy caller inherits with no extra work.
 */
class SproutGroovySmokeSpec extends Specification {

    private static void createWidgetTable(Connection c) {
        c.createStatement().withCloseable { st ->
            st.execute('CREATE TABLE widget (id INTEGER PRIMARY KEY AUTOINCREMENT, code TEXT, name TEXT)')
        }
    }

    private static long widgetCount(Connection c) {
        c.createStatement().withCloseable { st ->
            def rs = st.executeQuery('SELECT COUNT(*) FROM widget')
            rs.next()
            rs.getLong(1)
        }
    }

    def "SproutGroovy.apply(Connection) delegates to the engine and inserts the seed row"() {
        given: "an in-memory SQLite connection with the target table"
        def conn = DriverManager.getConnection('jdbc:sqlite::memory:')
        createWidgetTable(conn)

        when: "applying through the facade's Connection overload"
        List<FileResult> results = SproutGroovy.apply(conn)

        then: "the engine discovered the manifest seed and reported one INSERT"
        results.size() == 1
        results[0].fileName() == '001-widgets'
        results[0].success()
        results[0].count(Outcome.INSERTED) == 1L

        and: "the row actually exists in the database"
        widgetCount(conn) == 1L

        cleanup:
        conn?.close()
    }

    def "SproutGroovy.apply(Sql) unwraps sql.connection and delegates to the engine"() {
        given: "a groovy.sql.Sql over an in-memory SQLite DB with the target table"
        def sql = Sql.newInstance('jdbc:sqlite::memory:', 'org.sqlite.JDBC')
        createWidgetTable(sql.connection)

        when: "applying through the facade's Sql overload (the headline ergonomic win)"
        List<FileResult> results = SproutGroovy.apply(sql)

        then: "the seed was inserted, proving sql.connection reached the engine intact"
        results.size() == 1
        results[0].count(Outcome.INSERTED) == 1L
        widgetCount(sql.connection) == 1L

        cleanup:
        sql?.close()
    }
}

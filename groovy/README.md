# Sprout for Groovy / Grails

**Groovy "support" for Sprout is the Java artifact.** Groovy runs on the JVM and
calls Java directly, so the certified Java engine (`dev.sprout:sprout`) is
*already* a fully working Groovy seeding library. There is **no port, no second
engine, and no separate conformance run** — correctness is inherited byte-for-byte
from the Java conformance gate.

A Groovy or Grails app adds the `dev.sprout:sprout` dependency and calls
`Sprout.apply(connection)`. That line compiles and runs from Groovy unchanged:

```groovy
@Grab('dev.sprout:sprout:0.1.0')
import dev.sprout.Sprout
import groovy.sql.Sql

def sql = Sql.newInstance(url, user, pass, 'org.postgresql.Driver')
try {
    def results = Sprout.apply(sql.connection)   // sql.connection unwraps the JDBC Connection
    results.each { fr -> println "${fr.fileName()}: ${fr.count(INSERTED)} inserted" }
} finally {
    sql.close()
}
```

That is the **baseline and recommended** path for most callers. The optional
`SproutGroovy` facade below only saves you from remembering `sql.connection` and
the pool borrow/return dance — it adds no seeding behavior.

## Dependency coordinate

The engine artifact is `dev.sprout:sprout`. Depend on it directly:

**Gradle**
```groovy
implementation 'dev.sprout:sprout:0.1.0'
```

**Maven**
```xml
<dependency>
    <groupId>dev.sprout</groupId>
    <artifactId>sprout</artifactId>
    <version>0.1.0</version>
</dependency>
```

**Grape**
```groovy
@Grab('dev.sprout:sprout:0.1.0')
```

## The optional convenience facade

`dev.sprout.groovy.SproutGroovy` is a thin shim over the four `Sprout` static
methods. It lives in a separate package so it never shadows the Java entry point.
Every method is a one-line delegate; it returns the Java result type
(`List<FileResult>`) unchanged so you iterate with normal Groovy idioms.

| Call | What it adds | Delegates to |
|---|---|---|
| `SproutGroovy.apply(Sql sql)` | Unwraps `sql.connection` | `Sprout.apply(sql.connection)` |
| `SproutGroovy.apply(DataSource ds)` | Borrows a pooled connection and returns it | `ds.connection.withCloseable { Sprout.apply(it) }` |
| `SproutGroovy.apply(Connection c)` | Pass-through for parity | `Sprout.apply(c)` |
| `SproutGroovy.forceApply(Sql\|DataSource\|Connection)` | Same convenience, checksum-bypass path | `Sprout.forceApply(...)` |

```groovy
import dev.sprout.groovy.SproutGroovy
import groovy.sql.Sql

def sql = Sql.newInstance(url, user, pass, 'org.postgresql.Driver')
try {
    SproutGroovy.apply(sql).each { fr -> println "${fr.fileName()}: ${fr.count(INSERTED)}" }
} finally {
    sql.close()
}
```

With a pooled `DataSource`, the facade borrows and returns the connection for you:

```groovy
SproutGroovy.apply(dataSource)   // connection is returned to the pool before this returns
```

## Connection ownership

The engine **never opens or closes your connection** — it restores your
autocommit mode but leaves the connection's lifecycle to you. For the `Sql` and
`Connection` overloads (and the direct `Sprout.apply(sql.connection)` call), you
own the connection and must keep it alive across the call, then close it
yourself. The `DataSource` overloads are the one exception: they borrow a
connection from the pool and return it.

## Dialect selection

The Java engine selects the dialect from connection metadata (SQLite → SQLite
dialect; PostgreSQL/H2/unknown → Postgres dialect). Groovy callers inherit this
with no extra work. A caller wanting deterministic control uses the same
explicit-dialect overload a Java caller would — `Sprout.apply(connection, files,
dialect)` — directly; the facade does not invent it.

## Conformance is inherited

The 18 Sprout conformance cases are owned and run by the Java engine against
`dev.sprout:sprout`. This Groovy module does **not** re-run them — doing so would
test the Java engine through a Groovy caller and certify nothing new. The only
test here is a **pass-through smoke test** (`SproutGroovySmokeSpec`) proving the
facade calls through to the engine end-to-end: a real manifest-driven apply
against an in-memory SQLite database inserts the seed row. Correctness beyond that
delegation is the Java engine's, consumed unchanged.

## Building this module

```
./gradlew test
```

The smoke test resolves `dev.sprout:sprout` from your local Maven repository
(`mavenLocal()`), so publish the Java engine first:

```
cd ../java && ./gradlew publishToMavenLocal
```

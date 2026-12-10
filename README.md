# Sprout

Sprout is declarative YAML database seeding. You ship a canned set of rows with
the application, apply them in-process at startup, and Sprout inserts, updates,
and deletes those records idempotently. Change a seed file and the next boot
converges. Leave it alone and Sprout skips the file.

Sprout is based on the long time grails seed-me plugin - https://github.com/wondrify/seed-me 
And was created with the instruction to allow what seed-me does but for more than grails projects.

One seed-file format. One shared conformance suite. A native engine per
language, running against the connection your app already owns.

This repository is the source of truth. The engines are not published to Maven
Central, crates.io, npm, RubyGems, or NuGet yet. Use them from a checkout of
this repo.

Repository: [github.com/astroville/sprout](https://github.com/astroville/sprout)

## What it is for

Reference data, lookup tables, bootstrap admin rows, and any other records that
should exist whenever the app starts. Sprout is not a schema migrator. It does
not create your tables. It writes *data* into tables you already have, then
remembers what it applied so the next start is cheap.

Typical loop:

1. You write YAML seed files and list them in `seeds.list`.
2. At startup, you hand Sprout your open database connection.
3. Sprout applies pending files, one transaction per file.
4. Unchanged files are skipped by checksum. Changed files re-run. A failed
   entry rolls back that file and leaves earlier files committed.

## How it works

Sprout looks in a seed directory (default `db/seed/`) for a manifest named
`seeds.list`. That file names the YAML documents to load, in order. Blank lines
and `#` comments are ignored. Each YAML file can also declare `dependsOn` so
Sprout topological-sorts files that must run first (categories before products,
for example).

Each file is one transaction. On success Sprout records an MD5 checksum of the
file bytes (LF-normalized) in `sprout_checksum`. On the next apply, a file
whose checksum has not changed is skipped entirely. The first `FAILED` entry
rolls the whole file back and does not write a checksum, so a later apply will
retry it. Earlier files in the same run stay committed.

Sprout never opens, closes, or pools a connection. You own the handle. Engines
also write a `sprout_history` row for every non-`SKIPPED` entry so you can see
what actually changed.

## Write seed files

A seed file is a single YAML document. Two top-level keys are recognized:
optional `dependsOn` (file names without the `.yaml` / `.yml` extension) and
required `seed` (table name → list of entries). Unknown top-level keys are
ignored.

Each entry has:

| Field    | When                         | Meaning |
|----------|------------------------------|---------|
| `key`    | required for upsert / create | Identity column name, or a list of names, taken from `data` |
| `action` | optional, default `upsert`   | `upsert`, `create`, `delete`, or `ensure_absent` (alias of delete) |
| `data`   | required for upsert / create | Columns to write. A map-valued field is a foreign key. |
| `match`  | used by delete               | Identity column → value for the row to remove |

A map under `data` is an FK directive. `category: {code: electronics}` looks up
`category` where `code = electronics`, reads that row's `id`, and writes
`category_id`. A missing referenced row fails the entry and rolls back the file.

Actions:

- **upsert** (default): insert if the key is missing; update only changed
  fields if it exists; skip if nothing changed.
- **create**: insert if missing; if the row already exists, leave it untouched
  (even if `data` disagrees).
- **delete** / **ensure_absent**: delete the row matching `match`. An empty
  `match` is a skip, never a delete-all. A missing row is also a skip.

Each entry reports one of `INSERTED`, `UPDATED`, `DELETED`, `SKIPPED`, or
`FAILED`.

### A worked example

This is the multi-file case from
[`conformance/cases/09-multi-file-depends-on/`](conformance/cases/09-multi-file-depends-on/).
Put the same shape in your app.

`db/seed/seeds.list`

```
# categories first, then products that FK to them, then a cleanup delete
V01_categories.yaml
V02_products.yaml
V03_cleanup.yaml
```

`db/seed/V01_categories.yaml`

```yaml
seed:
  category:
    - key: code
      data:
        code: electronics
        name: Electronics
    - key: code
      data:
        code: books
        name: Books
    - key: code
      data:
        code: obsolete
        name: Obsolete Category
```

`db/seed/V02_products.yaml`

```yaml
dependsOn:
  - V01_categories

seed:
  product:
    - key: code
      data:
        code: laptop-1
        name: Gaming Laptop
        price: 1299.99
        category:
          code: electronics
    - key: code
      action: create
      data:
        code: java-book
        name: Effective Java
        price: 45.00
        category:
          code: books
```

`db/seed/V03_cleanup.yaml`

```yaml
dependsOn:
  - V01_categories

seed:
  category:
    - key: code
      action: delete
      match:
        code: obsolete
```

On first apply: three categories inserted, two products inserted (with
`category_id` resolved), obsolete category deleted. On second apply: every file
is checksum-skipped. Edit a file and only that file runs again.

Composite keys are a list: `key: [tenant_id, code]`. Every name in `key` must
appear in `data` or the entry fails.

The full rules live in [`spec/format.md`](spec/format.md). You do not need that
document to write ordinary seeds; you do need it if you are implementing an
engine or debugging a surprising `UPDATED` / `FAILED`.

## Put seeds in the app

Default layout:

```
your-app/
  db/seed/
    seeds.list
    V01_categories.yaml
    V02_products.yaml
    V03_cleanup.yaml
```

Java (and the Groovy / Kotlin layers) load from the *classpath*, so the same
files go in `src/main/resources/db/seed/`. Everyone else reads the filesystem
path you pass, defaulting to `db/seed`.

The tables named under `seed:` must already exist. Sprout creates only its own
metadata tables (`sprout_checksum`, `sprout_history`).

## Apply at startup

Clone this repo and depend on the engine directory for your language. The
snippets below are the real public APIs.

### Java (reference engine)

Classpath resource `db/seed/`. Dialect is taken from connection metadata:
product name containing `sqlite` → SQLite; anything else → Postgres. MySQL
works, but you should pass `MySqlDialect.INSTANCE` explicitly.

```java
try (var conn = dataSource.getConnection()) {
    var results = Sprout.apply(conn); // loads classpath db/seed/
}
// ignore stored checksums and re-run every file:
Sprout.forceApply(conn);
```

From this repo: `cd java && ./gradlew publishToMavenLocal`, then depend on
`dev.sprout:sprout:0.1.0-SNAPSHOT` from `mavenLocal()`. Or include
`java/` as a composite build / source module.

### Go

Module path: `github.com/bdwheeler/sprout/go`. Default dialect is SQLite; pass
`sprout.WithDialect(sprout.PostgresDialect{})` or `sprout.MySQLDialect{}` for
the other two.

```go
sprout.Apply(ctx, db, sprout.WithDir("db/seed"))

// ship seeds inside the binary
//go:embed db/seed/*.yaml db/seed/seeds.list
var seeds embed.FS
sprout.Apply(ctx, db, sprout.WithFS(seeds, "db/seed"))
```

Also available: `ApplyTx` (joins the caller's transaction), `Plan` (dry-run),
`Status` (read `sprout_checksum` + `sprout_history`).

Point a `replace` at this checkout, or `go get` the module from GitHub.

### Rust

```rust
let report = Sprout::new()
    .with_base_path("db/seed")
    .apply(&mut conn)?;
```

Cargo features: `sqlite` (default), `postgres`, `mysql`. Enable the feature
that matches the connection you pass (`rusqlite`, sync `postgres`, or `mysql`).

```toml
sprout = { path = "../sprout/rust", features = ["sqlite"] }
```

### Python

Package name on disk: `sprout-seed` (import `sprout`). PEP 249 connection,
caller-owned. Default dialect is SQLite; pass `PostgresDialect()` or
`MySqlDialect()` for those servers. Keep the connection in its default
non-autocommit mode so per-file rollback works.

```python
import sprout

sprout.apply(conn, base_path="db/seed")
```

```sh
pip install -e ./python
```

### TypeScript / Node

```ts
import { apply, sqliteAdapter } from '@sprout/seed';

await apply(sqliteAdapter(db), { basePath: 'db/seed' });
```

Adapters: `sqliteAdapter` (`better-sqlite3`), `postgresAdapter` (`pg` Pool),
`mysqlAdapter` (`mysql2/promise` Pool). Those drivers are peer dependencies;
install the one you already use. For MySQL, create the pool with
`MYSQL_PRECISION_OPTIONS` so DECIMAL / BIGINT stay exact.

```sh
npm install ./typescript
npm install better-sqlite3   # or pg / mysql2
```

### Ruby

```ruby
Sprout.apply(db, base_path: "db/seed/")
Sprout.force_apply(db, base_path: "db/seed/")
```

A `SQLite3::Database` is auto-detected. For Postgres or MySQL pass an adapter
explicitly (`Sprout::DB::PgAdapter` / `Sprout::DB::Mysql2Adapter`). Driver gems
are yours, not Sprout's.

```ruby
gem "sprout", path: "../sprout/ruby"
```

### C#

```csharp
var engine = new SproutEngine();
await engine.ApplyAsync(connection);
```

Caller owns the `IDbConnection`. `SproutOptions.BasePath` defaults to `db/seed`.
Default dialect is SQLite; set `options.Dialect` to `PostgresDialect` or
`MySqlDialect` for those servers. There is also a sync `Apply` wrapper.

Add a `ProjectReference` to `csharp/src/Sprout/Sprout.csproj`.

### Groovy and Kotlin

Not separate engines. They call the Java engine and inherit its certification.

Groovy:

```groovy
Sprout.apply(sql.connection)
// or the optional facade:
SproutGroovy.apply(sql)
```

Kotlin:

```kotlin
connection.applySprout()
```

## Command line (Go)

The `sprout` binary is a thin CLI over the Go engine. Build it from this repo:

```sh
cd go && go build ./cmd/sprout
```

```
sprout apply       --dsn sqlite://./app.db --dir db/seed
sprout force-apply --dsn sqlite://./app.db
sprout plan        --dsn sqlite://./app.db          # dry-run, no commit
sprout status      --dsn sqlite://./app.db
sprout validate    --dir db/seed                    # JSON-Schema, no DB
sprout version
```

`--dir` defaults to `db/seed`. `--format` is `table` or `json`. `--no-history`
skips writing `sprout_history`.

The CLI DSN currently accepts SQLite only (`sqlite://./app.db`, `sqlite3://`,
`file:`). `postgres://` and `mysql://` are recognized and rejected with "not
yet available". The Go *library* is certified on all three databases; use
`sprout.Apply` in-process for Postgres or MySQL.

## Engines and databases

Seven certified engines, each green on SQLite, Postgres, and MySQL against the
same 18-case [`conformance/`](conformance/) corpus:

| Engine | Directory | Connection you pass |
|--------|-----------|---------------------|
| Java (reference) | [`java/`](java/) | JDBC `Connection` |
| Go | [`go/`](go/) | `*sql.DB` / `*sql.Tx` |
| Rust | [`rust/`](rust/) | `rusqlite` / `postgres` / `mysql` |
| Python | [`python/`](python/) | PEP 249 connection |
| TypeScript | [`typescript/`](typescript/) | adapter over better-sqlite3 / pg / mysql2 |
| Ruby | [`ruby/`](ruby/) | sqlite3 / pg / mysql2 |
| C# | [`csharp/`](csharp/) | ADO.NET `IDbConnection` |

Groovy and Kotlin live in [`groovy/`](groovy/) and [`kotlin/`](kotlin/). They
are idiomatic JVM facades over Java, not eighth and ninth engines.

Java is the reference implementation because it is kept conformant to
[`spec/format.md`](spec/format.md), not because its source defines the format.
Where an engine and the spec disagree, the spec wins.

## Where to go next

- [`spec/format.md`](spec/format.md) — normative seed format and apply semantics
- [`spec/`](spec/) — JSON Schema for the seed file
- [`conformance/`](conformance/) — shared fixtures every engine runs
- Per-engine READMEs under `java/` (see the JavaDoc on `Sprout`),
  [`go/`](go/README.md), [`rust/`](rust/README.md), [`python/`](python/README.md),
  [`typescript/`](typescript/README.md), [`ruby/`](ruby/README.md),
  [`groovy/`](groovy/README.md), [`kotlin/`](kotlin/README.md)

## Layout

```
spec/          Normative format + JSON Schema
conformance/   Shared fixtures and expected state
java/          Reference engine (JDBC)
go/            Go engine + sprout CLI
rust/          Rust engine
python/        Python engine (DB-API)
typescript/    TypeScript / Node engine
ruby/          Ruby engine
csharp/        C# / .NET engine (ADO.NET)
groovy/        Groovy facade over Java
kotlin/        Kotlin facade over Java
```

Each engine points at `../spec` and `../conformance`. Those assets are not
copied into language trees.

## License

MIT. See [LICENSE](LICENSE).

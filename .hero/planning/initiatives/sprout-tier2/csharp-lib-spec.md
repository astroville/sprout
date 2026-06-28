---
title: "C#/.NET port — design-only spec"
slug: csharp-lib-spec
type: feature
status: done
size: medium
parent: sprout-tier2
depends-on: [spec-format-doc, seed-json-schema, conformance-suite]
tags: [csharp, dotnet, design-only, port-spec, ado-net]
---
# C#/.NET port — design-only spec

> **DESIGN-ONLY.** This spec produces the design for a future C#/.NET engine; it
> writes **no** implementation code. Delivery is **deferred (Tier 2)** — a later
> `/deliver csharp-lib-spec` pass executes it once the three foundation
> dependencies (`spec-format-doc`, `seed-json-schema`, `conformance-suite`) land.
> The deliverable of *this* spec is the design below: concrete enough that the
> delivery pass implements without re-deciding any design question.

## Summary

A native C#/.NET engine for Sprout — the YAML database-seeding library whose
behavior is fixed by `/spec/format.md` (designed in `spec-format-doc`). The port
targets **ADO.NET**, the substrate every .NET data-access stack sits on
(Dapper, Entity Framework Core, raw `DbCommand`, micro-ORMs), so a host app on
**any** of them can call Sprout against its own already-open connection.

This is the **highest-reach** of the Tier-2 ports: the .NET enterprise install
base is the largest target audience in the program, and binding to ADO.NET's
provider-neutral interfaces (`System.Data.IDbConnection` / `IDbTransaction`,
`System.Data.Common.DbCommand`) rather than a concrete provider means one package
works under SQLite (`Microsoft.Data.Sqlite`), Postgres (`Npgsql`), and MySQL
(`MySqlConnector`) alike.

The engine mirrors Java's **caller-owns-the-connection** contract: the host app
opens, configures, and disposes the connection; Sprout accepts it, runs each
seed file in a transaction, and returns results — joining the app's transaction
when one is supplied. Because modern .NET is async-first, the public surface is
**async-primary** (`ApplyAsync(..., CancellationToken)`) with a thin synchronous
`Apply(...)` wrapper for legacy/startup callers. The design pins the value-equality
rules to `System.Decimal`, the FK/case-folding/checksum/`record_key` corrected
behaviors to idiomatic .NET (`System.Text.Json`, `System.Security.Cryptography.MD5`),
YAML parsing to **YamlDotNet**, and the conformance runner to **xUnit** over
in-memory `Microsoft.Data.Sqlite`.

## Goals

- Define an ADO.NET-native `apply` surface that takes the **app's own**
  `IDbConnection` (and optionally `IDbTransaction`) and runs at startup, mirroring
  Java's `apply(connection)` and joining the caller's transaction when given one.
- Settle the **async/sync** question decisively (async-primary, sync wrapper) with
  a stated rationale, so the delivery pass does not re-litigate it.
- Map Sprout's **value-based numeric equality** (`format.md` §6) onto .NET's type
  system using `System.Decimal` as the canonical comparison form, with explicit
  int/long/double/decimal/string/null handling and the `DbType`/provider-coercion
  concerns called out.
- Specify the four corrected behaviors in idiomatic .NET terms: case-folding
  (lowercase both sides), partial-update, FK resolution, LF-normalized MD5
  checksum, and canonical-JSON `record_key`.
- Choose and justify the **YAML** library (YamlDotNet) and optional JSON-Schema
  pre-validation (`/spec/seed-file.schema.json`), and address YamlDotNet's
  scalar-typing behavior (scalars often surface as `string`) and its impact on
  value-equality.
- Define **NuGet packaging**: package id, target frameworks, nullable reference
  types, and a minimal dependency surface.
- Define the **xUnit conformance runner** that consumes `/conformance` per
  `RUNNER.md`: fresh in-memory SQLite, apply, four-surface diff, second-apply
  idempotency.

Non-goals are under **Boundaries**.

## Positioning

**Largest enterprise audience.** .NET's installed base across enterprise line-of-
business systems is the biggest single target in the polyglot program. The design
decision that unlocks it is **targeting ADO.NET, not a provider or an ORM**:

- The engine depends only on `System.Data` interfaces (`IDbConnection`,
  `IDbTransaction`, `IDbCommand`/`IDataParameter`) and `System.Data.Common`
  (`DbConnection`, `DbCommand`, `DbParameter`) for the async surface. It never
  references `Microsoft.Data.Sqlite`, `Npgsql`, or `MySqlConnector` in the
  shipping package (those appear only in the conformance test project).
- A **Dapper** app already holds an `IDbConnection`; it passes it straight to
  `Sprout.ApplyAsync(connection)`.
- An **EF Core** app gets the underlying connection via
  `dbContext.Database.GetDbConnection()` and, if it wants Sprout inside its own
  unit of work, the current transaction via
  `dbContext.Database.CurrentTransaction.GetDbTransaction()`.
- A **raw ADO.NET** app passes its `SqliteConnection` / `NpgsqlConnection` /
  `MySqlConnection` directly — each *is* an `IDbConnection`.

This is the same "the product is the behavior, not the code" stance as the rest
of the program: one normative spec (`format.md`), one conformance corpus
(`/conformance`), and an engine that proves equivalence against them. The .NET
port adds the largest audience without forking the behavior.

## API design

### Caller-owns-the-connection (mirrors Java `apply(connection)`)

The host application owns the connection lifecycle. Sprout:

1. Accepts an **already-open** `IDbConnection` (the engine MUST NOT open, close,
   or dispose it — symmetry with Java, which never closes the JDBC `Connection`
   it is handed).
2. Optionally accepts an **`IDbTransaction`** the caller has already begun. When
   supplied, Sprout **joins** that transaction: it does **not** begin/commit/
   rollback per file; instead it runs all files inside the caller's transaction
   and lets the caller commit or roll back. When **not** supplied, Sprout manages
   a **per-file transaction** itself (begin → process entries → commit, or roll
   back the file on the first FAILED entry — `format.md` §10).
3. Returns a result object describing every file and entry outcome.

This split matters: a startup seeder typically calls `ApplyAsync(connection)` and
lets Sprout own per-file transactions; an app that wants seeding inside its own
unit of work calls `ApplyAsync(connection, transaction)` and Sprout becomes a
participant, never committing on the caller's behalf.

#### Proposed public surface

```csharp
namespace Sprout;

public sealed class SproutEngine
{
    public SproutEngine(SproutOptions? options = null);

    // Async-primary (recommended). CancellationToken honored between entries
    // and around each awaited DbCommand.
    public Task<SproutResult> ApplyAsync(
        IDbConnection connection,
        CancellationToken cancellationToken = default);

    public Task<SproutResult> ApplyAsync(
        IDbConnection connection,
        IDbTransaction transaction,                 // join the caller's txn
        CancellationToken cancellationToken = default);

    // Synchronous wrapper for startup/legacy callers (see rationale).
    public SproutResult Apply(IDbConnection connection);
    public SproutResult Apply(IDbConnection connection, IDbTransaction transaction);
}

public sealed record SproutResult(IReadOnlyList<FileResult> Files)
{
    public bool Success => Files.All(f => f.Success);
}

public sealed record FileResult(
    string Name,
    IReadOnlyList<EntryResult> Entries,
    bool Success);

public sealed record EntryResult(
    string Table,
    Outcome Outcome,                                // enum below
    IReadOnlyDictionary<string, object?> Key);      // identity (declaration order)

public enum Outcome { Inserted, Updated, Deleted, Skipped, Failed }
```

`SproutOptions` carries: the base path (default `db/seed/`), the manifest name
(default `seeds.list`), the `Dialect` (default SQLite for the SQLite build — the
seam from `dialect-seam`), a `RecordHistory` flag, and a `ForceApply` flag
(bypass the checksum skip; mirrors Java `forceApply`). Discovery reads seed files
from the file system / embedded resources (a `ISeedSource` abstraction; default
file-system loader rooted at the base path).

> **Two-Reading note (per `agent-reliability`).** "Mirror `apply(connection)`"
> reads two ways: (a) expose a method named `Apply` that takes a connection, or
> (b) **reproduce the full caller-owns-connection + join-transaction semantics**.
> The mandated reading is **(b)** — the connection/transaction ownership contract
> is the load-bearing part, not the method name.

### Async-primary with a sync wrapper — decision and rationale

**Decision: ship async as the primary surface (`ApplyAsync`, returning
`Task<SproutResult>`, taking a `CancellationToken`), and provide a thin
synchronous `Apply` wrapper.**

Rationale:

- **Modern .NET is async-first.** ADO.NET providers expose async I/O
  (`DbConnection.OpenAsync`, `DbCommand.ExecuteReaderAsync`,
  `ExecuteNonQueryAsync`, `DbDataReader.ReadAsync`), ASP.NET Core hosting is
  async (`IHostedService.StartAsync`), and EF Core's idioms are async. An
  async-primary engine composes naturally with the dominant host shape and does
  not block a thread-pool thread during DB round-trips.
- **Sync still has real callers.** Console seeders, migration steps run from
  `Program.Main` before the host starts, and older `netstandard2.0` consumers
  often want a straight-line blocking call. A sync entry point serves them.
- **The wrapper direction is the safe one.** The wrapper is implemented as
  `Apply(...) => ApplyAsync(...).GetAwaiter().GetResult()`. This is acceptable
  **because** the engine takes a connection the caller owns and runs at
  **startup**, not inside a request on a captured `SynchronizationContext`
  (where sync-over-async deadlocks). The engine's own async code MUST use
  `ConfigureAwait(false)` throughout so the wrapper cannot deadlock even if a
  caller invokes it from a context-bearing thread. The reverse trick
  (`Task.Run` over a sync core) is rejected: it would force the I/O onto the
  thread pool and forfeit true async, defeating the point.
- **Why not async-only?** It would push every sync caller into the
  `GetAwaiter().GetResult()` boilerplate themselves and is hostile to simple
  startup seeders. Why not sync-only? It blocks threads under async hosts and is
  out of step with the ecosystem. Primary-async + sync-wrapper serves both with
  one real implementation.

**Duplication guard (see Risks).** There is exactly **one** real code path: the
async core. The sync surface is a one-line wrapper. The engine MUST NOT fork
logic across sync and async copies; if a provider lacks a true async method, the
async core calls the sync method directly (still inside the single async path)
rather than spawning a parallel implementation.

### ADO.NET internals — connection, transaction, command

The engine works against `System.Data` interfaces, reaching into
`System.Data.Common` only where async is required:

- **Connection.** Held as `IDbConnection`; asserted open. For the async path the
  engine checks for `DbConnection` (the common base that exposes async members)
  and uses async I/O when available, else falls back to the sync `IDbConnection`
  members within the async method.
- **Transaction.** When the caller supplies an `IDbTransaction`, every
  `IDbCommand` the engine creates has its `.Transaction` set to it, and the engine
  does not begin/commit/rollback. When the caller does not, the engine calls
  `connection.BeginTransaction()` per file (or `DbConnection.BeginTransactionAsync`
  on the async path), assigns it to each command, and commits/rolls back per
  `format.md` §10. The engine restores nothing about autocommit (ADO.NET has no
  JDBC-style autocommit toggle — transactions are explicit objects), which is a
  cleaner mapping than Java's `setAutoCommit` save/restore.
- **Command + parameters.** Every value is bound via a **`DbParameter`** (created
  through `command.CreateParameter()` and added to `command.Parameters`) — the
  engine MUST NOT interpolate values into SQL. This is the .NET counterpart to
  JDBC `setObject`. The placeholder token in the SQL text comes from the dialect
  seam's `placeholder(index)` (see next subsection); the parameter's `.ParameterName`
  is set to match.

### Parameter handling and placeholder naming (tie to the dialect seam)

ADO.NET providers differ in **both** placeholder syntax **and** parameter naming,
and the two are coupled. The engine routes this entirely through the
`dialect-seam`'s `placeholder(index)` operation rather than hardcoding `?`:

- **Microsoft.Data.Sqlite** and **MySqlConnector** accept positional `?`
  placeholders in SQL text, but the canonical, always-safe form is **named**
  parameters (`$p0`/`@p0` for Sqlite, `@p0` for MySqlConnector). To stay uniform
  and avoid positional-vs-named pitfalls, the engine MUST use **named parameters
  everywhere**, with the name supplied by the dialect.
- **Npgsql** uses `@p0` / `:p0`-style named parameters.
- Therefore the dialect seam's `placeholder(index)` returns the **named
  placeholder token as it appears in SQL** (e.g. `@p0`, `$p0`), and the engine
  sets `DbParameter.ParameterName` to the **same name without the prefix sigil
  the provider strips** (ADO.NET providers generally accept the name with or
  without the leading `@`; the engine sets `ParameterName = "p0"` and writes the
  dialect's token into the SQL). The exact sigil handling per provider is a
  dialect concern; the engine asks the dialect for both the SQL token and (if
  needed) the bare parameter name.

> **Scope note.** `dialect-seam` currently specifies `placeholder(index)` returning
> `?` for SQLite/MySQL and `$N` for Postgres. The .NET port's named-parameter
> requirement is a **provider-naming refinement** that the SQLite/.NET dialect
> realizes within the seam's existing `placeholder(index)` contract (it returns
> `@p{index}` / `$p{index}` instead of `?`). This is additive and does not change
> the seam's signature; the delivery pass implements the .NET SQLite dialect's
> `placeholder` accordingly. If the seam's owners prefer to keep `placeholder`
> returning `?`, the .NET engine MAY supply named parameters via a `?`→named
> rewrite, but the named-parameter approach is recommended and stated as the
> default. **This is the one cross-spec seam the delivery pass must confirm with
> the `dialect-seam` owner before coding.**

## Value-equality with `System.Decimal` + `DbType` mapping

`format.md` §6 mandates **value-based** numeric equality: `1300`, `1300.00`, and
`1.3e3` all compare equal; integer vs decimal of the same value are equal;
numeric vs string are never equal; both-null equal; one-null not equal. The .NET
realization:

### Canonical comparison form: `System.Decimal`

The engine normalizes each side of a `(old, new)` comparison into a canonical
form and compares **by value**:

1. **Both `null`** → equal.
2. **Exactly one `null`** → change.
3. **Both numeric** → convert both to `System.Decimal` and compare with
   `decimal.Compare(a, b) == 0` (value equality; `1300m == 1300.00m` is `true` in
   .NET, so scale is irrelevant — this is exactly the corrected rule, the
   opposite of Java's pre-fix scale-sensitive `BigDecimal.equals`).
4. **Numeric vs string** (one side numeric, the other a non-numeric string) →
   **not equal**. The engine MUST NOT parse the string and coerce across the
   boundary.
5. **String vs string** → ordinal `string.Equals(a, b, StringComparison.Ordinal)`.
6. **Other scalars** (bool, etc.) → value equality (`object.Equals`).

"Numeric" on the **new** side means a CLR numeric type (`int`, `long`, `short`,
`byte`, `decimal`, `double`, `float`) **or** a numeric-looking string that the
YAML/value pipeline has classified as numeric (see the YamlDotNet caveat below).
"Numeric" on the **old** (DB) side means whatever the provider returned for that
column (`long`, `double`, `decimal`, etc.).

### int/long/double/decimal/string/null handling

A single `ToCanonicalDecimal(object? value, out bool isNumeric)` helper is the
chokepoint:

- `int` / `long` / `short` / `byte` / `sbyte` / `uint` / `ulong` / `ushort` →
  exact `Convert.ToDecimal` (lossless; integers fit in `decimal`'s 96-bit
  mantissa for the ranges seed data uses). `isNumeric = true`.
- `decimal` → itself. `isNumeric = true`.
- `double` / `float` → `(decimal)d`. **Precision hazard:** a `double` only carries
  ~15–17 significant digits and `(decimal)` of a double is exact only to the
  double's own precision, so `0.1` typed as `double` becomes the decimal closest
  to the binary `0.1`. For seed data this is acceptable **because** the comparison
  is against a DB-stored decimal of the same magnitude and the conformance corpus
  pins the cases; but the design **prefers** that numeric scalars arrive as
  `decimal` (or as numeric strings parsed to `decimal`) rather than `double`. The
  engine MUST attempt `decimal.TryParse` on a numeric-looking **string** before
  ever falling back to `double`, so a YAML `price: 1300.00` that YamlDotNet hands
  back as the string `"1300.00"` is parsed straight to `decimal` and never touches
  `double`. (This is the .NET counterpart of "don't let `double` precision leak,"
  the stub's stated hazard.)
- `string` → `isNumeric` only if `decimal.TryParse(s, NumberStyles.Number |
  NumberStyles.AllowExponent, CultureInfo.InvariantCulture, out _)` succeeds —
  using **`InvariantCulture`** so a comma-decimal locale never changes parsing.
  A string that does not parse is non-numeric (rule 4/5 apply).
- `bool` → not numeric; equality by value.
- `null` / `DBNull.Value` → null (the engine MUST coalesce `DBNull.Value`, which
  ADO.NET returns for SQL NULL, to CLR `null` **before** comparison, or both-null
  detection breaks). This `DBNull` coalescing is a .NET-specific MUST with no Java
  analogue.

### `DbType` mapping on the bind side

Change detection is value-based and provider-agnostic, but the **bind** side
(INSERT/UPDATE parameters) must not accidentally coerce a value into a different
SQL type:

- The engine SHOULD let the provider infer `DbParameter.DbType` from the CLR value
  in the common case (set `parameter.Value` and leave `DbType` unset), which is
  what `Microsoft.Data.Sqlite` and most providers do correctly.
- For **decimal** values the engine SHOULD set `DbType = DbType.Decimal` and, where
  the provider honors it, leave **scale** unspecified so the column's declared
  scale governs storage. The engine MUST NOT re-quantize a `decimal` to a fixed
  scale before binding (that would fabricate trailing zeros and is unnecessary —
  value-equality already ignores scale on read-back).
- For **null** the engine MUST bind `DBNull.Value` (not CLR `null`), or the
  provider throws / treats it as "parameter unset."
- For **string** the engine binds the CLR `string`; for **bool**, the CLR `bool`
  (SQLite stores 0/1 — a provider/driver concern, not the engine's, consistent
  with `dialect-seam`'s "coercion stays in the driver layer").

The line is the same as `dialect-seam` draws: **value-equality normalization is
engine logic** (the `System.Decimal` canonicalization above); **type marshaling
on bind** is driver/provider behavior the engine nudges via `DbType` but does not
own.

## Corrected behaviors (the four fixes), in idiomatic .NET

These are the corrected rules from `format.md`; the engine implements the
corrected behavior directly (it never replicates Java's pre-fix bugs).

### Case-folding (fix #1) — lowercase both sides

Per `format.md` §7, field-name comparison is case-insensitive via **lowercasing
both sides**:

- The existing-row map is built with **lowercased** column names. When reading a
  row, the engine lowercases each `DbDataReader` column name via
  `reader.GetName(i).ToLowerInvariant()` and keys the dictionary with it
  (`StringComparer.Ordinal` over already-lowercased keys, **not**
  `OrdinalIgnoreCase` — lowercasing both sides is the mandated mechanism, and an
  ordinal map over lowercased keys is deterministic and avoids culture-sensitive
  comparer surprises).
- Each resolved-data key — including synthesized `<field>_id` keys from FK
  resolution — is lowercased with `ToLowerInvariant()` **before** lookup against
  the existing map and before emission into change detection.
- `ToLowerInvariant()` (not `ToLower()`) is mandatory to avoid the Turkish-I and
  other culture-dependent casing bugs.

So `userName` in YAML matches a `username` column; the entry converges to SKIPPED
on re-run. The identifier written into SQL is the case-folded (lowercase) name,
quoted by the dialect (`format.md` §14 / `dialect-seam`).

### Partial-update vs insert (format.md §9)

- **INSERT** writes the full resolved data set — key fields + scalar fields +
  synthesized `<field>_id` columns — in **declaration/document order**. The engine
  preserves order using an insertion-ordered structure: a `List<KeyValuePair<...>>`
  or a `Dictionary` enumerated in insertion order (.NET `Dictionary` enumeration
  order is **not** contractually guaranteed; the engine MUST therefore carry an
  explicit ordered list of `(column, value)` pairs, **not** rely on `Dictionary`
  iteration). Columns absent from `data` rely on DB defaults; the engine MUST NOT
  fabricate values.
- **UPDATE** sets **only** changed fields (from change detection), never nulls an
  omitted column, and never includes unchanged fields in the SET clause.
- WHERE uses identity columns (key for upsert/create, match for delete) in
  declaration order.

### FK resolution (format.md §8)

Within an entry's **top-level** `data` only, a field whose **value is a map** is
an FK directive:

- lookup table = field name; criteria = inner map (all AND-ed; criteria values
  MUST be scalars — a non-scalar criterion is a hard failure → entry FAILED);
- the referenced row's PK is read from column **`id`** (after case-folding);
  default `id`, configurable later (kept);
- the resolved output is a synthesized column **`<field>_id`** holding the PK; the
  original map-valued field is dropped;
- a missing referenced row → entry FAILED → file rollback.

In .NET terms: the inner map arrives from YamlDotNet as an
`IDictionary<object, object>` (or `Dictionary<string, object>` after the deserializer
maps it); the engine detects "value is a dictionary/map" via a type check
(`value is IDictionary`), runs a SELECT through the same parameterized command
path, reads `id` from the case-folded result map, and writes `$"{field}_id"`.

### Checksum (fix #5) — LF-normalized MD5

Per `format.md` §12: MD5 over the seed file's bytes **with line endings normalized
to LF** (strip `\r` / convert `\r\n` and lone `\r` to `\n`), computed on the
**normalized byte stream before YAML parsing**, rendered **lowercase hex** (32
chars):

```csharp
// read raw bytes, normalize CRLF/CR -> LF on the byte stream, then hash
byte[] normalized = NormalizeToLf(File.ReadAllBytes(path)); // strip 0x0D appropriately
using var md5 = System.Security.Cryptography.MD5.Create();
string hex = Convert.ToHexString(md5.ComputeHash(normalized)).ToLowerInvariant();
```

- Normalize on the **byte** stream (operate over `0x0D`/`0x0A`), not a decoded
  string, so encoding does not perturb the digest. `Convert.ToHexString(...)
  .ToLowerInvariant()` yields the 32-char lowercase hex (`Convert.ToHexString`
  emits uppercase, hence the lowercasing).
- The hash is over the **normalized raw bytes**, never a re-serialized YAML object
  graph — this is the easy-to-get-wrong rule from the stub; the design states it
  explicitly. Comments, key order, and whitespace (other than line-ending style)
  still affect the digest.
- Applied-state keyed on file **name** (extension stripped via the `\.ya?ml$`
  rule); string-equality compare against `sprout_checksum.checksum`; equal → skip
  file; different/absent → run all entries. One-time re-hash on upgrade is a
  format-level concern (`format.md` §12) the .NET engine inherits.

### `record_key` canonical JSON (fix #3) — `System.Text.Json`, declaration order

Per `format.md` §11, `record_key` is **canonical JSON** with keys in
**declaration order** (the key/match column declaration order, same as the
WHERE-clause order):

- Build an **ordered** structure (a `List<KeyValuePair<string, object?>>` or a
  pre-ordered property list), **not** a plain object, because `System.Text.Json`'s
  default serialization order for a `Dictionary<string,object>` is insertion order
  but is not a contract to lean on for correctness. The engine MUST control key
  order explicitly by writing the JSON with a `Utf8JsonWriter`, emitting properties
  in declaration order.
- Use `Utf8JsonWriter` (no indentation, no extra whitespace) so the output is
  canonical: `{"code":"electronics"}`, composite
  `{"tenant_id":"acme","code":"electronics"}` in declaration order (not sorted).
- String values are JSON-escaped per `System.Text.Json` defaults; **but** note
  `System.Text.Json`'s default encoder escapes some non-ASCII / HTML-sensitive
  characters (`<`, `>`, `&`, `+`) as `\uXXXX`. To keep `record_key` byte-identical
  across engines, the design pins the encoder to
  `JavaScriptEncoder.UnsafeRelaxedJsonEscaping` (escapes only what JSON strictly
  requires) so the .NET output matches a minimal-escaping canonical JSON the other
  ports produce. (This is a .NET-specific cross-engine-parity hazard worth calling
  out — see Risks.) Numeric values are written in their JSON numeric form.

## YAML parsing + JSON-Schema validation

### YAML — YamlDotNet

**Choice: YamlDotNet** — the de-facto .NET YAML library, actively maintained,
`netstandard2.0`-compatible, no transitive dependencies. The engine uses it to
parse each seed file's structure (`dependsOn`, `seed:` → table → entry list) and
the `seeds.list` manifest is parsed by hand (line-by-line trim / skip blank /
skip `#`), not by YamlDotNet, matching `format.md` §13.

**Scalar-typing caveat (the central .NET YAML hazard).** YamlDotNet's low-level
parser hands back scalars as **strings**; even the higher-level `Deserializer`,
when deserializing into `object` / `Dictionary<object, object>` (which is what an
untyped seed map requires), commonly yields **`string`** values for numeric and
boolean scalars rather than CLR `int`/`double`/`bool`. This is the **opposite** of
Jackson's behavior in Java (where `1300` becomes an `Integer`). Consequences the
design pins:

- The value-equality pipeline MUST treat a numeric-looking **string** as numeric
  (the `decimal.TryParse(..., InvariantCulture)` step in the canonicalization
  above is therefore **load-bearing**, not optional). Without it, every numeric
  seed value would be a string and would compare unequal to the DB's numeric
  column — re-introducing a spurious-update bug.
- The engine MUST NOT depend on YamlDotNet inferring `int` vs `double`; it treats
  the scalar as a string and applies `format.md` §6's both-numeric / numeric-vs-
  string rules after its own `decimal.TryParse`. This keeps the engine's behavior
  independent of YamlDotNet's typing, exactly as `format.md` requires ("MUST hold
  regardless of how the parser types the scalar").
- A YAML **`null`** (`~`, `null`, or empty) MUST surface as CLR `null` (configure
  the deserializer / handle YamlDotNet's null representation) so both-null
  detection and explicit-null inserts work.
- Map values (FK directives) surface as `IDictionary` — the FK detection uses
  `value is IDictionary`, robust to whether YamlDotNet yields
  `Dictionary<object, object>` or `Dictionary<string, object>`.

### JSON-Schema pre-validation (optional)

`seed-json-schema` produces `/spec/seed-file.schema.json` (derived from
`format.md` §3/§4). The .NET engine MAY pre-validate each parsed seed file against
it before applying, surfacing structural errors (e.g. `key` not a string/list,
`seed` not a map) as clear load-time failures rather than mid-apply exceptions:

- **Library:** `JsonSchema.Net` (the maintained `json-everything` schema
  validator) operating over a `System.Text.Json` `JsonNode`/`JsonDocument`. To
  validate YAML against a JSON schema the engine converts the parsed YAML to a
  `JsonNode` (YamlDotNet → object graph → `System.Text.Json` node) and validates.
- **Optional and off the hot path:** validation is a `SproutOptions.ValidateSchema`
  flag (default **off** to keep the dependency optional and startup fast); when on,
  a schema violation is a load-time hard error. The schema is a structural guard,
  **not** a substitute for the engine's own semantic rules (§4's hard failures
  still apply). The `JsonSchema.Net` dependency MUST be optional (separate package
  or a `[Conditional]`/plugin seam) so the core package stays minimal.

## Packaging / target frameworks

- **Package id:** `Sprout` (or `Sprout.Net` if `Sprout` is taken on nuget.org —
  the delivery pass checks availability; `Sprout` preferred for parity with the
  program name).
- **Target frameworks:** multi-target **`net8.0`** (primary; current LTS, best
  async + `Convert.ToHexString` + nullable) **and `netstandard2.0`** (reach into
  older .NET Framework 4.6.1+ and legacy enterprise apps — the largest-audience
  goal demands it). Where a `net8.0`-only API is used (e.g. `Convert.ToHexString`),
  provide a `netstandard2.0` polyfill (manual hex formatting). Optionally add
  `net48` if testing shows `netstandard2.0` consumption friction on .NET Framework.
- **Nullable reference types:** enabled project-wide (`<Nullable>enable</Nullable>`);
  the public surface uses `object?` for values and annotates nullability precisely.
- **Language version:** modern C# (records, pattern matching, file-scoped
  namespaces) on `net8.0`; for `netstandard2.0` the build sets `LangVersion` high
  enough for records (works with the right compiler) or falls back to plain
  classes where a polyfill (`IsExternalInit`) is cheaper than a feature.
- **Dependency surface (minimal):**
  - **Runtime/core package:** `YamlDotNet` only. No provider, no ORM, no DI
    framework. `System.Data`/`System.Data.Common` are in-box.
  - **Optional schema validation:** `JsonSchema.Net` behind the optional flag /
    a separate `Sprout.SchemaValidation` package, so the core stays single-dep.
  - **Test/conformance project (not shipped):** `Microsoft.Data.Sqlite`, `xunit`,
    `xunit.runner.visualstudio`, `Microsoft.NET.Test.Sdk`.
- **Symbols + sourcelink:** ship `.snupkg` symbols and SourceLink for debuggability
  (enterprise expectation). Deterministic builds on.

## Conformance-runner plan (xUnit over in-memory SQLite)

The .NET conformance runner implements `/conformance/RUNNER.md` as an **xUnit**
test project. It is **not** part of the shipped package — it lives in the .NET
repo's test tree and references `Microsoft.Data.Sqlite`.

Per `RUNNER.md`, for **each** case directory under `/conformance/cases/`:

1. **Discover cases** with an xUnit `[Theory]` + a `MemberData`/`ClassData`
   provider that enumerates `/conformance/cases/*/` directories — one test per
   case, so failures report per-case.
2. **Fresh DB.** Open a new in-memory SQLite connection
   (`new SqliteConnection("Data Source=:memory:")`, `Open()`). Because SQLite
   `:memory:` is per-connection, the runner keeps **one** connection open for the
   whole case and passes that same `IDbConnection` to both `schema.sql` execution
   and the engine, so the engine sees the schema. Execute `schema.sql` verbatim via
   a `DbCommand`. Do **not** create the metadata tables — the engine does.
3. **Preload.** If `expected.yaml` has a `preload:` block, INSERT those rows via
   direct parameterized SQL (bypassing the engine).
4. **First apply.** Call `engine.ApplyAsync(connection)` (the runner exercises the
   **async** primary surface). Capture per-entry outcomes in order from
   `SproutResult`.
5. **Four-surface diff** against `expected.yaml`:
   - returned outcomes == `outcomes` (exact ordered sequence incl. FAILED);
   - target-table rows == `tables` (order-independent; `$auto`/omitted-column
     rules; **decimal compared by numeric value**, reusing the engine's
     `System.Decimal` canonicalization so the manifest comparator and engine agree
     — `format.md` §6);
   - `sprout_checksum` == `checksum` (`$present`/`$absent`/exact);
   - `sprout_history` == `history` (order-independent; canonical-JSON `record_key`;
     lowercased `action`).
   Any mismatch → case FAIL, reporting which surface diverged.
6. **Second apply (idempotency).** Apply the same `seeds.list` again without
   touching the DB. Assert default file-level checksum skip (engine returns no
   entry results for the unchanged file) OR, for a case flagged
   `second_apply: entries`, every entry SKIPPED; and assert target rows /
   `sprout_checksum` / `sprout_history` unchanged. Any change → FAIL.
7. **Report.** One xUnit assertion per case; the suite "passes the corpus" iff all
   cases pass both applies.

The manifest comparator (null = literal `null`, decimals by numeric value via the
shared `System.Decimal` compare, `$auto`/`$present`/`$absent` sentinels) is
implemented once as a runner helper and reused across cases, matching `RUNNER.md`'s
"specify the comparison algorithm precisely" requirement so the .NET runner diffs
identically to every other engine's runner.

The runner reads `expected.yaml` and seed YAML with the **same YamlDotNet** the
engine uses (per `RUNNER.md`: "the runner parses it with the same parser it already
has").

## Acceptance Criteria

- THE SYSTEM SHALL produce a **design**, not an implementation; the delivery
  artifact of this spec is the design document, and no engine code is written here.
- THE SYSTEM SHALL specify an ADO.NET `apply` surface that accepts the caller's own
  `IDbConnection`, and an overload accepting an `IDbTransaction`, mirroring Java's
  caller-owns-the-connection contract: the engine MUST NOT open/close/dispose the
  connection, and WHEN a transaction is supplied THE SYSTEM SHALL join it (no
  begin/commit/rollback by the engine).
- WHEN no transaction is supplied THE SYSTEM SHALL run each seed file in an
  engine-managed transaction and roll the whole file back on the first FAILED entry
  without updating the checksum (format.md §10).
- THE SYSTEM SHALL provide an async-primary surface (`ApplyAsync` returning
  `Task<SproutResult>` and taking a `CancellationToken`) with a synchronous `Apply`
  wrapper, and SHALL state the rationale (async-first .NET; safe sync-over-async at
  startup with `ConfigureAwait(false)`; single async code path).
- THE SYSTEM SHALL bind every value as a `DbParameter` (never string-interpolated)
  and SHALL source the placeholder/parameter-name token from the dialect seam's
  `placeholder(index)`, accommodating provider differences (`?`/named for
  Sqlite/MySqlConnector vs `@p`/`:p` for Npgsql).
- THE SYSTEM SHALL define value-based numeric equality using `System.Decimal` such
  that `1300`, `1300.00`, and `1.3e3` compare equal, with explicit
  int/long/short/byte, decimal, double/float, string, bool, and null/`DBNull`
  handling, comparing numerics via `decimal.Compare(...) == 0`.
- THE SYSTEM SHALL coalesce `DBNull.Value` to CLR `null` before comparison and bind
  `DBNull.Value` (not CLR `null`) for null inserts.
- THE SYSTEM SHALL parse numeric-looking strings to `decimal` via
  `decimal.TryParse` with `InvariantCulture` **before** any `double` fallback, so
  YamlDotNet's string-typed scalars do not leak `double` precision or compare
  unequal to numeric DB columns.
- THE SYSTEM SHALL define case-folding (format.md §7) as lowercasing **both** sides
  via `ToLowerInvariant()` — existing-row column names and resolved-data/`_id`
  keys.
- THE SYSTEM SHALL define partial-update semantics (format.md §9): INSERT writes the
  full resolved set in deterministic declaration order using an explicit ordered
  structure (not `Dictionary` iteration order); UPDATE sets only changed fields and
  never nulls omitted columns.
- THE SYSTEM SHALL define FK resolution (format.md §8) over top-level `data` only,
  detecting map-valued fields via `value is IDictionary`, resolving `id`, emitting
  `<field>_id`, and failing the entry on a missing row or non-scalar criteria.
- THE SYSTEM SHALL compute the checksum (format.md §12) as MD5 over LF-normalized
  **raw file bytes** (normalized on the byte stream, before YAML parse) rendered
  lowercase hex, and SHALL state explicitly that the hash is over normalized bytes,
  never a re-serialized YAML graph.
- THE SYSTEM SHALL serialize `record_key` (format.md §11) as canonical JSON in
  key-declaration order using `Utf8JsonWriter` with no extra whitespace and a
  minimal-escaping encoder (`UnsafeRelaxedJsonEscaping`) so output is byte-identical
  across engines.
- THE SYSTEM SHALL choose **YamlDotNet** for YAML parsing and SHALL state that its
  scalars commonly surface as strings, making the `decimal.TryParse` numeric
  classification load-bearing, and that a YAML `null` must surface as CLR `null`.
- THE SYSTEM SHALL define optional JSON-Schema pre-validation against
  `/spec/seed-file.schema.json` (e.g. `JsonSchema.Net`) behind an off-by-default
  flag, keeping the core dependency surface to YamlDotNet only.
- THE SYSTEM SHALL define NuGet packaging: package id, multi-target `net8.0` +
  `netstandard2.0` (with a hex polyfill where needed), nullable reference types
  enabled, and a minimal dependency surface (YamlDotNet core; SQLite/xUnit in the
  test project only).
- THE SYSTEM SHALL define an xUnit conformance runner that, per `/conformance`
  case, uses a fresh in-memory `Microsoft.Data.Sqlite` connection + `schema.sql`,
  optional preload, an **async** first apply with a four-surface diff, and a second
  apply asserting idempotency, with a shared comparator (numeric-value decimals,
  explicit null, `$auto`/`$present`/`$absent`).
- WHEN a later `/deliver csharp-lib-spec` pass runs THE SYSTEM SHALL be executable
  without re-deciding any design question (API shape, async/sync, value-equality,
  YAML library, packaging, conformance runner are all settled here).

## Changes (delivered)

Delivery created a new .NET solution under `/csharp` (no existing C# code in the
repo). Files created:

- `csharp/Sprout.slnx` — solution referencing the library + conformance projects.
- `csharp/.gitignore` — ignores `bin/` and `obj/`.
- `csharp/src/Sprout/Sprout.csproj` — class library (`net10.0`, nullable enabled,
  YamlDotNet-only core dependency; `InternalsVisibleTo` the test project).
- `csharp/src/Sprout/SproutEngine.cs` — async-primary `ApplyAsync` surface (+
  `IDbTransaction` join overload), sync `Apply` wrappers, per-file transaction /
  savepoint handling, checksum skip.
- `csharp/src/Sprout/Executor.cs` — the three actions (+`ensure_absent`), five
  outcomes, FK resolution, partial-update, `DbParameter` binding through the seam,
  history/checksum writes; single async core.
- `csharp/src/Sprout/ValueEquality.cs` — `System.Decimal` value-equality chokepoint
  (§6); numeric-string classification before `double`; `DBNull` coalescing.
- `csharp/src/Sprout/RecordKey.cs` — canonical-JSON `record_key` via `Utf8JsonWriter`
  + `UnsafeRelaxedJsonEscaping`, declaration order (§11).
- `csharp/src/Sprout/Loader.cs` — `seeds.list` manifest, name derivation, LF-normalized
  MD5 checksum, YamlDotNet parse (scalars as strings), topo sort (§12, §13).
- `csharp/src/Sprout/Dialect.cs` + `SqliteDialect.cs` — the five-operation seam and the
  SQLite reference dialect (named-parameter `placeholder` refinement).
- `csharp/src/Sprout/OrderedMap.cs`, `Results.cs`, `SproutOptions.cs`, `Errors.cs` —
  ordered structure, public result/option types, load/entry error taxonomy.
- `csharp/test/Sprout.Conformance/*.cs` + `.csproj` — xUnit harness (one `[Theory]`
  case per corpus case over in-memory `Microsoft.Data.Sqlite`), the shared comparator,
  the `expected.yaml` reader, and focused unit tests for the two chokepoints.

## Boundaries

- **Not** writing the C#/.NET engine, the conformance runner code, or any NuGet
  package — this is a **design-only** spec; delivery is **deferred (Tier 2)**.
- **Not** authoring `/spec/format.md` (`spec-format-doc`), the JSON-Schema
  (`seed-json-schema`), or the conformance corpus (`conformance-suite`) — this
  design **consumes** all three and re-decides none of their content.
- **Not** specifying per-dialect quote characters, metadata-table DDL, or the
  placeholder/`$N` rules themselves — those are `dialect-seam`. This spec states how
  the .NET engine **consumes** the seam (named parameters via `placeholder(index)`)
  and flags the one named-parameter refinement to confirm with the seam owner.
- **Not** implementing Postgres/MySQL .NET support beyond designing the ADO.NET
  surface so Npgsql/MySqlConnector bind through it; the conformance target is
  SQLite-only, matching `conformance-suite`.
- **Not** adding DI-container integration, an `IHostedService` adapter, an
  `IServiceCollection` extension, or any framework glue — those are speculative
  conveniences a follow-up spec can add; the core is connection-in, result-out.
- **Not** introducing new format features (no new actions/fields, no FK PK-name
  configurability now — documented as later, matching `format.md`).

## Risks

- **Async/sync duplication.** The biggest correctness/maintenance risk is forking
  logic into parallel sync and async implementations. **Mitigation:** exactly one
  real path (async core); `Apply` is a one-line `GetAwaiter().GetResult()` wrapper;
  the async core uses `ConfigureAwait(false)` throughout to keep the wrapper
  deadlock-safe; where a provider lacks a true async method the async core calls
  the sync method inline rather than spawning a copy. An acceptance criterion pins
  this.
- **`decimal`/`DbType`/`double` coercion.** Three coupled hazards: (1) a `double`
  YAML scalar losing precision when cast to `decimal`; (2) a provider coercing a
  bound `decimal` to a different scale/type; (3) `DBNull.Value` vs CLR `null`
  confusion breaking both-null detection or null binding. **Mitigation:** parse
  numeric strings to `decimal` before any `double` fallback; bind via `DbParameter`
  with `DbType.Decimal` and unspecified scale; coalesce `DBNull` to `null` on read
  and bind `DBNull` for null writes — all stated as MUSTs and exercised by
  conformance cases 13 (decimal value-equality) and 16 (null handling).
- **YamlDotNet scalar typing.** YamlDotNet hands scalars back as **strings**, the
  inverse of Java's Jackson. If the value pipeline assumed CLR numeric types, every
  numeric seed value would compare unequal to its numeric DB column → spurious
  updates everywhere (a re-introduction of the very bug `format.md` §6 fixes).
  **Mitigation:** the engine treats scalars as strings and applies §6's rules after
  its own `decimal.TryParse(InvariantCulture)`; behavior is independent of
  YamlDotNet's typing, satisfying "MUST hold regardless of how the parser types the
  scalar." Conformance case 13 catches a regression here.
- **`record_key` cross-engine escaping drift.** `System.Text.Json`'s default
  encoder escapes `<`, `>`, `&`, `+`, and non-ASCII as `\uXXXX`, which would make
  the .NET `record_key` diverge byte-for-byte from other engines' canonical JSON.
  **Mitigation:** pin `JavaScriptEncoder.UnsafeRelaxedJsonEscaping` and emit via
  `Utf8JsonWriter` with explicit declaration-order properties; conformance case 14
  asserts exact `record_key` bytes.
- **`Dictionary` ordering assumption.** Relying on `Dictionary`/`System.Text.Json`
  enumeration order for column order or `record_key` order is undefined-behavior in
  spirit even if it usually works. **Mitigation:** carry explicit ordered
  `(column, value)` lists; never depend on hash-map iteration order. Conformance
  cases 17 (partial-update) and 18 (composite-key order) catch drift.
- **`netstandard2.0` API gaps.** `Convert.ToHexString`, some `decimal`/`Span`
  APIs, and records need polyfills/`LangVersion` care on `netstandard2.0`.
  **Mitigation:** a small hex helper and `IsExternalInit` shim; multi-targeting
  with `#if` guards; CI builds both TFMs.
- **Dialect-seam named-parameter refinement.** The .NET named-parameter approach
  extends how `placeholder(index)` is realized. **Mitigation:** the delivery pass
  confirms with the `dialect-seam` owner before coding; the seam signature does not
  change, so the risk is coordination, not redesign. Flagged inline in API design.
- **Under-specification (the design-spec risk).** As with the sibling port specs,
  the failure mode is a design too vague to deliver without re-deciding. This spec
  holds itself to an implementation-spec concreteness bar (named types, method
  signatures, the value-equality chokepoint, exact packaging) so the delivery pass
  is mechanical.

## Validation

- **Foundation-consistency check.** Confirm every behavior in this design traces to
  a `format.md` § (via the catalog) and matches `conformance-suite`'s expected
  outcomes and `dialect-seam`'s seam contract — no .NET-specific semantic drift.
- **API self-containment review.** A .NET engineer reads only this spec and can
  state the public surface (`ApplyAsync`/`Apply`, options, result types), the
  value-equality algorithm, the YAML library, and the packaging without consulting
  Java or another port spec.
- **Async/sync single-path review.** Confirm the design mandates one async core +
  a wrapper (no parallel implementations), with `ConfigureAwait(false)` and the
  deadlock-safety rationale stated.
- **Value-equality completeness.** Walk int/long/short/byte/decimal/double/float/
  string/bool/null/`DBNull` through the canonicalization and confirm each maps to a
  §6 rule; confirm `decimal.Compare`-based equality and the `decimal.TryParse`-
  before-`double` ordering.
- **Conformance-runner traceability.** Confirm the runner plan implements every
  `RUNNER.md` step (fresh in-memory SQLite per case via one open connection,
  `schema.sql`, preload, async first apply, four-surface diff, second-apply
  idempotency, shared comparator) and exercises the async surface.
- **Packaging review.** Confirm package id, `net8.0` + `netstandard2.0` targeting
  with polyfills, nullable enabled, and the YamlDotNet-only core dependency
  (optional `JsonSchema.Net`, test-only SQLite/xUnit).
- **EARS/lint.** Run `hero spec lint csharp-lib-spec` to confirm acceptance
  criteria classify cleanly.

## Kickoff

The C#/.NET port of Sprout — an **ADO.NET-native** seeding engine targeting the
largest enterprise audience. It accepts the host app's own `IDbConnection` (and
optional `IDbTransaction`), runs each seed file in a transaction (joining the
caller's when supplied), and conforms to `/spec/format.md` + `/conformance`. The
surface is **async-primary** (`ApplyAsync(connection, CancellationToken)`) with a
thin sync `Apply` wrapper. Value-equality is pinned to `System.Decimal`
(`decimal.Compare == 0`), YAML to **YamlDotNet**, checksum to LF-normalized
`MD5`, and `record_key` to canonical JSON via `Utf8JsonWriter`.

**Status:** done — **delivered**. The design was executed into a working
C#/.NET engine under `/csharp` (solution `Sprout.slnx`: class library
`src/Sprout` + xUnit conformance project `test/Sprout.Conformance`). The xUnit
harness runs all 18 `/conformance` cases against in-memory
`Microsoft.Data.Sqlite` and `dotnet test` is green (18/18 conformance + 14 unit
tests = 32 passing). Depended on `spec-format-doc`, `seed-json-schema`,
`conformance-suite` (and consumed `dialect-seam`), all delivered.

**Delivered:** the `SproutEngine` async-primary surface
(`ApplyAsync(IDbConnection, …)` + `IDbTransaction` join overload + sync `Apply`
wrappers), the `System.Decimal` value-equality chokepoint (YamlDotNet scalars
treated as strings; numerics classified via `decimal.TryParse(InvariantCulture)`
before any `double` fallback; `DBNull`↔null coalescing), the four corrected
behaviors (case-folding via `ToLowerInvariant`, partial-update via an explicit
ordered `(column,value)` list, FK resolution → `<field>_id`, LF-normalized MD5
checksum), canonical-JSON `record_key` via `Utf8JsonWriter` +
`UnsafeRelaxedJsonEscaping`, the SQLite dialect realizing the named-parameter
`placeholder` refinement (`$pN`), and the xUnit conformance runner. TFM is
`net10.0` (only the .NET 10 SDK resolved in the delivery environment; a release
build would multi-target `netstandard2.0;net8.0` for reach with a
`Convert.ToHexString` polyfill).

→ `.hero/planning/initiatives/sprout-tier2/csharp-lib-spec.md`

**Files (when delivered):** new .NET solution (engine project + test/conformance
project); references `/spec/format.md`, `/spec/seed-file.schema.json`, and
`/conformance/` (schema.sql, cases, RUNNER.md).
**Skip:** DI/host glue, Postgres/MySQL conformance, FK PK-name configurability,
any framework integration beyond connection-in/result-out.

The main .NET hazard to watch: **YamlDotNet hands scalars back as strings** (the
inverse of Java's Jackson), so the `decimal.TryParse`-before-`double` numeric
classification is load-bearing — get it wrong and every numeric seed value
spuriously "changes" against its numeric DB column.

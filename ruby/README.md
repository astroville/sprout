# Sprout (Ruby)

A native Ruby implementation of the [Sprout seeding engine](../spec/format.md): it
applies declarative YAML seed files to a relational database **idempotently**, with
change-tracking, checksum-based file skipping, and `dependsOn` ordering. It runs the
**same** seed corpus, with the **same** corrected apply semantics, as the
Java/Go/Rust/TS engines, and is certified against the shared
[`/conformance`](../conformance) corpus (18/18 cases, both applies).

## Usage

The host app owns its DB connection; Sprout borrows it (mirroring Java's
caller-owns-the-connection contract). Run it at app boot:

```ruby
require "sprout"
require "sqlite3"

db = SQLite3::Database.new("app.db")
result = Sprout.apply(db, base_path: "db/seed/")
# Sprout never opens or closes db. result.files holds per-file/per-entry outcomes.
```

- `Sprout.apply(conn, base_path:)` — default; checksum-skips unchanged files (§12).
- `Sprout.force_apply(conn, base_path:)` — bypasses the checksum skip, re-runs every
  entry (entry-level idempotency converges to SKIPPED).
- `content:` — a `{filename => bytes}` map instead of a directory (the harness path).
- `validate: true` — opt-in JSON-Schema pre-validation (needs the `json_schemer`
  soft dependency).
- `history: false` — disable `sprout_history` recording.

## Architecture

| Layer | File | Responsibility |
|---|---|---|
| Public API | `lib/sprout.rb` | `apply` / `force_apply`, adapter auto-detection |
| Engine | `lib/sprout/engine.rb` | per-file transaction & rollback (§10), checksum skip (§12) |
| Executor | `lib/sprout/executor.rb` | 3 actions + 5 outcomes, FK resolution (§8), partial-update (§9), case-folding (§7) |
| Comparator | `lib/sprout/equality.rb` | §6 value-based numeric equality via `BigDecimal` |
| Loader | `lib/sprout/loader.rb` | manifest, name derivation, LF-normalized MD5 checksum (§12), topo-sort (§13) |
| `record_key` | `lib/sprout/record_key.rb` | canonical-JSON identity (§11) via `JSON.generate` |
| Dialect seam | `lib/sprout/dialect.rb` | quote / placeholder / metadata DDL ([dialect-seam](../spec/dialect-seam.md)) |
| DB port | `lib/sprout/db/adapter.rb` | driver-agnostic port; `sqlite3_adapter.rb` is the conformance target |

### The spine: numeric value-equality

Psych types YAML `1300` as `Integer` and `1300.00` / `1.3e3` as `Float`, while a
driver may return a `DECIMAL` column as `BigDecimal`, a numeric `String`, an
`Integer`, or a `Float`. `Sprout::Equality.value_equal?` canonicalizes **every**
numeric to `BigDecimal` — via `BigDecimal(float.to_s)`, never `Float#==` — so
`1300 == 1300.00 == 1.3e3` regardless of how the parser or driver typed the value.

## Dependencies

- **Runtime:** stdlib only (`bigdecimal`, `digest`, `json`, `psych`/`yaml`).
  `bigdecimal` is declared explicitly for Ruby 3.4+ where it is a bundled gem.
- **Driver gems** (`sqlite3`, `pg`, `mysql2`) are brought by the host app; Sprout
  adapters require them lazily.
- **Soft deps** (`activerecord`, `json_schemer`) are never runtime dependencies and
  are required lazily only when their feature is used.

Supported Ruby: **3.1+**.

## Testing

```sh
bundle install
bundle exec rspec
```

The conformance harness (`spec/conformance_spec.rb` + `spec/conformance/runner.rb`)
runs one example per `/conformance` case against a fresh in-memory SQLite DB,
diffing the four surfaces (outcomes / tables / checksum / history) and re-applying
for idempotency.

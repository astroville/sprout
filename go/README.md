# go

Native, idiomatic Go implementation of the Sprout seeding engine (Tier 1). It
mirrors the Java reference's caller-owns-the-connection contract and certifies
**18/18 against the shared `/conformance` corpus** on pure-Go
`modernc.org/sqlite` (cgo-free).

Module path: `github.com/bdwheeler/sprout/go`.

## Public API (`package sprout`)

```go
sprout.Apply(ctx, db, opts...)    // *sql.DB: one transaction per seed file, commits each
sprout.ApplyTx(ctx, tx, opts...)  // *sql.Tx: joins the caller's tx, per-file rollback via SAVEPOINT, never commits
sprout.Plan(ctx, db, opts...)     // no-commit preview (sugar for Apply + WithDryRun)
sprout.Status(ctx, db, opts...)   // read sprout_checksum + sprout_history (read-only)
```

Options: `WithDir(path)`, `WithFS(fsys, base)` (go:embed), `WithForce()`,
`WithDryRun()`, `WithHistory(bool)`, `WithDialect(d)`.

Ship seeds inside the binary with `go:embed`:

```go
//go:embed db/seed/*.yaml db/seed/seeds.list
var seeds embed.FS

sprout.Apply(ctx, db, sprout.WithFS(seeds, "db/seed"))
```

## Build & test

```sh
cd go
go test ./...                 # unit tests + the conformance harness
go test ./conformance/ -v     # 18/18 conformance cases, one subtest each
CGO_ENABLED=0 go build ./...  # proves the cgo-free driver choice
```

The engine implements the corrected `format.md` semantics: case-folding, decimal
value-equality, canonical-JSON `record_key`, always-quote identifiers, and
LF-normalized checksums. The `modernc.org/sqlite` driver is a **test-only**
dependency (the library never imports it; applications use their own
`database/sql` driver).

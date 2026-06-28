---
title: "Sprout Tier 1 — native ports that deliver now"
slug: sprout-tier1
type: initiative
status: planning
size: x-large
parent: sprout-polyglot
tags: [tier1, go, rust, cli, port, dialect, conformance]
child:
  - go-lib
  - go-cli
  - rust-lib
  - dialect-pg-mysql
---
# Sprout Tier 1 — native ports that deliver now

## Summary

The deliver-now tier. Once the Foundation exit gate
(`java-conformance-wiring`) is green, Tier 1 fans out into native engines that
behave byte-identically to Java: a Go engine, a Rust engine, a cross-language
CLI over the Go engine, and Postgres + MySQL dialects across all three shipped
engines (Java, Go, Rust). These are real implementations certified against the
shared conformance corpus — the tier that proves the format-as-product thesis
with running code.

## Goals

1. **Native Go engine** (`go-lib`) certifying green against `/conformance`,
   accepting the host app's `*sql.DB` / `*sql.Tx`.
2. **Cross-language CLI** (`go-cli`) — a thin static binary over `go-lib` for
   apply / dry-run / force-apply / status / validate.
3. **Native Rust engine** (`rust-lib`) certifying green against `/conformance`,
   accepting the host app's connection / transaction.
4. **Postgres + MySQL dialects** (`dialect-pg-mysql`) across Java, Go, and Rust,
   behind the dialect seam, with per-dialect integration tests.

## Children

| # | Slug | Priority | Depends on | Status | What it delivers |
|---|------|----------|------------|--------|------------------|
| 1 | `go-lib` | P1 | java-conformance-wiring | planning | Native Go engine, certifies green against `/conformance`. |
| 2 | `go-cli` | P1 | go-lib | planning | Cross-language CLI, static binary over `go-lib`. |
| 3 | `rust-lib` | P1 | java-conformance-wiring | planning | Native Rust engine, certifies green against `/conformance`. |
| 4 | `dialect-pg-mysql` | P2 | go-lib, rust-lib, java-conformance-wiring | planning | Postgres + MySQL dialects in Java, Go, Rust. Per-dialect integration tests. (epic) |

## Sequencing / dependency order

```
java-conformance-wiring (Foundation exit gate)
   ├─> go-lib ──> go-cli
   └─> rust-lib
go-lib + rust-lib + java-conformance-wiring
   └─> dialect-pg-mysql
```

`go-lib` and `rust-lib` are independent languages sharing one oracle — they fan
out in parallel off the Foundation gate. `go-cli` is the **only hard
intra-tier serialization**: it is a thin wrapper and cannot start until `go-lib`
is real. `dialect-pg-mysql` waits for both engines to exist; it is an epic and
should be split into per-language sub-items (Java PG/MySQL, Go PG/MySQL, Rust
PG/MySQL) at delivery time.

## Tier-specific risks

1. **Numeric equality reproduction.** Go's `database/sql` and Rust's numeric
   typing each disagree with Java's BigDecimal `1`==`1.0`==`1.00` rule
   (`SeedExecutor.java:335-338`) by default. Go needs `math/big` or
   string-canonicalization; Rust needs `rust_decimal` or canonical-string
   compare. Easy to get subtly wrong → spurious updates or missed changes.
2. **FK nested-map detection in static type systems.** Java leans on
   `instanceof Map` (`SeedExecutor.java:289-313`). Go's `interface{}` switching
   and Rust's explicit value model (enum over `serde_yaml::Value`) are the most
   error-prone parts of those ports.
3. **Column case folding** must mirror the lowercasing at
   `SeedExecutor.java:230` so change-detection keys align across drivers.
4. **Checksum byte-identity** depends on hashing raw file bytes with no
   re-encoding — identical to Java's `SeedLoader.java:193-203` behavior.
5. **CLI scope creep.** `go-cli` must stay thin; any behavior it needs that
   isn't in `go-lib` is a signal to push it down into the library. `validate`
   must run with zero DB access.
6. **PG/MySQL integration weight.** Three languages × two databases = six
   dialect impls + six Testcontainers matrices. The per-language split keeps
   each deliverable reviewable. SQLite's dynamic typing may surface edge cases
   (numeric scale, booleans, reserved words) on strictly-typed PG/MySQL.

## Kickoff

The deliver-now tier — native Go and Rust engines that behave byte-identically
to Java, a cross-language CLI over the Go engine, then Postgres/MySQL dialects
across all three. Fans out off the Foundation exit gate.

**Status:** planning — 4 child stubs scaffolded; blocked on the Foundation gate
(`java-conformance-wiring`), no code yet.

**Pick up at:** once `java-conformance-wiring` is green, start `go-lib` and
`rust-lib` in parallel. `go-cli` follows `go-lib`; do not start it early.

→ `.hero/planning/initiatives/sprout-tier1/spec.md`

**Files:** `src/main/java/dev/sprout/SeedExecutor.java:230,289-313,335-338`, `src/main/java/dev/sprout/SeedLoader.java:193-203`
**Skip:** starting any Tier 1 port before the Foundation gate is green (no trustworthy oracle); pulling PG/MySQL forward (it waits on both engines).

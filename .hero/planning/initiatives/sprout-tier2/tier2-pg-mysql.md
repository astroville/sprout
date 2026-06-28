---
title: "Postgres + MySQL dialects across Python, TypeScript, Ruby, C#"
slug: tier2-pg-mysql
type: epic
status: done
size: large
parent: sprout-tier2
depends-on: [python-lib-spec, ts-lib-spec, ruby-lib-spec, csharp-lib-spec]
tags: [dialect, postgres, mysql, paramstyle, tier2, conformance]
---
# Postgres + MySQL dialects across Python, TypeScript, Ruby, C#

## Context

The four Tier-2 engines (Python, TypeScript, Ruby, C#) ship certified against
SQLite only. Each abstracts its DB access behind the dialect seam, so adding
Postgres + MySQL is additive — the engine logic does not change, only new
dialect implementations + driver wiring + live conformance harnesses. This epic
mirrors the Tier-1 `dialect-pg-mysql` work for the Tier-2 languages and reuses
the shared schema variants `conformance/schema.postgres.sql` /
`conformance/schema.mysql.sql` and the frozen `expected.yaml` corpus verbatim.

## Goal

Every Tier-2 engine certifies all 18 conformance cases against real local
Postgres 17 AND real local MySQL 8.0, on first + second apply, with the existing
SQLite suite staying green and the frozen corpus untouched.

## Approach

Per language: add a `PostgresDialect` (`$N` or driver-native paramstyle,
`BIGINT GENERATED ALWAYS AS IDENTITY`, ANSI double-quote) and a `MySqlDialect`
(`?` / driver-native paramstyle, `BIGINT AUTO_INCREMENT` + `DATETIME`, backtick
quote); wire the driver as a dependency; add a live conformance harness that
loads the matching schema variant, applies via the engine, diffs the four
surfaces against the shared `expected.yaml`, and re-applies for idempotency.
Drivers: Python — `psycopg` + `PyMySQL`; TypeScript — `pg` + `mysql2`;
Ruby — `pg` + `mysql2`; C# — `Npgsql` + `MySqlConnector`. Each language gets its
own conformance databases (`sprout_conformance_<lang>`) to run in isolation.

## Acceptance Criteria

- THE SYSTEM SHALL certify each Tier-2 engine 18/18 against live Postgres and
  18/18 against live MySQL, on first and second apply.
- THE SYSTEM SHALL keep each engine's existing SQLite conformance + unit tests green.
- THE SYSTEM SHALL route every placeholder and identifier through the dialect seam
  (no hardcoded token), handling each driver's decimal/identity scan types so
  §6 value-equality holds.
- THE SYSTEM SHALL NOT edit the frozen corpus (`expected.yaml`, `schema.sql`) and
  SHALL reuse the existing `schema.postgres.sql` / `schema.mysql.sql` variants.

## Delivery

Four independent per-language slices (Python, TypeScript, Ruby, C#), deliverable
in parallel against their own conformance databases.

## Kickoff

Additive multi-DB extension of the four Tier-2 engines, live-certified against
local Postgres + MySQL, reusing the shared schema variants and frozen corpus.

**Status:** planning — delivering the four per-language slices.

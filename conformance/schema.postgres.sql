-- conformance/schema.postgres.sql — the Postgres target schema for the Sprout
-- conformance corpus.
--
-- The Postgres-typed variant of schema.sql. Loaded into a FRESH Postgres schema
-- (search_path) before each case by the Postgres conformance harness (see
-- go/conformance/postgres_test.go and RUNNER.md). It defines ONLY the user
-- (target) tables; the same logical tables/columns as schema.sql, Postgres-typed.
--
-- The metadata tables `sprout_checksum` and `sprout_history` are INTENTIONALLY
-- ABSENT here. Per format.md §11 they are created by the engine under test
-- (idempotently, via the dialect's metadataDdl()), not by this schema.
--
-- Identity columns use `BIGINT GENERATED ALWAYS AS IDENTITY` (SQL-standard, the
-- canonical form in dialect-pg-mysql, the counterpart to SQLite's INTEGER PRIMARY
-- KEY AUTOINCREMENT). DECIMAL(10,2) is exact NUMERIC on Postgres (no affinity
-- ambiguity). Identifiers stay lowercase/mixed exactly as the SQLite schema
-- intends: unquoted names fold to lowercase (matching the engine's quoted
-- lowercase emission); the mixed-case "userName" column and the reserved-word
-- "order"/"select" identifiers are quoted so Postgres preserves them verbatim.

-- FK target. PK is named `id` (the mandated default for FK resolution, format.md §8).
CREATE TABLE category (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    code TEXT UNIQUE NOT NULL,
    name TEXT NOT NULL,
    sort_order INTEGER DEFAULT 0   -- proves partial-update leaves it untouched (§9)
);

-- FK child + DECIMAL value-equality surface (case 13 targets `price`).
CREATE TABLE product (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    code TEXT UNIQUE NOT NULL,
    name TEXT NOT NULL,
    price DECIMAL(10,2),
    category_id BIGINT REFERENCES category(id)
);

-- Column for the case-folding bug-catcher (case 12, fix #1).
--
-- The corpus is dialect-agnostic and frozen: case 12 expects the `userName` field
-- to fold to lowercase `username`, INSERT successfully, store the value, and
-- converge to SKIPPED on the second apply (NOT a spurious UPDATED). The engine
-- emits the field always-quoted-and-lowercased as "username".
--
-- On SQLite the column is declared "userName", but SQLite matches identifiers
-- case-insensitively, so the engine's "username" reaches it. Postgres is
-- case-SENSITIVE for quoted identifiers — a quoted "userName" column would NOT be
-- reachable by the engine's "username" and the insert would FAIL, diverging from
-- the frozen INSERTED expectation. The faithful Postgres realization of the same
-- intent ("the folded lowercase name reaches this column") is therefore an
-- UNQUOTED `username` column: Postgres folds the unquoted name to lowercase
-- `username`, which the engine's quoted "username" matches exactly. The §7
-- fold-to-lowercase behavior is exercised identically to SQLite — both sides fold
-- to `username` and line up — which is what makes the second apply SKIPPED rather
-- than a churned UPDATED. The comparator reads the column back as `username` and
-- case-insensitively matches the manifest's `userName` assertion.
CREATE TABLE account (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    email TEXT UNIQUE NOT NULL,
    username TEXT
);

-- Composite key (no surrogate `id`; identity is two columns).
-- Proves composite-key WHERE order + composite record_key (case 18).
CREATE TABLE membership (
    tenant_id TEXT NOT NULL,
    code TEXT NOT NULL,
    role TEXT NOT NULL,
    PRIMARY KEY (tenant_id, code)
);

-- Reserved-word table with a reserved-word column, for the always-quote
-- requirement (case 15, format.md §14). ANSI double-quote identifiers. An engine
-- that emits these bare fails to parse on Postgres.
CREATE TABLE "order" (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    code TEXT UNIQUE NOT NULL,
    "select" TEXT
);

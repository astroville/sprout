-- conformance/schema.sql — the SQLite target schema for the Sprout conformance corpus.
--
-- Loaded verbatim into a FRESH in-memory SQLite database before each case (see
-- RUNNER.md). It defines ONLY the user (target) tables.
--
-- The metadata tables `sprout_checksum` and `sprout_history` are INTENTIONALLY
-- ABSENT here. Per format.md §11 they are created by the engine under test
-- (idempotently, before any checksum/history access). The runner asserts the
-- engine created them; schema.sql must NOT create them.
--
-- This schema exercises the full apply surface:
--   * category    — FK target, default `id` PK, partial-update witness (sort_order)
--   * product     — FK child + DECIMAL value-equality surface (price)
--   * account     — mixed-case "userName" column (case-folding bug-catcher, fix #1)
--   * membership  — composite primary key (composite WHERE + composite record_key)
--   * "order"     — reserved-word table with reserved-word column "select" (always-quote, fix #4)

-- FK target. PK is named `id` (the mandated default for FK resolution, format.md §8).
CREATE TABLE category (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    code TEXT UNIQUE NOT NULL,
    name TEXT NOT NULL,
    sort_order INTEGER DEFAULT 0   -- proves partial-update leaves it untouched (§9)
);

-- FK child + DECIMAL value-equality surface (case 13 targets `price`).
CREATE TABLE product (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    code TEXT UNIQUE NOT NULL,
    name TEXT NOT NULL,
    price DECIMAL(10,2),
    category_id INTEGER REFERENCES category(id)
);

-- Mixed-case column for the case-folding bug-catcher (case 12, fix #1).
-- The column is physically created mixed-case as "userName"; the YAML field
-- `userName` must fold (lowercase both sides) to match it.
CREATE TABLE account (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    email TEXT UNIQUE NOT NULL,
    "userName" TEXT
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
-- requirement (case 15, format.md §14). An engine that emits these bare fails
-- to parse on SQLite.
CREATE TABLE "order" (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    code TEXT UNIQUE NOT NULL,
    "select" TEXT
);

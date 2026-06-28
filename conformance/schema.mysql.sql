-- conformance/schema.mysql.sql — the MySQL target schema for the Sprout
-- conformance corpus.
--
-- The MySQL-typed variant of schema.sql. Authored for the deferred MySQL
-- conformance verification (the local MySQL install is broken; live conformance
-- is explicitly deferred — see dialect-pg-mysql). It defines ONLY the user
-- (target) tables: the same logical tables/columns as schema.sql, MySQL-typed.
--
-- The metadata tables `sprout_checksum` and `sprout_history` are INTENTIONALLY
-- ABSENT here. Per format.md §11 they are created by the engine under test
-- (idempotently, via the dialect's metadataDdl()), not by this schema.
--
-- Identity columns use `BIGINT AUTO_INCREMENT` (MySQL idiom; requires the column
-- be a key — it is, via PRIMARY KEY). DECIMAL(10,2) is exact on MySQL (the
-- connector returns DECIMAL as text). Identifiers are backtick-quoted; the
-- mixed-case `userName` column and the reserved-word `order`/`select` identifiers
-- are backtick-quoted so MySQL preserves them. The harness must pin
-- lower_case_table_names=1 at container init so lowercase table names are
-- deterministic across CI operating systems.

-- FK target. PK is named `id` (the mandated default for FK resolution, format.md §8).
CREATE TABLE `category` (
    `id` BIGINT AUTO_INCREMENT PRIMARY KEY,
    `code` VARCHAR(255) UNIQUE NOT NULL,
    `name` VARCHAR(255) NOT NULL,
    `sort_order` INTEGER DEFAULT 0   -- proves partial-update leaves it untouched (§9)
);

-- FK child + DECIMAL value-equality surface (case 13 targets `price`).
CREATE TABLE `product` (
    `id` BIGINT AUTO_INCREMENT PRIMARY KEY,
    `code` VARCHAR(255) UNIQUE NOT NULL,
    `name` VARCHAR(255) NOT NULL,
    `price` DECIMAL(10,2),
    `category_id` BIGINT,
    FOREIGN KEY (`category_id`) REFERENCES `category` (`id`)
);

-- Column for the case-folding bug-catcher (case 12, fix #1).
-- MySQL column-name matching is case-insensitive regardless of quoting, so the
-- engine's lowercase backtick-quoted `username` reaches this column whether it is
-- declared `userName` or `username`. It is declared lowercase `username` to match
-- the Postgres variant and keep the three variants' logical column sets identical
-- (the schema-variant completeness check). Case 12 folds both sides to `username`,
-- INSERTs, stores the value, and converges to SKIPPED on the second apply.
CREATE TABLE `account` (
    `id` BIGINT AUTO_INCREMENT PRIMARY KEY,
    `email` VARCHAR(255) UNIQUE NOT NULL,
    `username` VARCHAR(255)
);

-- Composite key (no surrogate `id`; identity is two columns).
-- Proves composite-key WHERE order + composite record_key (case 18).
CREATE TABLE `membership` (
    `tenant_id` VARCHAR(255) NOT NULL,
    `code` VARCHAR(255) NOT NULL,
    `role` VARCHAR(255) NOT NULL,
    PRIMARY KEY (`tenant_id`, `code`)
);

-- Reserved-word table with a reserved-word column, for the always-quote
-- requirement (case 15, format.md §14). Backtick identifiers. An engine that
-- emits these bare fails to parse on MySQL.
CREATE TABLE `order` (
    `id` BIGINT AUTO_INCREMENT PRIMARY KEY,
    `code` VARCHAR(255) UNIQUE NOT NULL,
    `select` VARCHAR(255)
);

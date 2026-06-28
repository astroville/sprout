package sprout

import (
	"strconv"
	"strings"
)

// PostgresDialect is the Postgres realization of the dialect seam
// (spec/dialect-seam.md §7.1). It is an additive implementation of the same
// Dialect interface SQLiteDialect satisfies — no interface change.
//
//   - Quote: ANSI double-quote with "" doubling escape (identical rule to SQLite).
//   - Placeholder: positional-NUMBERED "$N" (1-based). database/sql does not
//     normalize placeholders; the pgx/lib/pq driver binds $1..$N positionally to
//     args[0..N-1], so the rendered index MUST equal the 1-based ordinal of the
//     value in the args slice (the engine's ordered-param walk guarantees this).
//   - MetadataDDL: BIGINT GENERATED ALWAYS AS IDENTITY, TIMESTAMPTZ applied_at,
//     record_key VARCHAR(1024).
type PostgresDialect struct{}

// Name returns "postgres".
func (PostgresDialect) Name() string { return "postgres" }

// Quote wraps the identifier in ANSI double quotes, doubling any embedded quote.
func (PostgresDialect) Quote(identifier string) string {
	return `"` + strings.ReplaceAll(identifier, `"`, `""`) + `"`
}

// Placeholder returns "$N" for the 1-based index (Postgres positional-numbered).
func (PostgresDialect) Placeholder(index int) string {
	return "$" + strconv.Itoa(index)
}

// MetadataDDL returns the Postgres-typed sprout_checksum then sprout_history DDL
// (dialect-pg-mysql §"Postgres metadataDdl()"). Idempotent CREATE TABLE IF NOT
// EXISTS in execution order.
func (PostgresDialect) MetadataDDL() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS sprout_checksum (
    file_name VARCHAR(255) PRIMARY KEY,
    checksum VARCHAR(32) NOT NULL,
    applied_at TIMESTAMPTZ DEFAULT now()
)`,
		`CREATE TABLE IF NOT EXISTS sprout_history (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    file_name VARCHAR(255) NOT NULL,
    table_name VARCHAR(255) NOT NULL,
    record_key VARCHAR(1024) NOT NULL,
    action VARCHAR(32) NOT NULL,
    applied_at TIMESTAMPTZ DEFAULT now()
)`,
	}
}

// MySQLDialect is the MySQL realization of the dialect seam
// (spec/dialect-seam.md §7.2). Additive implementation of the same Dialect
// interface.
//
//   - Quote: backtick with backtick-doubling escape — the ONLY target dialect
//     needing a non-`"` quote char, exactly the divergence the seam isolates.
//   - Placeholder: positional-ANONYMOUS "?" (index ignored); the go-sql-driver/mysql
//     driver uses "?" like SQLite.
//   - MetadataDDL: BIGINT AUTO_INCREMENT, DATETIME/TIMESTAMP applied_at,
//     record_key VARCHAR(1024) (plain text, NOT a JSON column).
//
// Live MySQL conformance is deferred (broken local install); this dialect is
// covered by unit tests on its emitted DDL, quoting, and placeholder only.
type MySQLDialect struct{}

// Name returns "mysql".
func (MySQLDialect) Name() string { return "mysql" }

// Quote wraps the identifier in backticks, doubling any embedded backtick.
func (MySQLDialect) Quote(identifier string) string {
	return "`" + strings.ReplaceAll(identifier, "`", "``") + "`"
}

// Placeholder returns "?" for every index; MySQL uses positional-anonymous binds.
func (MySQLDialect) Placeholder(index int) string { return "?" }

// MetadataDDL returns the MySQL-typed sprout_checksum then sprout_history DDL
// (dialect-pg-mysql §"MySQL metadataDdl()"). sprout_history.applied_at is DATETIME
// to avoid the bare-TIMESTAMP implicit ON UPDATE trap; record_key is VARCHAR(1024)
// (NOT a JSON column — it is opaque canonical-JSON text compared byte-for-byte).
func (MySQLDialect) MetadataDDL() []string {
	return []string{
		"CREATE TABLE IF NOT EXISTS sprout_checksum (\n" +
			"    file_name VARCHAR(255) PRIMARY KEY,\n" +
			"    checksum VARCHAR(32) NOT NULL,\n" +
			"    applied_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP\n" +
			")",
		"CREATE TABLE IF NOT EXISTS sprout_history (\n" +
			"    id BIGINT AUTO_INCREMENT PRIMARY KEY,\n" +
			"    file_name VARCHAR(255) NOT NULL,\n" +
			"    table_name VARCHAR(255) NOT NULL,\n" +
			"    record_key VARCHAR(1024) NOT NULL,\n" +
			"    action VARCHAR(32) NOT NULL,\n" +
			"    applied_at DATETIME DEFAULT CURRENT_TIMESTAMP\n" +
			")",
	}
}

package sprout

import "strings"

// Dialect is the Go realization of the format.md dialect seam (spec/dialect-seam.md).
// It isolates the small set of SQL fragments that vary by database engine so the
// portable engine never spells dialect-specific SQL.
//
// This is the four-operation surface the Java reference ships: MetadataDDL, Quote,
// Placeholder, and Name. The seam's fifth operation, paramStyle(), is omitted here
// for the same reason Java omits it — the shipped Go lib targets SQLite, whose
// paramstyle is the constant POSITIONAL_ANONYMOUS ("?"), and nothing in the apply
// path branches on a declarative descriptor. A future Go Postgres dialect using a
// native $N binding would surface the paramstyle generalization flagged as a
// dialect-seam coordination note; it is not a go-lib deliverable.
type Dialect interface {
	// MetadataDDL returns the ordered, idempotent CREATE TABLE IF NOT EXISTS
	// statements for sprout_checksum then sprout_history (format.md §11).
	MetadataDDL() []string
	// Quote always-quotes one identifier (already case-folded to lowercase per
	// format.md §7) with the dialect quote char and doubling escape, no
	// reserved-word list (format.md §14).
	Quote(identifier string) string
	// Placeholder renders the bind token for the 1-based index-th parameter.
	Placeholder(index int) string
	// Name is the stable lowercase dialect identifier (e.g. "sqlite").
	Name() string
}

// SQLiteDialect is the conformance target dialect. It emits SQL exactly per the
// SQLite reference in spec/dialect-seam.md §6.
type SQLiteDialect struct{}

// Name returns "sqlite".
func (SQLiteDialect) Name() string { return "sqlite" }

// Quote wraps the identifier in ANSI double quotes, doubling any embedded quote.
func (SQLiteDialect) Quote(identifier string) string {
	return `"` + strings.ReplaceAll(identifier, `"`, `""`) + `"`
}

// Placeholder returns "?" for every index; SQLite uses positional-anonymous binds.
func (SQLiteDialect) Placeholder(index int) string { return "?" }

// MetadataDDL returns the exact SQLite DDL from dialect-seam §6.4. The
// sprout_history.id column MUST be INTEGER (not BIGINT) for AUTOINCREMENT to attach.
func (SQLiteDialect) MetadataDDL() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS sprout_checksum (
    file_name TEXT PRIMARY KEY,
    checksum TEXT NOT NULL,
    applied_at TEXT DEFAULT CURRENT_TIMESTAMP
)`,
		`CREATE TABLE IF NOT EXISTS sprout_history (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    file_name TEXT NOT NULL,
    table_name TEXT NOT NULL,
    record_key TEXT NOT NULL,
    action TEXT NOT NULL,
    applied_at TEXT DEFAULT CURRENT_TIMESTAMP
)`,
	}
}

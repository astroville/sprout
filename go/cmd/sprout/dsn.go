package main

import (
	"fmt"
	"strings"

	sprout "github.com/bdwheeler/sprout/go"
)

// resolvedDSN is the outcome of mapping a user-facing DSN to a database/sql
// driver name, a normalized driver-native DSN, and a go-lib Dialect.
type resolvedDSN struct {
	Driver  string         // database/sql driver name (e.g. "sqlite")
	DSN     string         // driver-native DSN string
	Dialect sprout.Dialect // go-lib dialect for this engine
}

// dsnError is a usage/configuration error in the DSN: it maps to exit code 2.
type dsnError struct{ msg string }

func (e *dsnError) Error() string { return e.msg }

// resolveDSN maps a user-facing DSN to its driver, native DSN, and dialect. The
// scheme is the single source of routing: adding Postgres/MySQL later is a new
// case here, not a rewrite. Non-sqlite schemes are recognized so the error is
// specific rather than a generic driver-not-registered panic at sql.Open time.
func resolveDSN(raw string) (resolvedDSN, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return resolvedDSN{}, &dsnError{"a DSN is required (use --dsn)"}
	}

	scheme := schemeOf(trimmed)
	switch scheme {
	case "sqlite", "sqlite3", "file":
		return resolvedDSN{
			Driver:  "sqlite",
			DSN:     normalizeSQLiteDSN(trimmed, scheme),
			Dialect: sprout.SQLiteDialect{},
		}, nil
	case "postgres", "postgresql":
		return resolvedDSN{}, &dsnError{
			"postgres dialect not yet available (tracked in dialect-pg-mysql); only sqlite DSNs are supported today",
		}
	case "mysql":
		return resolvedDSN{}, &dsnError{
			"mysql dialect not yet available (tracked in dialect-pg-mysql); only sqlite DSNs are supported today",
		}
	default:
		return resolvedDSN{}, &dsnError{fmt.Sprintf(
			"unrecognized DSN scheme %q: expected one of sqlite://, file:, postgres://, mysql:// (got %q)",
			scheme, raw)}
	}
}

// schemeOf extracts the lowercase scheme from a DSN. It handles both the
// "scheme://rest" form and the bare "file:rest" form, and returns "" when no
// scheme delimiter is present.
func schemeOf(dsn string) string {
	if i := strings.Index(dsn, "://"); i >= 0 {
		return strings.ToLower(dsn[:i])
	}
	// file:./app.db (single colon, no //) — common SQLite spelling.
	if i := strings.Index(dsn, ":"); i >= 0 {
		return strings.ToLower(dsn[:i])
	}
	return ""
}

// normalizeSQLiteDSN converts a user-facing sqlite DSN into the form
// modernc.org/sqlite expects. modernc accepts a bare path or a "file:" URI; it
// does not understand the "sqlite://"/"sqlite3://" scheme, so we strip it.
//
//	sqlite://./app.db   -> file:./app.db
//	sqlite3://./app.db  -> file:./app.db
//	sqlite://:memory:   -> :memory:
//	file:./app.db       -> file:./app.db (passed through unchanged)
func normalizeSQLiteDSN(dsn, scheme string) string {
	switch scheme {
	case "file":
		return dsn // already in modernc's native form
	case "sqlite", "sqlite3":
		rest := strings.TrimPrefix(dsn, scheme+"://")
		if rest == ":memory:" {
			return ":memory:"
		}
		return "file:" + rest
	default:
		return dsn
	}
}

package sprout

import (
	"strings"
	"testing"
)

// TestPostgresDialect covers the Postgres dialect's quoting, $N placeholder, and
// metadata DDL (spec/dialect-seam.md §7.1, dialect-pg-mysql).
func TestPostgresDialect(t *testing.T) {
	d := PostgresDialect{}

	if d.Name() != "postgres" {
		t.Errorf("Name() = %q, want postgres", d.Name())
	}

	// Quote: ANSI double-quote with "" doubling escape (identical rule to SQLite).
	quoteCases := map[string]string{
		"order":       `"order"`,
		"category_id": `"category_id"`,
		"username":    `"username"`,
		`weird"name`:  `"weird""name"`,
	}
	for in, want := range quoteCases {
		if got := d.Quote(in); got != want {
			t.Errorf("Quote(%q) = %q, want %q", in, got, want)
		}
	}

	// Placeholder: positional-numbered $N, 1-based.
	for i, want := range map[int]string{1: "$1", 2: "$2", 3: "$3", 10: "$10"} {
		if got := d.Placeholder(i); got != want {
			t.Errorf("Placeholder(%d) = %q, want %q", i, got, want)
		}
	}

	ddl := d.MetadataDDL()
	if len(ddl) != 2 {
		t.Fatalf("MetadataDDL len = %d, want 2", len(ddl))
	}
	assertContainsAll(t, "postgres checksum DDL", ddl[0],
		"CREATE TABLE IF NOT EXISTS sprout_checksum", "file_name VARCHAR(255) PRIMARY KEY", "TIMESTAMPTZ")
	assertContainsAll(t, "postgres history DDL", ddl[1],
		"CREATE TABLE IF NOT EXISTS sprout_history",
		"id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY",
		"record_key VARCHAR(1024) NOT NULL", "TIMESTAMPTZ")
	if !strings.HasPrefix(ddl[0], "CREATE TABLE IF NOT EXISTS sprout_checksum") {
		t.Errorf("checksum DDL must come first, got: %s", ddl[0])
	}
}

// TestMySQLDialect covers the MySQL dialect (spec/dialect-seam.md §7.2). MySQL has
// no live conformance in this delivery (the local install is broken); it is
// dialect+unit-tested only — live conformance is DEFERRED.
func TestMySQLDialect(t *testing.T) {
	d := MySQLDialect{}

	if d.Name() != "mysql" {
		t.Errorf("Name() = %q, want mysql", d.Name())
	}

	// Quote: backtick with backtick-doubling escape — the only dialect needing a
	// non-`"` quote char.
	quoteCases := map[string]string{
		"order":       "`order`",
		"select":      "`select`",
		"category_id": "`category_id`",
		"weird`name":  "`weird``name`",
	}
	for in, want := range quoteCases {
		if got := d.Quote(in); got != want {
			t.Errorf("Quote(%q) = %q, want %q", in, got, want)
		}
	}

	// Placeholder: positional-anonymous "?" for every index.
	for _, i := range []int{1, 2, 5, 99} {
		if got := d.Placeholder(i); got != "?" {
			t.Errorf("Placeholder(%d) = %q, want ?", i, got)
		}
	}

	ddl := d.MetadataDDL()
	if len(ddl) != 2 {
		t.Fatalf("MetadataDDL len = %d, want 2", len(ddl))
	}
	assertContainsAll(t, "mysql checksum DDL", ddl[0],
		"CREATE TABLE IF NOT EXISTS sprout_checksum", "file_name VARCHAR(255) PRIMARY KEY",
		"TIMESTAMP DEFAULT CURRENT_TIMESTAMP")
	assertContainsAll(t, "mysql history DDL", ddl[1],
		"CREATE TABLE IF NOT EXISTS sprout_history",
		"id BIGINT AUTO_INCREMENT PRIMARY KEY",
		"record_key VARCHAR(1024) NOT NULL",
		"applied_at DATETIME DEFAULT CURRENT_TIMESTAMP")
	// record_key MUST NOT be a JSON column (it is opaque canonical-JSON text,
	// compared byte-for-byte by conformance).
	if strings.Contains(ddl[1], "JSON") {
		t.Errorf("mysql history DDL must not use a JSON column for record_key: %s", ddl[1])
	}
	if !strings.HasPrefix(ddl[0], "CREATE TABLE IF NOT EXISTS sprout_checksum") {
		t.Errorf("checksum DDL must come first, got: %s", ddl[0])
	}
}

// TestPlaceholderArgAlignment proves the Postgres $N token aligns 1-based with the
// i-th positional argument — the off-by-one hazard the epic Risks call out. The
// engine walks params in order and renders Placeholder(i) for the i-th value, so
// $1 binds args[0], $2 binds args[1], etc.
func TestPlaceholderArgAlignment(t *testing.T) {
	pg := PostgresDialect{}
	args := []string{"a", "b", "c", "d"}
	var tokens []string
	for i := range args {
		tokens = append(tokens, pg.Placeholder(i+1))
	}
	got := strings.Join(tokens, ",")
	if got != "$1,$2,$3,$4" {
		t.Errorf("postgres tokens = %q, want $1,$2,$3,$4", got)
	}
	// MySQL/SQLite render anonymous ? regardless of position.
	for _, d := range []Dialect{MySQLDialect{}, SQLiteDialect{}} {
		var anon []string
		for i := range args {
			anon = append(anon, d.Placeholder(i+1))
		}
		if got := strings.Join(anon, ","); got != "?,?,?,?" {
			t.Errorf("%s tokens = %q, want ?,?,?,?", d.Name(), got)
		}
	}
}

func assertContainsAll(t *testing.T, label, s string, subs ...string) {
	t.Helper()
	for _, sub := range subs {
		if !strings.Contains(s, sub) {
			t.Errorf("%s: missing %q in:\n%s", label, sub, s)
		}
	}
}

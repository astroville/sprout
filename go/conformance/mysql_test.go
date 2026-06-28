// MySQL conformance harness — runs the SAME 18 cases under ../../conformance/cases/
// against a REAL local MySQL, reusing the SQLite/Postgres harness comparator (this
// file lives in the same package).
//
// It is guarded: if SPROUT_MYSQL_DSN (or the default local DSN) is not reachable the
// suite SKIPS with a clear message. In an environment with a live MySQL it runs and
// MUST pass 18/18 on first and second apply, identical to the SQLite/Postgres result.
//
// Per case: get a clean schema in the test DB (DROP the case tables +
// sprout_checksum + sprout_history, then load schema.mysql.sql), apply the seeds via
// the engine with MySQLDialect over a go-sql-driver/mysql *sql.DB, diff the four
// surfaces against the SAME dialect-agnostic expected.yaml, then assert second-apply
// idempotency.
//
// MySQL type-return handling: the go-sql-driver/mysql connector returns
// DECIMAL(10,2) as []byte (e.g. []byte("1300.00")) and BIGINT AUTO_INCREMENT id as
// int64. The shared comparator (asDecimal / valueMatches) already normalizes []byte
// and int64 — queryRows' normalizeScan turns []byte into a string for non-decimal
// columns, and asDecimal parses []byte/string for the price column. A driver-probe
// test below pins the concrete DECIMAL scan type so a future driver change that
// breaks case 13 fails loudly.
package conformance

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	sprout "github.com/bdwheeler/sprout/go"
	_ "github.com/go-sql-driver/mysql"
)

const defaultMySQLDSN = "root@tcp(127.0.0.1:3306)/sprout_conformance"

// mysqlDSN returns the MySQL DSN, allowing SPROUT_MYSQL_DSN to override the default.
func mysqlDSN() string {
	if dsn := os.Getenv("SPROUT_MYSQL_DSN"); dsn != "" {
		return dsn
	}
	return defaultMySQLDSN
}

// openMySQL opens and pings the test MySQL, returning nil + a skip reason if the
// server is unreachable so the suite skips cleanly outside this environment.
func openMySQL(t *testing.T) (*sql.DB, bool) {
	t.Helper()
	db, err := sql.Open("mysql", mysqlDSN())
	if err != nil {
		t.Logf("SKIP mysql conformance: open %q: %v", mysqlDSN(), err)
		return nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3e9)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		t.Logf("SKIP mysql conformance: ping %q: %v (set SPROUT_MYSQL_DSN to a reachable server)", mysqlDSN(), err)
		return nil, false
	}
	return db, true
}

// mysqlTargetTables are the user (target) tables from schema.mysql.sql, plus the two
// engine-created metadata tables. All are dropped before each case for a clean
// per-case slate. The reserved-word table is backtick-quoted; children come before
// parents so FK constraints drop cleanly.
var mysqlTargetTables = []string{
	"sprout_history", "sprout_checksum", // metadata (engine-created)
	"`order`", "membership", "account", "product", "category", // user tables (FK order: children first)
}

func TestConformanceMySQL(t *testing.T) {
	db, ok := openMySQL(t)
	if !ok {
		t.Skip("mysql not reachable; skipping live conformance")
	}
	defer db.Close()

	schemaSQL, err := os.ReadFile(filepath.Join(corpusRoot, "schema.mysql.sql"))
	if err != nil {
		t.Fatalf("reading schema.mysql.sql: %v", err)
	}

	entries, err := os.ReadDir(casesRoot)
	if err != nil {
		t.Fatalf("reading cases dir: %v", err)
	}
	var caseDirs []string
	for _, e := range entries {
		if e.IsDir() {
			caseDirs = append(caseDirs, e.Name())
		}
	}
	sort.Strings(caseDirs)
	if len(caseDirs) == 0 {
		t.Fatalf("conformance corpus has no cases under %s", casesRoot)
	}

	for _, name := range caseDirs {
		caseDir := filepath.Join(casesRoot, name)
		t.Run(name, func(t *testing.T) {
			runCaseMySQL(t, db, caseDir, string(schemaSQL))
		})
	}
}

func runCaseMySQL(t *testing.T, db *sql.DB, caseDir, schemaSQL string) {
	ctx := context.Background()
	expected := readExpected(t, caseDir)

	resetMySQLSchema(t, ctx, db, schemaSQL)

	if preload, ok := expected["preload"].(map[string]any); ok {
		applyPreloadMySQL(t, ctx, db, preload)
	}

	dialect := sprout.MySQLDialect{}

	// First apply with the explicit MySQL dialect.
	first, err := sprout.Apply(ctx, db, sprout.WithDir(caseDir), sprout.WithDialect(dialect))
	if err != nil {
		t.Fatalf("first apply: %v", err)
	}

	// Diff the four surfaces against the SAME expected.yaml (reusing shared helpers).
	assertOutcomes(t, first, listOfMaps(expected["outcomes"]))
	assertTablesD(t, ctx, db, dialect, mapOf(expected["tables"]))
	assertSproutTablesExist(t, ctx, db)
	assertChecksum(t, ctx, db, listOfMaps(expected["checksum"]))
	assertHistory(t, ctx, db, listOfMaps(expected["history"]))

	// Snapshot post-first-apply state for the idempotency assertion.
	tablesAfter := snapshotTablesD(t, ctx, db, dialect, mapOf(expected["tables"]))
	checksumAfter := snapshotMeta(t, ctx, db, "sprout_checksum")
	historyAfter := snapshotMeta(t, ctx, db, "sprout_history")

	// Second apply (idempotency).
	mode, _ := expected["second_apply"].(string)
	secondApplyD(t, ctx, db, caseDir, dialect, mode)

	if got := snapshotTablesD(t, ctx, db, dialect, mapOf(expected["tables"])); !equalSnapshot(got, tablesAfter) {
		t.Errorf("target tables changed after second apply (%s)\n  before: %v\n  after:  %v", mode, tablesAfter, got)
	}
	if got := snapshotMeta(t, ctx, db, "sprout_checksum"); !equalRows(got, checksumAfter) {
		t.Errorf("sprout_checksum changed after second apply\n  before: %v\n  after:  %v", checksumAfter, got)
	}
	if got := snapshotMeta(t, ctx, db, "sprout_history"); !equalRows(got, historyAfter) {
		t.Errorf("sprout_history changed after second apply (new history rows?)\n  before: %v\n  after:  %v", historyAfter, got)
	}
}

// applyPreloadMySQL INSERTs preload rows via direct SQL with MySQL quoting and "?"
// placeholders, mirroring applyPreload (RUNNER.md §3.2). DECIMAL preload values are
// bound as the verbatim scale-preserving string so MySQL parses them into exact
// DECIMAL (no float rounding), keeping case 13 a value-equality test.
func applyPreloadMySQL(t *testing.T, ctx context.Context, db *sql.DB, preload map[string]any) {
	d := sprout.MySQLDialect{}
	for table, rowsAny := range preload {
		for _, row := range listOfMaps(rowsAny) {
			cols := sortedKeys(row)
			var colSQL, phSQL []string
			var args []any
			for i, c := range cols {
				colSQL = append(colSQL, d.Quote(strings.ToLower(c)))
				phSQL = append(phSQL, d.Placeholder(i+1))
				v := row[c]
				if s, ok := v.(string); ok && looksNumeric(s) {
					args = append(args, s)
					continue
				}
				args = append(args, v)
			}
			q := "INSERT INTO " + d.Quote(strings.ToLower(table)) + " (" + strings.Join(colSQL, ", ") + ") VALUES (" + strings.Join(phSQL, ", ") + ")"
			if _, err := db.ExecContext(ctx, q, args...); err != nil {
				t.Fatalf("preload %s: %v (sql=%s args=%v)", table, err, q, args)
			}
		}
	}
}

// resetMySQLSchema drops the case tables + the two engine-created metadata tables,
// then loads schema.mysql.sql, giving each case a clean slate on the shared DB. The
// schema is split on ";" and exec'd statement-by-statement so the driver does not
// need multiStatements=true.
func resetMySQLSchema(t *testing.T, ctx context.Context, db *sql.DB, schemaSQL string) {
	// FK checks off during reset so child/parent drop order never blocks.
	if _, err := db.ExecContext(ctx, "SET FOREIGN_KEY_CHECKS=0"); err != nil {
		t.Fatalf("disable fk checks: %v", err)
	}
	for _, tbl := range mysqlTargetTables {
		if _, err := db.ExecContext(ctx, "DROP TABLE IF EXISTS "+tbl); err != nil {
			t.Fatalf("drop %s: %v", tbl, err)
		}
	}
	if _, err := db.ExecContext(ctx, "SET FOREIGN_KEY_CHECKS=1"); err != nil {
		t.Fatalf("enable fk checks: %v", err)
	}
	execSchema(t, db, schemaSQL)
}

// TestMySQLDriverProbe is the per-backend driver-probe (dialect-pg-mysql
// Validation): scan a known 1300.00 DECIMAL(10,2) and a BIGINT AUTO_INCREMENT id
// from REAL MySQL, assert the concrete read-back types, and confirm the §6
// comparator (asDecimal / valueMatches) equates them to the manifest's value forms.
func TestMySQLDriverProbe(t *testing.T) {
	db, ok := openMySQL(t)
	if !ok {
		t.Skip("mysql not reachable; skipping driver probe")
	}
	defer db.Close()
	ctx := context.Background()

	var num any
	if err := db.QueryRowContext(ctx, "SELECT CAST('1300.00' AS DECIMAL(10,2))").Scan(&num); err != nil {
		t.Fatalf("probe decimal: %v", err)
	}
	t.Logf("mysql DECIMAL(10,2) scans as %T = %v", num, num)
	if _, ok := asDecimal(num); !ok {
		t.Fatalf("asDecimal could not parse mysql DECIMAL scan type %T (%v)", num, num)
	}
	for _, form := range []string{"1300.00", "1300", "1.3e3"} {
		if !valueMatches(form, num, "price", nil) {
			t.Errorf("valueMatches(%q, mysqlDecimal) = false; §6 numeric equality broken (scan type %T)", form, num)
		}
	}

	// BIGINT AUTO_INCREMENT id scans as int64 via database/sql for a real column.
	if _, err := db.ExecContext(ctx, "DROP TABLE IF EXISTS sprout_probe"); err != nil {
		t.Fatalf("drop probe table: %v", err)
	}
	if _, err := db.ExecContext(ctx, "CREATE TABLE sprout_probe (id BIGINT AUTO_INCREMENT PRIMARY KEY, v VARCHAR(8))"); err != nil {
		t.Fatalf("create probe table: %v", err)
	}
	defer db.ExecContext(ctx, "DROP TABLE IF EXISTS sprout_probe")
	if _, err := db.ExecContext(ctx, "INSERT INTO sprout_probe (v) VALUES ('x')"); err != nil {
		t.Fatalf("insert probe: %v", err)
	}
	var id any
	if err := db.QueryRowContext(ctx, "SELECT id FROM sprout_probe").Scan(&id); err != nil {
		t.Fatalf("probe id: %v", err)
	}
	t.Logf("mysql BIGINT AUTO_INCREMENT id scans as %T = %v", id, id)
	if _, ok := id.(int64); !ok {
		t.Errorf("mysql AUTO_INCREMENT id scanned as %T, want int64 (the $auto/id presence path expects a scannable scalar)", id)
	}
}

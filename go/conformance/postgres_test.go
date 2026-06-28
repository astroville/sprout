// Postgres conformance harness — runs the SAME 18 cases under
// ../../conformance/cases/ against a REAL local Postgres, reusing the SQLite
// harness's comparator logic (this file lives in the same package).
//
// It is guarded: if SPROUT_PG_DSN (or the default local DSN) is not reachable the
// suite SKIPS with a clear message. In an environment with a live Postgres it runs
// and MUST pass 18/18 on first and second apply, identical to the SQLite result.
//
// Per case: get a clean schema in the test DB (DROP the case tables +
// sprout_checksum + sprout_history, then load schema.postgres.sql), apply the seeds
// via the engine with PostgresDialect over a pgx *sql.DB, diff the four surfaces
// against the SAME dialect-agnostic expected.yaml, then assert second-apply
// idempotency.
//
// Postgres type-return handling: the engine's §6 value-equality and the harness
// comparator (valueMatches/asDecimal, shared with the SQLite harness) already cover
// the pgx scan types. pgx returns NUMERIC(10,2) as a string (e.g. "1300.00") and
// BIGINT identity as int64; asDecimal parses both, and queryRows' normalizeScan
// turns any []byte into a string. A driver-probe test below pins the concrete
// NUMERIC scan type so a future pgx change that breaks case 13 fails loudly.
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
	_ "github.com/jackc/pgx/v5/stdlib"
)

const defaultPGDSN = "postgres://bwheeler@localhost:5432/sprout_conformance?sslmode=disable"

// pgDSN returns the Postgres DSN, allowing SPROUT_PG_DSN to override the default.
func pgDSN() string {
	if dsn := os.Getenv("SPROUT_PG_DSN"); dsn != "" {
		return dsn
	}
	return defaultPGDSN
}

// openPG opens and pings the test Postgres, returning nil + a skip reason if the
// server is unreachable so the suite skips cleanly outside this environment.
func openPG(t *testing.T) (*sql.DB, bool) {
	t.Helper()
	db, err := sql.Open("pgx", pgDSN())
	if err != nil {
		t.Logf("SKIP postgres conformance: open %q: %v", pgDSN(), err)
		return nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3e9)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		t.Logf("SKIP postgres conformance: ping %q: %v (set SPROUT_PG_DSN to a reachable server)", pgDSN(), err)
		return nil, false
	}
	return db, true
}

// pgTargetTables are the user (target) tables from schema.postgres.sql, plus the
// two engine-created metadata tables. All are dropped before each case for a clean
// per-case slate (Postgres cannot use SQLite's :memory: fresh-DB trick).
var pgTargetTables = []string{
	"sprout_history", "sprout_checksum", // metadata (engine-created)
	`"order"`, "membership", "account", "product", "category", // user tables (FK order: children first)
}

func TestConformancePostgres(t *testing.T) {
	db, ok := openPG(t)
	if !ok {
		t.Skip("postgres not reachable; skipping live conformance")
	}
	defer db.Close()

	schemaSQL, err := os.ReadFile(filepath.Join(corpusRoot, "schema.postgres.sql"))
	if err != nil {
		t.Fatalf("reading schema.postgres.sql: %v", err)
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
			runCasePG(t, db, caseDir, string(schemaSQL))
		})
	}
}

func runCasePG(t *testing.T, db *sql.DB, caseDir, schemaSQL string) {
	ctx := context.Background()
	expected := readExpected(t, caseDir)

	resetPGSchema(t, ctx, db, schemaSQL)

	if preload, ok := expected["preload"].(map[string]any); ok {
		applyPreloadPG(t, ctx, db, preload)
	}

	dialect := sprout.PostgresDialect{}

	// First apply with the explicit Postgres dialect.
	first, err := sprout.Apply(ctx, db, sprout.WithDir(caseDir), sprout.WithDialect(dialect))
	if err != nil {
		t.Fatalf("first apply: %v", err)
	}

	// Diff the four surfaces against the SAME expected.yaml (reusing SQLite helpers).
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

// secondApplyD is the dialect-generic second-apply idempotency check, shared by the
// Postgres and MySQL harnesses.
func secondApplyD(t *testing.T, ctx context.Context, db *sql.DB, caseDir string, dialect sprout.Dialect, mode string) {
	if mode == "entries" {
		res, err := sprout.Apply(ctx, db, sprout.WithDir(caseDir),
			sprout.WithDialect(dialect), sprout.WithForce())
		if err != nil {
			t.Fatalf("second apply (entries): %v", err)
		}
		for _, fr := range res.Files {
			for _, e := range fr.Entries {
				if e.Outcome != sprout.Skipped {
					t.Errorf("second apply (entries): entry %s %v must be SKIPPED, got %s",
						e.Table, e.Key, e.Outcome)
				}
			}
		}
		return
	}
	res, err := sprout.Apply(ctx, db, sprout.WithDir(caseDir), sprout.WithDialect(dialect))
	if err != nil {
		t.Fatalf("second apply (checksum): %v", err)
	}
	for _, fr := range res.Files {
		if !fr.Skipped && fr.Success {
			t.Errorf("second apply (checksum): file %s re-ran and succeeded; it should have been checksum-skipped", fr.Name)
		}
	}
}

// ---- dialect-aware surface helpers (reuse the SQLite comparator internals) ----

// readTableD reads a target table's rows with the given dialect's quoting, so the
// Postgres reserved-word table "order" and mixed-case "userName" column round-trip.
func readTableD(t *testing.T, ctx context.Context, db *sql.DB, d sprout.Dialect, table string) []map[string]any {
	q := "SELECT * FROM " + d.Quote(strings.ToLower(table))
	return queryRows(t, ctx, db, q, false)
}

func assertTablesD(t *testing.T, ctx context.Context, db *sql.DB, d sprout.Dialect, expectedTables map[string]any) {
	for table, rowsAny := range expectedTables {
		expectedRows := listOfMaps(rowsAny)
		dbRows := readTableD(t, ctx, db, d, table)
		matchRows(t, "table="+table, expectedRows, dbRows)
	}
}

func snapshotTablesD(t *testing.T, ctx context.Context, db *sql.DB, d sprout.Dialect, expectedTables map[string]any) map[string][]string {
	snap := map[string][]string{}
	for table := range expectedTables {
		var rows []string
		for _, r := range readTableD(t, ctx, db, d, table) {
			keys := sortedKeys(r)
			var parts []string
			for _, k := range keys {
				parts = append(parts, strings.ToLower(k)+"="+normalizeSnapshotValue(r[k]))
			}
			rows = append(rows, strings.Join(parts, "|"))
		}
		sort.Strings(rows)
		snap[table] = rows
	}
	return snap
}

// applyPreloadPG INSERTs preload rows via direct SQL with Postgres quoting and $N
// placeholders, mirroring applyPreload (RUNNER.md §3.2). DECIMAL preload values are
// bound as real numbers so price stores as numeric, not text.
func applyPreloadPG(t *testing.T, ctx context.Context, db *sql.DB, preload map[string]any) {
	d := sprout.PostgresDialect{}
	for table, rowsAny := range preload {
		for _, row := range listOfMaps(rowsAny) {
			cols := sortedKeys(row)
			var colSQL, phSQL []string
			var args []any
			for i, c := range cols {
				colSQL = append(colSQL, d.Quote(strings.ToLower(c)))
				phSQL = append(phSQL, d.Placeholder(i+1))
				v := row[c]
				// Decimal preload values are quoted scale-preserving strings; bind the
				// string verbatim so Postgres parses it into NUMERIC exactly (no float
				// rounding), keeping case 13 a value-equality test, not a storage accident.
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

// resetPGSchema drops the case tables + the two engine-created metadata tables,
// then loads schema.postgres.sql, giving each case a clean slate on the shared DB.
func resetPGSchema(t *testing.T, ctx context.Context, db *sql.DB, schemaSQL string) {
	for _, tbl := range pgTargetTables {
		if _, err := db.ExecContext(ctx, "DROP TABLE IF EXISTS "+tbl+" CASCADE"); err != nil {
			t.Fatalf("drop %s: %v", tbl, err)
		}
	}
	execSchema(t, db, schemaSQL)
}

// TestPostgresDriverProbe is the per-backend driver-probe (dialect-pg-mysql
// Validation): scan a known 1300.00 DECIMAL(10,2) and a BIGINT identity from REAL
// Postgres, assert the concrete read-back types, and confirm the §6 comparator
// (asDecimal / valueMatches) equates them to the manifest's value forms. A future
// pgx change that returns NUMERIC or BIGINT as an unexpected type breaks case 13 or
// the $auto id assertion silently — this probe makes it fail loudly instead.
func TestPostgresDriverProbe(t *testing.T) {
	db, ok := openPG(t)
	if !ok {
		t.Skip("postgres not reachable; skipping driver probe")
	}
	defer db.Close()
	ctx := context.Background()

	var num any
	if err := db.QueryRowContext(ctx, "SELECT CAST('1300.00' AS DECIMAL(10,2))").Scan(&num); err != nil {
		t.Fatalf("probe numeric: %v", err)
	}
	t.Logf("pgx NUMERIC(10,2) scans as %T = %v", num, num)
	d, ok := asDecimal(num)
	if !ok {
		t.Fatalf("asDecimal could not parse pgx NUMERIC scan type %T (%v)", num, num)
	}
	// Value-equality with the manifest forms "1300.00", "1300", "1.3e3" (§6).
	for _, form := range []string{"1300.00", "1300", "1.3e3"} {
		if !valueMatches(form, num, "price", nil) {
			t.Errorf("valueMatches(%q, pgNumeric) = false; §6 numeric equality broken (scan type %T)", form, num)
		}
	}
	_ = d

	var id any
	if err := db.QueryRowContext(ctx, "SELECT CAST(42 AS BIGINT)").Scan(&id); err != nil {
		t.Fatalf("probe bigint: %v", err)
	}
	t.Logf("pgx BIGINT scans as %T = %v", id, id)
	if _, ok := id.(int64); !ok {
		t.Errorf("pgx BIGINT identity scanned as %T, want int64 (the $auto/id presence path expects a scannable scalar)", id)
	}
}

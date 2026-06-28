package sprout

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

// schema is a minimal target schema mirroring a couple of conformance tables.
const testSchema = `
CREATE TABLE category (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    code TEXT UNIQUE NOT NULL,
    name TEXT NOT NULL,
    sort_order INTEGER DEFAULT 0
);
CREATE TABLE product (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    code TEXT UNIQUE NOT NULL,
    name TEXT NOT NULL,
    price DECIMAL(10,2),
    category_id INTEGER
);
`

func newTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	db.SetMaxOpenConns(1)
	for _, ddl := range splitDDL(testSchema) {
		if _, err := db.Exec(ddl); err != nil {
			t.Fatalf("ddl %q: %v", ddl, err)
		}
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func splitDDL(s string) []string {
	var out []string
	for _, raw := range splitOnSemicolon(s) {
		if trimmed := trimSpace(raw); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func splitOnSemicolon(s string) []string {
	var parts []string
	cur := ""
	for _, c := range s {
		if c == ';' {
			parts = append(parts, cur)
			cur = ""
		} else {
			cur += string(c)
		}
	}
	parts = append(parts, cur)
	return parts
}

func trimSpace(s string) string {
	start, end := 0, len(s)
	for start < end && (s[start] == ' ' || s[start] == '\n' || s[start] == '\t' || s[start] == '\r') {
		start++
	}
	for end > start && (s[end-1] == ' ' || s[end-1] == '\n' || s[end-1] == '\t' || s[end-1] == '\r') {
		end--
	}
	return s[start:end]
}

// writeSeedDir writes a seeds.list + files into a temp dir and returns the path.
func writeSeedDir(t *testing.T, files map[string]string, manifest string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "seeds.list"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// ---- Driver-probe: the §6 risk surface ----

func TestDriverProbeDecimalScanType(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	if _, err := db.ExecContext(ctx,
		"INSERT INTO product (code, name, price) VALUES ('p', 'P', 1300.00)"); err != nil {
		t.Fatal(err)
	}
	var v any
	if err := db.QueryRowContext(ctx, "SELECT price FROM product WHERE code='p'").Scan(&v); err != nil {
		t.Fatal(err)
	}
	t.Logf("modernc.org/sqlite scans DECIMAL(10,2) 1300.00 into Go type %T (value %v)", v, v)
	// Whatever concrete type the driver returns, the §6 comparator must treat it as
	// numerically equal to a YAML integer 1300.
	if !valueEqual(v, 1300) {
		t.Errorf("scanned %v (%T) should value-equal 1300", v, v)
	}
	if d, ok := toDecimal(v); !ok || !d.Equal(mustDec(t, "1300")) {
		t.Errorf("toDecimal(%v) = %v ok=%v, want 1300", v, d, ok)
	}
}

// ---- Dialect ----

func TestSQLiteDialect(t *testing.T) {
	d := SQLiteDialect{}
	if d.Name() != "sqlite" {
		t.Errorf("Name = %q", d.Name())
	}
	if got := d.Quote("order"); got != `"order"` {
		t.Errorf("Quote(order) = %q", got)
	}
	if got := d.Quote(`weird"name`); got != `"weird""name"` {
		t.Errorf("Quote(weird\"name) = %q", got)
	}
	if got := d.Placeholder(3); got != "?" {
		t.Errorf("Placeholder(3) = %q", got)
	}
	ddl := d.MetadataDDL()
	if len(ddl) != 2 {
		t.Fatalf("MetadataDDL len = %d", len(ddl))
	}
	if !contains(ddl[0], "sprout_checksum") || !contains(ddl[1], "sprout_history") {
		t.Error("MetadataDDL order wrong")
	}
	if !contains(ddl[1], "INTEGER PRIMARY KEY AUTOINCREMENT") {
		t.Error("sprout_history.id must be INTEGER PRIMARY KEY AUTOINCREMENT")
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// ---- Order determinism: multi-column INSERT column order is stable ----

func TestInsertColumnOrderDeterministic(t *testing.T) {
	seed := `seed:
  category:
    - key: code
      data:
        code: c1
        name: First
        sort_order: 3
`
	// Run the same insert many times against fresh DBs; the resulting row is always
	// identical regardless of Go map iteration randomization.
	for i := 0; i < 20; i++ {
		db := newTestDB(t)
		ctx := context.Background()
		dir := writeSeedDir(t, map[string]string{"V01.yaml": seed}, "V01.yaml\n")
		if _, err := Apply(ctx, db, WithDir(dir), WithDialect(SQLiteDialect{})); err != nil {
			t.Fatalf("apply: %v", err)
		}
		var code, name string
		var sortOrder int
		if err := db.QueryRowContext(ctx,
			"SELECT code, name, sort_order FROM category WHERE code='c1'").Scan(&code, &name, &sortOrder); err != nil {
			t.Fatal(err)
		}
		if code != "c1" || name != "First" || sortOrder != 3 {
			t.Fatalf("iteration %d: got (%q,%q,%d)", i, code, name, sortOrder)
		}
	}
}

// ---- Apply per-file rollback leaves prior committed files intact ----

func TestApplyPerFileRollbackKeepsPriorFiles(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	good := `seed:
  category:
    - key: code
      data: { code: keep, name: Keep }
`
	// V02 fails (FK to a missing category) and must roll back, but V01 committed.
	bad := `dependsOn: [V01]
seed:
  product:
    - key: code
      data:
        code: p1
        name: P1
        category:
          code: nope
`
	dir := writeSeedDir(t, map[string]string{"V01.yaml": good, "V02.yaml": bad}, "V01.yaml\nV02.yaml\n")
	res, err := Apply(ctx, db, WithDir(dir), WithDialect(SQLiteDialect{}))
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if len(res.Files) != 2 {
		t.Fatalf("expected 2 file results, got %d", len(res.Files))
	}
	if !res.Files[0].Success {
		t.Error("V01 should have succeeded")
	}
	if res.Files[1].Success {
		t.Error("V02 should have failed")
	}
	// V01's category survived.
	var n int
	db.QueryRowContext(ctx, "SELECT COUNT(*) FROM category WHERE code='keep'").Scan(&n)
	if n != 1 {
		t.Errorf("V01 category should persist, count=%d", n)
	}
	// V02's product rolled back.
	db.QueryRowContext(ctx, "SELECT COUNT(*) FROM product").Scan(&n)
	if n != 0 {
		t.Errorf("V02 product should be rolled back, count=%d", n)
	}
	// V02 wrote no checksum (re-runs next time); V01 did.
	var cs int
	db.QueryRowContext(ctx, "SELECT COUNT(*) FROM sprout_checksum WHERE file_name='V02'").Scan(&cs)
	if cs != 0 {
		t.Errorf("failed file V02 must not record a checksum, count=%d", cs)
	}
}

// ---- ApplyTx: never commits/rolls caller tx; savepoint isolates a failed file;
//      the next file proceeds; the caller commits the rest ----

func TestApplyTxSavepointMultiFileOneFailed(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	v01 := `seed:
  category:
    - key: code
      data: { code: a, name: A }
`
	v02 := `seed:
  product:
    - key: code
      data:
        code: p
        name: P
        category:
          code: missing
`
	v03 := `seed:
  category:
    - key: code
      data: { code: c, name: C }
`
	dir := writeSeedDir(t, map[string]string{
		"V01.yaml": v01, "V02.yaml": v02, "V03.yaml": v03,
	}, "V01.yaml\nV02.yaml\nV03.yaml\n")

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ApplyTx(ctx, tx, WithDir(dir), WithDialect(SQLiteDialect{}))
	if err != nil {
		tx.Rollback()
		t.Fatalf("applytx: %v", err)
	}
	if len(res.Files) != 3 {
		t.Fatalf("expected 3 files, got %d", len(res.Files))
	}
	if !res.Files[0].Success || res.Files[1].Success || !res.Files[2].Success {
		t.Errorf("expected success T,F,T got %v,%v,%v",
			res.Files[0].Success, res.Files[1].Success, res.Files[2].Success)
	}
	// The engine did NOT commit: a fresh connection sees nothing yet (single conn,
	// so just check the work is visible inside tx then the caller commits).
	if err := tx.Commit(); err != nil {
		t.Fatalf("caller commit: %v", err)
	}
	var n int
	db.QueryRowContext(ctx, "SELECT COUNT(*) FROM category").Scan(&n)
	if n != 2 { // a and c committed; the failed V02 (product) rolled to savepoint
		t.Errorf("expected 2 categories committed, got %d", n)
	}
	db.QueryRowContext(ctx, "SELECT COUNT(*) FROM product").Scan(&n)
	if n != 0 {
		t.Errorf("failed file's product must be rolled back, got %d", n)
	}
}

func TestApplyTxDryRunRejected(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	tx, _ := db.BeginTx(ctx, nil)
	defer tx.Rollback()
	if _, err := ApplyTx(ctx, tx, WithDir(t.TempDir()), WithDryRun()); err == nil {
		t.Error("ApplyTx with WithDryRun should error")
	}
}

// ---- Context cancellation aborts the run ----

func TestContextCancellationAborts(t *testing.T) {
	db := newTestDB(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	seed := `seed:
  category:
    - key: code
      data: { code: x, name: X }
`
	dir := writeSeedDir(t, map[string]string{"V01.yaml": seed}, "V01.yaml\n")
	if _, err := Apply(ctx, db, WithDir(dir), WithDialect(SQLiteDialect{})); err == nil {
		t.Error("cancelled context should abort apply")
	}
	var n int
	db.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM category").Scan(&n)
	if n != 0 {
		t.Errorf("nothing should be committed on cancellation, got %d", n)
	}
}

// ---- Dry-run / Plan ----

func TestPlanLeavesDatabaseUnchanged(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	seed := `seed:
  category:
    - key: code
      data: { code: x, name: X }
`
	dir := writeSeedDir(t, map[string]string{"V01.yaml": seed}, "V01.yaml\n")

	plan, err := Plan(ctx, db, WithDir(dir), WithDialect(SQLiteDialect{}))
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(plan.Files) != 1 || len(plan.Files[0].Entries) != 1 || plan.Files[0].Entries[0].Outcome != Inserted {
		t.Errorf("plan should project INSERTED, got %+v", plan.Files)
	}
	// No writes leaked.
	for _, tbl := range []string{"category", "sprout_history", "sprout_checksum"} {
		var n int
		db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+tbl).Scan(&n)
		if n != 0 {
			t.Errorf("dry-run leaked writes to %s: count=%d", tbl, n)
		}
	}

	// A real Apply produces the same projected outcome.
	real, err := Apply(ctx, db, WithDir(dir), WithDialect(SQLiteDialect{}))
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if real.Files[0].Entries[0].Outcome != plan.Files[0].Entries[0].Outcome {
		t.Errorf("plan outcome %v != real outcome %v",
			plan.Files[0].Entries[0].Outcome, real.Files[0].Entries[0].Outcome)
	}
}

func TestDryRunPreviewsAlreadyAppliedFile(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	seed := `seed:
  category:
    - key: code
      data: { code: x, name: X }
`
	dir := writeSeedDir(t, map[string]string{"V01.yaml": seed}, "V01.yaml\n")
	if _, err := Apply(ctx, db, WithDir(dir), WithDialect(SQLiteDialect{})); err != nil {
		t.Fatal(err)
	}
	// Now the file's checksum matches; a plain Apply would file-skip it. Dry-run must
	// still preview it (bypass the checksum skip) and report SKIPPED at entry level.
	plan, err := Plan(ctx, db, WithDir(dir), WithDialect(SQLiteDialect{}))
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if len(plan.Files) != 1 || plan.Files[0].Skipped {
		t.Fatalf("dry-run should preview the file (not checksum-skip it): %+v", plan.Files)
	}
	if len(plan.Files[0].Entries) != 1 || plan.Files[0].Entries[0].Outcome != Skipped {
		t.Errorf("preview should report entry SKIPPED, got %+v", plan.Files[0].Entries)
	}
}

// ---- Status ----

func TestStatus(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()

	// Fresh DB: Status creates metadata idempotently and returns empty.
	rep, err := Status(ctx, db, WithDialect(SQLiteDialect{}))
	if err != nil {
		t.Fatalf("status on fresh: %v", err)
	}
	if len(rep.Checksums) != 0 || len(rep.History) != 0 {
		t.Errorf("fresh status should be empty, got %+v", rep)
	}

	seed := `seed:
  category:
    - key: code
      data: { code: x, name: X }
`
	dir := writeSeedDir(t, map[string]string{"V01.yaml": seed}, "V01.yaml\n")
	if _, err := Apply(ctx, db, WithDir(dir), WithDialect(SQLiteDialect{})); err != nil {
		t.Fatal(err)
	}
	rep, err = Status(ctx, db, WithDialect(SQLiteDialect{}))
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if len(rep.Checksums) != 1 || rep.Checksums[0].FileName != "V01" {
		t.Errorf("checksum row wrong: %+v", rep.Checksums)
	}
	if !isLowerHex(rep.Checksums[0].Checksum) {
		t.Errorf("checksum not lowercase hex: %q", rep.Checksums[0].Checksum)
	}
	if len(rep.History) != 1 || rep.History[0].RecordKey != `{"code":"x"}` || rep.History[0].Action != "inserted" {
		t.Errorf("history row wrong: %+v", rep.History)
	}
}

func isLowerHex(s string) bool {
	if len(s) != 32 {
		return false
	}
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// ---- Checksum cross-platform (LF normalization) ----

func TestChecksumLFNormalization(t *testing.T) {
	lf := []byte("seed:\n  category:\n    - key: code\n")
	crlf := []byte("seed:\r\n  category:\r\n    - key: code\r\n")
	if checksum(lf) != checksum(crlf) {
		t.Errorf("LF and CRLF of the same logical file must hash equal:\n  lf=%s\n  crlf=%s",
			checksum(lf), checksum(crlf))
	}
	// Lone CR also normalizes.
	cr := []byte("seed:\r  category:\r    - key: code\r")
	lf2 := []byte("seed:\n  category:\n    - key: code\n")
	if checksum(cr) != checksum(lf2) {
		t.Errorf("lone CR must normalize to LF")
	}
}

// ---- Missing manifest is a no-op ----

func TestMissingManifestNoOp(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	res, err := Apply(ctx, db, WithDir(t.TempDir()), WithDialect(SQLiteDialect{}))
	if err != nil {
		t.Fatalf("missing manifest should be a no-op, got error: %v", err)
	}
	if len(res.Files) != 0 {
		t.Errorf("expected empty results, got %+v", res.Files)
	}
}

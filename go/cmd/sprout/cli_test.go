package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

// schemaPath resolves the repo's spec/seed-file.schema.json by walking up from
// the test's working directory.
func schemaTestPath(t *testing.T) string {
	t.Helper()
	p, err := defaultSchemaPath(".")
	if err != nil {
		t.Fatalf("locating schema: %v", err)
	}
	return p
}

// newTargetDB creates a file-backed SQLite DB carrying the app's target tables
// (category, product) and returns its sqlite:// DSN and file path.
func newTargetDB(t *testing.T) (dsn, path string) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "app.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()
	ddl := []string{
		`CREATE TABLE category (id INTEGER PRIMARY KEY AUTOINCREMENT, code TEXT UNIQUE NOT NULL, name TEXT NOT NULL)`,
		`CREATE TABLE product (id INTEGER PRIMARY KEY AUTOINCREMENT, code TEXT UNIQUE NOT NULL, name TEXT NOT NULL, category_id INTEGER)`,
	}
	for _, s := range ddl {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("ddl: %v", err)
		}
	}
	return "sqlite://" + path, path
}

// runCLI invokes a command via the testable entry points, capturing streams.
// It mirrors run() dispatch but with bytes.Buffer streams (run() takes *os.File).
func runCLI(ctx context.Context, args []string) (stdout, stderr string, code int) {
	var out, errb bytes.Buffer
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "apply":
		code = runApply(ctx, &out, &errb, rest, false, false)
	case "force-apply":
		code = runApply(ctx, &out, &errb, rest, true, false)
	case "plan":
		code = runApply(ctx, &out, &errb, rest, false, true)
	case "status":
		code = runStatus(ctx, &out, &errb, rest)
	case "validate":
		code = runValidateCmd(&out, &errb, rest)
	}
	return out.String(), errb.String(), code
}

func TestApplyEndToEnd(t *testing.T) {
	dsn, _ := newTargetDB(t)
	dir := "testdata/good/db/seed"
	ctx := context.Background()

	// First apply: both entries inserted.
	out, errOut, code := runCLI(ctx, []string{"apply", "--dsn", dsn, "--dir", dir})
	if code != exitOK {
		t.Fatalf("apply exit=%d stderr=%s", code, errOut)
	}
	if got := strings.Count(out, "INSERTED"); got != 2 {
		t.Fatalf("expected 2 INSERTED, got %d:\n%s", got, out)
	}
	if !strings.Contains(out, "2 inserted") {
		t.Fatalf("summary missing 2 inserted:\n%s", out)
	}

	// Second apply: checksum-skipped, no entry results.
	out, _, code = runCLI(ctx, []string{"apply", "--dsn", dsn, "--dir", dir})
	if code != exitOK {
		t.Fatalf("second apply exit=%d", code)
	}
	if !strings.Contains(out, "checksum-skipped") {
		t.Fatalf("expected checksum-skip:\n%s", out)
	}

	// force-apply: re-evaluates every file; value-equal entries resolve to SKIPPED.
	out, _, code = runCLI(ctx, []string{"force-apply", "--dsn", dsn, "--dir", dir})
	if code != exitOK {
		t.Fatalf("force-apply exit=%d", code)
	}
	if got := strings.Count(out, "SKIPPED"); got != 2 {
		t.Fatalf("expected 2 SKIPPED on force-apply, got %d:\n%s", got, out)
	}
}

func TestPlanDoesNotCommit(t *testing.T) {
	dsn, path := newTargetDB(t)
	dir := "testdata/good/db/seed"
	ctx := context.Background()

	out, errOut, code := runCLI(ctx, []string{"plan", "--dsn", dsn, "--dir", dir})
	if code != exitOK {
		t.Fatalf("plan exit=%d stderr=%s", code, errOut)
	}
	if !strings.Contains(out, "dry run") {
		t.Fatalf("plan missing dry-run banner:\n%s", out)
	}
	if strings.Count(out, "INSERTED") != 2 {
		t.Fatalf("plan should preview 2 INSERTED:\n%s", out)
	}

	// Nothing was committed: the category table is still empty.
	db, _ := sql.Open("sqlite", "file:"+path)
	defer db.Close()
	var n int
	if err := db.QueryRow("SELECT count(*) FROM category").Scan(&n); err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 0 {
		t.Fatalf("plan committed %d rows; expected 0", n)
	}
}

func TestApplyDryRunFlag(t *testing.T) {
	dsn, path := newTargetDB(t)
	ctx := context.Background()
	_, _, code := runCLI(ctx, []string{"apply", "--dsn", dsn, "--dir", "testdata/good/db/seed", "--dry-run"})
	if code != exitOK {
		t.Fatalf("apply --dry-run exit=%d", code)
	}
	db, _ := sql.Open("sqlite", "file:"+path)
	defer db.Close()
	var n int
	db.QueryRow("SELECT count(*) FROM category").Scan(&n)
	if n != 0 {
		t.Fatalf("apply --dry-run committed %d rows", n)
	}
}

func TestStatusReadOnly(t *testing.T) {
	dsn, _ := newTargetDB(t)
	ctx := context.Background()

	// Apply first so there is state to report.
	if _, _, code := runCLI(ctx, []string{"apply", "--dsn", dsn, "--dir", "testdata/good/db/seed"}); code != exitOK {
		t.Fatalf("setup apply failed code=%d", code)
	}

	out, errOut, code := runCLI(ctx, []string{"status", "--dsn", dsn, "--format", "json"})
	if code != exitOK {
		t.Fatalf("status exit=%d stderr=%s", code, errOut)
	}
	var rep jsonStatusReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("status json: %v\n%s", err, out)
	}
	if len(rep.Checksums) != 1 {
		t.Fatalf("expected 1 checksum row, got %d", len(rep.Checksums))
	}
	if len(rep.Checksums[0].Checksum) != 32 {
		t.Fatalf("checksum not 32-hex: %q", rep.Checksums[0].Checksum)
	}
	if len(rep.History) != 2 {
		t.Fatalf("expected 2 history rows, got %d", len(rep.History))
	}
	if !strings.HasPrefix(rep.History[0].RecordKey, "{") {
		t.Fatalf("record_key not canonical JSON: %q", rep.History[0].RecordKey)
	}
}

func TestStatusFreshDB(t *testing.T) {
	dsn, _ := newTargetDB(t)
	ctx := context.Background()
	out, _, code := runCLI(ctx, []string{"status", "--dsn", dsn})
	if code != exitOK {
		t.Fatalf("status fresh exit=%d", code)
	}
	if !strings.Contains(out, "no seeds applied") {
		t.Fatalf("expected 'no seeds applied':\n%s", out)
	}
}

func TestApplyFailedEntryExit1(t *testing.T) {
	// A product entry referencing a non-existent category via an FK directive
	// produces a FAILED entry -> file rollback -> exit 1.
	dsn, _ := newTargetDB(t)
	dir := t.TempDir()
	seedDir := filepath.Join(dir, "db", "seed")
	if err := os.MkdirAll(seedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(seedDir, "seeds.list"), "V01_bad.yaml\n")
	mustWrite(t, filepath.Join(seedDir, "V01_bad.yaml"), `seed:
  product:
    - key: code
      data:
        code: widget
        name: Widget
        category_id:
          category:
            code: nonexistent
`)
	ctx := context.Background()
	out, _, code := runCLI(ctx, []string{"apply", "--dsn", dsn, "--dir", seedDir})
	if code != exitFailed {
		t.Fatalf("expected exit %d (failed), got %d:\n%s", exitFailed, code, out)
	}
	if !strings.Contains(out, "FAILED") {
		t.Fatalf("expected FAILED in output:\n%s", out)
	}
}

func TestExitCodesUsage(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name string
		args []string
	}{
		{"missing-dsn", []string{"apply", "--dir", "testdata/good/db/seed"}},
		{"garbage-dsn", []string{"apply", "--dsn", "not a dsn", "--dir", "testdata/good/db/seed"}},
		{"postgres-deferred", []string{"apply", "--dsn", "postgres://localhost/x", "--dir", "testdata/good/db/seed"}},
		{"mysql-deferred", []string{"apply", "--dsn", "mysql://localhost/x", "--dir", "testdata/good/db/seed"}},
		{"bad-format", []string{"status", "--dsn", "sqlite://./x.db", "--format", "xml"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, code := runCLI(ctx, tc.args)
			if code != exitUsage {
				t.Fatalf("%s: expected exit %d, got %d", tc.name, exitUsage, code)
			}
		})
	}
}

func TestValidateGood(t *testing.T) {
	out, errOut, code := runCLI(context.Background(),
		[]string{"validate", "--dir", "testdata/good/db/seed", "--schema", schemaTestPath(t)})
	if code != exitOK {
		t.Fatalf("validate good exit=%d stderr=%s\n%s", code, errOut, out)
	}
	if !strings.Contains(out, "V01_seed.yaml: OK") {
		t.Fatalf("expected OK:\n%s", out)
	}
}

func TestValidateInvalid(t *testing.T) {
	out, _, code := runCLI(context.Background(),
		[]string{"validate", "--dir", "testdata/invalid", "--schema", schemaTestPath(t)})
	if code != exitFailed {
		t.Fatalf("validate invalid expected exit %d, got %d:\n%s", exitFailed, code, out)
	}
	if !strings.Contains(out, "bad_key.yaml: INVALID") {
		t.Fatalf("bad_key not reported invalid:\n%s", out)
	}
	if !strings.Contains(out, "bad_action.yaml: INVALID") {
		t.Fatalf("bad_action not reported invalid:\n%s", out)
	}
}

func TestApplyJSONShape(t *testing.T) {
	dsn, _ := newTargetDB(t)
	out, _, code := runCLI(context.Background(),
		[]string{"apply", "--dsn", dsn, "--dir", "testdata/good/db/seed", "--format", "json"})
	if code != exitOK {
		t.Fatalf("apply json exit=%d", code)
	}
	var rep jsonApplyReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("apply json unmarshal: %v\n%s", err, out)
	}
	if len(rep.Files) != 1 || len(rep.Files[0].Entries) != 2 {
		t.Fatalf("unexpected json shape: %+v", rep)
	}
	if rep.Files[0].Entries[0].Outcome != "INSERTED" {
		t.Fatalf("expected INSERTED, got %q", rep.Files[0].Entries[0].Outcome)
	}
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

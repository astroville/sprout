// Package conformance is the Go conformance harness implementing the
// language-neutral runner contract in /conformance/RUNNER.md against in-memory
// modernc.org/sqlite. Each case under ../../conformance/cases/ runs as a subtest.
//
// For each case: open a fresh in-memory SQLite DB, exec schema.sql, optionally
// preload rows, apply the seeds via the engine's SQLite dialect, diff the four
// surfaces (outcomes / tables / sprout_checksum / sprout_history) against
// expected.yaml, then re-apply asserting idempotency per the case's mode.
package conformance

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	sprout "github.com/bdwheeler/sprout/go"
	"github.com/shopspring/decimal"
	"gopkg.in/yaml.v3"
	_ "modernc.org/sqlite"
)

const (
	corpusRoot = "../../conformance"
	casesRoot  = corpusRoot + "/cases"
)

func TestConformance(t *testing.T) {
	info, err := os.Stat(casesRoot)
	if err != nil || !info.IsDir() {
		abs, _ := filepath.Abs(casesRoot)
		t.Fatalf("conformance corpus not found at %s: %v", abs, err)
	}
	schemaSQL, err := os.ReadFile(filepath.Join(corpusRoot, "schema.sql"))
	if err != nil {
		t.Fatalf("reading schema.sql: %v", err)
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
			runCase(t, caseDir, string(schemaSQL))
		})
	}
}

func runCase(t *testing.T, caseDir, schemaSQL string) {
	ctx := context.Background()
	expected := readExpected(t, caseDir)

	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	// A single connection guarantees the in-memory DB is shared across all queries.
	db.SetMaxOpenConns(1)

	execSchema(t, db, schemaSQL)

	if preload, ok := expected["preload"].(map[string]any); ok {
		applyPreload(t, ctx, db, preload)
	}

	// 3.3 First apply with the explicit SQLite dialect.
	first, err := sprout.Apply(ctx, db, sprout.WithDir(caseDir), sprout.WithDialect(sprout.SQLiteDialect{}))
	if err != nil {
		t.Fatalf("first apply: %v", err)
	}

	// 3.4 Diff the four surfaces.
	assertOutcomes(t, first, listOfMaps(expected["outcomes"]))
	assertTables(t, ctx, db, mapOf(expected["tables"]))
	assertSproutTablesExist(t, ctx, db)
	assertChecksum(t, ctx, db, listOfMaps(expected["checksum"]))
	assertHistory(t, ctx, db, listOfMaps(expected["history"]))

	// Snapshot post-first-apply state for the idempotency assertion.
	tablesAfter := snapshotTables(t, ctx, db, mapOf(expected["tables"]))
	checksumAfter := snapshotMeta(t, ctx, db, "sprout_checksum")
	historyAfter := snapshotMeta(t, ctx, db, "sprout_history")

	// 3.5 Second apply (idempotency).
	mode, _ := expected["second_apply"].(string)
	secondApply(t, ctx, db, caseDir, mode)

	// 3.5 No state change.
	if got := snapshotTables(t, ctx, db, mapOf(expected["tables"])); !equalSnapshot(got, tablesAfter) {
		t.Errorf("target tables changed after second apply (%s)\n  before: %v\n  after:  %v", mode, tablesAfter, got)
	}
	if got := snapshotMeta(t, ctx, db, "sprout_checksum"); !equalRows(got, checksumAfter) {
		t.Errorf("sprout_checksum changed after second apply\n  before: %v\n  after:  %v", checksumAfter, got)
	}
	if got := snapshotMeta(t, ctx, db, "sprout_history"); !equalRows(got, historyAfter) {
		t.Errorf("sprout_history changed after second apply (new history rows?)\n  before: %v\n  after:  %v", historyAfter, got)
	}
}

func secondApply(t *testing.T, ctx context.Context, db *sql.DB, caseDir, mode string) {
	if mode == "entries" {
		// Entry-level idempotency: bypass the checksum file-skip (force path). Every
		// entry must converge to SKIPPED.
		res, err := sprout.Apply(ctx, db, sprout.WithDir(caseDir),
			sprout.WithDialect(sprout.SQLiteDialect{}), sprout.WithForce())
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
	// Default checksum mode: a committed file must be checksum-skipped; a file that
	// FAILED first apply (no committed checksum) legitimately re-runs.
	res, err := sprout.Apply(ctx, db, sprout.WithDir(caseDir), sprout.WithDialect(sprout.SQLiteDialect{}))
	if err != nil {
		t.Fatalf("second apply (checksum): %v", err)
	}
	for _, fr := range res.Files {
		if !fr.Skipped && fr.Success {
			t.Errorf("second apply (checksum): file %s re-ran and succeeded; it should have been checksum-skipped", fr.Name)
		}
	}
}

// ---- Surface 1: outcomes ----

func assertOutcomes(t *testing.T, results sprout.Results, expected []map[string]any) {
	var actual []map[string]any
	for _, fr := range results.Files {
		for _, e := range fr.Entries {
			actual = append(actual, map[string]any{
				"file":    fr.Name,
				"table":   e.Table,
				"key":     lowercaseKeys(e.Key),
				"outcome": e.Outcome.String(),
			})
		}
	}
	var exp []map[string]any
	for _, e := range expected {
		exp = append(exp, map[string]any{
			"file":    str(e["file"]),
			"table":   str(e["table"]),
			"key":     lowercaseKeys(mapOf(e["key"])),
			"outcome": str(e["outcome"]),
		})
	}
	if len(actual) != len(exp) {
		t.Errorf("surface=outcomes: expected %d entries, got %d\n  expected: %v\n  actual:   %v",
			len(exp), len(actual), exp, actual)
		return
	}
	for i := range exp {
		if !outcomeRowEqual(exp[i], actual[i]) {
			t.Errorf("surface=outcomes: entry %d mismatch\n  expected: %v\n  actual:   %v", i, exp[i], actual[i])
		}
	}
}

func outcomeRowEqual(a, b map[string]any) bool {
	if a["file"] != b["file"] || a["table"] != b["table"] || a["outcome"] != b["outcome"] {
		return false
	}
	ak := a["key"].(map[string]string)
	bk := b["key"].(map[string]string)
	if len(ak) != len(bk) {
		return false
	}
	for k, v := range ak {
		if bk[k] != v {
			return false
		}
	}
	return true
}

func lowercaseKeys(m map[string]any) map[string]string {
	out := map[string]string{}
	for k, v := range m {
		out[strings.ToLower(k)] = str(v)
	}
	return out
}

// ---- Surface 2: tables ----

func assertTables(t *testing.T, ctx context.Context, db *sql.DB, expectedTables map[string]any) {
	for table, rowsAny := range expectedTables {
		expectedRows := listOfMaps(rowsAny)
		dbRows := readTable(t, ctx, db, table)
		matchRows(t, "table="+table, expectedRows, dbRows)
	}
}

func matchRows(t *testing.T, surface string, expectedRows, dbRows []map[string]any) {
	if len(expectedRows) != len(dbRows) {
		t.Errorf("%s: expected %d rows, got %d\n  expected: %v\n  actual:   %v",
			surface, len(expectedRows), len(dbRows), expectedRows, dbRows)
		return
	}
	// Sort columns are the asserted columns whose expected values are concrete
	// (not sentinels), so an auto-increment id never drives DB-side ordering.
	sortCols := concreteCols(expectedRows)
	exp := sortRowsByCols(expectedRows, sortCols)
	act := sortRowsByCols(dbRows, sortCols)

	for i := range exp {
		for col, expVal := range exp[i] {
			actVal := lookupCol(act[i], col)
			if !valueMatches(expVal, actVal, col, act) {
				t.Errorf("%s: row %d column %q mismatch\n  expected: %v (%T)\n  actual:   %v (%T)\n  exp row: %v\n  act row: %v",
					surface, i, col, expVal, expVal, actVal, actVal, exp[i], act[i])
			}
		}
	}
}

func concreteCols(rows []map[string]any) []string {
	seen := map[string]bool{}
	var cols []string
	for _, r := range rows {
		for k, v := range r {
			if !isSentinel(v) && !seen[k] {
				seen[k] = true
				cols = append(cols, k)
			}
		}
	}
	sort.Strings(cols)
	return cols
}

func sortRowsByCols(rows []map[string]any, cols []string) []map[string]any {
	out := append([]map[string]any(nil), rows...)
	sort.SliceStable(out, func(i, j int) bool {
		for _, c := range cols {
			si := sortString(lookupCol(out[i], c))
			sj := sortString(lookupCol(out[j], c))
			if si != sj {
				return si < sj
			}
		}
		return false
	})
	return out
}

func sortString(v any) string {
	if v == nil {
		return " "
	}
	if isSentinel(v) {
		return "￿"
	}
	if d, ok := asDecimal(v); ok {
		return d.String()
	}
	return str(v)
}

// ---- Surface 3: checksum ----

func assertChecksum(t *testing.T, ctx context.Context, db *sql.DB, expected []map[string]any) {
	rows := readMeta(t, ctx, db, "SELECT file_name, checksum FROM sprout_checksum")
	byName := map[string]string{}
	for _, r := range rows {
		byName[str(r["file_name"])] = str(r["checksum"])
	}
	for _, e := range expected {
		fileName := str(e["file_name"])
		want := str(e["checksum"])
		switch want {
		case "$absent":
			if _, ok := byName[fileName]; ok {
				t.Errorf("checksum surface: expected $absent for %s, but a row exists (%s)", fileName, byName[fileName])
			}
		case "$present":
			got, ok := byName[fileName]
			if !ok {
				t.Errorf("checksum surface: expected $present for %s, but no row exists", fileName)
			} else if !isLowerHex32(got) {
				t.Errorf("checksum surface: %s checksum %q is not 32-char lowercase hex", fileName, got)
			}
		default:
			if byName[fileName] != want {
				t.Errorf("checksum surface: %s expected %q, got %q", fileName, want, byName[fileName])
			}
		}
	}
}

func isLowerHex32(s string) bool {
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

// ---- Surface 4: history ----

func assertHistory(t *testing.T, ctx context.Context, db *sql.DB, expected []map[string]any) {
	dbRows := readMeta(t, ctx, db, "SELECT file_name, table_name, record_key, action FROM sprout_history")
	exp := normHistoryRows(expected)
	act := normHistoryRows(dbRows)
	sortHistory(exp)
	sortHistory(act)
	if len(exp) != len(act) {
		t.Errorf("surface=history: expected %d rows, got %d\n  expected: %v\n  actual:   %v", len(exp), len(act), exp, act)
		return
	}
	for i := range exp {
		if exp[i] != act[i] {
			t.Errorf("surface=history: row %d mismatch\n  expected: %v\n  actual:   %v", i, exp[i], act[i])
		}
	}
}

type histKey struct{ file, table, record, action string }

func normHistoryRows(rows []map[string]any) []histKey {
	var out []histKey
	for _, r := range rows {
		out = append(out, histKey{
			file:   str(r["file_name"]),
			table:  str(r["table_name"]),
			record: str(r["record_key"]),
			action: str(r["action"]),
		})
	}
	return out
}

func sortHistory(rows []histKey) {
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.file != b.file {
			return a.file < b.file
		}
		if a.table != b.table {
			return a.table < b.table
		}
		if a.record != b.record {
			return a.record < b.record
		}
		return a.action < b.action
	})
}

// ---- Value comparison (§4.2) ----

func valueMatches(expected, actual any, col string, actRows []map[string]any) bool {
	if expected == "$auto" {
		return actual != nil && autoColumnDistinct(col, actRows)
	}
	if expected == nil {
		return actual == nil
	}
	if actual == nil {
		return false
	}
	expNum, eOK := asDecimal(expected)
	actNum, aOK := asDecimal(actual)
	if eOK && aOK {
		return expNum.Equal(actNum)
	}
	return str(expected) == str(actual)
}

func autoColumnDistinct(col string, actRows []map[string]any) bool {
	seen := map[string]bool{}
	for _, r := range actRows {
		v := lookupCol(r, col)
		if v == nil {
			return false
		}
		k := str(v)
		if seen[k] {
			return false
		}
		seen[k] = true
	}
	return true
}

// ---- Preload (§3.2) ----

func applyPreload(t *testing.T, ctx context.Context, db *sql.DB, preload map[string]any) {
	d := sprout.SQLiteDialect{}
	for table, rowsAny := range preload {
		for _, row := range listOfMaps(rowsAny) {
			cols := sortedKeys(row)
			var colSQL, phSQL []string
			var args []any
			for _, c := range cols {
				colSQL = append(colSQL, d.Quote(strings.ToLower(c)))
				phSQL = append(phSQL, "?")
				v := row[c]
				// Decimal preload values are quoted scale-preserving strings; bind as a
				// real number so SQLite's NUMERIC affinity stores a number, not text
				// (RUNNER.md §3.2 — never decided by storage accident).
				if s, ok := v.(string); ok {
					if dec, err := decimal.NewFromString(s); err == nil && looksNumeric(s) {
						f, _ := dec.Float64()
						args = append(args, f)
						continue
					}
				}
				args = append(args, v)
			}
			q := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)",
				d.Quote(strings.ToLower(table)), strings.Join(colSQL, ", "), strings.Join(phSQL, ", "))
			if _, err := db.ExecContext(ctx, q, args...); err != nil {
				t.Fatalf("preload %s: %v (sql=%s args=%v)", table, err, q, args)
			}
		}
	}
}

func looksNumeric(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	for _, c := range s {
		if !((c >= '0' && c <= '9') || c == '.' || c == '-' || c == '+' || c == 'e' || c == 'E') {
			return false
		}
	}
	// Must contain at least one digit.
	for _, c := range s {
		if c >= '0' && c <= '9' {
			return true
		}
	}
	return false
}

// ---- DB reads ----

func readTable(t *testing.T, ctx context.Context, db *sql.DB, table string) []map[string]any {
	d := sprout.SQLiteDialect{}
	q := "SELECT * FROM " + d.Quote(strings.ToLower(table))
	return queryRows(t, ctx, db, q, false)
}

func readMeta(t *testing.T, ctx context.Context, db *sql.DB, q string) []map[string]any {
	return queryRows(t, ctx, db, q, true)
}

func queryRows(t *testing.T, ctx context.Context, db *sql.DB, q string, lowerCols bool) []map[string]any {
	rows, err := db.QueryContext(ctx, q)
	if err != nil {
		t.Fatalf("query %q: %v", q, err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatalf("columns: %v", err)
	}
	var out []map[string]any
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatalf("scan: %v", err)
		}
		m := map[string]any{}
		for i, c := range cols {
			name := c
			if lowerCols {
				name = strings.ToLower(c)
			}
			m[name] = normalizeScan(vals[i])
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows err: %v", err)
	}
	return out
}

// normalizeScan converts []byte to string for stable comparison.
func normalizeScan(v any) any {
	if b, ok := v.([]byte); ok {
		return string(b)
	}
	return v
}

func assertSproutTablesExist(t *testing.T, ctx context.Context, db *sql.DB) {
	for _, tbl := range []string{"sprout_checksum", "sprout_history"} {
		if _, err := db.ExecContext(ctx, "SELECT 1 FROM "+tbl); err != nil {
			t.Errorf("metadata table %s does not exist after apply: %v", tbl, err)
		}
	}
}

// ---- Idempotency snapshots ----

func snapshotTables(t *testing.T, ctx context.Context, db *sql.DB, expectedTables map[string]any) map[string][]string {
	snap := map[string][]string{}
	for table := range expectedTables {
		var rows []string
		for _, r := range readTable(t, ctx, db, table) {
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

func snapshotMeta(t *testing.T, ctx context.Context, db *sql.DB, table string) []string {
	cols := "checksum"
	if table == "sprout_history" {
		cols = "table_name, record_key, action"
	}
	q := "SELECT file_name, " + cols + " FROM " + table
	var rows []string
	for _, r := range readMeta(t, ctx, db, q) {
		keys := sortedKeys(r)
		var parts []string
		for _, k := range keys {
			parts = append(parts, k+"="+normalizeSnapshotValue(r[k]))
		}
		rows = append(rows, strings.Join(parts, "|"))
	}
	sort.Strings(rows)
	return rows
}

func normalizeSnapshotValue(v any) string {
	if v == nil {
		return " NULL"
	}
	if d, ok := asDecimal(v); ok {
		return d.String()
	}
	return str(v)
}

func equalSnapshot(a, b map[string][]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !equalRows(a[k], b[k]) {
			return false
		}
	}
	return true
}

func equalRows(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// ---- helpers ----

func execSchema(t *testing.T, db *sql.DB, schemaSQL string) {
	stripped := stripSQLComments(schemaSQL)
	for _, raw := range strings.Split(stripped, ";") {
		ddl := strings.TrimSpace(raw)
		if ddl == "" {
			continue
		}
		if _, err := db.Exec(ddl); err != nil {
			t.Fatalf("schema ddl failed: %v\n  ddl: %s", err, ddl)
		}
	}
}

func stripSQLComments(sqlText string) string {
	var lines []string
	for _, line := range strings.Split(sqlText, "\n") {
		if idx := strings.Index(line, "--"); idx >= 0 {
			line = line[:idx]
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func readExpected(t *testing.T, caseDir string) map[string]any {
	b, err := os.ReadFile(filepath.Join(caseDir, "expected.yaml"))
	if err != nil {
		t.Fatalf("read expected.yaml: %v", err)
	}
	var m map[string]any
	if err := yaml.Unmarshal(b, &m); err != nil {
		t.Fatalf("parse expected.yaml: %v", err)
	}
	return m
}

func lookupCol(row map[string]any, col string) any {
	if v, ok := row[col]; ok {
		return v
	}
	for k, v := range row {
		if strings.EqualFold(k, col) {
			return v
		}
	}
	return nil
}

func isSentinel(v any) bool {
	s, ok := v.(string)
	return ok && (s == "$auto" || s == "$present" || s == "$absent")
}

func asDecimal(v any) (decimal.Decimal, bool) {
	switch n := v.(type) {
	case nil:
		return decimal.Decimal{}, false
	case int:
		return decimal.NewFromInt(int64(n)), true
	case int64:
		return decimal.NewFromInt(n), true
	case float64:
		d, err := decimal.NewFromString(fmt.Sprintf("%v", n))
		return d, err == nil
	case []byte:
		d, err := decimal.NewFromString(string(n))
		return d, err == nil
	case string:
		if isSentinel(v) {
			return decimal.Decimal{}, false
		}
		d, err := decimal.NewFromString(strings.TrimSpace(n))
		return d, err == nil
	default:
		return decimal.Decimal{}, false
	}
}

func str(v any) string {
	if v == nil {
		return ""
	}
	if b, ok := v.([]byte); ok {
		return string(b)
	}
	return fmt.Sprintf("%v", v)
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func mapOf(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

func listOfMaps(v any) []map[string]any {
	list, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []map[string]any
	for _, item := range list {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

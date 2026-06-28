package sprout

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// execer is the minimal database surface the per-entry logic runs against. Both
// *sql.Tx and a savepoint-scoped wrapper satisfy it, so the same execution code
// serves the Apply (per-file tx) and ApplyTx (caller tx + savepoints) entry points.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// executor carries the dialect and history flag shared across a run.
type executor struct {
	dialect       Dialect
	recordHistory bool
}

// executeEntries runs a file's entries in document order against ex, writing
// history rows for non-SKIPPED outcomes when recordHistory is on. It returns the
// per-entry results and whether the file succeeded (false on the first FAILED
// entry, at which point processing stops). It does NOT manage the transaction
// boundary — the caller commits/rolls back/savepoints around this.
func (e *executor) executeEntries(ctx context.Context, ex execer, sf *seedFile) ([]EntryResult, bool, error) {
	results := make([]EntryResult, 0, len(sf.entries))
	for _, entry := range sf.entries {
		res := e.executeEntry(ctx, ex, entry)
		results = append(results, res)
		if res.Outcome == Failed {
			return results, false, nil
		}
		if e.recordHistory && res.Outcome != Skipped {
			if err := e.writeHistory(ctx, ex, sf.name, entry, res); err != nil {
				return results, false, err
			}
		}
	}
	return results, true, nil
}

// executeEntry runs one entry's state machine. Any error inside a branch yields
// Outcome == Failed with the wrapped error on EntryResult.Err (format.md §5.2); a
// load-shaped invariant never panics across the boundary.
func (e *executor) executeEntry(ctx context.Context, ex execer, entry *seedEntry) EntryResult {
	switch entry.action {
	case actionUpsert:
		return e.executeUpsert(ctx, ex, entry)
	case actionCreate:
		return e.executeCreate(ctx, ex, entry)
	case actionDelete:
		return e.executeDelete(ctx, ex, entry)
	default:
		return e.failed(entry, fmt.Errorf("sprout: unhandled action"))
	}
}

func (e *executor) executeUpsert(ctx context.Context, ex execer, entry *seedEntry) EntryResult {
	identity, err := e.lookupValues(entry)
	if err != nil {
		return e.failed(entry, err)
	}
	resolved, err := e.resolveReferences(ctx, ex, entry.data)
	if err != nil {
		return e.failedWithKey(entry, identity, err)
	}
	existing, err := e.findRecord(ctx, ex, entry.table, identity)
	if err != nil {
		return e.failedWithKey(entry, identity, err)
	}
	if existing != nil {
		changes := detectChanges(existing, resolved)
		if changes.isEmpty() {
			return e.outcome(entry, identity, Skipped)
		}
		if err := e.updateRecord(ctx, ex, entry.table, identity, changes); err != nil {
			return e.failedWithKey(entry, identity, err)
		}
		return e.outcome(entry, identity, Updated)
	}
	if err := e.insertRecord(ctx, ex, entry.table, resolved); err != nil {
		return e.failedWithKey(entry, identity, err)
	}
	return e.outcome(entry, identity, Inserted)
}

func (e *executor) executeCreate(ctx context.Context, ex execer, entry *seedEntry) EntryResult {
	identity, err := e.lookupValues(entry)
	if err != nil {
		return e.failed(entry, err)
	}
	// CREATE checks existence BEFORE resolving FK directives (format.md §5.2).
	existing, err := e.findRecord(ctx, ex, entry.table, identity)
	if err != nil {
		return e.failedWithKey(entry, identity, err)
	}
	if existing != nil {
		return e.outcome(entry, identity, Skipped)
	}
	resolved, err := e.resolveReferences(ctx, ex, entry.data)
	if err != nil {
		return e.failedWithKey(entry, identity, err)
	}
	if err := e.insertRecord(ctx, ex, entry.table, resolved); err != nil {
		return e.failedWithKey(entry, identity, err)
	}
	return e.outcome(entry, identity, Inserted)
}

func (e *executor) executeDelete(ctx context.Context, ex execer, entry *seedEntry) EntryResult {
	// DELETE identity is the match map; key is ignored (format.md §5.2).
	identity := lowercaseOrdered(entry.match)
	if identity.isEmpty() {
		// Empty/absent match -> SKIPPED; never delete all rows (format.md §5.2).
		return e.outcome(entry, identity, Skipped)
	}
	existing, err := e.findRecord(ctx, ex, entry.table, identity)
	if err != nil {
		return e.failedWithKey(entry, identity, err)
	}
	if existing == nil {
		return e.outcome(entry, identity, Skipped)
	}
	if err := e.deleteRecord(ctx, ex, entry.table, identity); err != nil {
		return e.failedWithKey(entry, identity, err)
	}
	return e.outcome(entry, identity, Deleted)
}

// lookupValues builds the identity (key->value) map for an upsert/create entry,
// reading the key fields from data with their names case-folded to lowercase
// (format.md §7). A missing key field is an entry-level hard failure (§4.1.2).
func (e *executor) lookupValues(entry *seedEntry) (*orderedMap, error) {
	identity := newOrderedMap()
	for _, k := range entry.keyFields {
		v, ok := entry.data.get(k)
		if !ok {
			return nil, &MissingKeyFieldError{Table: entry.table, Field: k}
		}
		identity.put(strings.ToLower(k), v)
	}
	return identity, nil
}

// resolveReferences applies FK resolution (format.md §8) and case-folds every key
// (§7). A field whose value is a map[string]any is an FK directive: look up the
// referenced row's id and emit <field>_id; otherwise pass the scalar through.
func (e *executor) resolveReferences(ctx context.Context, ex execer, data *orderedMap) (*orderedMap, error) {
	resolved := newOrderedMap()
	for _, field := range data.keys {
		value, _ := data.get(field)
		if refMap, ok := value.(map[string]any); ok {
			id, err := e.resolveFK(ctx, ex, field, refMap)
			if err != nil {
				return nil, err
			}
			resolved.put(strings.ToLower(field+"_id"), id)
		} else {
			resolved.put(strings.ToLower(field), value)
		}
	}
	return resolved, nil
}

// resolveFK issues SELECT id FROM <field> WHERE <criteria AND-ed> and returns the
// referenced id. Criteria values MUST be scalar; a missing row or non-scalar
// criterion is an entry-level hard failure (format.md §8).
func (e *executor) resolveFK(ctx context.Context, ex execer, field string, criteria map[string]any) (any, error) {
	// Criteria order is not significant for an AND lookup, but build an ordered map
	// so the emitted SQL is deterministic.
	crit := newOrderedMap()
	for k, v := range criteria {
		switch v.(type) {
		case map[string]any, []any:
			return nil, &NonScalarCriterionError{Table: field, Field: k}
		}
		crit.put(strings.ToLower(k), v)
	}
	row, err := e.findColumn(ctx, ex, field, crit, "id")
	if err != nil {
		return nil, err
	}
	if !row.found {
		return nil, &FKNotFoundError{Table: field, Criteria: criteria}
	}
	return row.value, nil
}

// existingRow holds an existing record's columns keyed by lowercased column name.
type existingRow struct {
	cols *orderedMap
}

// findRecord SELECTs * from table matching the identity WHERE clause, returning the
// row with lowercased column names, or nil if absent.
func (e *executor) findRecord(ctx context.Context, ex execer, table string, where *orderedMap) (*existingRow, error) {
	sqlText, args := e.selectSQL(table, "*", where)
	rows, err := ex.QueryContext(ctx, sqlText, args...)
	if err != nil {
		return nil, fmt.Errorf("sprout: find in %q: %w", table, err)
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	if !rows.Next() {
		return nil, rows.Err()
	}
	values := make([]any, len(cols))
	ptrs := make([]any, len(cols))
	for i := range values {
		ptrs[i] = &values[i]
	}
	if err := rows.Scan(ptrs...); err != nil {
		return nil, err
	}
	out := newOrderedMap()
	for i, c := range cols {
		out.put(strings.ToLower(c), values[i])
	}
	return &existingRow{cols: out}, rows.Err()
}

type scalarResult struct {
	found bool
	value any
}

// findColumn SELECTs a single column from table matching where, returning the
// first row's column value.
func (e *executor) findColumn(ctx context.Context, ex execer, table string, where *orderedMap, column string) (scalarResult, error) {
	sqlText, args := e.selectSQL(table, e.dialect.Quote(strings.ToLower(column)), where)
	rows, err := ex.QueryContext(ctx, sqlText, args...)
	if err != nil {
		return scalarResult{}, fmt.Errorf("sprout: find %s in %q: %w", column, table, err)
	}
	defer rows.Close()
	if !rows.Next() {
		return scalarResult{}, rows.Err()
	}
	var v any
	if err := rows.Scan(&v); err != nil {
		return scalarResult{}, err
	}
	return scalarResult{found: true, value: v}, rows.Err()
}

// selectSQL builds "SELECT <cols> FROM <table> [WHERE c1 = ? AND ...]" with the
// table and identity columns always-quoted (§14) and lowercased identity columns.
func (e *executor) selectSQL(table, cols string, where *orderedMap) (string, []any) {
	var sb strings.Builder
	sb.WriteString("SELECT ")
	sb.WriteString(cols)
	sb.WriteString(" FROM ")
	sb.WriteString(e.dialect.Quote(strings.ToLower(table)))
	args := make([]any, 0, where.len())
	if !where.isEmpty() {
		sb.WriteString(" WHERE ")
		for i, c := range where.keys {
			if i > 0 {
				sb.WriteString(" AND ")
			}
			sb.WriteString(e.dialect.Quote(c))
			sb.WriteString(" = ")
			sb.WriteString(e.dialect.Placeholder(i + 1))
			v, _ := where.get(c)
			args = append(args, v)
		}
	}
	return sb.String(), args
}

// insertRecord emits INSERT INTO <table> (cols...) VALUES (?...) in declaration
// order (format.md §9). Table and columns are always-quoted.
func (e *executor) insertRecord(ctx context.Context, ex execer, table string, data *orderedMap) error {
	var sb strings.Builder
	sb.WriteString("INSERT INTO ")
	sb.WriteString(e.dialect.Quote(strings.ToLower(table)))
	sb.WriteString(" (")
	args := make([]any, 0, data.len())
	for i, c := range data.keys {
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString(e.dialect.Quote(c))
	}
	sb.WriteString(") VALUES (")
	for i, c := range data.keys {
		if i > 0 {
			sb.WriteString(", ")
		}
		sb.WriteString(e.dialect.Placeholder(i + 1))
		v, _ := data.get(c)
		args = append(args, v)
	}
	sb.WriteString(")")
	if _, err := ex.ExecContext(ctx, sb.String(), args...); err != nil {
		return fmt.Errorf("sprout: insert into %q: %w", table, err)
	}
	return nil
}

// updateRecord emits UPDATE <table> SET <changed cols> WHERE <identity> in
// declaration order (format.md §9). Only changed fields appear in SET.
func (e *executor) updateRecord(ctx context.Context, ex execer, table string, where, changes *orderedMap) error {
	var sb strings.Builder
	sb.WriteString("UPDATE ")
	sb.WriteString(e.dialect.Quote(strings.ToLower(table)))
	sb.WriteString(" SET ")
	args := make([]any, 0, changes.len()+where.len())
	p := 0
	for i, c := range changes.keys {
		if i > 0 {
			sb.WriteString(", ")
		}
		p++
		sb.WriteString(e.dialect.Quote(c))
		sb.WriteString(" = ")
		sb.WriteString(e.dialect.Placeholder(p))
		v, _ := changes.get(c)
		args = append(args, v)
	}
	sb.WriteString(" WHERE ")
	for i, c := range where.keys {
		if i > 0 {
			sb.WriteString(" AND ")
		}
		p++
		sb.WriteString(e.dialect.Quote(c))
		sb.WriteString(" = ")
		sb.WriteString(e.dialect.Placeholder(p))
		v, _ := where.get(c)
		args = append(args, v)
	}
	if _, err := ex.ExecContext(ctx, sb.String(), args...); err != nil {
		return fmt.Errorf("sprout: update %q: %w", table, err)
	}
	return nil
}

// deleteRecord emits DELETE FROM <table> WHERE <identity>.
func (e *executor) deleteRecord(ctx context.Context, ex execer, table string, where *orderedMap) error {
	var sb strings.Builder
	sb.WriteString("DELETE FROM ")
	sb.WriteString(e.dialect.Quote(strings.ToLower(table)))
	sb.WriteString(" WHERE ")
	args := make([]any, 0, where.len())
	for i, c := range where.keys {
		if i > 0 {
			sb.WriteString(" AND ")
		}
		sb.WriteString(e.dialect.Quote(c))
		sb.WriteString(" = ")
		sb.WriteString(e.dialect.Placeholder(i + 1))
		v, _ := where.get(c)
		args = append(args, v)
	}
	if _, err := ex.ExecContext(ctx, sb.String(), args...); err != nil {
		return fmt.Errorf("sprout: delete from %q: %w", table, err)
	}
	return nil
}

// detectChanges returns the resolved fields whose value differs from the existing
// row, by the §6 value comparator, in declaration order.
func detectChanges(existing *existingRow, resolved *orderedMap) *orderedMap {
	changes := newOrderedMap()
	for _, field := range resolved.keys {
		newVal, _ := resolved.get(field)
		oldVal, _ := existing.cols.get(field)
		if !valueEqual(oldVal, newVal) {
			changes.put(field, newVal)
		}
	}
	return changes
}

// lowercaseOrdered returns a copy of m with all keys lowercased (§7).
func lowercaseOrdered(m *orderedMap) *orderedMap {
	out := newOrderedMap()
	for _, k := range m.keys {
		v, _ := m.get(k)
		out.put(strings.ToLower(k), v)
	}
	return out
}

// writeHistory inserts one sprout_history row for a non-SKIPPED entry, with the
// record_key as canonical JSON in identity declaration order (format.md §11).
func (e *executor) writeHistory(ctx context.Context, ex execer, fileName string, entry *seedEntry, res EntryResult) error {
	identity := newOrderedMap()
	for _, k := range res.keyOrder {
		identity.put(k, res.Key[k])
	}
	recordKey, err := recordKeyJSON(identity)
	if err != nil {
		return fmt.Errorf("sprout: serialize record_key: %w", err)
	}
	d := e.dialect
	insertHistory := "INSERT INTO sprout_history (file_name, table_name, record_key, action) VALUES (" +
		d.Placeholder(1) + ", " + d.Placeholder(2) + ", " + d.Placeholder(3) + ", " + d.Placeholder(4) + ")"
	_, err = ex.ExecContext(ctx, insertHistory,
		fileName, entry.table, recordKey, strings.ToLower(res.Outcome.String()))
	if err != nil {
		return fmt.Errorf("sprout: record history: %w", err)
	}
	return nil
}

// upsertChecksum writes (or updates) the sprout_checksum row for a fully-applied
// file (format.md §12).
func (e *executor) upsertChecksum(ctx context.Context, ex execer, fileName, sum string) error {
	d := e.dialect
	rows, err := ex.QueryContext(ctx, "SELECT 1 FROM sprout_checksum WHERE file_name = "+d.Placeholder(1), fileName)
	if err != nil {
		return fmt.Errorf("sprout: read checksum: %w", err)
	}
	exists := rows.Next()
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if exists {
		_, err = ex.ExecContext(ctx,
			"UPDATE sprout_checksum SET checksum = "+d.Placeholder(1)+", applied_at = CURRENT_TIMESTAMP WHERE file_name = "+d.Placeholder(2),
			sum, fileName)
	} else {
		_, err = ex.ExecContext(ctx,
			"INSERT INTO sprout_checksum (file_name, checksum) VALUES ("+d.Placeholder(1)+", "+d.Placeholder(2)+")",
			fileName, sum)
	}
	if err != nil {
		return fmt.Errorf("sprout: write checksum: %w", err)
	}
	return nil
}

// storedChecksum reads the committed checksum for fileName, or "" if absent.
func (e *executor) storedChecksum(ctx context.Context, ex execer, fileName string) (string, bool, error) {
	rows, err := ex.QueryContext(ctx, "SELECT checksum FROM sprout_checksum WHERE file_name = "+e.dialect.Placeholder(1), fileName)
	if err != nil {
		return "", false, fmt.Errorf("sprout: read checksum: %w", err)
	}
	defer rows.Close()
	if !rows.Next() {
		return "", false, rows.Err()
	}
	var sum string
	if err := rows.Scan(&sum); err != nil {
		return "", false, err
	}
	return sum, true, rows.Err()
}

// ensureMetadata runs the dialect's idempotent metadata DDL (format.md §11).
func (e *executor) ensureMetadata(ctx context.Context, ex execer) error {
	for _, ddl := range e.dialect.MetadataDDL() {
		if _, err := ex.ExecContext(ctx, ddl); err != nil {
			return fmt.Errorf("sprout: create metadata tables: %w", err)
		}
	}
	return nil
}

// --- EntryResult construction helpers ---

func (e *executor) outcome(entry *seedEntry, identity *orderedMap, o Outcome) EntryResult {
	return EntryResult{
		Table:    entry.table,
		Key:      identity.toMap(),
		keyOrder: append([]string(nil), identity.keys...),
		Outcome:  o,
	}
}

func (e *executor) failed(entry *seedEntry, err error) EntryResult {
	return e.failedWithKey(entry, e.safeIdentity(entry), err)
}

func (e *executor) failedWithKey(entry *seedEntry, identity *orderedMap, err error) EntryResult {
	return EntryResult{
		Table:    entry.table,
		Key:      identity.toMap(),
		keyOrder: append([]string(nil), identity.keys...),
		Outcome:  Failed,
		Err:      err,
	}
}

// safeIdentity best-effort builds the identity for a FAILED entry's reporting,
// tolerating a missing key field (used only for the result key, never SQL).
func (e *executor) safeIdentity(entry *seedEntry) *orderedMap {
	if entry.action == actionDelete {
		return lowercaseOrdered(entry.match)
	}
	identity := newOrderedMap()
	for _, k := range entry.keyFields {
		v, _ := entry.data.get(k)
		identity.put(strings.ToLower(k), v)
	}
	return identity
}

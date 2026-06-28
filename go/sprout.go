// Package sprout is a native, idiomatic Go implementation of the Sprout seeding
// engine. It mirrors the Java reference's caller-owns-the-connection contract:
// callers pass their own *sql.DB (the engine runs one transaction per seed file
// and commits each) or *sql.Tx (the engine joins it and never commits/rolls back,
// emulating per-file rollback with savepoints).
//
// The engine implements the corrected format.md semantics — case-folding, decimal
// value-equality, canonical-JSON record_key, always-quote identifiers, and
// LF-normalized checksums — and is certified against the shared /conformance corpus.
package sprout

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
)

// Outcome is the result of executing one entry (format.md §5.1).
type Outcome int

const (
	Inserted Outcome = iota
	Updated
	Deleted
	Skipped
	Failed
)

// String renders the uppercase outcome name used by the conformance harness.
func (o Outcome) String() string {
	switch o {
	case Inserted:
		return "INSERTED"
	case Updated:
		return "UPDATED"
	case Deleted:
		return "DELETED"
	case Skipped:
		return "SKIPPED"
	case Failed:
		return "FAILED"
	default:
		return "UNKNOWN"
	}
}

// Results is the per-file apply report, in apply order.
type Results struct {
	Files []FileResult
}

// FileResult reports one seed file's apply.
type FileResult struct {
	Name    string        // seed file name, extension stripped (§13)
	Success bool          // false if a FAILED entry rolled the file back (§10)
	Skipped bool          // true if the whole file was checksum-skipped (§12)
	Entries []EntryResult // empty when Skipped; in document order otherwise
}

// EntryResult reports one entry's outcome.
type EntryResult struct {
	Table   string         // target table name as declared
	Key     map[string]any // identity map (case-folded keys)
	Outcome Outcome        // INSERTED | UPDATED | DELETED | SKIPPED | FAILED
	Err     error          // set (and wrapped) only when Outcome == Failed

	// keyOrder preserves identity declaration order for record_key serialization
	// (§11) and for the conformance harness, since Key (a Go map) does not.
	keyOrder []string
}

// KeyOrder returns the identity column names in declaration order.
func (r EntryResult) KeyOrder() []string {
	return append([]string(nil), r.keyOrder...)
}

// StatusReport is the read-only applied-state metadata (sprout_checksum +
// sprout_history) returned by Status.
type StatusReport struct {
	Checksums []ChecksumRow
	History   []HistoryRow
}

// ChecksumRow is one sprout_checksum row.
type ChecksumRow struct {
	FileName  string
	Checksum  string
	AppliedAt string
}

// HistoryRow is one sprout_history row.
type HistoryRow struct {
	FileName  string
	TableName string
	RecordKey string
	Action    string
	AppliedAt string
}

// config holds resolved options for one call.
type config struct {
	fsys          fs.FS
	basePath      string
	dir           string
	force         bool
	dryRun        bool
	recordHistory bool
	dialect       Dialect
}

// Option configures discovery source and behavior.
type Option func(*config)

// WithFS sources seeds from an fs.FS (e.g. a go:embed embed.FS), rooted at
// basePath. basePath defaults to "db/seed" when empty.
func WithFS(fsys fs.FS, basePath string) Option {
	return func(c *config) {
		c.fsys = fsys
		c.dir = ""
		if basePath != "" {
			c.basePath = basePath
		}
	}
}

// WithDir sources seeds from a real directory on disk at path (used verbatim).
func WithDir(path string) Option {
	return func(c *config) {
		c.dir = path
		c.fsys = nil
	}
}

// WithForce bypasses the §12 checksum skip and re-runs every file's entries.
func WithForce() Option {
	return func(c *config) { c.force = true }
}

// WithDryRun runs the full pipeline but persists nothing: every per-file
// transaction is rolled back, no history is written, no checksum is updated. It
// implies the checksum bypass so already-applied files are still previewed.
func WithDryRun() Option {
	return func(c *config) { c.dryRun = true }
}

// WithHistory toggles sprout_history recording (default on).
func WithHistory(enabled bool) Option {
	return func(c *config) { c.recordHistory = enabled }
}

// WithDialect overrides dialect selection with an explicit Dialect.
func WithDialect(d Dialect) Option {
	return func(c *config) { c.dialect = d }
}

func newConfig(opts []Option) *config {
	c := &config{
		basePath:      "db/seed",
		recordHistory: true,
		dialect:       SQLiteDialect{},
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// Apply discovers, orders, and applies seeds against db. Because db is a *sql.DB,
// the engine runs ONE TRANSACTION PER SEED FILE (format.md §10) and commits each
// file on success. The caller owns db: the engine never closes it.
func Apply(ctx context.Context, db *sql.DB, opts ...Option) (Results, error) {
	cfg := newConfig(opts)
	files, err := loadSeeds(cfg)
	if err != nil {
		return Results{}, err
	}
	exec := &executor{dialect: cfg.dialect, recordHistory: cfg.recordHistory}
	// Create the metadata tables once, outside any per-file transaction, so a file
	// that rolls back (§10) does not also drop the metadata DDL (format.md §11:
	// created before any checksum/history access). On a *sql.DB this runs in
	// autocommit, mirroring Java's up-front ensureSproutTables().
	if err := exec.ensureMetadata(ctx, db); err != nil {
		return Results{}, err
	}
	results := Results{}
	for _, sf := range files {
		fr, err := applyFileDB(ctx, db, exec, cfg, sf)
		if err != nil {
			return results, err
		}
		results.Files = append(results.Files, fr)
	}
	return results, nil
}

// ApplyTx applies seeds joining the caller's existing transaction. The engine runs
// all work on tx and NEVER commits or rolls back tx — the caller owns the boundary.
// Per-file rollback is emulated with SAVEPOINTs: a failed file is rolled back to
// its savepoint and the next file proceeds (mirroring Java's per-file independence).
func ApplyTx(ctx context.Context, tx *sql.Tx, opts ...Option) (Results, error) {
	cfg := newConfig(opts)
	if cfg.dryRun {
		return Results{}, fmt.Errorf("sprout: dry-run is not supported on ApplyTx; roll back your own tx")
	}
	files, err := loadSeeds(cfg)
	if err != nil {
		return Results{}, err
	}
	exec := &executor{dialect: cfg.dialect, recordHistory: cfg.recordHistory}
	if err := exec.ensureMetadata(ctx, tx); err != nil {
		return Results{}, err
	}
	results := Results{}
	for i, sf := range files {
		fr, err := applyFileTx(ctx, tx, exec, cfg, sf, i)
		if err != nil {
			return results, err
		}
		results.Files = append(results.Files, fr)
	}
	return results, nil
}

// Plan runs the full pipeline and reports the would-be Outcome per entry WITHOUT
// persisting anything. It is sugar for Apply(ctx, db, WithDryRun()).
func Plan(ctx context.Context, db *sql.DB, opts ...Option) (Results, error) {
	return Apply(ctx, db, append(opts, WithDryRun())...)
}

// loadSeeds resolves the seed source and returns topo-ordered files. A missing
// source yields no files (no-op).
func loadSeeds(cfg *config) ([]*seedFile, error) {
	if cfg.fsys == nil && cfg.dir == "" {
		return nil, ErrNoSource
	}
	return loadFromSource(cfg)
}

// applyFileDB runs one file in its own transaction on db (format.md §10). On the
// first FAILED entry the file rolls back without writing the checksum. In dry-run
// mode the transaction is always rolled back and the checksum skip is bypassed.
func applyFileDB(ctx context.Context, db *sql.DB, exec *executor, cfg *config, sf *seedFile) (FileResult, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return FileResult{}, fmt.Errorf("sprout: begin tx for %q: %w", sf.name, err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	// Metadata tables are created once up-front in Apply (outside the per-file tx),
	// so a rollback here does not drop them. Nothing to ensure inside the tx.

	// Checksum skip (§12), bypassed under force or dry-run.
	if !cfg.force && !cfg.dryRun {
		stored, ok, err := exec.storedChecksum(ctx, tx, sf.name)
		if err != nil {
			return FileResult{}, err
		}
		if ok && stored == sf.checksum {
			if err := tx.Commit(); err != nil {
				return FileResult{}, fmt.Errorf("sprout: commit skip for %q: %w", sf.name, err)
			}
			committed = true
			return FileResult{Name: sf.name, Success: true, Skipped: true}, nil
		}
	}

	entries, ok, err := exec.executeEntries(ctx, tx, sf)
	if err != nil {
		return FileResult{}, err
	}
	if !ok {
		// First FAILED entry: roll back (deferred), do not write checksum.
		return FileResult{Name: sf.name, Success: false, Entries: entries}, nil
	}

	if cfg.dryRun {
		// Persist nothing: roll back (deferred) even on full success.
		return FileResult{Name: sf.name, Success: true, Entries: entries}, nil
	}

	if err := exec.upsertChecksum(ctx, tx, sf.name, sf.checksum); err != nil {
		return FileResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return FileResult{}, fmt.Errorf("sprout: commit %q: %w", sf.name, err)
	}
	committed = true
	return FileResult{Name: sf.name, Success: true, Entries: entries}, nil
}

// applyFileTx runs one file scoped by a SAVEPOINT on the caller's tx. A failed
// file is rolled back to its savepoint; a successful file is RELEASEd, leaving its
// work staged in the caller's transaction. The engine never commits/rolls back tx.
func applyFileTx(ctx context.Context, tx *sql.Tx, exec *executor, cfg *config, sf *seedFile, index int) (FileResult, error) {
	savepoint := fmt.Sprintf("sprout_file_%d", index)

	// Checksum skip (§12), bypassed under force. (Dry-run is rejected for ApplyTx.)
	if !cfg.force {
		stored, ok, err := exec.storedChecksum(ctx, tx, sf.name)
		if err != nil {
			return FileResult{}, err
		}
		if ok && stored == sf.checksum {
			return FileResult{Name: sf.name, Success: true, Skipped: true}, nil
		}
	}

	if _, err := tx.ExecContext(ctx, "SAVEPOINT "+savepoint); err != nil {
		return FileResult{}, fmt.Errorf("sprout: savepoint for %q: %w", sf.name, err)
	}

	entries, ok, err := exec.executeEntries(ctx, tx, sf)
	if err != nil {
		// Infrastructure error: undo this file's work, surface the error.
		_, _ = tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT "+savepoint)
		_, _ = tx.ExecContext(ctx, "RELEASE SAVEPOINT "+savepoint)
		return FileResult{}, err
	}
	if !ok {
		if _, err := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT "+savepoint); err != nil {
			return FileResult{}, fmt.Errorf("sprout: rollback to savepoint for %q: %w", sf.name, err)
		}
		if _, err := tx.ExecContext(ctx, "RELEASE SAVEPOINT "+savepoint); err != nil {
			return FileResult{}, fmt.Errorf("sprout: release savepoint for %q: %w", sf.name, err)
		}
		return FileResult{Name: sf.name, Success: false, Entries: entries}, nil
	}

	if err := exec.upsertChecksum(ctx, tx, sf.name, sf.checksum); err != nil {
		return FileResult{}, err
	}
	if _, err := tx.ExecContext(ctx, "RELEASE SAVEPOINT "+savepoint); err != nil {
		return FileResult{}, fmt.Errorf("sprout: release savepoint for %q: %w", sf.name, err)
	}
	return FileResult{Name: sf.name, Success: true, Entries: entries}, nil
}

// Status reads sprout_checksum and sprout_history (read-only). It runs the
// metadata DDL defensively so a never-applied DB returns empty rather than
// erroring. The caller owns db; the engine never closes it.
func Status(ctx context.Context, db *sql.DB, opts ...Option) (StatusReport, error) {
	cfg := newConfig(opts)
	exec := &executor{dialect: cfg.dialect}
	if err := exec.ensureMetadata(ctx, db); err != nil {
		return StatusReport{}, err
	}
	report := StatusReport{}

	crows, err := db.QueryContext(ctx,
		"SELECT file_name, checksum, applied_at FROM sprout_checksum ORDER BY file_name")
	if err != nil {
		return StatusReport{}, fmt.Errorf("sprout: read sprout_checksum: %w", err)
	}
	for crows.Next() {
		var r ChecksumRow
		if err := crows.Scan(&r.FileName, &r.Checksum, &r.AppliedAt); err != nil {
			crows.Close()
			return StatusReport{}, err
		}
		report.Checksums = append(report.Checksums, r)
	}
	crows.Close()
	if err := crows.Err(); err != nil {
		return StatusReport{}, err
	}

	hrows, err := db.QueryContext(ctx,
		"SELECT file_name, table_name, record_key, action, applied_at FROM sprout_history ORDER BY id")
	if err != nil {
		return StatusReport{}, fmt.Errorf("sprout: read sprout_history: %w", err)
	}
	for hrows.Next() {
		var r HistoryRow
		if err := hrows.Scan(&r.FileName, &r.TableName, &r.RecordKey, &r.Action, &r.AppliedAt); err != nil {
			hrows.Close()
			return StatusReport{}, err
		}
		report.History = append(report.History, r)
	}
	hrows.Close()
	if err := hrows.Err(); err != nil {
		return StatusReport{}, err
	}
	return report, nil
}

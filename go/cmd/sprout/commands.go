package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	sprout "github.com/bdwheeler/sprout/go"
)

// runApply implements apply / force-apply / plan. force re-evaluates every file;
// dryRun previews without committing. All engine behavior is go-lib's.
func runApply(ctx context.Context, stdout, stderr io.Writer, args []string, force, dryRun bool) int {
	name := "apply"
	switch {
	case force:
		name = "force-apply"
	case dryRun:
		name = "plan"
	}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	dsn := fs.String("dsn", "", "connection string (required)")
	dir := fs.String("dir", "db/seed", "seed directory")
	format := fs.String("format", "table", "output format: table|json")
	noHistory := fs.Bool("no-history", false, "disable sprout_history recording")
	dryRunFlag := fs.Bool("dry-run", false, "preview without committing (apply only)")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if *dryRunFlag {
		dryRun = true
	}
	if err := checkFormat(*format); err != nil {
		fmt.Fprintf(stderr, "sprout %s: %v\n", name, err)
		return exitUsage
	}

	resolved, err := resolveDSN(*dsn)
	if err != nil {
		fmt.Fprintf(stderr, "sprout %s: %v\n", name, err)
		return exitUsage
	}

	db, err := openDB(ctx, resolved)
	if err != nil {
		fmt.Fprintf(stderr, "sprout %s: %v\n", name, err)
		return exitUsage
	}
	defer db.Close()

	opts := []sprout.Option{
		sprout.WithDir(*dir),
		sprout.WithDialect(resolved.Dialect),
	}
	if force {
		opts = append(opts, sprout.WithForce())
	}
	if dryRun {
		opts = append(opts, sprout.WithDryRun())
	}
	if *noHistory {
		opts = append(opts, sprout.WithHistory(false))
	}

	res, err := sprout.Apply(ctx, db, opts...)
	if err != nil {
		// Load-time/infrastructure errors (bad seed dir, parse error, etc.) are
		// operational failures, not seed FAILED entries.
		fmt.Fprintf(stderr, "sprout %s: %v\n", name, err)
		return exitUsage
	}

	if *format == "json" {
		if err := renderApplyJSON(stdout, res, dryRun); err != nil {
			fmt.Fprintf(stderr, "sprout %s: %v\n", name, err)
			return exitUsage
		}
	} else {
		renderApplyTable(stdout, res, dryRun)
	}
	return applyExitCode(res)
}

// runStatus implements status: read-only metadata inspection via go-lib's Status.
func runStatus(ctx context.Context, stdout, stderr io.Writer, args []string) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dsn := fs.String("dsn", "", "connection string (required)")
	format := fs.String("format", "table", "output format: table|json")
	file := fs.String("file", "", "filter history to one seed file")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if err := checkFormat(*format); err != nil {
		fmt.Fprintf(stderr, "sprout status: %v\n", err)
		return exitUsage
	}

	resolved, err := resolveDSN(*dsn)
	if err != nil {
		fmt.Fprintf(stderr, "sprout status: %v\n", err)
		return exitUsage
	}

	db, err := openDB(ctx, resolved)
	if err != nil {
		fmt.Fprintf(stderr, "sprout status: %v\n", err)
		return exitUsage
	}
	defer db.Close()

	rep, err := sprout.Status(ctx, db, sprout.WithDialect(resolved.Dialect))
	if err != nil {
		fmt.Fprintf(stderr, "sprout status: %v\n", err)
		return exitUsage
	}

	if *format == "json" {
		if err := renderStatusJSON(stdout, rep, *file); err != nil {
			fmt.Fprintf(stderr, "sprout status: %v\n", err)
			return exitUsage
		}
	} else {
		renderStatusTable(stdout, rep, *file)
	}
	return exitOK
}

// runValidateCmd parses validate flags and delegates to the DB-free validator.
func runValidateCmd(stdout, stderr io.Writer, args []string) int {
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", "db/seed", "seed directory")
	format := fs.String("format", "table", "output format: table|json")
	schema := fs.String("schema", "", "path to seed-file.schema.json (default: discovered)")
	dsn := fs.String("dsn", "", "(not used by validate)")
	if err := fs.Parse(args); err != nil {
		return exitUsage
	}
	if err := checkFormat(*format); err != nil {
		fmt.Fprintf(stderr, "sprout validate: %v\n", err)
		return exitUsage
	}
	if *dsn != "" {
		// Soft warning: validate needs no DB, but don't fail a script that passes one.
		fmt.Fprintln(stderr, "sprout validate: note: --dsn is ignored (validate makes no database connection)")
	}

	schemaPath := *schema
	if schemaPath == "" {
		p, err := defaultSchemaPath(*dir)
		if err != nil {
			fmt.Fprintf(stderr, "sprout validate: %v\n", err)
			return exitUsage
		}
		schemaPath = p
	}
	return runValidate(stdout, stderr, *dir, *format, schemaPath)
}

// checkFormat validates the --format value.
func checkFormat(format string) error {
	if format != "table" && format != "json" {
		return fmt.Errorf("unknown --format %q: expected table or json", format)
	}
	return nil
}

// openDB opens, pings (fail fast), and returns the connection. The caller owns
// Close. SetMaxOpenConns(1) matches the lib's SQLite test setup and avoids the
// shared-cache surprises of an in-memory pool.
func openDB(ctx context.Context, r resolvedDSN) (*sql.DB, error) {
	db, err := sql.Open(r.Driver, r.DSN)
	if err != nil {
		return nil, fmt.Errorf("opening database: %w", err)
	}
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("connecting to database: %w", err)
	}
	return db, nil
}

// defaultSchemaPath finds spec/seed-file.schema.json by walking up from the seed
// directory (and then the working directory) until a spec/ sibling is found. This
// supports both running from a repo root and from a project that vendored /spec.
func defaultSchemaPath(seedDir string) (string, error) {
	starts := []string{}
	if abs, err := filepath.Abs(seedDir); err == nil {
		starts = append(starts, abs)
	}
	if wd, err := os.Getwd(); err == nil {
		starts = append(starts, wd)
	}
	for _, start := range starts {
		dir := start
		for {
			candidate := filepath.Join(dir, "spec", "seed-file.schema.json")
			if _, err := os.Stat(candidate); err == nil {
				return candidate, nil
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return "", fmt.Errorf("could not locate spec/seed-file.schema.json; pass --schema <path>")
}

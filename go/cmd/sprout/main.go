// Command sprout is the cross-language CLI over go-lib: a thin static binary that
// applies, previews, inspects, and structurally validates Sprout YAML seeds from
// the shell. All seeding behavior lives in go-lib; this binary is argument
// parsing + DSN→driver/dialect mapping + connection lifecycle + output formatting
// + exit codes.
//
// The SQLite driver is registered here (binary-only) so the library's runtime
// dependency surface stays unchanged. The build is pure-Go (CGO_ENABLED=0).
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	_ "modernc.org/sqlite" // binary-only SQLite driver registration (pure Go)
)

// Build metadata, injected via -ldflags -X at release time.
var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run dispatches a subcommand and returns the process exit code. It is the
// testable entry point (no os.Exit, injectable streams).
func run(args []string, stdout, stderr *os.File) int {
	if len(args) == 0 {
		usage(stderr)
		return exitUsage
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	cmd, rest := args[0], args[1:]
	switch cmd {
	case "apply":
		return runApply(ctx, stdout, stderr, rest, false, false)
	case "force-apply":
		return runApply(ctx, stdout, stderr, rest, true, false)
	case "plan":
		return runApply(ctx, stdout, stderr, rest, false, true)
	case "status":
		return runStatus(ctx, stdout, stderr, rest)
	case "validate":
		return runValidateCmd(stdout, stderr, rest)
	case "version", "--version", "-version":
		fmt.Fprintf(stdout, "sprout %s (commit %s, built %s)\n", version, commit, date)
		return exitOK
	case "help", "-h", "--help":
		usage(stdout)
		return exitOK
	default:
		fmt.Fprintf(stderr, "sprout: unknown command %q\n", cmd)
		usage(stderr)
		return exitUsage
	}
}

func usage(w *os.File) {
	fmt.Fprint(w, `sprout — apply YAML seeds to a database (thin CLI over go-lib)

Usage:
  sprout <command> [flags]

Commands:
  apply         Apply pending seeds (skips unchanged files by checksum)
  force-apply   Re-apply every file's entries, ignoring stored checksums
  plan          Preview what apply would change without committing (--dry-run)
  status        Show applied files and history (read-only)
  validate      Structurally validate seeds against the JSON-Schema (no DB)
  version       Print build metadata

Common flags:
  --dsn <string>     Connection string (sqlite://./app.db). Required for
                     apply/force-apply/plan/status; not used by validate.
  --dir <path>       Seed directory (default "db/seed").
  --format <fmt>     Output format: table (default) or json.
  --no-history       Disable sprout_history recording (apply/force-apply/plan).
  --file <name>      status only: filter history to one seed file.
  --schema <path>    validate only: path to seed-file.schema.json.

Exit codes:
  0  success
  1  a seed file had a FAILED entry (or validate found an invalid file)
  2  usage / DSN / connectivity / operational error
`)
}

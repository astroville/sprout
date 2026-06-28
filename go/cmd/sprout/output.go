package main

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"

	sprout "github.com/bdwheeler/sprout/go"
)

// Exit codes (see the spec's exit-code contract).
const (
	exitOK     = 0 // success
	exitFailed = 1 // a seed file had a FAILED entry
	exitUsage  = 2 // usage / DSN / connectivity / operational error
)

// applyExitCode derives the process exit code from an apply/force-apply/plan run.
// Any FAILED entry in any file yields exitFailed; otherwise exitOK. Operational
// errors are handled by the caller (exitUsage) before this is consulted.
func applyExitCode(res sprout.Results) int {
	for _, f := range res.Files {
		if !f.Success {
			return exitFailed
		}
		for _, e := range f.Entries {
			if e.Outcome == sprout.Failed {
				return exitFailed
			}
		}
	}
	return exitOK
}

// keyString renders an entry's identity map as a stable canonical-ish string in
// declaration order, e.g. {code=electronics} or {a=1, b=2}.
func keyString(e sprout.EntryResult) string {
	order := e.KeyOrder()
	if len(order) == 0 {
		// delete entries carry no key order; fall back to sorted map keys.
		for k := range e.Key {
			order = append(order, k)
		}
		sort.Strings(order)
	}
	parts := make([]string, 0, len(order))
	for _, k := range order {
		parts = append(parts, fmt.Sprintf("%s=%v", k, e.Key[k]))
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

// renderApplyTable writes a human-readable per-file/per-entry report and summary.
// dryRun toggles the "no changes committed" banner.
func renderApplyTable(w io.Writer, res sprout.Results, dryRun bool) {
	if dryRun {
		fmt.Fprintln(w, "(dry run — no changes committed)")
	}
	var ins, upd, del, skip, fail int
	for _, f := range res.Files {
		switch {
		case f.Skipped:
			fmt.Fprintf(w, "%s: checksum-skipped (unchanged)\n", f.Name)
		case !f.Success:
			fmt.Fprintf(w, "%s: FAILED (rolled back)\n", f.Name)
		default:
			fmt.Fprintf(w, "%s: applied\n", f.Name)
		}
		for _, e := range f.Entries {
			outcome := e.Outcome.String()
			line := fmt.Sprintf("    %-10s %-24s %s", outcome, e.Table, keyString(e))
			if e.Outcome == sprout.Failed && e.Err != nil {
				line += "  -- " + e.Err.Error()
			}
			fmt.Fprintln(w, line)
			switch e.Outcome {
			case sprout.Inserted:
				ins++
			case sprout.Updated:
				upd++
			case sprout.Deleted:
				del++
			case sprout.Skipped:
				skip++
			case sprout.Failed:
				fail++
			}
		}
	}
	fmt.Fprintf(w, "%d inserted, %d updated, %d deleted, %d skipped, %d failed across %d files\n",
		ins, upd, del, skip, fail, len(res.Files))
}

// JSON shapes. These are a stable serialization of go-lib's Results — scripts may
// depend on this schema.

type jsonEntry struct {
	Table   string         `json:"table"`
	Key     map[string]any `json:"key"`
	Outcome string         `json:"outcome"`
	Error   string         `json:"error,omitempty"`
}

type jsonFile struct {
	Name    string      `json:"name"`
	Success bool        `json:"success"`
	Skipped bool        `json:"skipped"`
	Entries []jsonEntry `json:"entries"`
}

type jsonApplyReport struct {
	DryRun bool       `json:"dryRun"`
	Files  []jsonFile `json:"files"`
}

// renderApplyJSON writes the apply Results as machine-readable JSON.
func renderApplyJSON(w io.Writer, res sprout.Results, dryRun bool) error {
	report := jsonApplyReport{DryRun: dryRun, Files: make([]jsonFile, 0, len(res.Files))}
	for _, f := range res.Files {
		jf := jsonFile{Name: f.Name, Success: f.Success, Skipped: f.Skipped, Entries: make([]jsonEntry, 0, len(f.Entries))}
		for _, e := range f.Entries {
			je := jsonEntry{Table: e.Table, Key: e.Key, Outcome: e.Outcome.String()}
			if e.Outcome == sprout.Failed && e.Err != nil {
				je.Error = e.Err.Error()
			}
			jf.Entries = append(jf.Entries, je)
		}
		report.Files = append(report.Files, jf)
	}
	return writeJSON(w, report)
}

// renderStatusTable writes the applied-files and history tables.
func renderStatusTable(w io.Writer, rep sprout.StatusReport, fileFilter string) {
	if len(rep.Checksums) == 0 && len(rep.History) == 0 {
		fmt.Fprintln(w, "no seeds applied")
		return
	}
	fmt.Fprintln(w, "Applied files:")
	fmt.Fprintf(w, "    %-24s %-34s %s\n", "FILE", "CHECKSUM", "APPLIED_AT")
	for _, c := range rep.Checksums {
		if fileFilter != "" && c.FileName != fileFilter {
			continue
		}
		fmt.Fprintf(w, "    %-24s %-34s %s\n", c.FileName, c.Checksum, c.AppliedAt)
	}
	fmt.Fprintln(w, "History:")
	fmt.Fprintf(w, "    %-20s %-16s %-10s %s\n", "FILE", "TABLE", "ACTION", "RECORD_KEY")
	for _, h := range rep.History {
		if fileFilter != "" && h.FileName != fileFilter {
			continue
		}
		fmt.Fprintf(w, "    %-20s %-16s %-10s %s\n", h.FileName, h.TableName, h.Action, h.RecordKey)
	}
}

type jsonChecksum struct {
	FileName  string `json:"fileName"`
	Checksum  string `json:"checksum"`
	AppliedAt string `json:"appliedAt"`
}

type jsonHistory struct {
	FileName  string `json:"fileName"`
	TableName string `json:"tableName"`
	RecordKey string `json:"recordKey"`
	Action    string `json:"action"`
	AppliedAt string `json:"appliedAt"`
}

type jsonStatusReport struct {
	Checksums []jsonChecksum `json:"checksums"`
	History   []jsonHistory  `json:"history"`
}

// renderStatusJSON writes the status metadata as machine-readable JSON.
func renderStatusJSON(w io.Writer, rep sprout.StatusReport, fileFilter string) error {
	out := jsonStatusReport{Checksums: []jsonChecksum{}, History: []jsonHistory{}}
	for _, c := range rep.Checksums {
		if fileFilter != "" && c.FileName != fileFilter {
			continue
		}
		out.Checksums = append(out.Checksums, jsonChecksum{c.FileName, c.Checksum, c.AppliedAt})
	}
	for _, h := range rep.History {
		if fileFilter != "" && h.FileName != fileFilter {
			continue
		}
		out.History = append(out.History, jsonHistory{h.FileName, h.TableName, h.RecordKey, h.Action, h.AppliedAt})
	}
	return writeJSON(w, out)
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

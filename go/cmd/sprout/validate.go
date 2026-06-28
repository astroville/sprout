package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
	"gopkg.in/yaml.v3"
)

// schemaPrinter localizes jsonschema error-kind messages. A non-nil printer is
// required: jsonschema's LocalizedString panics on a nil *message.Printer.
var schemaPrinter = message.NewPrinter(language.English)

// validateResult is one file's structural verdict.
type validateResult struct {
	File    string `json:"file"`
	Valid   bool   `json:"valid"`
	Pointer string `json:"pointer,omitempty"`
	Message string `json:"message,omitempty"`
}

// loadSchema compiles the seed-file JSON-Schema from a local path with no network
// access. The schema's $id is an https URL, so we register the parsed document
// under that URL and compile by that name — the compiler resolves $id internally
// and never reaches out to the network.
func loadSchema(schemaPath string) (*jsonschema.Schema, error) {
	raw, err := os.ReadFile(schemaPath)
	if err != nil {
		return nil, fmt.Errorf("reading schema %s: %w", schemaPath, err)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("parsing schema %s: %w", schemaPath, err)
	}
	id := "https://sprout.dev/spec/seed-file.schema.json"
	if m, ok := doc.(map[string]any); ok {
		if v, ok := m["$id"].(string); ok && v != "" {
			id = v
		}
	}
	c := jsonschema.NewCompiler()
	if err := c.AddResource(id, doc); err != nil {
		return nil, fmt.Errorf("registering schema: %w", err)
	}
	sch, err := c.Compile(id)
	if err != nil {
		return nil, fmt.Errorf("compiling schema: %w", err)
	}
	return sch, nil
}

// discoverSeedFiles lists seed YAML files in dir. It honors seeds.list when
// present (manifest order), otherwise globs *.yaml/*.yml in sorted order. This is
// discovery for the DB-free validate path only; it imports no SQL driver.
func discoverSeedFiles(dir string) ([]string, error) {
	manifest := filepath.Join(dir, "seeds.list")
	if data, err := os.ReadFile(manifest); err == nil {
		var names []string
		scanner := bufio.NewScanner(bytes.NewReader(data))
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			names = append(names, line)
		}
		return names, scanner.Err()
	} else if !os.IsNotExist(err) {
		return nil, err
	}

	var names []string
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		n := e.Name()
		if strings.HasSuffix(n, ".yaml") || strings.HasSuffix(n, ".yml") {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	return names, nil
}

// normalizeActions lowercases every entry's "action" field so a real-world
// "action: Upsert" is checked against the schema's canonical lowercase enum
// rather than being falsely rejected (the documented schema-vs-engine seam).
func normalizeActions(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			if k == "action" {
				if s, ok := val.(string); ok {
					t[k] = strings.ToLower(s)
					continue
				}
			}
			t[k] = normalizeActions(val)
		}
		return t
	case []any:
		for i := range t {
			t[i] = normalizeActions(t[i])
		}
		return t
	default:
		return v
	}
}

// validateFile parses one seed YAML to a JSON-equivalent document, normalizes
// actions, and validates it structurally against the schema.
func validateFile(sch *jsonschema.Schema, path string) validateResult {
	name := filepath.Base(path)
	raw, err := os.ReadFile(path)
	if err != nil {
		return validateResult{File: name, Valid: false, Message: err.Error()}
	}
	var doc any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return validateResult{File: name, Valid: false, Message: "YAML parse error: " + err.Error()}
	}
	// Round-trip through JSON so the document uses JSON-native types (map[string]any,
	// []any, float64, string, bool, nil) the validator expects.
	jsonBytes, err := json.Marshal(doc)
	if err != nil {
		return validateResult{File: name, Valid: false, Message: "not JSON-representable: " + err.Error()}
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(jsonBytes))
	if err != nil {
		return validateResult{File: name, Valid: false, Message: err.Error()}
	}
	inst = normalizeActions(inst)

	if err := sch.Validate(inst); err != nil {
		ptr, msg := firstValidationError(err)
		return validateResult{File: name, Valid: false, Pointer: ptr, Message: msg}
	}
	return validateResult{File: name, Valid: true}
}

// firstValidationError extracts a representative JSON pointer + message from a
// jsonschema validation error.
func firstValidationError(err error) (string, string) {
	var ve *jsonschema.ValidationError
	if errors.As(err, &ve) {
		leaf := deepestCause(ve)
		ptr := "/" + strings.Join(leaf.InstanceLocation, "/")
		return ptr, leaf.ErrorKind.LocalizedString(schemaPrinter)
	}
	return "", err.Error()
}

// deepestCause walks to a leaf validation error for the most specific message.
func deepestCause(ve *jsonschema.ValidationError) *jsonschema.ValidationError {
	for len(ve.Causes) > 0 {
		ve = ve.Causes[0]
	}
	return ve
}

// runValidate is the validate subcommand. It opens NO database connection and
// imports NO SQL driver on this path. Returns an exit code.
func runValidate(stdout, stderr io.Writer, dir, format, schemaPath string) int {
	sch, err := loadSchema(schemaPath)
	if err != nil {
		fmt.Fprintf(stderr, "sprout validate: %v\n", err)
		return exitUsage
	}
	names, err := discoverSeedFiles(dir)
	if err != nil {
		fmt.Fprintf(stderr, "sprout validate: discovering seeds in %s: %v\n", dir, err)
		return exitUsage
	}

	results := make([]validateResult, 0, len(names))
	anyInvalid := false
	for _, n := range names {
		res := validateFile(sch, filepath.Join(dir, n))
		results = append(results, res)
		if !res.Valid {
			anyInvalid = true
		}
	}

	if format == "json" {
		if err := writeJSON(stdout, results); err != nil {
			fmt.Fprintf(stderr, "sprout validate: %v\n", err)
			return exitUsage
		}
	} else {
		for _, r := range results {
			if r.Valid {
				fmt.Fprintf(stdout, "%s: OK\n", r.File)
			} else if r.Pointer != "" {
				fmt.Fprintf(stdout, "%s: INVALID %s: %s\n", r.File, r.Pointer, r.Message)
			} else {
				fmt.Fprintf(stdout, "%s: INVALID: %s\n", r.File, r.Message)
			}
		}
	}

	if anyInvalid {
		return exitFailed
	}
	return exitOK
}

package sprout

import (
	"bufio"
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// action is the parsed entry action. ensure_absent is folded into delete.
type action int

const (
	actionUpsert action = iota
	actionCreate
	actionDelete
)

// seedEntry is one parsed entry in document order. data/match preserve declaration
// order via orderedMap. keyFields holds the identity column names in declaration
// order (empty for delete, which uses match).
type seedEntry struct {
	table     string
	action    action
	keyFields []string
	data      *orderedMap
	match     *orderedMap
}

// seedFile is a parsed seed file. entries are in document order (tables in mapping
// order, entries within a table in list order).
type seedFile struct {
	name      string
	checksum  string
	dependsOn []string
	entries   []*seedEntry
}

var yamlExtRe = regexp.MustCompile(`\.ya?ml$`)

// deriveName strips a trailing .yaml/.yml extension (format.md §13.2).
func deriveName(fileName string) string {
	return yamlExtRe.ReplaceAllString(fileName, "")
}

// checksum computes MD5 over LF-normalized bytes, lowercase hex (format.md §12).
func checksum(content []byte) string {
	normalized := normalizeLineEndings(content)
	sum := md5.Sum(normalized)
	return hex.EncodeToString(sum[:])
}

// normalizeLineEndings converts CRLF and lone CR to LF before hashing (format.md §12).
func normalizeLineEndings(content []byte) []byte {
	out := bytes.ReplaceAll(content, []byte("\r\n"), []byte("\n"))
	out = bytes.ReplaceAll(out, []byte("\r"), []byte("\n"))
	return out
}

// loadFromContent parses raw seed-file bytes keyed by manifest filename, then
// topo-orders them. This is the content-map entry point the conformance harness
// uses (it has already read the files from disk). fileNames gives manifest order
// for the tie-break.
func loadFromContent(fileNames []string, contentByName map[string][]byte) ([]*seedFile, error) {
	filesByName := make(map[string]*seedFile, len(fileNames))
	order := make([]string, 0, len(fileNames))
	for _, fileName := range fileNames {
		content, ok := contentByName[fileName]
		if !ok {
			return nil, fmt.Errorf("sprout: content not provided for %q", fileName)
		}
		name := deriveName(fileName)
		sf, err := parseSeedFile(name, checksum(content), content)
		if err != nil {
			return nil, err
		}
		if _, dup := filesByName[name]; !dup {
			order = append(order, name)
		}
		filesByName[name] = sf
	}
	return resolveDependencyOrder(order, filesByName)
}

// readManifest parses seeds.list as UTF-8 lines: trim, skip blank and #-comment
// lines (format.md §13.1). A missing manifest yields a nil slice (no-op apply).
func readManifest(content []byte) []string {
	var result []string
	scanner := bufio.NewScanner(bytes.NewReader(content))
	for scanner.Scan() {
		trimmed := strings.TrimSpace(scanner.Text())
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		result = append(result, trimmed)
	}
	return result
}

// loadFromSource reads the manifest and seed files from a directory or fs.FS.
func loadFromSource(cfg *config) ([]*seedFile, error) {
	manifestBytes, ok, err := readSource(cfg, "seeds.list")
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, nil // missing manifest is a no-op (format.md §13.1)
	}
	fileNames := readManifest(manifestBytes)
	if len(fileNames) == 0 {
		return nil, nil
	}
	contentByName := make(map[string][]byte, len(fileNames))
	for _, fileName := range fileNames {
		content, found, err := readSource(cfg, fileName)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, fmt.Errorf("sprout: seed file not found: %s", fileName)
		}
		contentByName[fileName] = content
	}
	return loadFromContent(fileNames, contentByName)
}

// readSource reads relName under the configured base path from either the fs.FS or
// the directory. The bool reports existence (false, nil) for a missing file.
func readSource(cfg *config, relName string) ([]byte, bool, error) {
	if cfg.fsys != nil {
		p := path.Join(cfg.basePath, relName)
		b, err := fs.ReadFile(cfg.fsys, p)
		if err != nil {
			if isNotExist(err) {
				return nil, false, nil
			}
			return nil, false, fmt.Errorf("sprout: reading %s: %w", p, err)
		}
		return b, true, nil
	}
	p := cfg.dir
	if relName != "" {
		p = filepath.Join(cfg.dir, relName)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("sprout: reading %s: %w", p, err)
	}
	return b, true, nil
}

func isNotExist(err error) bool {
	return os.IsNotExist(err) || err == fs.ErrNotExist
}

// resolveDependencyOrder runs a depth-first topological sort over dependsOn,
// seeded in manifest order so independent files keep manifest order (format.md
// §13.4). Cycles and missing dependencies are hard errors (§13.5).
func resolveDependencyOrder(order []string, filesByName map[string]*seedFile) ([]*seedFile, error) {
	var result []*seedFile
	visited := make(map[string]bool)
	visiting := make(map[string]bool)

	var visit func(name string) error
	visit = func(name string) error {
		if visited[name] {
			return nil
		}
		if visiting[name] {
			return fmt.Errorf("%w: %s", ErrDependencyCycle, name)
		}
		file, ok := filesByName[name]
		if !ok {
			return fmt.Errorf("%w: %s", ErrMissingDependency, name)
		}
		visiting[name] = true
		for _, dep := range file.dependsOn {
			if err := visit(dep); err != nil {
				return err
			}
		}
		delete(visiting, name)
		visited[name] = true
		result = append(result, file)
		return nil
	}

	for _, name := range order {
		if err := visit(name); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// parseSeedFile decodes a seed file's bytes into ordered structures. It uses
// yaml.Node so document order is preserved (yaml.v3 does not preserve order when
// decoding into a map[string]any).
func parseSeedFile(name, sum string, content []byte) (*seedFile, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(content, &doc); err != nil {
		return nil, fmt.Errorf("sprout: parsing %s: %w", name, err)
	}

	sf := &seedFile{name: name, checksum: sum}

	root := documentRoot(&doc)
	if root == nil {
		return nil, fmt.Errorf("sprout: %s: empty document", name)
	}
	if root.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("sprout: %s: root must be a mapping", name)
	}

	// Walk the root mapping's key/value pairs in document order.
	for i := 0; i+1 < len(root.Content); i += 2 {
		keyNode := root.Content[i]
		valNode := root.Content[i+1]
		switch keyNode.Value {
		case "dependsOn":
			deps, err := parseDependsOn(name, valNode)
			if err != nil {
				return nil, err
			}
			sf.dependsOn = deps
		case "seed":
			if err := parseSeed(name, valNode, sf); err != nil {
				return nil, err
			}
			// Unknown top-level keys MUST be ignored (format.md §3.1).
		}
	}
	return sf, nil
}

func documentRoot(doc *yaml.Node) *yaml.Node {
	if doc.Kind == yaml.DocumentNode {
		if len(doc.Content) == 0 {
			return nil
		}
		return doc.Content[0]
	}
	return doc
}

func parseDependsOn(name string, node *yaml.Node) ([]string, error) {
	if node.Kind != yaml.SequenceNode {
		return nil, fmt.Errorf("sprout: %s: dependsOn must be a list of strings", name)
	}
	deps := make([]string, 0, len(node.Content))
	for _, item := range node.Content {
		deps = append(deps, item.Value)
	}
	return deps, nil
}

func parseSeed(name string, seedNode *yaml.Node, sf *seedFile) error {
	if seedNode.Kind != yaml.MappingNode {
		return fmt.Errorf("sprout: %s: seed must be a mapping", name)
	}
	for i := 0; i+1 < len(seedNode.Content); i += 2 {
		table := seedNode.Content[i].Value
		entriesNode := seedNode.Content[i+1]
		if entriesNode.Kind != yaml.SequenceNode {
			return fmt.Errorf("sprout: %s: seed table %q must be a list of entries", name, table)
		}
		for _, entryNode := range entriesNode.Content {
			entry, err := parseEntry(name, table, entryNode)
			if err != nil {
				return err
			}
			sf.entries = append(sf.entries, entry)
		}
	}
	return nil
}

func parseEntry(name, table string, entryNode *yaml.Node) (*seedEntry, error) {
	if entryNode.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("sprout: %s: entry in table %q must be a mapping", name, table)
	}

	entry := &seedEntry{table: table, action: actionUpsert, data: newOrderedMap(), match: newOrderedMap()}
	var keyNode *yaml.Node
	actionStr := "upsert"

	for i := 0; i+1 < len(entryNode.Content); i += 2 {
		field := entryNode.Content[i].Value
		valNode := entryNode.Content[i+1]
		switch field {
		case "key":
			keyNode = valNode
		case "action":
			actionStr = valNode.Value
		case "data":
			m, err := nodeToOrderedMap(valNode)
			if err != nil {
				return nil, fmt.Errorf("sprout: %s table %q: data: %w", name, table, err)
			}
			entry.data = m
		case "match":
			m, err := nodeToOrderedMap(valNode)
			if err != nil {
				return nil, fmt.Errorf("sprout: %s table %q: match: %w", name, table, err)
			}
			entry.match = m
		}
	}

	switch strings.ToLower(actionStr) {
	case "upsert":
		entry.action = actionUpsert
	case "create":
		entry.action = actionCreate
	case "delete", "ensure_absent":
		entry.action = actionDelete
	default:
		return nil, fmt.Errorf("%w: %q in table %q", ErrUnknownAction, actionStr, table)
	}

	if entry.action != actionDelete {
		keyFields, err := parseKey(table, keyNode)
		if err != nil {
			return nil, err
		}
		entry.keyFields = keyFields
	}

	return entry, nil
}

// parseKey returns the identity column names. key MUST be a string or a list of
// strings; anything else is a load-time hard error (format.md §4.1.1).
func parseKey(table string, keyNode *yaml.Node) ([]string, error) {
	if keyNode == nil {
		// key is REQUIRED for upsert/create; a nil key is a bad key type.
		return nil, fmt.Errorf("%w (table %q): key is missing", ErrBadKeyType, table)
	}
	switch keyNode.Kind {
	case yaml.ScalarNode:
		if keyNode.Tag != "" && keyNode.Tag != "!!str" {
			return nil, fmt.Errorf("%w (table %q): got %s", ErrBadKeyType, table, keyNode.Tag)
		}
		return []string{keyNode.Value}, nil
	case yaml.SequenceNode:
		fields := make([]string, 0, len(keyNode.Content))
		for _, item := range keyNode.Content {
			if item.Kind != yaml.ScalarNode || (item.Tag != "" && item.Tag != "!!str") {
				return nil, fmt.Errorf("%w (table %q): list contains a non-string", ErrBadKeyType, table)
			}
			fields = append(fields, item.Value)
		}
		return fields, nil
	default:
		return nil, fmt.Errorf("%w (table %q)", ErrBadKeyType, table)
	}
}

// nodeToOrderedMap converts a YAML mapping node into an orderedMap preserving
// declaration order. Scalar values are decoded to their natural Go type; nested
// mappings (FK directives, §8) are decoded recursively into map[string]any so the
// executor's FK type switch keys on them.
func nodeToOrderedMap(node *yaml.Node) (*orderedMap, error) {
	m := newOrderedMap()
	if node.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("expected a mapping")
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		key := node.Content[i].Value
		val, err := nodeToValue(node.Content[i+1])
		if err != nil {
			return nil, err
		}
		m.put(key, val)
	}
	return m, nil
}

// nodeToValue decodes a value node. Mappings become map[string]any (so FK
// directives are detectable via a type switch); sequences become []any; scalars
// decode to their natural Go type (int, float64, bool, string, nil).
func nodeToValue(node *yaml.Node) (any, error) {
	switch node.Kind {
	case yaml.MappingNode:
		inner := make(map[string]any, len(node.Content)/2)
		for i := 0; i+1 < len(node.Content); i += 2 {
			v, err := nodeToValue(node.Content[i+1])
			if err != nil {
				return nil, err
			}
			inner[node.Content[i].Value] = v
		}
		return inner, nil
	case yaml.SequenceNode:
		items := make([]any, 0, len(node.Content))
		for _, item := range node.Content {
			v, err := nodeToValue(item)
			if err != nil {
				return nil, err
			}
			items = append(items, v)
		}
		return items, nil
	default:
		var v any
		if err := node.Decode(&v); err != nil {
			return nil, err
		}
		return v, nil
	}
}

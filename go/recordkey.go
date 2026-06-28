package sprout

import (
	"bytes"
	"encoding/json"
	"strings"
)

// recordKeyJSON serializes an identity into canonical JSON per format.md §11.2:
// a JSON object, no insignificant whitespace, keys in declaration order (NOT
// sorted), string values double-quoted with JSON escaping, numbers in JSON form.
//
// The identity MUST be carried in an orderedMap, never a Go map: json.Marshal on a
// map sorts keys alphabetically and would break the composite-key case (18). The
// object is assembled by hand in declaration order; each value is marshaled
// individually (with HTML escaping disabled, matching Jackson's output) so string
// escaping and numeric form are correct.
func recordKeyJSON(identity *orderedMap) (string, error) {
	var sb strings.Builder
	sb.WriteByte('{')
	for i, k := range identity.keys {
		if i > 0 {
			sb.WriteByte(',')
		}
		kj, err := marshalValue(k)
		if err != nil {
			return "", err
		}
		sb.Write(kj)
		sb.WriteByte(':')
		v, _ := identity.get(k)
		vj, err := marshalValue(v)
		if err != nil {
			return "", err
		}
		sb.Write(vj)
	}
	sb.WriteByte('}')
	return sb.String(), nil
}

// marshalValue JSON-encodes a single scalar with HTML escaping disabled (so '&',
// '<', '>' are emitted literally) and the trailing newline the encoder adds
// stripped, yielding the compact canonical form for that value.
func marshalValue(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

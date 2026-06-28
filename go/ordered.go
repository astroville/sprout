package sprout

// orderedMap is an insertion-ordered key/value structure. Go's built-in map has
// randomized iteration order, which is incorrect for any place format.md requires
// document/declaration order: the WHERE/SET/INSERT column lists (§9), the
// record_key canonical-JSON key order (§11), and the identity key order (§4.1).
// Every order-sensitive structure in the engine is carried as an orderedMap, never
// a bare Go map.
type orderedMap struct {
	keys   []string
	values map[string]any
}

func newOrderedMap() *orderedMap {
	return &orderedMap{values: make(map[string]any)}
}

// put appends key in declaration order on first insertion and stores value. A
// repeated key overwrites the value but keeps its original position.
func (m *orderedMap) put(key string, value any) {
	if _, ok := m.values[key]; !ok {
		m.keys = append(m.keys, key)
	}
	m.values[key] = value
}

func (m *orderedMap) get(key string) (any, bool) {
	v, ok := m.values[key]
	return v, ok
}

func (m *orderedMap) has(key string) bool {
	_, ok := m.values[key]
	return ok
}

func (m *orderedMap) len() int {
	return len(m.keys)
}

func (m *orderedMap) isEmpty() bool {
	return len(m.keys) == 0
}

// toMap copies the contents into a plain map[string]any for the API edge
// (EntryResult.Key). Order is not preserved here — callers that need order use
// the orderedMap directly or recordKeyJSON.
func (m *orderedMap) toMap() map[string]any {
	out := make(map[string]any, len(m.keys))
	for _, k := range m.keys {
		out[k] = m.values[k]
	}
	return out
}

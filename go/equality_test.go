package sprout

import "testing"

func TestValueEqual(t *testing.T) {
	cases := []struct {
		name     string
		old, new any
		want     bool
	}{
		// §6 numeric value-equality across concrete scan types.
		{"int vs []byte decimal equal", []byte("1300.00"), 1300, true},
		{"int64 vs float64 equal", int64(1300), float64(1300.0), true},
		{"int vs string decimal equal", "1300.00", 1300, true},
		{"int vs scientific equal", []byte("1.3e3"), 1300, true},
		{"unequal decimals", 1300, 1300.01, false},
		{"float vs []byte equal", float64(1299.99), []byte("1299.99"), true},
		// Shortest-exact-string normalization avoids binary-float artifacts: the
		// float64 0.1+0.2 has the same bits as 0.3, so it normalizes to "0.3" and
		// equals a stored 0.3 — not the long 0.30000000000000004 form.
		{"float precision avoids artifact", 0.1 + 0.2, []byte("0.3"), true},
		{"float precision not the long form", 0.1 + 0.2, []byte("0.30000000000000004"), false},

		// Null rules (§6.1.1, §6.1.2).
		{"both nil equal", nil, nil, true},
		{"typed nil []byte equal nil", []byte(nil), nil, true},
		{"nil vs zero not equal", nil, 0, false},
		{"value vs nil not equal", "x", nil, false},

		// Numeric-vs-string boundary (§6 rule 4): genuine non-numeric text.
		{"text vs text equal", "alice", "alice", true},
		{"text vs text not equal", "alice", "bob", false},
		{"[]byte text vs string text equal", []byte("alice"), "alice", true},

		// Booleans.
		{"bool equal", true, true, true},
		{"bool not equal", true, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := valueEqual(tc.old, tc.new); got != tc.want {
				t.Errorf("valueEqual(%v, %v) = %v, want %v", tc.old, tc.new, got, tc.want)
			}
		})
	}
}

func TestToDecimal(t *testing.T) {
	if _, ok := toDecimal(nil); ok {
		t.Error("nil should not be numeric")
	}
	if _, ok := toDecimal(true); ok {
		t.Error("bool should not be numeric")
	}
	if _, ok := toDecimal([]byte("alice")); ok {
		t.Error("non-numeric text should not parse as decimal")
	}
	if d, ok := toDecimal([]byte("1300.00")); !ok || !d.Equal(mustDec(t, "1300")) {
		t.Errorf("[]byte(1300.00) -> %v, ok=%v", d, ok)
	}
	if d, ok := toDecimal(int64(42)); !ok || !d.Equal(mustDec(t, "42")) {
		t.Errorf("int64(42) -> %v, ok=%v", d, ok)
	}
}

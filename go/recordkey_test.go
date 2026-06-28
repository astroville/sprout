package sprout

import (
	"testing"

	"github.com/shopspring/decimal"
)

func mustDec(t *testing.T, s string) decimal.Decimal {
	t.Helper()
	d, err := decimal.NewFromString(s)
	if err != nil {
		t.Fatalf("bad decimal %q: %v", s, err)
	}
	return d
}

func TestRecordKeyJSON(t *testing.T) {
	t.Run("single key", func(t *testing.T) {
		m := newOrderedMap()
		m.put("code", "electronics")
		got, err := recordKeyJSON(m)
		if err != nil {
			t.Fatal(err)
		}
		want := `{"code":"electronics"}`
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("composite key in declaration order, not sorted", func(t *testing.T) {
		m := newOrderedMap()
		m.put("tenant_id", "acme")
		m.put("code", "x")
		got, err := recordKeyJSON(m)
		if err != nil {
			t.Fatal(err)
		}
		// Declaration order: tenant_id before code. Sorted order would put code first.
		want := `{"tenant_id":"acme","code":"x"}`
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("html chars not escaped", func(t *testing.T) {
		m := newOrderedMap()
		m.put("code", "a&b<c>")
		got, err := recordKeyJSON(m)
		if err != nil {
			t.Fatal(err)
		}
		want := `{"code":"a&b<c>"}`
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})
}

package sprout

import (
	"strconv"

	"github.com/shopspring/decimal"
)

// toDecimal normalizes any numeric-bearing concrete value that database/sql or
// yaml.v3 can produce into a canonical base-10 decimal that compares by value,
// not representation. The bool result reports whether v is numeric at all.
//
// The concrete types handled mirror the spec's table: int64/float64 from the
// driver for INTEGER/REAL columns, []byte or string for DECIMAL/NUMERIC columns
// (SQLite stores no true decimal), int/float from yaml.v3 scalars, and nil for
// SQL NULL (which is not numeric here — null is handled before the numeric path).
func toDecimal(v any) (decimal.Decimal, bool) {
	switch n := v.(type) {
	case nil:
		return decimal.Decimal{}, false
	case int:
		return decimal.NewFromInt(int64(n)), true
	case int8:
		return decimal.NewFromInt(int64(n)), true
	case int16:
		return decimal.NewFromInt(int64(n)), true
	case int32:
		return decimal.NewFromInt(int64(n)), true
	case int64:
		return decimal.NewFromInt(n), true
	case uint:
		return decimal.NewFromUint64(uint64(n)), true
	case uint8:
		return decimal.NewFromUint64(uint64(n)), true
	case uint16:
		return decimal.NewFromUint64(uint64(n)), true
	case uint32:
		return decimal.NewFromUint64(uint64(n)), true
	case uint64:
		return decimal.NewFromUint64(n), true
	case float32:
		// Parse via the shortest exact string of the float so 1300.00 does not
		// pick up binary-float artifacts.
		d, err := decimal.NewFromString(strconv.FormatFloat(float64(n), 'g', -1, 32))
		if err != nil {
			return decimal.Decimal{}, false
		}
		return d, true
	case float64:
		d, err := decimal.NewFromString(strconv.FormatFloat(n, 'g', -1, 64))
		if err != nil {
			return decimal.Decimal{}, false
		}
		return d, true
	case []byte:
		d, err := decimal.NewFromString(string(n))
		if err != nil {
			return decimal.Decimal{}, false
		}
		return d, true
	case string:
		d, err := decimal.NewFromString(n)
		if err != nil {
			return decimal.Decimal{}, false
		}
		return d, true
	default:
		return decimal.Decimal{}, false
	}
}

// valueEqual realizes format.md §6 value-based equality for change detection.
//
//  1. both nil                  -> equal
//  2. exactly one nil           -> change
//  3. both numeric              -> compare by value (scale-insensitive)
//  4. exactly one numeric       -> never equal (no numeric/string coercion)
//  5. both non-numeric strings  -> exact string equality
//  6. other scalars             -> equality by value
//
// Note on the §6 numeric-vs-string boundary: because Go cannot see the SQL column
// type from a scanned `any`, "numeric" is decided by whether toDecimal succeeds on
// each side. A DECIMAL column value arriving as []byte("1300.00") parses as a
// number and compares by value against a YAML integer 1300 (case 13). A genuine
// non-numeric TEXT value ("alice") fails toDecimal and compares as a string.
func valueEqual(old, new any) bool {
	oldNil := isNil(old)
	newNil := isNil(new)
	if oldNil && newNil {
		return true
	}
	if oldNil != newNil {
		return false
	}

	od, okOld := toDecimal(old)
	nd, okNew := toDecimal(new)
	if okOld && okNew {
		return od.Equal(nd)
	}
	if okOld != okNew {
		// exactly one side is numeric -> never equal (§6 rule 4).
		return false
	}

	// Neither side is numeric.
	os, oIsStr := asString(old)
	ns, nIsStr := asString(new)
	if oIsStr && nIsStr {
		return os == ns
	}

	ob, oIsBool := old.(bool)
	nb, nIsBool := new.(bool)
	if oIsBool && nIsBool {
		return ob == nb
	}

	return old == new
}

// isNil treats both a Go nil and a typed nil []byte as SQL NULL.
func isNil(v any) bool {
	if v == nil {
		return true
	}
	if b, ok := v.([]byte); ok {
		return b == nil
	}
	return false
}

// asString normalizes the string-ish types ([]byte and string) to a Go string.
func asString(v any) (string, bool) {
	switch s := v.(type) {
	case string:
		return s, true
	case []byte:
		return string(s), true
	default:
		return "", false
	}
}

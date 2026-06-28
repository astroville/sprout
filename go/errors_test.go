package sprout

import (
	"context"
	"errors"
	"testing"
)

// TestLoadTimeHardErrors verifies the load-time hard failures abort the whole run
// with a wrapped error (not a panic) before any apply.
func TestLoadTimeHardErrors(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()

	cases := []struct {
		name    string
		seed    string
		wantErr error
	}{
		{
			name: "unknown action",
			seed: `seed:
  category:
    - key: code
      action: frobnicate
      data: { code: x, name: X }
`,
			wantErr: ErrUnknownAction,
		},
		{
			name: "bad key type (mapping)",
			seed: `seed:
  category:
    - key: { col: code }
      data: { code: x, name: X }
`,
			wantErr: ErrBadKeyType,
		},
		{
			name: "dependency cycle",
			seed: "", // built inline below
		},
	}

	for _, tc := range cases[:2] {
		t.Run(tc.name, func(t *testing.T) {
			dir := writeSeedDir(t, map[string]string{"V01.yaml": tc.seed}, "V01.yaml\n")
			_, err := Apply(ctx, db, WithDir(dir), WithDialect(SQLiteDialect{}))
			if err == nil {
				t.Fatalf("expected error, got nil")
			}
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("expected %v, got %v", tc.wantErr, err)
			}
		})
	}

	t.Run("dependency cycle", func(t *testing.T) {
		a := "dependsOn: [V02]\nseed:\n  category:\n    - key: code\n      data: { code: a, name: A }\n"
		b := "dependsOn: [V01]\nseed:\n  category:\n    - key: code\n      data: { code: b, name: B }\n"
		dir := writeSeedDir(t, map[string]string{"V01.yaml": a, "V02.yaml": b}, "V01.yaml\nV02.yaml\n")
		_, err := Apply(ctx, db, WithDir(dir), WithDialect(SQLiteDialect{}))
		if !errors.Is(err, ErrDependencyCycle) {
			t.Errorf("expected ErrDependencyCycle, got %v", err)
		}
	})

	t.Run("missing dependency", func(t *testing.T) {
		a := "dependsOn: [V99]\nseed:\n  category:\n    - key: code\n      data: { code: a, name: A }\n"
		dir := writeSeedDir(t, map[string]string{"V01.yaml": a}, "V01.yaml\n")
		_, err := Apply(ctx, db, WithDir(dir), WithDialect(SQLiteDialect{}))
		if !errors.Is(err, ErrMissingDependency) {
			t.Errorf("expected ErrMissingDependency, got %v", err)
		}
	})
}

// TestEntryLevelHardFailures verifies entry-level hard failures become
// Outcome == Failed with a wrapped EntryResult.Err (no panic) and roll the file.
func TestEntryLevelHardFailures(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()

	t.Run("missing key field", func(t *testing.T) {
		seed := `seed:
  category:
    - key: [code, tenant_id]
      data: { code: x, name: X }
`
		dir := writeSeedDir(t, map[string]string{"V01.yaml": seed}, "V01.yaml\n")
		res, err := Apply(ctx, db, WithDir(dir), WithDialect(SQLiteDialect{}))
		if err != nil {
			t.Fatalf("apply returned error (should be entry FAILED): %v", err)
		}
		e := res.Files[0].Entries[0]
		if e.Outcome != Failed {
			t.Fatalf("expected Failed, got %s", e.Outcome)
		}
		var mk *MissingKeyFieldError
		if !errors.As(e.Err, &mk) {
			t.Errorf("expected MissingKeyFieldError, got %v", e.Err)
		}
	})

	t.Run("fk not found", func(t *testing.T) {
		seed := `seed:
  product:
    - key: code
      data:
        code: p
        name: P
        category:
          code: nope
`
		dir := writeSeedDir(t, map[string]string{"V01.yaml": seed}, "V01.yaml\n")
		res, err := Apply(ctx, db, WithDir(dir), WithDialect(SQLiteDialect{}))
		if err != nil {
			t.Fatalf("apply returned error: %v", err)
		}
		e := res.Files[0].Entries[0]
		if e.Outcome != Failed {
			t.Fatalf("expected Failed, got %s", e.Outcome)
		}
		var fk *FKNotFoundError
		if !errors.As(e.Err, &fk) {
			t.Errorf("expected FKNotFoundError, got %v", e.Err)
		}
	})

	t.Run("non-scalar fk criterion", func(t *testing.T) {
		seed := `seed:
  product:
    - key: code
      data:
        code: p
        name: P
        category:
          code:
            nested: bad
`
		dir := writeSeedDir(t, map[string]string{"V01.yaml": seed}, "V01.yaml\n")
		res, err := Apply(ctx, db, WithDir(dir), WithDialect(SQLiteDialect{}))
		if err != nil {
			t.Fatalf("apply returned error: %v", err)
		}
		e := res.Files[0].Entries[0]
		if e.Outcome != Failed {
			t.Fatalf("expected Failed, got %s", e.Outcome)
		}
		var ns *NonScalarCriterionError
		if !errors.As(e.Err, &ns) {
			t.Errorf("expected NonScalarCriterionError, got %v", e.Err)
		}
	})
}

package sprout

import (
	"errors"
	"fmt"
)

// Load-time hard errors. These are returned from discovery/parse before any apply
// and abort the whole run, mirroring Java's parse-time throw (format.md §4, §13.5).
var (
	// ErrUnknownAction is returned when an entry's action, after lowercasing, is
	// not one of upsert/create/delete/ensure_absent (format.md §4.1.6).
	ErrUnknownAction = errors.New("sprout: unknown seed action")
	// ErrBadKeyType is returned when an entry's key is not a string or list of
	// strings (format.md §4.1.1).
	ErrBadKeyType = errors.New("sprout: key must be a string or list of strings")
	// ErrDependencyCycle is returned when dependsOn forms a cycle (format.md §13.5).
	ErrDependencyCycle = errors.New("sprout: circular dependency in seed files")
	// ErrMissingDependency is returned when a dependsOn target is not in the loaded
	// set of files (format.md §13.5).
	ErrMissingDependency = errors.New("sprout: seed file dependency not found")
	// ErrNoSource is returned when neither WithDir nor WithFS was provided.
	ErrNoSource = errors.New("sprout: no seed source configured (use WithDir or WithFS)")
)

// MissingKeyFieldError is an entry-level hard failure: a name listed in key is not
// present in data for an upsert/create entry (format.md §4.1.2). It becomes
// Outcome == Failed and triggers a file rollback (§10).
type MissingKeyFieldError struct {
	Table string
	Field string
}

func (e *MissingKeyFieldError) Error() string {
	return fmt.Sprintf("sprout: key field %q not found in data for table %q", e.Field, e.Table)
}

// FKNotFoundError is an entry-level hard failure: an FK directive's lookup matched
// no row (format.md §8). It becomes Outcome == Failed and triggers a file rollback.
type FKNotFoundError struct {
	Table    string
	Criteria map[string]any
}

func (e *FKNotFoundError) Error() string {
	return fmt.Sprintf("sprout: referenced row not found in %q matching %v", e.Table, e.Criteria)
}

// NonScalarCriterionError is an entry-level hard failure: an FK directive criterion
// value is itself a map or list (format.md §8). It becomes Outcome == Failed.
type NonScalarCriterionError struct {
	Table string
	Field string
}

func (e *NonScalarCriterionError) Error() string {
	return fmt.Sprintf("sprout: non-scalar FK criterion %q for lookup table %q", e.Field, e.Table)
}

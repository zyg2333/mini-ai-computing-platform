package servicetest

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// InjectWriteFailure checks that attempt hits a SQLite trigger and then removes it.
func InjectWriteFailure(t *testing.T, path, trigger string, attempt func() error) {
	t.Helper()
	WithWriteFailure(t, path, trigger, func(marker string) {
		failure := attempt()
		for cause := failure; cause != nil; cause = errors.Unwrap(cause) {
			if strings.Contains(cause.Error(), marker) {
				return
			}
		}
		t.Fatalf("expected %q in error chain, got %v", marker, failure)
	})
}

// WithWriteFailure also supports workers that report the error in their logs.
// The caller checks the marker while the trigger is active.
func WithWriteFailure(t *testing.T, path, trigger string, attempt func(marker string)) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// ABORT fails only this statement. The service must roll back earlier writes.
	marker := "injected failure: " + t.Name()
	stmt := fmt.Sprintf("CREATE TRIGGER fail_write BEFORE %s BEGIN SELECT RAISE(ABORT, '%s'); END", trigger, marker)
	if _, err := db.ExecContext(t.Context(), stmt); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := db.ExecContext(t.Context(), "DROP TRIGGER fail_write"); err != nil {
			t.Error(err)
		}
	}()
	attempt(marker)
}

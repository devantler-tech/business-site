package identity

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
)

// The web role serves only once the ledger holds every migration this release
// embeds. Each ledger change runs in a migrator transaction that rolls back, so
// the shared disposable store keeps its complete ledger.
func TestCheckSchemaCurrent(t *testing.T) {
	runtime := fixtureDB(t)
	if err := CheckSchemaCurrent(t.Context(), runtime); err != nil {
		t.Fatal("the web role refused a store migrated by this release")
	}
	migrator := migrationDB(t)
	for _, tc := range []struct {
		name, change string
		current      bool
		wait         bool
	}{
		{"the latest migration is missing", `DELETE FROM portal_schema_version WHERE version=(SELECT max(version) FROM portal_schema_version)`, false, true},
		{"an earlier migration is missing", `DELETE FROM portal_schema_version WHERE version=5`, false, false},
		{"a migration changed", `UPDATE portal_schema_version SET checksum='changed' WHERE version=12`, false, false},
		{"the ledger is empty", `DELETE FROM portal_schema_version`, false, true},
		{"a later release migrated further", `INSERT INTO portal_schema_version SELECT max(version)+1, 'later' FROM portal_schema_version`, true, false},
	} {
		err := pgx.BeginFunc(t.Context(), migrator, func(tx pgx.Tx) error {
			if _, err := tx.Exec(t.Context(), tc.change); err != nil {
				t.Fatalf("ledger fixture %q failed", tc.name)
			}
			if err := CheckSchemaCurrent(t.Context(), tx); (err == nil) != tc.current || err != nil && !errors.Is(err, ErrDenied) {
				t.Fatalf("schema check was wrong when %s", tc.name)
			}
			probe := &schemaLedgerSequence{first: tx, next: runtime}
			err := WaitForSchemaCurrent(t.Context(), probe)
			calls := 1
			if tc.wait {
				calls++
			}
			if (err == nil) != (tc.current || tc.wait) || probe.calls != calls {
				t.Fatalf("startup queried the schema %d times when %s, error %v", probe.calls, tc.name, err)
			}
			return errRollbackLedger
		})
		if !errors.Is(err, errRollbackLedger) {
			t.Fatal("ledger fixture did not roll back")
		}
	}
	if err := CheckSchemaCurrent(t.Context(), runtime); err != nil {
		t.Fatal("a rolled-back ledger fixture changed the shared store")
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if CheckSchemaCurrent(canceled, runtime) == nil {
		t.Fatal("an unreadable ledger passed the schema check")
	}
}

type schemaLedgerSequence struct {
	first, next queryRower
	calls       int
}

// Read the staged ledger first, then the current ledger once the wait retries.
func (s *schemaLedgerSequence) QueryRow(ctx context.Context, query string, args ...any) pgx.Row {
	s.calls++
	if s.calls == 1 {
		return s.first.QueryRow(ctx, query, args...)
	}
	return s.next.QueryRow(ctx, query, args...)
}

var errRollbackLedger = errors.New("roll back the ledger fixture")

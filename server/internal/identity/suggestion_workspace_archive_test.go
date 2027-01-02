package identity

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestSuggestionRetentionWorkspaceArchive(t *testing.T) {
	r, p := newSuggestion(t)
	event := readySuggestion(t, r, p)
	finishSuggestionOrder(t, r)
	ctx := t.Context()
	workspace, err := r.svc.requestClient(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	op := r.operator
	archive := func(reopen, want bool) {
		t.Helper()
		var ok bool
		err := r.pool.QueryRow(ctx, `SELECT public.portal_archive_workspace($1,$2,$3,$4,
 (SELECT archived_at FROM portal_workspace_archives WHERE workspace_id=$4 AND $5))`,
			op.issuer, op.subject, op.membershipIncarnation, workspace, reopen).Scan(&ok)
		if err != nil || ok != want {
			t.Fatal("workspace archive", ok, err)
		}
	}
	// A direct closure before archiving must still see pending work when
	// billing has ended. Roll back each trial to preserve the same customer.
	closeAccount := func(want error) {
		t.Helper()
		trial(t, r.owner, func(tx pgx.Tx) {
			fixtureExec(t, tx, `INSERT INTO portal_workspaces(id) VALUES($1) ON CONFLICT DO NOTHING`, workspace)
			fixtureExec(t, tx, `UPDATE portal_order_ends SET last_month=last_month-interval '2 months'`)
			b := browser{foundation: r.svc}
			if err := b.closeWorkspace(ctx, tx, workspace); !errors.Is(err, want) {
				t.Fatalf("direct closure: got %v, want %v", err, want)
			}
		})
	}
	archive(false, false)
	closeAccount(errWorkspaceStillBills)
	suggestionChoice(t, r, p, event, "refuse", "")
	closeAccount(nil)
	archive(false, true)
	if suggestionState(t, r, p).Visible() {
		t.Fatal("archived workspace still offered suggestions")
	}
	archive(true, true)
	if panel := suggestionState(t, r, p); !panel.Paid || panel.Enabled {
		t.Fatal("reopening restored permission or lost the paid month")
	}
}

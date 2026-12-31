package identity

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// The customer keeps this month's paid service. Only outstanding work can
// now prevent the operator from closing the project.
func finishSuggestionOrder(t *testing.T, r *reportFixture) {
	t.Helper()
	fixtureExec(t, r.owner, `INSERT INTO portal_order_ends(order_id,last_month,source)
 SELECT id,date_trunc('month',now() AT TIME ZONE 'Europe/Copenhagen')::date,'stripe' FROM portal_orders;
 INSERT INTO portal_order_completions(order_id,operator_issuer,operator_subject)
 SELECT id,'fixture','operator' FROM portal_orders ON CONFLICT DO NOTHING`)
}

func checkSuggestionArchive(t *testing.T, r *reportFixture, project, want string) {
	t.Helper()
	op := r.operator
	var got string
	err := r.pool.QueryRow(t.Context(), `SELECT public.portal_archive_project($1,$2,$3,$4,$5)`,
		project, op.issuer, op.subject, op.membershipIncarnation, want == "reopened").Scan(&got)
	if err != nil || got != want {
		t.Fatalf("archive returned %q, want %q: %v", got, want, err)
	}
}

func TestSuggestionRetentionArchive(t *testing.T) {
	r, p := newSuggestion(t)
	suggestionChoice(t, r, p, 0, "enable", "")
	finishSuggestionOrder(t, r)
	pending := func(state string) int64 {
		t.Helper()
		panel := suggestionState(t, r, p)
		if !panel.Enabled || len(panel.Items) != 1 || panel.Items[0].State != state {
			t.Fatalf("missing pending suggestion %q", state)
		}
		checkSuggestionArchive(t, r, proposalRequestID, "work")
		return panel.Event
	}
	r.idle(t, "awaiting review")
	pending("build")
	build := buildSuggestion(t, r)
	if err := r.svc.releaseWork(t.Context(), r.worker, offerSuggestion(t, r, build, "menu"), admitted); err != nil {
		t.Fatal(err)
	}
	suggestionChoice(t, r, p, pending("ready"), "accept", "")
	pending("accepted")
	publishSuggestion(t, r, claimSuggestion(t, r, "publish"))
	before := suggestionState(t, r, p)
	if len(before.Items) != 1 || before.Items[0].State != "live" {
		t.Fatal("missing publication")
	}
	// Even a valid workspace cannot use an unordered request as the parent.
	_, err := r.pool.Exec(t.Context(), `INSERT INTO portal_suggestion_events(project,client_id,state,member)
 VALUES($1,$2,'enable',$3)`, build.Request, build.Client, p.membershipIncarnation)
	refused(t, "55000", "new permission without an order", err)
	checkSuggestionArchive(t, r, proposalRequestID, "closed")
	if panel := suggestionState(t, r, p); panel.Visible() || panel.Event != 0 {
		t.Fatal("closed project offered suggestions")
	}
	_, err = r.pool.Exec(t.Context(), `INSERT INTO portal_suggestion_events(project,client_id,state,member)
 VALUES($1,$2,'enable',$3)`, proposalRequestID, build.Client, p.membershipIncarnation)
	refused(t, "55000", "new permission on a closed project", err)
	var paid bool
	if err := r.pool.QueryRow(t.Context(), `SELECT public.portal_suggestion_paid($1,$2)`, proposalRequestID, build.Client).Scan(&paid); err != nil || paid {
		t.Fatal("closed project could fund another suggestion", err)
	}
	now := time.Now()
	assertPaceFunding(t, r.browserFixture, build.Request, build.Client, now, "slow", monthPeriod(currentMonth(now)))
	deletionState(t, deletionActor(t, r.owner), r.pool, "records")
	checkSuggestionArchive(t, r, proposalRequestID, "reopened")
	panel := suggestionState(t, r, p)
	if !panel.Paid || panel.Enabled || panel.Event <= before.Event || len(panel.Items) != 1 || panel.Items[0].State != "live" {
		t.Fatal("reopening lost service or history, or restored permission")
	}
	r.idle(t, "no new permission")
	if suggestionState(t, r, p).Event != panel.Event {
		t.Fatal("reopening queued work")
	}
	suggestionChoice(t, r, p, panel.Event, "enable", "")
}

func TestSuggestionRetentionTerminal(t *testing.T) {
	for _, action := range []string{"refuse", "withdraw", "change"} {
		t.Run(action, func(t *testing.T) {
			r, p := newSuggestion(t)
			event := readySuggestion(t, r, p)
			finishSuggestionOrder(t, r)
			switch action {
			case "refuse":
				suggestionChoice(t, r, p, event, "refuse", "")
			case "withdraw":
				ageSuggestionPreview(t, r, 721)
				trial(t, r.owner, func(tx pgx.Tx) {
					fixtureExec(t, tx, `INSERT INTO portal_project_archives(request_id,client_id,operator_issuer,operator_subject)
 SELECT id,client_id,'fixture','operator' FROM portal_requests WHERE id=$1`, proposalRequestID)
					if err := withdrawProjectSuggestion(t.Context(), tx, proposalRequestID); err != nil {
						t.Fatal("closed project blocked the expiry sweep", err)
					}
				})
				r.idle(t, "expired preview")
			case "change":
				suggestionChoice(t, r, p, event, "change", "Please use the shorter menu.")
				checkSuggestionArchive(t, r, proposalRequestID, "work")
				fixtureExec(t, r.owner, `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject)
 SELECT id,client_id,'fixture','operator' FROM portal_requests q WHERE q.project_order_id=$1
 AND NOT EXISTS (SELECT 1 FROM portal_suggestion_events e WHERE e.feature=q.id)`, r.order)
			}
			checkSuggestionArchive(t, r, proposalRequestID, "closed")
		})
	}
}

// A discovery selected before the operator closes the project must check
// the choice again once it acquires the same request lock.
func TestSuggestionRetentionArchiveRace(t *testing.T) {
	r, p := newSuggestion(t)
	suggestionChoice(t, r, p, 0, "enable", "")
	finishSuggestionOrder(t, r)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var project, client string
	if err := r.pool.QueryRow(ctx, nextSuggestion).Scan(&project, &client); err != nil {
		t.Fatal(err)
	}
	tx := beginFixtureTransaction(ctx, t, r.pool)
	op := r.operator
	var result string
	if err := tx.QueryRow(ctx, `SELECT public.portal_archive_project($1,$2,$3,$4,false)`, project, op.issuer, op.subject, op.membershipIncarnation).Scan(&result); err != nil || result != "closed" {
		t.Fatal("project did not close", result, err)
	}
	done := make(chan error, 1)
	go func() {
		done <- pgx.BeginFunc(ctx, r.pool, func(other pgx.Tx) error {
			created, err := startSuggestion(ctx, other, project, client)
			if created {
				return ErrDenied
			}
			return err
		})
	}()
	waitForFixtureProposalWrite(ctx, t, r.owner, project)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal("stale discovery did not stand down", err)
	}
}

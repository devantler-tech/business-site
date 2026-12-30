package identity

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestWorkLeaseStorageSuggestionMonthIsSharedByWorkspace(t *testing.T) {
	r, p := newSuggestion(t)
	suggestionChoice(t, r, p, 0, "enable", "")
	r.idle(t, "prepare a suggestion")
	ctx := t.Context()
	var current string
	if err := r.owner.QueryRow(ctx, "SELECT feature FROM portal_suggestion_events WHERE state='build'").Scan(&current); err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(copenhagen)
	start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, copenhagen)
	at := start.AddDate(0, 1, 0).Add(-time.Microsecond)
	previous := r.feature(t, r.order, start)
	request := r.feature(t, r.order, start)
	trial(t, r.owner, func(tx pgx.Tx) {
		fixtureExec(t, tx, `INSERT INTO portal_suggestion_events(project,client_id,feature,state)
 VALUES($1,'private-client-key',$2,'refused')`, proposalRequestID, previous)
		fixtureExec(t, tx, `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject)
 VALUES($1,'private-client-key',$2,$3)`, request, r.operator.issuer, r.operator.subject)
		fixtureExec(t, tx, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief)
 VALUES($1,'another-workspace',$1,'website','Visitor guide','List the opening hours.')`, otherFixtureRequest)
		fixtureExec(t, tx, withoutSelection+`, DISABLE TRIGGER portal_assign_work_lease_fence, DISABLE TRIGGER portal_admit_active_work_lease`)
		window := func(fence int, item string, began, expires time.Time, released *time.Time) {
			t.Helper()
			fixtureExec(t, tx, `INSERT INTO portal_work_leases
 (fence,turn,class,request_id,client_id,order_id,addon_id,charge_period,queue_revision,actor_key,submission_key,acquired_at,expires_at,released_at)
 SELECT $1,$1,'pace',id,client_id,$3,'pace-slow',$4,0,repeat('b',64),$5,$6,$7,$8 FROM portal_requests WHERE id=$2`,
				fence, item, r.order, monthPeriod(began), secret(), began, expires, released)
		}
		left := func(want time.Duration) {
			t.Helper()
			var end *time.Time
			if err := tx.QueryRow(ctx, "SELECT public.portal_suggestion_window($1,$2)", current, at).Scan(&end); err != nil {
				t.Fatal(err)
			}
			if want == 0 && end != nil || want > 0 && (end == nil || end.Sub(at) != want) {
				t.Fatalf("at %v expected %v remaining, got end %v", at, want, end)
			}
		}
		// Count only this month's part of the old idea. A second window
		// closed early. The current window has fifteen minutes left to run.
		window(1, previous, start.Add(-15*time.Minute), start.Add(15*time.Minute), nil)
		released := start.Add(45 * time.Minute)
		window(2, previous, start.Add(30*time.Minute), start.Add(time.Hour), &released)
		window(3, otherFixtureRequest, start.Add(time.Hour), start.Add(2*time.Hour), nil)
		window(4, current, at.Add(-15*time.Minute), at.Add(15*time.Minute), nil)
		left(75 * time.Minute)
		// Slow has four hours in total. Completed customer requests still
		// consume time, including the final minute of the monthly share.
		window(5, request, start.Add(2*time.Hour), start.Add(5*time.Hour), nil)
		left(15 * time.Minute)
		window(6, request, start.Add(5*time.Hour), start.Add(315*time.Minute), nil)
		left(0)
	})
}

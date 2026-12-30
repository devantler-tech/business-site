package identity

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// A fictional month uses Slow at 400 DKK net. Discovery has a two
// hour ceiling and must also fit inside the four hour total.
func TestWorkFundingSuggestionUsesOnlyRemainingHalf(t *testing.T) {
	r, p := newSuggestion(t)
	suggestionChoice(t, r, p, 0, "enable", "")
	r.idle(t, "initial discovery")
	ctx := t.Context()
	var feature string
	if err := r.owner.QueryRow(ctx, `SELECT feature FROM portal_suggestion_events WHERE state='build'`).Scan(&feature); err != nil {
		t.Fatal(err)
	}
	// Read the budget at the last instant of this billing month. Keep even
	// the longest synthetic history inside one Copenhagen month.
	now := time.Now().In(copenhagen)
	at := time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, copenhagen).Add(-time.Microsecond)
	for _, tc := range []struct {
		name                 string
		own, discovery, left int
	}{
		{"empty", 0, 0, 7200}, {"one second to half", 0, 7199, 1}, {"used half", 0, 7200, 0},
		{"one second left", 13500, 899, 1}, {"customer used it all", 14400, 0, 0}, {"share exceeded", 15000, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			trial(t, r.owner, func(tx pgx.Tx) {
				fixtureExec(t, tx, withoutSelection+`, DISABLE TRIGGER portal_assign_work_lease_fence, DISABLE TRIGGER portal_admit_active_work_lease`)
				earlier := at.Add(-time.Duration(tc.own+tc.discovery) * time.Second)
				for i, seconds := range []int{tc.own, tc.discovery} {
					if seconds == 0 {
						continue
					}
					request := proposalRequestID
					if i == 1 {
						request = feature
					}
					end := earlier.Add(time.Duration(seconds) * time.Second)
					fixtureExec(t, tx, `INSERT INTO portal_work_leases
 (fence,turn,class,request_id,client_id,order_id,addon_id,charge_period,queue_revision,actor_key,submission_key,acquired_at,expires_at)
 VALUES($1,$1,'pace',$2,'private-client-key',$3,'pace-slow',$4,0,repeat('b',64),$5,$6,$7)`,
						i+1, request, r.order, monthPeriod(now), secret(), earlier, end)
					earlier = end
				}
				var end *time.Time
				if err := tx.QueryRow(ctx, `SELECT public.portal_suggestion_window($1,$2)`, feature, at).Scan(&end); err != nil {
					t.Fatal(err)
				}
				if tc.left == 0 && end != nil || tc.left > 0 && (end == nil || end.Sub(at) != time.Duration(tc.left)*time.Second) {
					t.Fatalf("expected %d seconds at %v, got %v", tc.left, at, end)
				}
			})
		})
	}
}

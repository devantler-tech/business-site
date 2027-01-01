package identity

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestOperatorRequestWaitTimingMigration(t *testing.T) {
	runtime, owner := fixtureDB(t), migrationDB(t)
	ctx := t.Context()
	rewindSuggestionsFixture(t, owner)
	rewindOperatorRequestWaitTiming(t, owner)
	const workspace = "fictional-wait-workspace"
	const issuer, operator, customer = "https://fictional.example.invalid", "wait-operator", "wait-customer"
	month := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	placed := month.Add(-time.Hour)
	order, request := seedOrderForWaitTiming(t, owner, workspace, placed)
	otherOrder, otherRequest := seedOrderForWaitTiming(t, owner, workspace, placed.Add(time.Minute))
	seedWaitTimingMembers(t, owner, issuer, operator, customer, workspace)
	current := waitTimingMembershipIncarnation(t, owner, issuer, operator)
	insertEvent := func(project, kind, reason string, at time.Time) {
		t.Helper()
		fixtureExec(t, owner, `INSERT INTO portal_work_events
 (request_id,client_id,submission_key,kind,reason,operator_issuer,operator_subject,recorded_at)
 VALUES($1,$2,$3,$4,nullif($5,''),$6,$7,$8)`, project, workspace, secret(), kind, reason, issuer, operator, at)
	}
	firstEnd := month.Add(29 * time.Second)
	secondStart := month.Add(time.Hour)
	insertEvent(request, "held", "operator", placed.Add(-time.Hour))
	insertEvent(request, "resumed", "", placed.Add(-time.Minute))
	insertEvent(request, "held", "operator", placed)
	insertEvent(request, "held", "operator", placed.Add(time.Minute))
	insertEvent(request, "resumed", "", firstEnd)
	insertEvent(request, "held", "operator", secondStart)
	insertEvent(request, "held", "technology", secondStart.Add(31*time.Second))
	insertEvent(request, "resumed", "", secondStart.Add(time.Minute))
	insertEvent(request, "held", "operator", secondStart.Add(2*time.Minute))
	insertEvent(request, "finished", "", time.Now().Add(time.Hour))
	insertEvent(otherRequest, "held", "operator", secondStart)

	const monthlySQL = `SELECT completed,typical_minutes FROM public.portal_operator_wait_timing($1,$2,$3,$4,$5,$6::uuid)`
	checkMonthly := func(end time.Time, count, typical int64) {
		t.Helper()
		var gotCount, gotTypical int64
		err := runtime.QueryRow(ctx, monthlySQL, workspace, month, end, issuer, operator, current).Scan(&gotCount, &gotTypical)
		if err != nil || gotCount != count || gotTypical != typical {
			t.Fatalf("monthly report returned %d samples at %d minutes, want %d at %d: %v", gotCount, gotTypical, count, typical, err)
		}
		var boundaryCount int64
		err = runtime.QueryRow(ctx, `SELECT count(*) FROM public.portal_operator_wait_timing($1,$2,$3,$4,$5,$6::uuid)`,
			workspace, month, firstEnd, issuer, operator, current).Scan(&boundaryCount)
		if err != nil || boundaryCount != 0 {
			t.Fatalf("an interval ending at the cutoff contributed %d samples: %v", boundaryCount, err)
		}
	}
	checkMonthly(month.AddDate(0, 1, 0), 2, 30)
	applyFixtureMigrationsWithRuntimeGrants(t, owner, runtime, 166)
	checkMonthly(month.AddDate(0, 1, 0), 2, 30)

	const totalSQL = `SELECT public.portal_operator_request_wait_minutes($1,$2,$3,$4,$5,$6::uuid)`
	checkTotal := func(t *testing.T, order, request, workspace, issuer, subject, incarnation string, want *int64) {
		t.Helper()
		var got *int64
		err := runtime.QueryRow(t.Context(), totalSQL, order, request, workspace, issuer, subject, incarnation).Scan(&got)
		if err != nil || (got == nil) != (want == nil) || (got != nil && *got != *want) {
			t.Fatal("unexpected operator wait total", got, "want", want, err)
		}
	}
	// The completed intervals are 60m29s and 31s. Their exact sum floors to 61 minutes.
	want := int64(61)
	checkTotal(t, order, request, workspace, issuer, operator, current, &want)
	checkTotal(t, otherOrder, otherRequest, workspace, issuer, operator, current, nil)
	insertEvent(otherRequest, "ready", "", secondStart.Add(5*time.Minute))
	otherWant := int64(5)
	checkTotal(t, otherOrder, otherRequest, workspace, issuer, operator, current, &otherWant)
	checkMonthly(time.Now().Add(2*time.Hour), 3, 5)

	for _, test := range []struct {
		name, order, request, workspace, issuer, subject, incarnation string
	}{
		{"order from another request", otherOrder, request, workspace, issuer, operator, current},
		{"request from another order", order, otherRequest, workspace, issuer, operator, current},
		{"wrong workspace", order, request, "other-fictional-workspace", issuer, operator, current},
		{"wrong issuer", order, request, workspace, "https://other.example.invalid", operator, current},
		{"customer", order, request, workspace, issuer, customer, waitTimingMembershipIncarnation(t, owner, issuer, customer)},
	} {
		t.Run(test.name, func(t *testing.T) {
			checkTotal(t, test.order, test.request, test.workspace, test.issuer, test.subject, test.incarnation, nil)
		})
	}
	const change = `UPDATE portal_memberships SET revoked=$1 WHERE issuer=$2 AND subject=$3`
	fixtureExec(t, owner, change, true, issuer, operator)
	checkTotal(t, order, request, workspace, issuer, operator, waitTimingMembershipIncarnation(t, owner, issuer, operator), nil)
	fixtureExec(t, owner, change, false, issuer, operator)
	checkTotal(t, order, request, workspace, issuer, operator, current, nil)
	checkTotal(t, order, request, workspace, issuer, operator, waitTimingMembershipIncarnation(t, owner, issuer, operator), &want)

	_, err := runtime.Exec(ctx, `SELECT * FROM public.portal_completed_operator_waits($1,$2,$3,$4)`, request, workspace, placed, month)
	refused(t, "42501", "direct wait interval reader", err)
	_, err = runtime.Exec(ctx, `SELECT recorded_at FROM portal_work_events LIMIT 0`)
	refused(t, "42501", "direct event reader", err)
	fixtureExec(t, owner, "REVOKE EXECUTE ON FUNCTION "+operatorRequestWaitMinutesFunction+" FROM portal_runtime; GRANT EXECUTE ON FUNCTION "+completedOperatorWaitsFunction+" TO portal_runtime")
	if err := MigrateWithRuntimeRole(ctx, owner, "portal_runtime"); err != nil {
		t.Fatal("repair wait reader grants", err)
	}
	if err := CheckRuntimeRole(ctx, runtime); err != nil {
		t.Fatal("verify repaired runtime grants", err)
	}
	checkTotal(t, order, request, workspace, issuer, operator, waitTimingMembershipIncarnation(t, owner, issuer, operator), &want)
}

func seedWaitTimingMembers(t *testing.T, owner *pgxpool.Pool, issuer, operator, customer, workspace string) {
	t.Helper()
	fixtureExec(t, owner, `INSERT INTO portal_memberships(issuer,subject,client_id,role)
 VALUES($1,$2,'devantler-tech','operator'),($1,$3,$4,'client')`, issuer, operator, customer, workspace)
}

func waitTimingMembershipIncarnation(t *testing.T, owner *pgxpool.Pool, issuer, subject string) string {
	t.Helper()
	var incarnation string
	if err := owner.QueryRow(t.Context(), `SELECT incarnation::text FROM portal_memberships WHERE issuer=$1 AND subject=$2`, issuer, subject).Scan(&incarnation); err != nil {
		t.Fatal(err)
	}
	return incarnation
}

func seedOrderForWaitTiming(t *testing.T, owner *pgxpool.Pool, workspace string, placed time.Time) (order, request string) {
	t.Helper()
	shared := placed.Add(-time.Hour)
	seedSharedOffer(t, owner, workspace, shared, time.Hour)
	order = secret()
	const insert = `WITH accepted AS (
 INSERT INTO portal_proposal_acceptances(id,request_id,client_id,client_issuer,client_subject,context_key,proposal_version,visibility_event,content_hash,recorded_at)
 SELECT $1,request_id,client_id,'fixture','customer',$2,proposal_version,event,repeat('a',64),recorded_at
 FROM portal_proposal_visibility WHERE client_id=$3 AND recorded_at=$4
 RETURNING id,request_id,client_id,client_issuer,client_subject
)
INSERT INTO portal_orders(id,request_id,client_id,acceptance_id,client_issuer,client_subject,collection,one_time_minor,monthly_minor,monthly_from,placed_at)
SELECT $5,request_id,client_id,id,client_issuer,client_subject,'invoice',10000,0,'2026-04-01',$6 FROM accepted
RETURNING request_id`
	if err := owner.QueryRow(t.Context(), insert, secret(), secret(), workspace, shared, order, placed).Scan(&request); err != nil {
		t.Fatal("seed order for wait timing", err)
	}
	return order, request
}

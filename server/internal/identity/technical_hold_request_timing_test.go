package identity

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

func rewindTechnicalHoldRequestTiming(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	fixtureExec(t, owner, "DROP FUNCTION "+technicalHoldRequestMinutesFunction)
	fixtureExec(t, owner, "DELETE FROM portal_schema_version WHERE version=182 AND checksum=$1", migrationChecksum(technicalHoldRequestTimingMigration()))
}

func TestTechnicalHoldRequestTimingMigration(t *testing.T) {
	runtime, owner := fixtureDB(t), migrationDB(t)
	ctx := t.Context()
	rewindTechnicalHoldRequestTiming(t, owner)

	const workspace, otherWorkspace = "fictional-hold-workspace", "other-fictional-hold-workspace"
	const issuer, operator, customer = "https://fictional.example.invalid", "hold-operator", "hold-customer"
	placed := time.Date(2026, 4, 1, 0, 0, 0, 0, time.UTC)
	order, request := seedOrderForWaitTiming(t, owner, workspace, placed)
	siblingOrder, siblingRequest := seedOrderForWaitTiming(t, owner, workspace, placed.Add(time.Minute))
	otherOrder, otherRequest := seedOrderForWaitTiming(t, owner, otherWorkspace, placed)
	fixtureExec(t, owner, `INSERT INTO portal_memberships(issuer,subject,client_id,role)
 VALUES($1,$2,'devantler-tech','operator'),($1,$3,$4,'client')`, issuer, operator, customer, workspace)
	incarnation := func(subject string) string {
		t.Helper()
		var value string
		if err := owner.QueryRow(ctx, `SELECT incarnation::text FROM portal_memberships
 WHERE issuer=$1 AND subject=$2`, issuer, subject).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	operatorIncarnation, customerIncarnation := incarnation(operator), incarnation(customer)
	type holdEvent struct {
		kind, reason string
		offset       time.Duration
	}
	insertEvents := func(request, workspace string, events ...holdEvent) {
		t.Helper()
		for _, event := range events {
			fixtureExec(t, owner, `INSERT INTO portal_work_events
 (request_id,client_id,submission_key,kind,reason,operator_issuer,operator_subject,recorded_at)
 VALUES($1,$2,$3,$4,nullif($5,''),$6,$7,$8)`,
				request, workspace, secret(), event.kind, event.reason, issuer, operator, placed.Add(event.offset))
		}
	}
	// Only the two technical intervals after ordering, 60m29s and 31s, count.
	// Repeating a reason keeps its start. Switching to a legal hold ends it.
	insertEvents(request, workspace,
		holdEvent{"held", "technology", -10 * time.Minute},
		holdEvent{"resumed", "", -time.Minute},
		holdEvent{"held", "technology", 0},
		holdEvent{"held", "technology", 20 * time.Minute},
		holdEvent{"resumed", "", time.Hour + 29*time.Second},
		holdEvent{"held", "operator", 65 * time.Minute},
		holdEvent{"resumed", "", 80 * time.Minute},
		holdEvent{"held", "technology", 90 * time.Minute},
		holdEvent{"held", "legal", 90*time.Minute + 31*time.Second},
		holdEvent{"resumed", "", 100 * time.Minute},
		holdEvent{"held", "technology", 2 * time.Hour})
	insertEvents(siblingRequest, workspace,
		holdEvent{"held", "legal", 5 * time.Minute},
		holdEvent{"resumed", "", 11 * time.Minute},
		holdEvent{"held", "technology", 25 * time.Minute})
	insertEvents(otherRequest, otherWorkspace,
		holdEvent{"held", "technology", 8 * time.Minute},
		holdEvent{"ready", "", 12 * time.Minute})

	applyFixtureMigrationsWithRuntimeGrants(t, owner, runtime, 181)
	if err := CheckRuntimeRole(ctx, runtime); err != nil {
		t.Fatal("verify technical hold runtime grants", err)
	}
	const totalSQL = `SELECT public.portal_technical_hold_request_minutes($1,$2,$3,$4,$5,$6::uuid)`
	checkTotal := func(t *testing.T, order, request, workspace, issuer, subject, incarnation string, want pgtype.Int8) {
		t.Helper()
		var got pgtype.Int8
		if err := runtime.QueryRow(t.Context(), totalSQL, order, request, workspace, issuer, subject, incarnation).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("technical hold minutes = %+v, want %+v", got, want)
		}
	}
	noTotal := pgtype.Int8{}
	completed := pgtype.Int8{Int64: 61, Valid: true}
	for _, test := range []struct {
		name, order, request, workspace, issuer, subject, incarnation string
		want                                                          pgtype.Int8
	}{
		{"completed holds", order, request, workspace, issuer, operator, operatorIncarnation, completed},
		{"only legal or unfinished holds", siblingOrder, siblingRequest, workspace, issuer, operator, operatorIncarnation, noTotal},
		{"other workspace's order", otherOrder, otherRequest, otherWorkspace, issuer, operator, operatorIncarnation, pgtype.Int8{Int64: 4, Valid: true}},
		{"sibling order with requested project", siblingOrder, request, workspace, issuer, operator, operatorIncarnation, noTotal},
		{"order with another request", order, siblingRequest, workspace, issuer, operator, operatorIncarnation, noTotal},
		{"order with wrong workspace", order, request, otherWorkspace, issuer, operator, operatorIncarnation, noTotal},
		{"foreign order with original workspace", otherOrder, otherRequest, workspace, issuer, operator, operatorIncarnation, noTotal},
		{"wrong issuer", order, request, workspace, "https://other.example.invalid", operator, operatorIncarnation, noTotal},
		{"wrong subject", order, request, workspace, issuer, "other-operator", operatorIncarnation, noTotal},
		{"wrong incarnation", order, request, workspace, issuer, operator, customerIncarnation, noTotal},
		{"customer", order, request, workspace, issuer, customer, customerIncarnation, noTotal},
	} {
		t.Run(test.name, func(t *testing.T) {
			checkTotal(t, test.order, test.request, test.workspace, test.issuer, test.subject, test.incarnation, test.want)
		})
	}
	insertEvents(siblingRequest, workspace, holdEvent{"resumed", "", 32 * time.Minute})
	checkTotal(t, siblingOrder, siblingRequest, workspace, issuer, operator, operatorIncarnation, pgtype.Int8{Int64: 7, Valid: true})
	checkTotal(t, order, request, workspace, issuer, operator, operatorIncarnation, completed)

	const changeMembership = `UPDATE portal_memberships SET revoked=$1 WHERE issuer=$2 AND subject=$3`
	fixtureExec(t, owner, changeMembership, true, issuer, operator)
	checkTotal(t, order, request, workspace, issuer, operator, incarnation(operator), noTotal)
	fixtureExec(t, owner, changeMembership, false, issuer, operator)
	checkTotal(t, order, request, workspace, issuer, operator, operatorIncarnation, noTotal)
	checkTotal(t, order, request, workspace, issuer, operator, incarnation(operator), completed)

	_, err := runtime.Exec(ctx, `SELECT * FROM public.portal_completed_work_holds($1,$2,$3,$4,'technology')`,
		request, workspace, placed, placed.Add(time.Hour))
	refused(t, "42501", "direct hold interval reader", err)
}

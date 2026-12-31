package identity

import (
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestSuggestionEligibilityApplicationNeedsCurrentAuthority(t *testing.T) {
	r, p, a := fileChoiceFixture(t)
	state := registerChoices(t, r, a)
	fixtureExec(t, r.owner, `UPDATE portal_orders SET monthly_from=date_trunc('month',now())::date,placed_at=now()-interval '2 months' WHERE id=$1`, state.Order)
	confirmSharedProject(t, r.queueFixture)
	if !readChoices(t, r, p, state.Request).Paid {
		t.Fatal("missing initial allowance")
	}
	// The operator reads ordinary Pace funding with the restricted web login.
	var private, funded bool
	err := r.pool.QueryRow(t.Context(), `SELECT has_function_privilege(current_user,$1,'EXECUTE'),
 EXISTS (SELECT 1 FROM public.portal_pace_funding($2,'devantler-tech',statement_timestamp()))`,
		applicationBudget, state.Request).Scan(&private, &funded)
	if err != nil || private || funded {
		t.Fatal("ordinary funding must stay readable without company budget access", err)
	}
	for name, change := range map[string]string{
		"operator":   `UPDATE portal_memberships SET revoked=true WHERE incarnation=(SELECT source_operator FROM portal_suggestion_events WHERE source_operator IS NOT NULL)`,
		"member":     `UPDATE portal_memberships SET revoked=true WHERE incarnation=(SELECT member FROM portal_suggestion_events WHERE source_operator IS NOT NULL)`,
		"repository": `UPDATE portal_work_targets SET repository='devantler-tech/another-guide'`,
		"customer": `WITH other AS (
 INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief)
 VALUES(repeat('Y',26),'fictional-workspace',repeat('Z',26),'website','Other guide','A visitor guide') RETURNING id,client_id)
 INSERT INTO portal_work_targets(request_id,client_id,repository,operator_issuer,operator_subject)
 SELECT id,client_id,'devantler-tech/fictional-atlas','i','s' FROM other`,
	} {
		t.Run(name, func(t *testing.T) {
			trial(t, r.owner, func(tx pgx.Tx) {
				fixtureExec(t, tx, change)
				var funded bool
				if err := tx.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM public.portal_application_budget($1,statement_timestamp()))`, state.Request).Scan(&funded); err != nil || funded {
					t.Fatal("stale company allowance", err)
				}
			})
		})
	}
}

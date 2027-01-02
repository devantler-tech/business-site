package identity

// cspell:words teknisk

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestOperatorMonthlyDeliveryTimingUsesCompletedWorkspaceMilestones(t *testing.T) {
	b := monthlyDeliveryFixture(t)
	path := customerWorkspacePath + "?workspace=private-client-key&view=pace-usage"
	detail := mustPage(t, b, path+"&month=2026-03&lang=en")
	section, ok := monthlyDeliverySection(detail)
	if !ok {
		t.Fatal("the selected month's Pace view has no delivery timing report")
	}
	if !strings.Contains(detail, "lang=da&amp;workspace=private-client-key&amp;view=pace-usage&amp;month=2026-03") {
		t.Fatal("the language switch lost the selected workspace or month")
	}
	for _, row := range []string{
		"<th scope=\"row\">Request to first shared offer</th> <td>4 h 00 min</td> <td>2</td>",
		"<th scope=\"row\">Shared offer to order</th> <td>4 h 00 min</td> <td>1</td>",
		"<th scope=\"row\">Order to work start</th> <td>2 h 00 min</td> <td>1</td>",
		"<th scope=\"row\">Work start to ready for review</th> <td>3 h 00 min</td> <td>1</td>",
		"<th scope=\"row\">Ready for review to verified handoff</th> <td>1 h 00 min</td> <td>1</td>",
		"<th scope=\"row\">Wait for customer input</th> <td>1 h 00 min</td> <td>2</td>",
	} {
		if !strings.Contains(section, row) {
			t.Errorf("monthly report is missing %q", row)
		}
	}
	danish, _ := monthlyDeliverySection(mustPage(t, b, path+"&month=2026-03&lang=da"))
	if !strings.Contains(danish, "Fra opstart til klar til gennemgang") ||
		!strings.Contains(danish, "<td>3 t 00 min</td>") ||
		!strings.Contains(danish, "<th scope=\"row\">Ventetid på svar fra kunden</th> <td>1 t 00 min</td> <td>2</td>") {
		t.Fatal("the Danish view is missing the localized work timing")
	}
	other, _ := monthlyDeliverySection(mustPage(t, b, customerWorkspacePath+"?workspace=other-workspace&view=pace-usage&month=2026-03&lang=en"))
	if !strings.Contains(other, "<td>20 h 00 min</td> <td>1</td>") || strings.Contains(other, "<td>4 h 00 min</td>") ||
		strings.Contains(other, "Wait for customer input") {
		t.Fatal("the report did not isolate the selected workspace's delivery timings")
	}
	empty, _ := monthlyDeliverySection(mustPage(t, b, path+"&month=2026-04&lang=en"))
	if !strings.Contains(empty, "No measured stages ended this month.") || strings.Contains(empty, "<td>4 h 00 min</td>") {
		t.Fatal("a month without completion showed the previous month's times")
	}

	requestPath := "/portal/operator/requests/" + proposalRequestID
	for _, localized := range []struct{ lang, label, total string }{
		{"en", "Total recorded wait for customer input", "2 h 00 min"},
		{"da", "Samlet ventetid på svar fra kunden", "2 t 00 min"},
	} {
		page := strings.Join(strings.Fields(mustPage(t, b, requestPath+"?lang="+localized.lang)), " ")
		if !strings.Contains(page, `id="customer-input-wait"> <dt>`+localized.label+`</dt> <dd>`+localized.total+`</dd>`) {
			t.Fatalf("the %s request view did not total the two completed waits", localized.lang)
		}
	}

	// Pausing project progress stops those reads without affecting sharing
	// already authorized by the separate quote capability.
	billingFlags(t, b, true)
	limited, _ := monthlyDeliverySection(mustPage(t, b, path+"&month=2026-03&lang=en"))
	if !strings.Contains(limited, "Shared offer to order") || strings.Contains(limited, "Work start to ready for review") ||
		strings.Contains(limited, "Wait for customer input") {
		t.Fatal("pausing progress did not close the corresponding timing stages")
	}
	b.signOut()
	b.as("consent-client")
	b.finish(b.start())
	if status, html, _ := b.request(http.MethodGet, path+"&month=2026-03", nil, ""); status != http.StatusForbidden ||
		strings.Contains(html, `id="monthly-delivery-timing"`) {
		t.Fatalf("the customer could read the operator report: %d", status)
	}
}

func TestOperatorDeliveryTimingEndsCustomerWaitAtTheAnswer(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	setFixtureHandoffProgress(t, b, true)
	owner := migrationDB(t)
	starts := copenhagenAt(t, "2025-12-30 12:00:00")
	statusChange := copenhagenAt(t, "2026-01-02 12:00:00")
	earlierStart := copenhagenAt(t, "2025-11-30 12:00:00")
	const workspace, otherWorkspace = "private-client-key", "other-workspace"
	_, request := seedOrderForWaitTiming(t, owner, workspace, starts.Add(-2*time.Hour))
	_, unanswered := seedOrderForWaitTiming(t, owner, workspace, earlierStart.Add(-time.Hour))
	_, other := seedOrderForWaitTiming(t, owner, otherWorkspace, starts.Add(-2*time.Hour))
	addProgress := func(request string, revision int, stage projectProgressStage, at time.Time) {
		t.Helper()
		fixtureExec(t, owner, `INSERT INTO portal_project_progress(request_id,client_id,revision,submission_key,stage,operator_issuer,operator_subject,recorded_at)
 SELECT id,client_id,$2,$3,$4,'fixture','operator',$5 FROM portal_requests WHERE id=$1`,
			request, revision, secret(), stage, at)
	}
	const insertAnswer = `INSERT INTO portal_project_progress_answers(request_id,client_id,revision,note_version,outcome,details,received_at)
 SELECT id,client_id,$2,0,'answer','Fictional answer',$3 FROM portal_requests WHERE id=$1`
	addProgress(request, 1, progressAwaitInput, starts)
	addProgress(unanswered, 1, progressAwaitInput, earlierStart)
	addProgress(unanswered, 2, progressInProgress, earlierStart.Add(15*time.Minute))
	addProgress(unanswered, 3, progressAwaitInput, starts)
	// This receipt belongs to the November wait, which had already ended. Its
	// timestamp falls in the December wait to exercise the revision binding.
	fixtureExec(t, owner, insertAnswer, unanswered, 1, starts.Add(30*time.Minute))
	// This separate workspace's answer lands in January in Copenhagen even
	// though it is still December in UTC.
	otherStarts := copenhagenAt(t, "2025-12-31 23:30:00")
	addProgress(other, 1, progressAwaitInput, otherStarts)
	fixtureExec(t, owner, insertAnswer, other, 1, otherStarts.Add(time.Hour))

	report := func(workspace, month, lang string) string {
		t.Helper()
		path := customerWorkspacePath + "?workspace=" + workspace + "&view=pace-usage&month=" + month + "&lang=" + lang
		section, ok := monthlyDeliverySection(mustPage(t, b, path))
		if !ok {
			t.Fatalf("the %s report has no monthly delivery section for %s", lang, month)
		}
		return section
	}
	detail := func(request, lang string) string {
		t.Helper()
		page := mustPage(t, b, "/portal/operator/requests/"+request+"?lang="+lang)
		return strings.Join(strings.Fields(page), " ")
	}
	checkRow := func(phase, page, label, want string) {
		t.Helper()
		if want == "" {
			if strings.Contains(page, label) {
				t.Errorf("%s unexpectedly included %q", phase, label)
			}
		} else if strings.Count(page, label) != 1 || !strings.Contains(page, want) {
			t.Errorf("%s should show one row %q", phase, want)
		}
	}
	checkTiming := func(phase string, answered bool) {
		t.Helper()
		for _, localized := range []struct{ lang, monthly, detail, duration string }{
			{"en", "Wait for customer input", "Total recorded wait for customer input", "1 h 00 min"},
			{"da", "Ventetid på svar fra kunden", "Samlet ventetid på svar fra kunden", "1 t 00 min"},
		} {
			stage := phase + " (" + localized.lang + ")"
			monthlyLabel := `<th scope="row">` + localized.monthly + `</th>`
			const detailID = `id="customer-input-wait"`
			var monthlyRow, detailRow string
			if answered {
				monthlyRow = monthlyLabel + ` <td>` + localized.duration + `</td> <td>1</td>`
				detailRow = detailID + `> <dt>` + localized.detail + `</dt> <dd>` + localized.duration + `</dd>`
			}
			checkRow(stage+" December report", report(workspace, "2025-12", localized.lang), monthlyLabel, monthlyRow)
			checkRow(stage+" January report", report(workspace, "2026-01", localized.lang), monthlyLabel, "")
			checkRow(stage+" selected request", detail(request, localized.lang), detailID, detailRow)
			earlierRow := detailID + `> <dt>` + localized.detail + `</dt> <dd>15 min</dd>`
			checkRow(stage+" request still waiting for its latest answer", detail(unanswered, localized.lang), detailID, earlierRow)
		}
	}

	checkTiming("before the answer", false)
	fixtureExec(t, owner, insertAnswer, request, 1, starts.Add(time.Hour))
	_, err := owner.Exec(t.Context(), insertAnswer, request, 1, starts.Add(2*time.Hour))
	refused(t, "23505", "a duplicate answer to the same revision", err)
	checkTiming("after the answer while the status still asks for input", true)
	addProgress(request, 2, progressInProgress, statusChange)
	checkTiming("after the January status change", true)

	const otherLabel = `<th scope="row">Wait for customer input</th>`
	checkRow("other workspace December report", report(otherWorkspace, "2025-12", "en"), otherLabel, "")
	checkRow("other workspace January report", report(otherWorkspace, "2026-01", "en"), otherLabel, otherLabel+` <td>1 h 00 min</td> <td>1</td>`)
}

func TestOperatorMonthlyDeliveryTimingUsesCompletedOperatorHolds(t *testing.T) {
	b := monthlyDeliveryFixture(t)
	owner := migrationDB(t)
	april := copenhagenAt(t, "2026-04-01 00:00:00")
	type holdEvent struct {
		kind, reason string
		offset       time.Duration
	}
	insertEvents := func(request string, events []holdEvent) {
		t.Helper()
		for _, event := range events {
			fixtureExec(t, owner, `INSERT INTO portal_work_events
 (request_id,client_id,submission_key,kind,reason,operator_issuer,operator_subject,recorded_at,note)
 SELECT id,client_id,$2,$3,nullif($4,''),'fixture','operator',$5,
        CASE WHEN $3='note' THEN 'Fixture note' END FROM portal_requests WHERE id=$1`,
				request, secret(), event.kind, event.reason, april.Add(event.offset))
		}
	}
	insertEvents(proposalRequestID, []holdEvent{
		{"held", "operator", -2 * time.Hour},
		{"held", "operator", -time.Hour},
		{"resumed", "", time.Hour},
		{"held", "technology", 2 * time.Hour},
		{"resumed", "", 3 * time.Hour},
		{"held", "operator", 4 * time.Hour},
		{"resumed", "", 5 * time.Hour},
		{"held", "operator", 6 * time.Hour},
	})
	_, technicalRequest := seedOrderForWaitTiming(t, owner, "private-client-key", april.Add(-6*time.Hour))
	// This hold ends in April in Copenhagen while it is still March UTC. The
	// repeated hold and note leave its start intact. The legal hold closes it.
	insertEvents(technicalRequest, []holdEvent{
		{"held", "technology", -2 * time.Hour},
		{"held", "technology", -time.Hour},
		{"note", "", -30 * time.Minute},
		{"held", "legal", 30*time.Minute + 30*time.Second},
		{"resumed", "", 90 * time.Minute},
		{"held", "technology", 4 * time.Hour},
		{"resumed", "", 10 * time.Hour},
		{"held", "technology", 12 * time.Hour},
	})

	const technicalLabel = "Wait on a technical hold"
	path := customerWorkspacePath + "?workspace=private-client-key&view=pace-usage"
	requestPath := "/portal/operator/requests/" + proposalRequestID
	for _, localized := range []struct {
		lang, monthlyLabel, detailLabel, median, total string
		technicalLabel, technicalMedian                string
	}{
		{"en", "Wait for operator action", "Total recorded wait for operator action", "2 h 00 min", "4 h 00 min", technicalLabel, "2 h 30 min"},
		{"da", "Ventetid hos os", "Samlet registreret ventetid hos os", "2 t 00 min", "4 t 00 min", "Ventetid ved teknisk stop", "2 t 30 min"},
	} {
		report, _ := monthlyDeliverySection(mustPage(t, b, path+"&month=2026-04&lang="+localized.lang))
		row := `<th scope="row">` + localized.monthlyLabel + "</th> <td>" + localized.median + "</td> <td>2</td>"
		if !strings.Contains(report, row) {
			t.Errorf("the %s April report does not show two completed operator waits", localized.lang)
		}
		// The completed technical holds lasted 60m, 150m30s and 360m.
		row = `<th scope="row">` + localized.technicalLabel + "</th> <td>" + localized.technicalMedian + "</td> <td>3</td>"
		if !strings.Contains(report, row) {
			t.Errorf("the %s April report does not show three completed technical holds with a 150-minute median", localized.lang)
		}
		detail := strings.Join(strings.Fields(mustPage(t, b, requestPath+"?lang="+localized.lang)), " ")
		row = `id="operator-action-wait"> <dt>` + localized.detailLabel + `</dt> <dd>` + localized.total + `</dd>`
		if !strings.Contains(detail, row) {
			t.Errorf("the %s request view did not total the two completed operator waits", localized.lang)
		}
	}
	march, _ := monthlyDeliverySection(mustPage(t, b, path+"&month=2026-03&lang=en"))
	if strings.Contains(march, "Wait for operator action") || strings.Contains(march, technicalLabel) {
		t.Fatal("the report assigned the wait to the month it started in")
	}
	otherPath := customerWorkspacePath + "?workspace=other-workspace&view=pace-usage&month=2026-04&lang=en"
	other, _ := monthlyDeliverySection(mustPage(t, b, otherPath))
	if strings.Contains(other, "Wait for operator action") || strings.Contains(other, technicalLabel) {
		t.Fatal("the report showed a hold from another workspace")
	}
	assertOperatorProjectTechnicalHold(t, b, requestPath)

	b.signOut()
	b.as("consent-client")
	b.finish(b.start())
	if status, html, _ := b.request(http.MethodGet, path+"&month=2026-04&lang=en", nil, ""); status != http.StatusForbidden ||
		strings.Contains(html, `id="monthly-delivery-timing"`) || strings.Contains(html, technicalLabel) {
		t.Fatalf("the customer could read the operator report: %d", status)
	}
	if status, html, _ := b.request(http.MethodGet, requestPath, nil, ""); status != http.StatusForbidden ||
		strings.Contains(html, `id="operator-action-wait"`) || strings.Contains(html, `id="technical-hold-wait"`) {
		t.Fatalf("the customer could read the operator request timing: %d", status)
	}
	if body := mustPage(t, b, "/portal/requests/"+proposalRequestID); strings.Contains(body, `id="operator-action-wait"`) || strings.Contains(body, `id="technical-hold-wait"`) {
		t.Fatal("the customer receipt included private work timing")
	}
	testDeliveryHoldTimingAuthority(t, b, owner, april)
}

func assertOperatorProjectTechnicalHold(t *testing.T, b *browserFixture, path string) {
	t.Helper()
	const rowID = `id="technical-hold-wait"`
	if page := mustPage(t, b, path+"?lang=en"); strings.Contains(page, rowID) {
		t.Fatal("project technical wait appeared without its release flag")
	}
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress", "portal-project-technical-holds"),
		[]any{true, true, true, true, true, true, true, true, true})
	for _, localized := range []struct{ lang, label, total string }{
		{"en", "Total recorded wait on technical holds", "1 h 00 min"},
		{"da", "Samlet registreret ventetid ved teknisk stop", "1 t 00 min"},
	} {
		page := strings.Join(strings.Fields(mustPage(t, b, path+"?lang="+localized.lang)), " ")
		row := rowID + "> <dt>" + localized.label + "</dt> <dd>" + localized.total + "</dd>"
		if !strings.Contains(page, row) {
			t.Errorf("the %s request view did not show only this order's completed technical wait", localized.lang)
		}
	}
}

func testDeliveryHoldTimingAuthority(t *testing.T, b *browserFixture, owner *pgxpool.Pool, april time.Time) {
	t.Helper()
	const query = `SELECT
 (SELECT count(*) FROM public.portal_operator_wait_timing('private-client-key',$1,$2,$3,$4,$5::uuid)),
 (SELECT count(*) FROM public.portal_technical_hold_timing('private-client-key',$1,$2,$3,$4,$5::uuid))`
	for _, role := range []string{"client", "operator"} {
		var issuer, subject, incarnation string
		err := owner.QueryRow(t.Context(), `SELECT issuer,subject,incarnation::text FROM portal_memberships
 WHERE role=$1 AND NOT revoked ORDER BY issuer,subject LIMIT 1`, role).Scan(&issuer, &subject, &incarnation)
		if err != nil {
			t.Fatal(err)
		}
		if role == "operator" {
			fixtureExec(t, owner, "UPDATE portal_memberships SET revoked=true WHERE incarnation=$1::uuid", incarnation)
		}

		var operatorRows, technicalRows int
		err = b.pool.QueryRow(t.Context(), query, april, april.AddDate(0, 1, 0), issuer, subject, incarnation).Scan(&operatorRows, &technicalRows)
		if err != nil || operatorRows != 0 || technicalRows != 0 {
			t.Fatalf("%s read %d operator wait rows and %d technical hold rows, want none: %v", role, operatorRows, technicalRows, err)
		}
	}
}

func monthlyDeliveryFixture(t *testing.T) *browserFixture {
	t.Helper()
	b := billingFixture(t)
	placeInvoiceOrder(t, b)
	owner := migrationDB(t)
	march := copenhagenAt(t, "2026-03-01 00:00:00")

	// March starts in February UTC. The original request started before the
	// period and its first share belongs to March in Copenhagen.
	fixtureExec(t, owner, `UPDATE portal_requests SET submitted_at=$2 WHERE id=$1`, proposalRequestID, march.Add(-3*time.Hour))
	fixtureExec(t, owner, `UPDATE portal_proposal_visibility SET recorded_at=$2 WHERE request_id=$1 AND action='share'`, proposalRequestID, march)
	fixtureExec(t, owner, `UPDATE portal_proposal_acceptances SET recorded_at=$2 WHERE request_id=$1`, proposalRequestID, march.Add(2*time.Hour))
	insertLegacyOfferDraft(t, owner, 1, "Newer fictional offer")
	fixtureExec(t, owner, `INSERT INTO portal_proposal_visibility(request_id,client_id,event,expected_event,proposal_version,expected_proposal,
 action,submission_key,operator_issuer,operator_subject,recorded_at)
 SELECT id,client_id,2,1,2,2,'share',$3,'fixture','operator',$2 FROM portal_requests WHERE id=$1`,
		proposalRequestID, march.Add(3*time.Hour), secret())
	fixtureExec(t, owner, `UPDATE portal_orders SET placed_at=$2 WHERE request_id=$1`, proposalRequestID, march.Add(4*time.Hour))
	fixtureExec(t, owner, `INSERT INTO portal_project_progress(request_id,client_id,revision,submission_key,stage,operator_issuer,operator_subject,recorded_at)
 SELECT id,client_id,1,$3,'in-progress','fixture','operator',$2 FROM portal_requests WHERE id=$1`, proposalRequestID, march.Add(6*time.Hour), secret())
	for i, entry := range []struct {
		stage projectProgressStage
		at    time.Duration
	}{
		{progressAwaitInput, 6*time.Hour + 30*time.Minute},
		{progressInProgress, 7 * time.Hour},
		{progressAwaitInput, 7*time.Hour + 15*time.Minute},
		{progressInProgress, 8*time.Hour + 45*time.Minute},
		{progressAwaitInput, 8*time.Hour + 50*time.Minute},
	} {
		fixtureExec(t, owner, `INSERT INTO portal_project_progress(request_id,client_id,revision,submission_key,stage,operator_issuer,operator_subject,recorded_at)
 SELECT id,client_id,$3,$4,$5,'fixture','operator',$2 FROM portal_requests WHERE id=$1`,
			proposalRequestID, march.Add(entry.at), i+2, secret(), entry.stage)
	}
	seedVerifiedDelivery(t, owner, proposalRequestID)
	fixtureExec(t, owner, `UPDATE portal_work_events SET recorded_at=$2 WHERE request_id=$1 AND kind='ready'`, proposalRequestID, march.Add(9*time.Hour))
	fixtureExec(t, owner, `UPDATE portal_project_handoffs SET verified_at=$2 WHERE request_id=$1`, proposalRequestID, march.Add(10*time.Hour))

	seedSharedOffer(t, owner, "private-client-key", march.Add(24*time.Hour), 5*time.Hour)
	seedSharedOffer(t, owner, "private-client-key", march.Add(-time.Second), 50*time.Hour)
	seedSharedOffer(t, owner, "other-workspace", march.Add(time.Hour), 20*time.Hour)
	fixtureExec(t, owner, `INSERT INTO portal_workspace_settings(workspace_id,display_name)
 VALUES('private-client-key','Fictional Bakery')`)

	b.signOut()
	configureOperatorBrowser(t, b)
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress"),
		[]any{true, true, true, true, true, true, true, true})
	return b
}

func monthlyDeliverySection(html string) (string, bool) {
	_, section, ok := strings.Cut(html, `aria-labelledby="monthly-delivery-timing"`)
	section, _, _ = strings.Cut(section, "</section>")
	return strings.Join(strings.Fields(section), " "), ok
}

func seedSharedOffer(t *testing.T, owner *pgxpool.Pool, workspace string, shared time.Time, duration time.Duration) {
	t.Helper()
	id := secret()
	fixtureExec(t, owner, `INSERT INTO portal_workspaces(id) VALUES($1) ON CONFLICT DO NOTHING`, workspace)
	fixtureExec(t, owner, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief,submitted_at)
 VALUES($1,$2,$1,'website','Fictional request','Fictional brief',$3)`, id, workspace, shared.Add(-duration))
	fixtureExec(t, owner, `INSERT INTO portal_proposals(request_id,client_id,version,expected_version,submission_key,operator_issuer,
 operator_subject,scope,deliverables,currency,one_time_minor,monthly_minor,one_time_terms,monthly_terms,prepared_at)
 VALUES($1,$2,1,0,$3,'fixture','operator','Fictional scope','Fictional work','DKK',10000,0,'One payment','None',$4)`,
		id, workspace, secret(), shared)
	fixtureExec(t, owner, `INSERT INTO portal_proposal_visibility(request_id,client_id,event,expected_event,proposal_version,expected_proposal,
 action,submission_key,operator_issuer,operator_subject,recorded_at)
 VALUES($1,$2,1,0,1,1,'share',$3,'fixture','operator',$4)`, id, workspace, secret(), shared)
}

func seedVerifiedDelivery(t *testing.T, owner *pgxpool.Pool, id string) {
	t.Helper()
	tag, err := owner.Exec(t.Context(), `WITH delivered AS (
 INSERT INTO portal_work_events(seq,request_id,client_id,submission_key,kind,operator_issuer,operator_subject)
 OVERRIDING SYSTEM VALUE
 SELECT e.seq,q.id,q.client_id,e.submission,e.kind,'fixture','operator'
 FROM portal_requests q CROSS JOIN (VALUES
   (1001,'AAAAAAAAAAAAAAAAAAAAAAAAAA','ready'), (1002,'BBBBBBBBBBBBBBBBBBBBBBBBBB','finished')
 ) e(seq,submission,kind)
 WHERE q.id=$1 RETURNING request_id,client_id,seq
)
INSERT INTO portal_project_handoffs(request_id,client_id,ready_event,finished_event,outcome,verified_at)
SELECT request_id,client_id,min(seq),max(seq),'complete','2026-01-05T13:15:00Z'::timestamptz
FROM delivered GROUP BY request_id,client_id`, id)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatal("could not seed a verified delivery", err)
	}
}

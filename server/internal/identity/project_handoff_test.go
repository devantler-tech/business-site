package identity

import (
	"context"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const handoffReference = "https://github.com/devantler-tech/fictional-project/pull/42"
const handoffNote = "private fictional readiness note"

func projectHandoffFixture(t *testing.T) *browserFixture {
	t.Helper()
	b := billingFixture(t)
	placeInvoiceOrder(t, b)
	b.signOut()
	triageSignIn(t, b, "handoff-operator", "operator-workspace", "operator")
	setFixtureHandoffProgress(t, b, true)
	return b
}

func setFixtureHandoffProgress(t *testing.T, b *browserFixture, enabled bool) {
	t.Helper()
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress"),
		[]any{true, true, true, true, true, true, true, enabled})
}

func seedProjectHandoffReady(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	fixtureExec(t, owner, `INSERT INTO portal_work_targets(request_id,client_id,repository,operator_issuer,operator_subject)
 SELECT id,client_id,'devantler-tech/fictional-project','fixture','operator' FROM portal_requests WHERE id=$1`, proposalRequestID)
	fixtureExec(t, owner, `INSERT INTO portal_work_events(request_id,client_id,fence,submission_key,kind,note,reference)
 SELECT id,client_id,1,$2,'ready',$3,$4 FROM portal_requests WHERE id=$1`, proposalRequestID, secret(), handoffNote, handoffReference)
}

func projectHandoffForm(t *testing.T, b *browserFixture, path, body string) url.Values {
	t.Helper()
	form := url.Values{"csrf_token": {b.csrf(path)}, "lang": {"en"}, "outcome": {"complete"}}
	for _, field := range []string{"handoff_key", "ready_event", "seen_event"} {
		value := regexp.MustCompile(`name="` + field + `" value="([^"]+)"`).FindStringSubmatch(body)
		if len(value) != 2 {
			t.Fatalf("handoff form did not bind %s", field)
		}
		form.Set(field, value[1])
	}
	return form
}

func recordProjectHandoffAndRetry(t *testing.T, b *browserFixture, path string, form url.Values) {
	t.Helper()
	for range 2 {
		if status, _, _ := b.request(http.MethodPost, path+"/handoff", form, b.site.URL); status != http.StatusSeeOther {
			t.Fatal("handoff or its identical retry failed", status)
		}
	}
}

func confirmProjectHandoff(t *testing.T, b *browserFixture, path string) {
	t.Helper()
	form := projectHandoffForm(t, b, path, mustPage(t, b, path))
	recordProjectHandoffAndRetry(t, b, path, form)
}

func TestOperatorVerifiedDeliveryReleasesTheNextProjectRequest(t *testing.T) {
	for _, delivery := range []struct {
		name, outcome string
		fromReview    bool
	}{
		{"complete handoff", "complete", true},
		{"partial handoff", "partial", true},
		{"recorded closeout", "partial", false},
	} {
		t.Run(delivery.name, func(t *testing.T) {
			b := billingFixture(t)
			placeInvoiceOrder(t, b)
			client := b.client
			operator := triageSignIn(t, b, "handoff-operator", "operator-workspace", "operator")
			setFixtureHandoffProgress(t, b, true)
			if delivery.fromReview {
				seedProjectHandoffReady(t, migrationDB(t))
			}
			b.client = client
			next := newRequestForm(t, b, "Fictional next project")
			if status, _, _ := b.request(http.MethodPost, "/portal/requests", next, b.site.URL); status != http.StatusConflict {
				t.Fatalf("a new project request returned %d before delivery was verified", status)
			}

			b.client = operator
			path := "/portal/operator/requests/" + proposalRequestID
			page := mustPage(t, b, path+"?lang=en")
			if delivery.fromReview {
				handoff := projectHandoffForm(t, b, path, page)
				handoff.Set("outcome", delivery.outcome)
				recordProjectHandoffAndRetry(t, b, path, handoff)
			} else {
				closeout := workNativeForm(t, page, "closeout")
				closeout.Set("outcome", delivery.outcome)
				closeout.Set("delivery_evidence", "Delivered the fictional configuration guide.")
				if status, _, _ := b.request(http.MethodPost, path+"/closeout", closeout, b.site.URL); status != http.StatusSeeOther {
					t.Fatalf("recording delivered work returned %d", status)
				}
			}

			b.client = client
			for range 2 {
				if status, _, _ := b.request(http.MethodPost, "/portal/requests", next, b.site.URL); status != http.StatusSeeOther {
					t.Fatalf("the next project request or its retry returned %d after verified delivery", status)
				}
			}
			if status, _ := newRequest(t, b, "Fictional third project"); status != http.StatusConflict {
				t.Fatalf("the next independent project request bypassed the limit: %d", status)
			}

			b.client = operator
			page = mustPage(t, b, path+"?lang=en")
			label := "Part of the work was delivered"
			if delivery.outcome == "complete" {
				label = "Delivered, hosting runs"
			}
			if !strings.Contains(page, label) || strings.Contains(page, "this request was closed on") ||
				strings.Contains(mustPage(t, b, path+"?lang=en&end=choose"), "end=request") {
				t.Fatal("verified delivery did not replace the operator's manual finish action")
			}
		})
	}
}

func TestOperatorInboxLinksOnlyToPendingDeliveryReview(t *testing.T) {
	b := projectHandoffFixture(t)
	const inbox = "/portal/operator/requests"
	operatorPath := inbox + "/" + proposalRequestID
	if page := mustPage(t, b, inbox); strings.Contains(page, "#review-delivery") {
		t.Fatal("an order without a ready delivery appeared as awaiting review")
	}
	seedProjectHandoffReady(t, migrationDB(t))
	review := regexp.MustCompile(`href="([^"]*#review-delivery)">([^<]+)</a>`)
	for _, language := range []struct{ code, label string }{{"en", "Review delivery"}, {"da", "Gennemgå leveringen"}} {
		page := mustPage(t, b, inbox+"?lang="+language.code+"&q=Fictional+proposal")
		link := review.FindStringSubmatch(page)
		query := url.Values{"lang": {language.code}, "q": {"Fictional proposal"}}
		if len(link) != 3 || html.UnescapeString(link[1]) != operatorPath+"?"+query.Encode()+"#review-delivery" || link[2] != language.label {
			t.Fatalf("%s inbox did not link to the pending review", language.code)
		}
		if strings.Contains(page, handoffReference) || strings.Contains(page, handoffNote) {
			t.Fatalf("%s inbox exposed private delivery evidence", language.code)
		}
	}
	if page := mustPage(t, b, inbox+"?q=Unrelated"); strings.Contains(page, "#review-delivery") {
		t.Fatal("review action appeared outside its matching search result")
	}
	setFixtureHandoffProgress(t, b, false)
	if page := mustPage(t, b, inbox); strings.Contains(page, "#review-delivery") {
		t.Fatal("review action appeared while project progress was disabled")
	}
	setFixtureHandoffProgress(t, b, true)
	confirmProjectHandoff(t, b, operatorPath)
	if page := mustPage(t, b, inbox); strings.Contains(page, "#review-delivery") {
		t.Fatal("a confirmed delivery remained on the inbox as awaiting review")
	}
}

func TestOperatorInboxRechecksGatesAfterEvaluatingDeliveryReviews(t *testing.T) {
	for _, gate := range []string{"portal-requests", "portal-triage", "portal-proposal-sharing", "portal-proposal-acceptance"} {
		t.Run(gate, func(t *testing.T) {
			b := projectHandoffFixture(t)
			seedProjectHandoffReady(t, migrationDB(t))
			pause := installReadProvider(t, b, "portal-project-progress", 1,
				"portal-project-progress", "portal-invoice-billing", "portal-proposal-acceptance")
			result, release := startPausedOperatorInbox(t, b, pause.blocked, pause.release)
			names := append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress")
			values := []any{true, true, true, true, true, true, true, true}
			values[slices.Index(names, gate)] = false
			setFixturePortalFlags(t, b, names, values)
			release()
			select {
			case got := <-result:
				if got.status != http.StatusForbidden || strings.Contains(got.body, "Fictional proposal request") {
					t.Fatalf("the inbox read before the gate closed was returned: %d", got.status)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the inbox did not respond after the gate closed")
			}
		})
	}
}

func TestOperatorInboxFiltersDeliveryReviewsBeforePaging(t *testing.T) {
	b := projectHandoffFixture(t)
	const inbox = "/portal/operator/requests"
	const filtered = inbox + "?offer=delivery-review"
	operatorPath := inbox + "/" + proposalRequestID
	for i := range triagePageSize + 1 {
		id := strings.Repeat("B", 25) + string(rune('A'+i))
		seedTriageRequest(t, b, id, "Older unfinished request", time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC))
	}
	if page := mustPage(t, b, filtered); strings.Contains(page, `class="operator-inbox-title"`) {
		t.Fatal("an order without a ready delivery appeared in the review filter")
	}
	seedProjectHandoffReady(t, migrationDB(t))
	reviewLink := regexp.MustCompile(`href="([^"]*#review-delivery)">`)
	for _, lang := range []string{"en", "da"} {
		query := url.Values{"lang": {lang}, "offer": {"delivery-review"}, "q": {"Fictional proposal"}}
		page := mustPage(t, b, inbox+"?"+query.Encode())
		link := reviewLink.FindStringSubmatch(page)
		if !strings.Contains(page, `<option value="delivery-review" selected>`) ||
			strings.Count(page, `class="operator-inbox-title"`) != 1 ||
			len(link) != 2 || html.UnescapeString(link[1]) != operatorPath+"?"+query.Encode()+"#review-delivery" ||
			strings.Contains(page, handoffReference) || strings.Contains(page, handoffNote) {
			t.Fatalf("%s filtered review: %d rows, review link %q", lang, strings.Count(page, `class="operator-inbox-title"`), link)
		}
	}
	raw := mustPage(t, b, filtered)
	if !strings.Contains(raw, operatorPath) || strings.Contains(raw, "Older unfinished request") ||
		strings.Contains(raw, `rel="next"`) {
		t.Fatal("an eligible review beyond the first unfiltered page was missed")
	}
	if page := mustPage(t, b, filtered+"&q=Older"); strings.Contains(page, `class="operator-inbox-title"`) {
		t.Fatal("a request with no pending review matched the combined filters")
	}
	setFixtureHandoffProgress(t, b, false)
	if page := mustPage(t, b, filtered); !strings.Contains(page, "Delivery review is currently unavailable.") ||
		strings.Contains(page, operatorPath) {
		t.Fatal("the disabled review gate disclosed a matching request")
	}
	setFixtureHandoffProgress(t, b, true)
	confirmProjectHandoff(t, b, operatorPath)
	if page := mustPage(t, b, filtered); strings.Contains(page, operatorPath) {
		t.Fatal("confirmed delivery still matched the review filter")
	}
	triageSignIn(t, b, "delivery-filter-customer", "private-client-key", "client")
	if status, body, _ := b.request(http.MethodGet, filtered, nil, ""); status != http.StatusForbidden ||
		strings.Contains(body, operatorPath) {
		t.Fatalf("customer could open the operator review filter: %d", status)
	}
}

func startPausedOperatorInbox(t *testing.T, b *browserFixture, blocked, resume chan struct{}) (<-chan contactResponse, func()) {
	t.Helper()
	release := onceRelease(resume)
	result, _ := startBrowserRequest(t, b, http.MethodGet, "/portal/operator/requests", nil, "", release)
	select {
	case <-blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("the inbox did not reach the requested checkpoint")
	}
	return result, release
}

func TestOperatorInboxReportsUnavailableMembershipAfterLoadingRequests(t *testing.T) {
	b := projectHandoffFixture(t)
	migrator := migrationDB(t)
	seedProjectHandoffReady(t, migrator)
	pause := installCompletedRead(t, b, "SELECT client_id,role,incarnation::text FROM portal_memberships")
	// The handler checks membership once before the request list, and that
	// read checks it both before and after querying the list.
	pause.blockAt = 3
	result, release := startPausedOperatorInbox(t, b, pause.blocked, pause.release)
	fixtureExec(t, migrator, `REVOKE SELECT ON portal_memberships FROM portal_runtime`)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := migrator.Exec(ctx, `GRANT SELECT ON portal_memberships TO portal_runtime`); err != nil {
			t.Error("fixture storage privilege cleanup failed", err)
		}
	})
	release()
	select {
	case got := <-result:
		if got.status != http.StatusServiceUnavailable || strings.Contains(got.body, "Fictional proposal request") ||
			strings.Contains(got.body, "permission denied for table") {
			t.Fatalf("the inbox membership outage was not sanitized as unavailable: %d", got.status)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the inbox did not respond after the membership lookup failed")
	}
}

func TestOperatorConfirmsCustomerHandoffFromTheCurrentReadyEvent(t *testing.T) {
	b := projectHandoffFixture(t)

	const reviewLink = `class="button" href="#review-delivery"`
	operatorPath := "/portal/operator/requests/" + proposalRequestID
	clientPath := "/portal/requests/" + proposalRequestID
	status, body, _ := b.request(http.MethodGet, operatorPath, nil, "")
	if status != http.StatusOK || strings.Contains(body, `/handoff"`) || strings.Contains(body, reviewLink) {
		t.Fatal("an operator could confirm a handoff without a reviewed candidate", status)
	}

	owner := migrationDB(t)
	seedProjectHandoffReady(t, owner)
	var canWrite, exposesReference bool
	if err := b.pool.QueryRow(t.Context(), `SELECT has_table_privilege(current_user,'portal_project_handoffs','INSERT'),
 EXISTS(SELECT 1 FROM public.portal_project_handoff_candidate(
   $1,'private-client-key','https://foreign.example.test','forged','00000000-0000-0000-0000-000000000001'))`,
		proposalRequestID).Scan(&canWrite, &exposesReference); err != nil || canWrite || exposesReference {
		t.Fatal("the runtime could bypass verification or read a private reference for a forged operator", err)
	}
	status, body, _ = b.request(http.MethodGet, operatorPath, nil, "")
	if status != http.StatusOK || !strings.Contains(body, "Mark as delivered") || !strings.Contains(body, handoffReference) {
		t.Fatal("operator could not review the current handoff candidate", status)
	}
	for _, language := range []struct{ code, label string }{{"en", "Review delivery"}, {"da", "Gennemgå leveringen"}} {
		page := mustPage(t, b, operatorPath+"?lang="+language.code)
		action := strings.Index(page, reviewLink+">"+language.label+"</a>")
		brief := strings.Index(page, `class="project-views"`)
		if action == -1 || brief == -1 || action >= brief || !strings.Contains(page, `<h3 id="review-delivery"`) {
			t.Fatalf("%s operator could not jump from the request summary to the pending review", language.code)
		}
	}
	form := projectHandoffForm(t, b, operatorPath, body)
	fixtureExec(t, owner, `INSERT INTO portal_work_events(request_id,client_id,submission_key,kind,note,operator_issuer,operator_subject)
 SELECT id,client_id,$2,'note','Private note recorded after opening the form','fixture','operator'
 FROM portal_requests WHERE id=$1`, proposalRequestID, secret())
	if status, _, _ := b.request(http.MethodPost, operatorPath+"/handoff", form, b.site.URL); status != http.StatusConflict {
		t.Fatal("handoff accepted a stale queue event", status)
	}
	status, body, _ = b.request(http.MethodGet, operatorPath, nil, "")
	if status != http.StatusOK {
		t.Fatal("operator could not refresh the handoff form", status)
	}
	form = projectHandoffForm(t, b, operatorPath, body)
	recordProjectHandoffAndRetry(t, b, operatorPath, form)
	var finished int
	if err := owner.QueryRow(t.Context(), `SELECT count(*) FROM portal_work_events WHERE request_id=$1 AND kind='finished'`, proposalRequestID).Scan(&finished); err != nil || finished != 1 {
		t.Fatalf("expected one finished event, got %d: %v", finished, err)
	}
	changed := make(url.Values)
	copyForm(changed, form)
	changed.Set("outcome", "partial")
	if status, _, _ := b.request(http.MethodPost, operatorPath+"/handoff", changed, b.site.URL); status != http.StatusConflict {
		t.Fatal("handoff retry changed the verified outcome", status)
	}
	confirmed := mustPage(t, b, operatorPath)
	if strings.Contains(confirmed, reviewLink) {
		t.Fatal("the verified delivery still asked for operator review")
	}
	if strings.Contains(confirmed, `id="work-start-to-handoff"`) {
		t.Fatal("delivery timing appeared despite missing work start evidence")
	}

	status, body = signedInProjectCustomerView(b, clientPath)
	if status != http.StatusOK || !strings.Contains(body, "Leveret til dig") ||
		strings.Contains(body, handoffReference) || strings.Contains(body, handoffNote) || strings.Contains(body, "/handoff") || strings.Contains(body, reviewLink) {
		t.Fatal("customer could not see the handoff status without private evidence", status)
	}
	progress, original := strings.Index(body, "Leveret til dig"), strings.Index(body, `<details class="offer-original-request">`)
	if original >= 0 && progress > original {
		t.Fatal("the customer had to expand the original request to see the handoff")
	}
	form.Set("csrf_token", b.csrf(clientPath))
	if status, _, _ := b.request(http.MethodPost, operatorPath+"/handoff", form, b.site.URL); status != http.StatusForbidden {
		t.Fatal("customer could confirm a handoff", status)
	}
	b.signOut()
	triageSignIn(t, b, "other-handoff-customer", "other-handoff-workspace", "client")
	if status, _, _ := b.request(http.MethodGet, clientPath, nil, ""); status != http.StatusNotFound {
		t.Fatal("a different customer could see the handoff", status)
	}
}

func TestOperatorCanConfirmOnlyPartialDeliveryAfterWithdrawal(t *testing.T) {
	b := projectHandoffFixture(t)
	seedProjectHandoffReady(t, migrationDB(t))
	b.signOut()
	b.as("consent-client")
	b.finish(b.start())
	withdraw(t, b)

	b.signOut()
	b.as("handoff-operator")
	b.finish(b.start())
	operatorPath := "/portal/operator/requests/" + proposalRequestID
	// Closing after withdrawal cannot clear a pending handover.
	expectText(t, changeArchive(t, b, b.csrf(operatorPath), "close", proposalRequestID), "Project closed.")
	reviewPending := func(want bool) {
		t.Helper()
		for _, path := range []string{operatorRequestInbox, operatorRequestInbox + "?offer=delivery-review", overviewPath + "en"} {
			if page := mustPage(t, b, path); strings.Contains(page, "#review-delivery") != want {
				t.Errorf("pending delivery review on %s, want %t", path, want)
			}
		}
	}
	reviewPending(true)
	status, body, _ := b.request(http.MethodGet, operatorPath, nil, "")
	if status != http.StatusOK || !strings.Contains(body, `value="partial"`) || strings.Contains(body, `value="complete"`) {
		t.Fatal("a withdrawn order did not present only the partial delivery option", status)
	}
	form := projectHandoffForm(t, b, operatorPath, body)
	if status, _, _ := b.request(http.MethodPost, operatorPath+"/handoff", form, b.site.URL); status != http.StatusConflict {
		t.Fatal("a withdrawn order accepted a full handoff", status)
	}
	form.Set("outcome", "partial")
	if status, _, _ := b.request(http.MethodPost, operatorPath+"/handoff", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatal("a verified partial handoff was refused", status)
	}
	reviewPending(false)

	b.signOut()
	b.as("consent-client")
	b.finish(b.start())
	status, body, _ = b.request(http.MethodGet, "/portal/requests/"+proposalRequestID, nil, "")
	if status != http.StatusOK || !strings.Contains(body, "Part of the work was delivered") || strings.Contains(body, handoffReference) {
		t.Fatal("customer could not distinguish a verified partial handoff from a full delivery", status)
	}
}

func TestOperatorSeesTimeFromRecordedStartToVerifiedDelivery(t *testing.T) {
	for _, outcome := range []string{"complete", "partial"} {
		t.Run(outcome, func(t *testing.T) {
			b := projectHandoffFixture(t)
			owner := migrationDB(t)
			fixtureExec(t, owner, `UPDATE portal_orders SET placed_at=placed_at-interval '30 minutes' WHERE request_id=$1`, proposalRequestID)
			fixtureExec(t, owner, `INSERT INTO portal_project_progress(request_id,client_id,revision,submission_key,stage,recorded_at,operator_issuer,operator_subject)
 SELECT request_id,client_id,1,$2,'in-progress',placed_at,'fixture','operator' FROM portal_orders WHERE request_id=$1`, proposalRequestID, secret())
			seedProjectHandoffReady(t, owner)
			fixtureExec(t, owner, `UPDATE portal_work_events e SET recorded_at=o.placed_at+interval '8 minutes'
 FROM portal_orders o WHERE (e.request_id,e.client_id)=(o.request_id,o.client_id) AND e.kind='ready' AND o.request_id=$1`, proposalRequestID)
			operatorPath := "/portal/operator/requests/" + proposalRequestID
			const durationID = `id="work-start-to-handoff"`
			const startToReviewID = `id="work-start-to-review"`
			const reviewToHandoffID = `id="review-to-handoff"`
			before := mustPage(t, b, operatorPath+"?lang=en")
			if !strings.Contains(before, `id="order-to-work-start"`) || strings.Contains(before, durationID) || strings.Contains(before, reviewToHandoffID) {
				t.Fatal("an unconfirmed handoff must leave delivery timing absent")
			}
			form := projectHandoffForm(t, b, operatorPath, before)
			form.Set("outcome", outcome)
			recordProjectHandoffAndRetry(t, b, operatorPath, form)
			fixtureExec(t, owner, `UPDATE portal_project_handoffs h SET verified_at=e.recorded_at+interval '7 minutes'
 FROM portal_work_events e WHERE h.ready_event=e.seq AND h.request_id=$1`, proposalRequestID)
			fixtureExec(t, owner, `INSERT INTO portal_work_events(request_id,client_id,fence,submission_key,kind,note,reference,recorded_at)
 SELECT h.request_id,h.client_id,e.fence,$2,'ready',$3,$4,e.recorded_at+interval '1 minute'
 FROM portal_project_handoffs h JOIN portal_work_events e ON e.seq=h.ready_event WHERE h.request_id=$1`,
				proposalRequestID, secret(), handoffNote, handoffReference)
			var readyAtBound bool
			if err := b.pool.QueryRow(t.Context(), `SELECT
 public.portal_project_handoff_ready_at(h.request_id,h.client_id,h.ready_event,m.issuer,m.subject,m.incarnation) IS NULL
 AND public.portal_project_handoff_ready_at(h.request_id,'unrelated-workspace',h.finished_event,m.issuer,m.subject,m.incarnation) IS NULL
 AND public.portal_project_handoff_ready_at(h.request_id,h.client_id,h.finished_event,m.issuer,'unrelated-operator',m.incarnation) IS NULL
 AND NOT has_table_privilege(current_user,'portal_work_events','SELECT')
 FROM portal_project_handoffs h CROSS JOIN portal_memberships m
 WHERE h.request_id=$1 AND m.subject='handoff-operator'`, proposalRequestID).Scan(&readyAtBound); err != nil || !readyAtBound {
				t.Fatal("a different handoff, workspace, or viewer could read the recorded review time", err)
			}
			for _, labels := range []struct{ lang, complete, partial, ready, verified, verifiedPartial string }{
				{"en", "Work start to delivery", "Work start to partial delivery", "Work start to ready for review", "Ready for review to delivery", "Ready for review to partial delivery"},
				{"da", "Fra opstart til levering", "Fra opstart til delvis levering", "Fra opstart til klar til gennemgang", "Fra klar til gennemgang til levering", "Fra klar til gennemgang til delvis levering"},
			} {
				label, verified := labels.complete, labels.verified
				if outcome == "partial" {
					label, verified = labels.partial, labels.verifiedPartial
				}
				body := mustPage(t, b, operatorPath+"?lang="+labels.lang)
				for _, interval := range []struct{ id, label, duration string }{
					{durationID, label, "15 min"},
					{startToReviewID, labels.ready, "8 min"},
					{reviewToHandoffID, verified, "7 min"},
				} {
					_, row, found := strings.Cut(body, interval.id)
					row, _, _ = strings.Cut(row, "</div>")
					if !found || !strings.Contains(row, "<dt>"+interval.label+"</dt>") || !strings.Contains(row, "<dd>"+interval.duration+"</dd>") {
						t.Fatalf("%s operator page did not show %s from the verified handoff events", labels.lang, interval.label)
					}
				}
			}
			status, body := signedInProjectCustomerView(b, "/portal/requests/"+proposalRequestID)
			if status != http.StatusOK || strings.Contains(body, durationID) || strings.Contains(body, startToReviewID) || strings.Contains(body, reviewToHandoffID) {
				t.Fatal("operator delivery timing leaked into the customer view", status)
			}
		})
	}
}

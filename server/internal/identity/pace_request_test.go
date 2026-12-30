package identity

import (
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func paceRequestFixture(t *testing.T) (*browserFixture, string) {
	t.Helper()
	b := billingFixture(t)
	placeInvoiceOrder(t, b)
	var order string
	if err := b.pool.QueryRow(t.Context(), `SELECT id FROM portal_orders WHERE request_id=$1`, proposalRequestID).Scan(&order); err != nil {
		t.Fatal(err)
	}
	enablePaceRequestFixture(t, b)
	return b, order
}

func enablePaceRequestFixture(t *testing.T, b *browserFixture) {
	t.Helper()
	names := append(acceptanceFlagNames(), "portal-invoice-billing", "portal-pace-work")
	values := make([]any, len(names))
	for i := range values {
		values[i] = true
	}
	setFixturePortalFlags(t, b, names, values)
}

func TestPaceRequestKeepsItsProjectOnRetry(t *testing.T) {
	b, order := paceRequestFixture(t)
	form := requestForm(t, b)
	form.Set("project_order", order)
	if first, second := concurrentPortalPosts(b, "/portal/requests", form, form); first != http.StatusSeeOther || second != http.StatusSeeOther {
		t.Fatalf("concurrent feature submissions returned %d and %d", first, second)
	}
	status, _, headers := b.request(http.MethodPost, "/portal/requests", form, b.site.URL)
	if status != http.StatusSeeOther {
		t.Fatalf("feature submission returned %d, want %d", status, http.StatusSeeOther)
	}
	receipt := headers.Get("Location")
	status, _, headers = b.request(http.MethodPost, "/portal/requests", form, b.site.URL)
	if status != http.StatusSeeOther || receipt == "" || headers.Get("Location") != receipt {
		t.Fatalf("retry returned %d and receipt %q, want %d and %q", status, headers.Get("Location"), http.StatusSeeOther, receipt)
	}
	form.Del("project_order")
	if status, _, _ := b.request(http.MethodPost, "/portal/requests", form, b.site.URL); status != http.StatusConflict {
		t.Fatalf("changing a feature into a new project with the same submission key returned %d, want %d", status, http.StatusConflict)
	}
	var count int
	var linkedOrder string
	err := b.pool.QueryRow(t.Context(), `SELECT count(*),coalesce(max(project_order_id),'') FROM portal_requests
		WHERE submission_key=$1`, form.Get("submission_key")).Scan(&count, &linkedOrder)
	if err != nil || count != 1 || linkedOrder != order {
		t.Fatalf("found %d requests with project order %q, want 1 with %q: %v", count, linkedOrder, order, err)
	}
}

func TestPaceRequestLimitSerializesAcrossProjectsAndKeepsReceipts(t *testing.T) {
	b, firstOrder := paceRequestFixture(t)
	browser := b.client
	triageSignIn(t, b, "pace-limit-operator", "operator-workspace", "operator")
	projects := &queueFixture{
		browserFixture: b,
		owner:          migrationDB(t),
		operator:       authenticateExistingMember(t, b, "pace-limit-operator"),
	}
	otherProject := secret()
	projects.project(t, otherProject, "private-client-key", time.Now())
	var secondOrder string
	if err := b.pool.QueryRow(t.Context(), `SELECT id FROM portal_orders WHERE request_id=$1`, otherProject).Scan(&secondOrder); err != nil {
		t.Fatal("read the fixture's second project", err)
	}
	b.client = browser
	retainedForm, retainedReceipt := submitPaceRequest(t, b, firstOrder)
	for range 8 {
		submitPaceRequest(t, b, firstOrder)
	}
	first, second := requestForm(t, b), requestForm(t, b)
	first.Set("project_order", firstOrder)
	second.Set("project_order", secondOrder)
	ctx := t.Context()
	lock, err := projects.owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rollbackProposalWrite(ctx, lock)
	fixtureExec(t, lock, `SELECT pg_advisory_xact_lock($1::int,hashtext($2))`, fairUseLock, "private-client-key")
	firstResponse, _ := startBrowserRequest(t, b, http.MethodPost, "/portal/requests", first, b.site.URL, func() {})
	secondResponse, _ := startBrowserRequest(t, b, http.MethodPost, "/portal/requests", second, b.site.URL, func() {})
	waitForFixtureDatabaseLock(ctx, t, projects.owner, `SELECT count(*)=2 FROM pg_locks WHERE locktype='advisory'
 AND database=(SELECT oid FROM pg_database WHERE datname=current_database()) AND classid=$1::oid
 AND objid=hashtext($2)::oid AND objsubid=2 AND NOT granted`, fairUseLock, "private-client-key")
	if err = lock.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	accepted, refused := (<-firstResponse).status, (<-secondResponse).status
	if accepted == http.StatusConflict {
		accepted, refused = refused, accepted
	}
	if accepted != http.StatusSeeOther || refused != http.StatusConflict {
		t.Fatalf("two projects racing for the tenth open feature returned %d and %d", accepted, refused)
	}
	if status, _, headers := b.request(http.MethodPost, "/portal/requests", retainedForm, b.site.URL); status != http.StatusSeeOther || headers.Get("Location") != retainedReceipt {
		t.Fatal("the open feature limit changed an accepted receipt")
	}
	for lang, message := range map[string]string{"en": "You can have 10 open feature requests", "da": "Du kan have 10 åbne ændringsønsker"} {
		form := requestForm(t, b)
		form.Set("lang", lang)
		form.Set("project_order", secondOrder)
		status, body, _ := b.request(http.MethodPost, "/portal/requests", form, b.site.URL)
		if status != http.StatusConflict || !strings.Contains(body, message) || !strings.Contains(body, `value="`+secondOrder+`" selected`) ||
			!strings.Contains(body, form.Get("title")) || !strings.Contains(body, form.Get("brief")) {
			t.Fatalf("the %s limit response lost the explanation or draft: %d", lang, status)
		}
	}
	var open int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_requests
 WHERE client_id='private-client-key' AND project_order_id IS NOT NULL`).Scan(&open); err != nil || open != 10 {
		t.Fatalf("the workspace retained %d features, want 10: %v", open, err)
	}
	fixtureExec(t, projects.owner, `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject)
 SELECT id,client_id,'https://fixture.invalid','fixture-operator'
 FROM portal_requests WHERE client_id='private-client-key' AND submission_key=$1`, retainedForm.Get("submission_key"))
	submitPaceRequest(t, b, secondOrder)
}

func TestPaceRequestShowsNamedProjectsOnlyInTheirWorkspace(t *testing.T) {
	b := billingFixture(t)
	placeInvoiceOrder(t, b)
	cases := []struct{ lang, quoteHeading, requestHeading, guidance, titleLabel, briefLabel string }{
		{"en", "Request a proposal", "New request", "Choose a new project to request a proposal. With an active, paid Pace plan, we can work on features for an existing project.", "Request title", "What would you like to build or change?"},
		{"da", "Bed om et tilbud", "Ny forespørgsel", "Vælg et nyt projekt for at bede om et tilbud. Med et aktivt, betalt Pace-abonnement kan vi arbejde på ændringsønsker til et eksisterende projekt.", "Titel på forespørgslen", "Hvad vil du bygge eller ændre?"},
	}
	for _, c := range cases {
		status, body, _ := b.request(http.MethodGet, "/portal/requests/new?lang="+c.lang, nil, "")
		if status != http.StatusOK || !strings.Contains(body, "<h1>"+c.quoteHeading+"</h1>") ||
			strings.Contains(body, `name="project_order"`) || strings.Contains(body, `id="request-paths"`) {
			t.Fatalf("the %s form did not preserve the offer path while Pace work was off", c.lang)
		}
	}
	enablePaceRequestFixture(t, b)
	for _, c := range cases {
		status, body, _ := b.request(http.MethodGet, "/portal/requests/new?lang="+c.lang, nil, "")
		if status != http.StatusOK || !strings.Contains(body, `name="project_order"`) || !strings.Contains(body, "Fictional proposal request</option>") {
			t.Fatalf("the %s form did not offer the customer's named project", c.lang)
		}
		if !strings.Contains(body, `<h1 id="request-heading" >`+c.requestHeading+"</h1>") || strings.Contains(body, "<h1>"+c.quoteHeading+"</h1>") ||
			!strings.Contains(body, `method="post" aria-labelledby="request-heading"`) ||
			!strings.Contains(body, `<p id="request-paths">`+c.guidance+`</p>`) ||
			!strings.Contains(body, `name="project_order" aria-describedby="request-paths"`) {
			t.Fatalf("the %s form did not distinguish a new project from a Pace request", c.lang)
		}
		if !strings.Contains(body, `<label for="request-title">`+c.titleLabel+`</label>`) ||
			!strings.Contains(body, `<label for="request-brief">`+c.briefLabel+`</label>`) {
			t.Fatalf("the %s form asked for a project name instead of a request title and brief", c.lang)
		}
		// With scripts off the description must reference the visible
		// container, never the hidden text for Other requests directly.
		const product = `id="request-product" name="product" required aria-describedby="request-product-hint`
		if !strings.Contains(body, product+`"`) || !strings.Contains(body, `<div id="request-product-hint"><p id="request-assessment">`) {
			t.Fatalf("the %s work type describes other requests even when their hint is hidden", c.lang)
		}
		form := requestForm(t, b)
		form.Set("lang", c.lang)
		form.Set("product", "")
		status, body, _ = b.request(http.MethodPost, "/portal/requests", form, b.site.URL)
		if status != http.StatusBadRequest || !strings.Contains(body, product+` request-product-error"`) ||
			!strings.Contains(body, `id="request-product-error" href="#request-product"`) {
			t.Fatalf("the %s work type lost its validation error", c.lang)
		}
	}
	triageSignIn(t, b, "other-pace-client", "other-pace-workspace", "client")
	status, body, _ := b.request(http.MethodGet, "/portal/requests/new?lang=en", nil, "")
	if status != http.StatusOK || !strings.Contains(body, "<h1>Request a proposal</h1>") || strings.Contains(body, "Fictional proposal request") ||
		strings.Contains(body, `name="project_order"`) || strings.Contains(body, `id="request-paths"`) {
		t.Fatal("the second workspace could see the first workspace's project")
	}
}

func TestPaceRequestProjectQueueRoundTrip(t *testing.T) {
	b, firstOrder := paceRequestFixture(t)
	assertPaceIntakeOnly(t, b)
	customer := b.client
	triageSignIn(t, b, "project-queue-operator", "operator-workspace", "operator")
	operator := b.client
	q := &queueFixture{browserFixture: b, owner: migrationDB(t),
		operator: authenticateExistingMember(t, b, "project-queue-operator")}
	second := secret()
	q.project(t, second, "private-client-key", time.Now())
	var secondOrder string
	if err := q.pool.QueryRow(t.Context(), `SELECT id FROM portal_orders WHERE request_id=$1`, second).Scan(&secondOrder); err != nil {
		t.Fatal(err)
	}
	b.client = customer
	const base = "/portal/requests/"
	for _, c := range []struct{ lang, project, order, product, heading, add, title, other, received string }{
		{"en", proposalRequestID, firstOrder, "app", "Pace queue · Fictional proposal request", "Ask for a change", "Booking calendar", "Ny menu", "Feature request received"},
		{"da", second, secondOrder, "website", "Pace-kø · Site of private-client-key", "Bed om en ændring", "Ny menu", "Booking calendar", "Ændringsønske modtaget"},
	} {
		path := base + c.project + "?lang=" + c.lang
		add := base + "new?lang=" + c.lang + "&project=" + c.project
		page := mustPage(t, b, path)
		if !strings.Contains(page, `<h2 id="pace-queue-title">`+c.heading+`</h2>`) || !strings.Contains(page, strings.ReplaceAll(add, "&", "&amp;")+`">`+c.add+`</a>`) {
			t.Fatalf("the %s project lacks its own queue or add action", c.lang)
		}
		document := mustPage(t, b, add)
		form := workNativeForm(t, document, "requests")
		if form.Get("project_order") != c.order || form.Get("product") != c.product {
			t.Fatalf("the %s form lost the selection (matched project %t, product %q)", c.lang, form.Get("project_order") == c.order, form.Get("product"))
		}
		if !strings.Contains(document, `value="`+c.order+`" selected data-project-product="`+c.product+`"`) {
			t.Fatalf("the %s form omitted the suggested product", c.lang)
		}
		if !strings.Contains(document, "&amp;project="+c.project) {
			t.Fatalf("the %s language link lost the project", c.lang)
		}
		values := url.Values{"title": {c.title}, "brief": {"Fictional request."}}
		for _, field := range []string{"lang", "submission_key", "csrf_token", "project_order", "product"} {
			values.Set(field, form.Get(field))
		}
		status, _, headers := b.request(http.MethodPost, "/portal/requests", values, b.site.URL)
		if status != http.StatusSeeOther {
			t.Fatalf("the %s request returned %d", c.lang, status)
		}
		receipt := headers.Get("Location")
		if body := mustPage(t, b, receipt); !strings.Contains(body, path+"#pace-queue") || !strings.Contains(body, c.received) {
			t.Fatalf("the %s receipt lost its project link", c.lang)
		}
		for range 2 {
			body := mustPage(t, b, path)
			if !strings.Contains(body, c.title) || !strings.Contains(body, receipt) || !strings.Contains(body, c.received) || strings.Contains(body, c.other) {
				t.Fatalf("the %s queue lost or mixed feature requests on reload", c.lang)
			}
		}
	}
	page := mustPage(t, b, base+proposalRequestID+"?lang=en")
	if strings.Contains(page, "Ny menu") || !strings.Contains(page, "Booking calendar") {
		t.Fatal("the second project changed the first queue")
	}
	checkSameTitleHistory(t, b, firstOrder, secondOrder)
	invalid := func(target string) {
		t.Helper()
		status, body, _ := b.request(http.MethodGet, base+"new?lang=en&project="+target, nil, "")
		if status != http.StatusNotFound || strings.Contains(body, firstOrder) || strings.Contains(body, "submission_key") {
			t.Fatalf("invalid project offered a form or disclosed an order: %d", status)
		}
	}
	invalid("")
	invalid("invalid")
	invalid(proposalRequestID + "&project=" + second)
	invalid(secret())
	b.client = operator
	if body := mustPage(t, b, "/portal/operator/requests?lang=en"); !strings.Contains(body, "Pace · Fictional proposal request") ||
		!strings.Contains(body, "Pace · Site of private-client-key") {
		t.Error("the operator inbox does not distinguish the two projects")
	}
	b.client = customer
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-requests"}, []any{true, true})
	invalid(proposalRequestID)
	if strings.Contains(mustPage(t, b, base+proposalRequestID+"?lang=en"), "pace-queue") {
		t.Error("the project still offers the queue when Pace work is off")
	}
	enablePaceRequestFixture(t, b)
	triageSignIn(t, b, "other-pace-client", "other-pace-workspace", "client")
	invalid(proposalRequestID)
	if status, body, _ := b.request(http.MethodGet, base+second+"?lang=da", nil, ""); status != http.StatusNotFound || strings.Contains(body, "Ny menu") {
		t.Fatal("another workspace learned the project queue")
	}
}

func assertPaceIntakeOnly(t *testing.T, b *browserFixture) {
	t.Helper()
	ctx := t.Context()
	if !b.svc.paceReviewReady(ctx) || b.svc.projectProgressReady(ctx) || b.svc.workQueueReady(ctx) {
		t.Fatal("expected project intake and review without project progress or worker access")
	}
}

// A feature title need not be unique, even in the same workspace.
func checkSameTitleHistory(t *testing.T, b *browserFixture, firstOrder, secondOrder string) {
	t.Helper()
	first, firstLink := submitPaceRequest(t, b, firstOrder)
	second, secondLink := submitPaceRequest(t, b, secondOrder)
	if first.Get("title") != second.Get("title") {
		t.Fatal("expected identically named features")
	}
	queue := mustPage(t, b, "/portal/requests/"+proposalRequestID+"?lang=en")
	if _, later, found := strings.Cut(queue, "Booking calendar"); !found || !strings.Contains(later, firstLink) || strings.Contains(queue, secondLink) {
		t.Fatal("the project did not list its own open requests oldest first")
	}
	for _, lang := range []string{"en", "da"} {
		home := mustPage(t, b, "/portal/?lang="+lang)
		if strings.Contains(home, firstOrder) || strings.Contains(home, secondOrder) || strings.Contains(home, first.Get("title")) ||
			!strings.Contains(home, "Fictional proposal request") || !strings.Contains(home, "Site of private-client-key") {
			t.Fatalf("the %s Home did not group the changes under their own projects", lang)
		}
		page := mustPage(t, b, "/portal/requests?lang="+lang)
		for link, project := range map[string]string{firstLink: "Fictional proposal request", secondLink: "Site of private-client-key"} {
			_, tail, found := strings.Cut(page, strings.Replace(link, "?lang=en", "?lang="+lang, 1)+`"`)
			row, _, closed := strings.Cut(tail, "</a>")
			if !found || !closed || !strings.Contains(row, first.Get("title")) || !strings.Contains(row, "Pace · "+project) ||
				strings.Contains(row, firstOrder) || strings.Contains(row, secondOrder) {
				t.Fatalf("the %s history link did not identify its feature and project", lang)
			}
		}
	}
}

func TestPaceRequestValidatesTheSelectedProject(t *testing.T) {
	b, order := paceRequestFixture(t)
	triageSignIn(t, b, "other-pace-client", "other-pace-workspace", "client")
	form := requestForm(t, b)
	form.Set("project_order", order)
	status, body, _ := b.request(http.MethodPost, "/portal/requests", form, b.site.URL)
	if status != http.StatusConflict || strings.Contains(body, order) || strings.Contains(body, "Fictional proposal request") {
		t.Fatal("foreign project was accepted or disclosed")
	}
	var count int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_requests WHERE submission_key=$1`, form.Get("submission_key")).Scan(&count); err != nil || count != 0 {
		t.Fatalf("refused selection left a request: %d, %v", count, err)
	}
	form.Del("project_order")
	if status, _, _ := b.request(http.MethodPost, "/portal/requests", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("valid new-project request returned %d after the refused selection", status)
	}
}

func TestPaceRequestDoesNotCommitAfterSignOut(t *testing.T) {
	b, order := paceRequestFixture(t)
	form := requestForm(t, b)
	form.Set("project_order", order)
	provider := installReadProvider(t, b, "portal-pace-work", 2, "portal-pace-work", "portal-invoice-billing", "portal-proposal-acceptance")
	release := sync.OnceFunc(func() { close(provider.release) })
	defer release()
	done := make(chan int, 1)
	go func() {
		status, _, _ := b.request(http.MethodPost, "/portal/requests", form, b.site.URL)
		done <- status
	}()
	select {
	case <-provider.blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("submission did not reach the pre-commit checkpoint")
	}
	if _, err := b.pool.Exec(t.Context(), `DELETE FROM portal_sessions`); err != nil {
		t.Fatal("remove fictional session", err)
	}
	release()
	select {
	case status := <-done:
		if status != http.StatusForbidden {
			t.Fatalf("signed-out submission returned %d, want %d", status, http.StatusForbidden)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("submission did not settle after sign-out")
	}
	var count int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_requests WHERE submission_key=$1`, form.Get("submission_key")).Scan(&count); err != nil || count != 0 {
		t.Fatalf("signed-out submission left a request: %d, %v", count, err)
	}
}

func TestPaceRequestReceiptAndTriageUseTheExistingProject(t *testing.T) {
	b, order := paceRequestFixture(t)
	_, location := submitPaceRequest(t, b, order)
	receipt, err := url.Parse(location)
	if err != nil || receipt.Path == "" {
		t.Fatalf("received an invalid feature receipt: %v", err)
	}
	for lang, heading := range map[string]string{"en": "Feature request received", "da": "Ændringsønske modtaget"} {
		status, body, _ := b.request(http.MethodGet, receipt.Path+"?lang="+lang, nil, "")
		if status != http.StatusOK || !strings.Contains(body, heading) || !strings.Contains(body, "Fictional proposal request") {
			t.Fatalf("the %s receipt did not identify the feature and its project", lang)
		}
	}
	triageSignIn(t, b, "pace-triage-operator", "operator-workspace", "operator")
	operatorRequest := "/portal/operator" + strings.TrimPrefix(receipt.Path, "/portal")
	status, body, _ := b.request(http.MethodGet, operatorRequest+"?lang=en", nil, "")
	if status != http.StatusOK || !strings.Contains(body, "Fictional proposal request") ||
		!strings.Contains(body, "Pace payment unconfirmed") || strings.Contains(body, `action="`+operatorRequest+`/proposals"`) {
		t.Fatal("operator triage did not distinguish the feature from a new quote")
	}
	const openRequest = "BBBBBBBBBBBBBBBBBBBBBBBBBB"
	seedTriageRequest(t, b, openRequest, "Unordered project request", time.Now().UTC())
	draft := proposalFormFor(t, b, openRequest)
	if status, _, _ := b.request(http.MethodPost, operatorRequest+"/proposals", draft, b.site.URL); status != http.StatusConflict {
		t.Fatalf("the draft proposal endpoint returned %d for a feature, want %d", status, http.StatusConflict)
	}
}

func TestPaceRequestCanBeMarkedFinishedFromOperatorTriage(t *testing.T) {
	b, order := paceRequestFixture(t)
	request, location := submitPaceRequest(t, b, order)
	receipt, err := url.Parse(location)
	if err != nil || receipt.Path == "" {
		t.Fatal("invalid fictional feature receipt", err)
	}
	operatorPath := "/portal/operator" + strings.TrimPrefix(receipt.Path, "/portal")
	finishPath := operatorPath + "/finished"
	customer := b.client
	if status, _, _ := b.request(http.MethodPost, finishPath, url.Values{
		"csrf_token": {b.csrf("/portal/requests/new")},
	}, b.site.URL); status != http.StatusForbidden {
		t.Fatalf("the customer could submit the operator action: %d", status)
	}
	// Recording a closure still works when paid order paths are off.
	names := append(acceptanceFlagNames(), "portal-pace-work", "portal-invoice-billing", "portal-card-billing")
	values := make([]any, len(names))
	for i := range values {
		values[i] = i < len(names)-2
	}
	setFixturePortalFlags(t, b, names, values)
	triageSignIn(t, b, "pace-finish-operator", "operator-workspace", "operator")
	assertPaceIntakeOnly(t, b)
	for _, localized := range []struct{ lang, action, quoteStatus string }{
		{"en", "Close request", "Not approved for work"}, {"da", "Afslut forespørgsel", "Ikke godkendt til arbejde"},
	} {
		status, body, _ := b.request(http.MethodGet, operatorPath+"?lang="+localized.lang, nil, "")
		review := mustPage(t, b, operatorPath+"?lang="+localized.lang+"&end=request")
		if status != http.StatusOK || !strings.Contains(body, "end=choose") || strings.Contains(body, `action="`+finishPath+`"`) ||
			!strings.Contains(review, `action="`+finishPath+`"`) || !strings.Contains(review, `type="submit">`+localized.action+"</button>") {
			t.Errorf("%s triage did not offer to close this feature request: %d", localized.lang, status)
		}
		if strings.Contains(body, localized.quoteStatus) {
			t.Errorf("%s feature triage showed the approval status of a new project", localized.lang)
		}
	}
	form := url.Values{"lang": {"en"}, "csrf_token": {b.csrf(operatorPath + "?lang=en&end=request")}}
	if status, _, _ := b.request(http.MethodPost, finishPath, form, b.site.URL); status != http.StatusBadRequest {
		t.Fatalf("finishing without confirmation returned %d", status)
	}
	form.Set("confirmation", "yes")
	if status, _, _ := b.request(http.MethodPost, finishPath, form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("finishing the feature returned %d", status)
	}
	ordinaryFinish := "/portal/operator/requests/" + proposalRequestID + "/finished"
	if status, _, _ := b.request(http.MethodPost, ordinaryFinish, form, b.site.URL); status != http.StatusForbidden {
		t.Fatalf("finishing an ordinary request bypassed its billing gate: %d", status)
	}
	for lang, closed := range map[string]string{"en": "Closed on", "da": "Afsluttet den"} {
		status, body, _ := b.request(http.MethodGet, operatorPath+"?lang="+lang, nil, "")
		if status != http.StatusOK || strings.Contains(body, `action="`+finishPath+`"`) ||
			!strings.Contains(body, "<p>"+closed+" <time ") {
			t.Fatalf("%s triage did not replace the action with the closure date: %d", lang, status)
		}
	}
	b.client = customer
	for _, localized := range []struct{ lang, finished, received, date, zone string }{
		{"en", "Request closed", "Feature request received", "Closed", "(Danish time"},
		{"da", "Forespørgsel afsluttet", "Ændringsønske modtaget", "Afsluttet", "(dansk tid"},
	} {
		project := mustPage(t, b, "/portal/requests/"+proposalRequestID+"?lang="+localized.lang)
		if !strings.Contains(project, `id="pace-queue"`) || strings.Contains(project, receipt.Path) || strings.Contains(project, request.Get("title")) {
			t.Errorf("the %s project queue retained a closed feature", localized.lang)
		}
		if home := mustPage(t, b, "/portal/?lang="+localized.lang); strings.Contains(home, receipt.Path) || strings.Contains(home, request.Get("title")) {
			t.Errorf("the %s home page still lists a closed request as open", localized.lang)
		}
		for _, path := range []string{receipt.Path, "/portal/requests"} {
			status, body, _ := b.request(http.MethodGet, path+"?lang="+localized.lang, nil, "")
			if status != http.StatusOK || !strings.Contains(body, localized.finished) || strings.Contains(body, localized.received) {
				t.Errorf("%s %s did not show the closed request: %d", localized.lang, path, status)
			}
			if path == receipt.Path && (!strings.Contains(body, "<h1>"+request.Get("title")+"</h1>") || !strings.Contains(body, "<dt>"+localized.date+"</dt>") || !strings.Contains(body, localized.zone+", UTC&#43;0")) {
				t.Errorf("%s receipt did not lead with the feature and show its closure date", localized.lang)
			}
		}
	}
	triageSignIn(t, b, "other-pace-customer", "other-pace-workspace", "client")
	if status, body, _ := b.request(http.MethodGet, receipt.Path+"?lang=en", nil, ""); status != http.StatusNotFound ||
		strings.Contains(body, "Request closed") {
		t.Fatalf("another workspace learned the feature status: %d", status)
	}
}

func TestPaceRequestEndedProjectAcceptsOnlyAnExactRetry(t *testing.T) {
	b, order := paceRequestFixture(t)
	form, receipt := submitPaceRequest(t, b, order)
	owner := migrationDB(t)
	if _, err := owner.Exec(t.Context(), `
		INSERT INTO portal_order_ends(order_id,last_month,source,operator_issuer,operator_subject)
		VALUES($1,$2,'operator',$3,'proposal-operator')`,
		order, currentMonth(time.Now()).AddDate(0, -1, 0), b.f.issuer); err != nil {
		t.Fatal("record ended fictional project", err)
	}
	_, rendered, _ := b.request(http.MethodGet, "/portal/requests/new?lang=en", nil, "")
	if strings.Contains(rendered, "Fictional proposal request</option>") {
		t.Fatal("the form still offers a project after its last billed month")
	}
	newFeature := requestForm(t, b)
	newFeature.Set("project_order", order)
	if status, _, _ := b.request(http.MethodPost, "/portal/requests", newFeature, b.site.URL); status != http.StatusConflict {
		t.Fatalf("new feature returned %d for an ended project, want %d", status, http.StatusConflict)
	}
	status, _, headers := b.request(http.MethodPost, "/portal/requests", form, b.site.URL)
	if status != http.StatusSeeOther || receipt != headers.Get("Location") {
		t.Fatalf("a retry after the project ended returned %d and changed its receipt", status)
	}
}

func submitPaceRequest(t *testing.T, b *browserFixture, order string) (url.Values, string) {
	t.Helper()
	form := requestForm(t, b)
	form.Set("project_order", order)
	status, _, headers := b.request(http.MethodPost, "/portal/requests", form, b.site.URL)
	receipt := headers.Get("Location")
	if status != http.StatusSeeOther || receipt == "" {
		t.Fatalf("feature submission returned %d without a usable receipt", status)
	}
	return form, receipt
}

func checkPreviewPaceRequest(t *testing.T, b *browserFixture, demo *pgxpool.Pool, project string) {
	t.Helper()
	enablePaceRequestFixture(t, b)
	var order string
	if err := demo.QueryRow(t.Context(), `SELECT id FROM portal_orders WHERE request_id=$1`, project).Scan(&order); err != nil {
		t.Fatal("read the fictional order", err)
	}
	for _, lang := range []string{"en", "da"} {
		page := mustPage(t, b, "/requests/"+project+"?lang="+lang)
		if !strings.Contains(page, `href="/requests/new?lang=`+lang+`&amp;project=`+project+`"`) {
			t.Fatal("the customer view did not offer the project's own queue")
		}
		add := mustPage(t, b, "/requests/new?lang="+lang+"&project="+project)
		if preselected := workNativeForm(t, add, "requests"); preselected.Get("project_order") != order || preselected.Get("product") != "website" {
			t.Fatalf("the %s customer view did not preselect the project and its product", lang)
		}
	}
	page := mustPage(t, b, "/requests/new?lang=en")
	form := workNativeForm(t, page, "requests")
	form.Set("project_order", order)
	form.Del("request_addon") // The existing-project choice disables these checkboxes in the browser.
	form.Set("product", "app")
	form.Set("title", "Add appointment reminders")
	form.Set("brief", "Let a fictional customer choose a reminder before an appointment.")
	status, _, headers := b.request(http.MethodPost, "/requests", form, b.site.URL)
	if status != http.StatusSeeOther {
		t.Fatalf("the customer view refused its own feature request: %d", status)
	}
	receipt := mustPage(t, b, headers.Get("Location"))
	if !strings.Contains(receipt, "Feature request received") || !strings.Contains(receipt, "Add appointment reminders") {
		t.Fatal("the fictional customer receipt did not show the feature request")
	}
	var selected string
	if err := demo.QueryRow(t.Context(), `SELECT project_order_id FROM portal_requests
 WHERE client_id=$1 AND submission_key=$2`, previewWorkspace, form.Get("submission_key")).Scan(&selected); err != nil || selected != order {
		t.Fatal("the fictional feature did not preserve the exact order in the preview store", err)
	}
}

func TestPaceRequestReceiptExplainsWhenWorkCanStart(t *testing.T) {
	b, order := paceRequestFixture(t)
	_, location := submitPaceRequest(t, b, order)
	path, _, _ := strings.Cut(location, "?")
	const base = "/portal/requests/"
	quote := secret()
	seedTriageRequest(t, b, quote, "New project", time.Now())
	guidance := map[string]string{
		"en": "We review each request before we start. The work requires an active, paid Pace plan.",
		"da": "Vi gennemgår hvert ønske, før vi går i gang. Arbejdet kræver et aktivt, betalt Pace-abonnement.",
	}
	check := func(state string, want int) {
		t.Helper()
		for lang, text := range guidance {
			if got := strings.Count(mustPage(t, b, path+"?lang="+lang), text); got != want {
				t.Errorf("the %s receipt of a %s request explains when work can start %d times, want %d", lang, state, got, want)
			}
		}
	}
	check("new", 1)
	for lang, text := range guidance {
		for _, page := range []string{proposalRequestID, quote} {
			if strings.Contains(mustPage(t, b, base+page+"?lang="+lang), text) {
				t.Errorf("the %s text for a Pace request appeared on another request", lang)
			}
		}
	}

	cancellationFlags(t, b, true, true)
	form := cancellationForm(t, mustPage(t, b, path+"/cancellation?lang=en"))
	if status, _, _ := b.request(http.MethodPost, path+"/cancellation", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("cancelling the request returned %d", status)
	}
	enablePaceRequestFixture(t, b)
	check("cancelled", 0)
}

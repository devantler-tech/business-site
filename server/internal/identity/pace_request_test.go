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

func TestPaceRequestShowsNamedProjectsOnlyInTheirWorkspace(t *testing.T) {
	b := billingFixture(t)
	placeInvoiceOrder(t, b)
	for _, lang := range []string{"en", "da"} {
		status, body, _ := b.request(http.MethodGet, "/portal/requests/new?lang="+lang, nil, "")
		if status != http.StatusOK || strings.Contains(body, `name="project_order"`) {
			t.Fatalf("the %s form exposed the project selector while Pace work was off", lang)
		}
	}
	enablePaceRequestFixture(t, b)
	for _, lang := range []string{"en", "da"} {
		status, body, _ := b.request(http.MethodGet, "/portal/requests/new?lang="+lang, nil, "")
		if status != http.StatusOK || !strings.Contains(body, `name="project_order"`) || !strings.Contains(body, "Fictional proposal request</option>") {
			t.Fatalf("the %s form did not offer the customer's named project", lang)
		}
	}
	triageSignIn(t, b, "other-pace-client", "other-pace-workspace", "client")
	status, body, _ := b.request(http.MethodGet, "/portal/requests/new?lang=en", nil, "")
	if status != http.StatusOK || strings.Contains(body, "Fictional proposal request") || strings.Contains(body, `name="project_order"`) {
		t.Fatal("the second workspace could see the first workspace's project")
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
		!strings.Contains(body, "Pace payment unconfirmed") || strings.Contains(body, "Draft proposals") {
		t.Fatal("operator triage did not distinguish the feature from a new quote")
	}
	draft := proposalForm(t, b)
	draft.Set("expected_version", "0")
	if status, _, _ := b.request(http.MethodPost, operatorRequest+"/proposals", draft, b.site.URL); status != http.StatusConflict {
		t.Fatalf("the draft proposal endpoint returned %d for a feature, want %d", status, http.StatusConflict)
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
	page := mustPage(t, b, "/requests/new?lang=en")
	if !strings.Contains(page, `name="project_order"`) || !strings.Contains(page, `value="`+order+`"`) {
		t.Fatal("the customer view did not offer its existing project")
	}
	form := workNativeForm(t, page, "requests")
	form.Set("project_order", order)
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

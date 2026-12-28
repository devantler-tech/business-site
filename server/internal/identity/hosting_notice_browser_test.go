package identity

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// cspell:words sagen
func TestHostingNoticeIsPublicAndReceivesADurableReference(t *testing.T) {
	b := newBrowserFixture(t)
	const path = "/portal/hosting/report"
	if status, _, _ := b.request(http.MethodGet, path, nil, ""); status != http.StatusNotFound {
		t.Fatalf("the report form was exposed before activation: %d", status)
	}
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-hosting-notices"}, []any{true, true})
	report := url.Values{
		"submission_key": {"AAAAAAAAAAAAAAAAAAAAAAAAAA"},
		"lang":           {"en"},
		"category":       {"other"},
		"location":       {"https://hosted.example.invalid/article?part=4"},
		"reason":         {"The page publishes a private record without permission."},
		"reporter_name":  {"Fictional Reporter"},
		"reporter_email": {"reporter@example.invalid"},
		"confirmed":      {"yes"},
	}
	status, body, headers := b.request(http.MethodGet, path+"?lang=da", nil, "")
	if status != http.StatusOK || headers.Get("Cache-Control") != "no-store" || !strings.Contains(body, "Indberet ulovligt indhold") {
		t.Fatalf("the Danish public report form returned %d", status)
	}
	if !strings.Contains(body, "Den slettes ét år efter, at sagen er afsluttet.") || !strings.Contains(body, "/privacy/\">Privatliv og cookies</a>") {
		t.Fatal("the report form does not say how long a report is kept")
	}
	if status, _, _ := b.request(http.MethodPost, path, report, b.site.URL); status != http.StatusForbidden {
		t.Fatalf("the report form accepted a submission without CSRF: %d", status)
	}
	report.Set("csrf_token", b.csrf(path))
	gotStatus, receipt, _ := b.request(http.MethodPost, path, report, b.site.URL)
	if gotStatus != http.StatusCreated || !strings.Contains(receipt, report.Get("submission_key")) ||
		strings.Contains(receipt, report.Get("reporter_email")) || strings.Contains(receipt, report.Get("location")) {
		t.Fatalf("the native form did not return a private receipt: %d", gotStatus)
	}
	if status, receipt, _ := b.request(http.MethodPost, path, report, b.site.URL); status != http.StatusCreated ||
		!strings.Contains(receipt, report.Get("submission_key")) {
		t.Fatalf("retry did not return the same reference: %d", status)
	}
	var rows int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_issue_reports
WHERE id=$1 AND location=$2`, report.Get("submission_key"), report.Get("location")).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("the submission and retry stored %d notices: %v", rows, err)
	}
	report.Set("reason", "A different explanation sent with the same submission key.")
	if status, _, _ := b.request(http.MethodPost, path, report, b.site.URL); status != http.StatusConflict {
		t.Fatalf("a reused key accepted different report contents: %d", status)
	}

	const inbox = "/portal/operator/hosting-reports"
	triageSignIn(t, b, "fixture-notice-customer", "fixture-notice-workspace", "client")
	if status, body, _ := b.request(http.MethodGet, inbox+"?report="+report.Get("submission_key"), nil, ""); status == http.StatusOK ||
		strings.Contains(body, report.Get("reporter_email")) {
		t.Fatalf("a customer could read the operator report: %d", status)
	}
	triageSignIn(t, b, "fixture-notice-operator", "operator-workspace", "operator")
	status, body, _ = b.request(http.MethodGet, inbox, nil, "")
	if status != http.StatusOK || !strings.Contains(body, "hosted.example.invalid") || strings.Contains(body, report.Get("reporter_email")) {
		t.Fatalf("the operator's report inbox was unavailable or disclosed contact details: %d", status)
	}
	status, body, _ = b.request(http.MethodGet, inbox+"?report="+report.Get("submission_key"), nil, "")
	if status != http.StatusOK || !strings.Contains(body, report.Get("reporter_email")) ||
		!strings.Contains(body, report.Get("location")) || strings.Contains(body, `href="`+report.Get("location")+`"`) ||
		!strings.Contains(body, "The page publishes a private record without permission.") {
		t.Fatalf("the operator could not read the recorded report as plain text: %d", status)
	}
}

func TestHostingNoticeProtectsAnonymousReporting(t *testing.T) {
	b := newBrowserFixture(t)
	const path = "/portal/hosting/report"
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-hosting-notices"}, []any{true, true})
	if status, _, _ := b.request(http.MethodGet, path, nil, ""); status != http.StatusOK {
		t.Fatalf("the public report form returned %d", status)
	}
	report := url.Values{
		"csrf_token":     {b.csrf(path)},
		"submission_key": {"BBBBBBBBBBBBBBBBBBBBBBBBBB"},
		"lang":           {"en"},
		"category":       {"other"},
		"location":       {"https://hosted.example.invalid/reportable-item"},
		"reason":         {"The notice describes the material without copying it."},
		"confirmed":      {"yes"},
	}
	if status, _, _ := b.request(http.MethodPost, path, report, b.site.URL); status != http.StatusBadRequest {
		t.Fatalf("an ordinary notice accepted missing name and email: %d", status)
	}
	report.Set("category", "child-safety")
	report.Set("location", "file:///local/item")
	if status, _, _ := b.request(http.MethodPost, path, report, b.site.URL); status != http.StatusBadRequest {
		t.Fatalf("the report accepted a non-web source address: %d", status)
	}
	report.Set("location", "https://hosted.example.invalid/reportable-item")
	if status, _, _ := b.request(http.MethodPost, path, report, b.site.URL); status != http.StatusCreated {
		t.Fatalf("a child-safety report required identifying details: %d", status)
	}
	if status, body, _ := b.request(http.MethodGet, "/portal/operator/hosting-reports", nil, ""); status == http.StatusOK ||
		strings.Contains(body, report.Get("location")) {
		t.Fatalf("an anonymous reporter could read the operator report inbox: %d", status)
	}
}

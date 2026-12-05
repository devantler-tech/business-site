package identity

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Check the added draft status in its exact position before using the frozen
// body reference for the rest of the request page.
func checkTriageOfferFollowUp(markup, lang string, expected bool) (string, error) {
	const id = `id="offer-follow-up"`
	if !expected {
		if strings.Contains(markup, id) {
			return "", errors.New("unexpected offer follow-up in the triage inventory")
		}
		return markup, nil
	}
	label, action, since := "Offer follow-up", "Share the current draft", "Since"
	if lang == "da" {
		label, action, since = "Status for tilbuddet", "Del det aktuelle udkast", "Siden"
	}
	const received = "    <dd><time datetime=\"2026-10-01T12:00:00.000123Z\">2026-10-01 12:00</time></dd>\n  </div>"
	const brief = "\n  <div class=\"request-detail-brief\">"
	const shareTime = `<time datetime="2026-10-01T12:00:00Z">2026-10-01 12:00</time> UTC`
	followUp := "\n  <div " + id + ">\n    <dt>" + label + "</dt>\n    <dd>" + action +
		"<br> " + since + " " + shareTime + "</dd>\n  </div>"
	insert := received + followUp + brief
	if strings.Count(markup, id) != 1 || strings.Count(markup, insert) != 1 {
		return "", errors.New("offer follow-up differs from its independent reference")
	}
	return strings.Replace(markup, insert, received+brief, 1), nil
}

func TestContactMaintenanceRejectsAlteredOfferFollowUp(t *testing.T) {
	pages, err := renderedMaintenancePages("triage.html")
	states := maintenanceCases["triage.html"]
	if err != nil || len(pages) != 2*len(states) {
		t.Fatal("actual triage inventory unavailable", err)
	}
	for i, page := range pages {
		if states[i%len(states)] != "sharing" {
			continue
		}
		for _, replacement := range []string{`id="wrong-status"`, `id="offer-follow-up" hidden`, `id="offer-follow-up" id="offer-follow-up"`} {
			bad := strings.Replace(page.markup, `id="offer-follow-up"`, replacement, 1)
			if bad == page.markup || checkMaintenanceInventoryPage("triage.html", i, bad, *maintenanceTask) == nil {
				t.Fatal("the complete page accepted altered offer follow-up")
			}
		}
	}
}

func TestOperatorSeesAnUnansweredOfferAndItsShareTime(t *testing.T) {
	b := acceptanceFixture(t)
	var shared time.Time
	if err := b.pool.QueryRow(t.Context(), `SELECT recorded_at FROM portal_proposal_visibility
 WHERE request_id=$1 AND action='share'`, proposalRequestID).Scan(&shared); err != nil {
		t.Fatal(err)
	}
	path := "/portal/requests/" + proposalRequestID
	customer := mustPage(t, b, path+"?lang=en")
	if strings.Contains(customer, "offer-follow-up") {
		t.Fatal("the customer sees internal follow-up")
	}
	b.signOut()
	b.as("proposal-operator")
	b.finish(b.start())
	for lang, copy := range map[string]string{
		"en": "Waiting for customer decision",
		"da": "Afventer kundens svar",
	} {
		status, body, _ := b.request(http.MethodGet, "/portal/operator/requests/"+proposalRequestID+"?lang="+lang, nil, "")
		if status != http.StatusOK || !strings.Contains(body, copy) ||
			!strings.Contains(body, `datetime="`+shared.UTC().Format(time.RFC3339)+`"`) {
			t.Fatalf("%s follow-up did not show the actual share time and customer wait: %d", lang, status)
		}
	}
	draft := proposalForm(t, b)
	draft.Set("expected_version", "1")
	draft.Set("scope", "A different fictional scope")
	saveFixtureProposal(t, b, draft)
	body := mustPage(t, b, "/portal/operator/requests/"+proposalRequestID+"?lang=en")
	if !strings.Contains(body, "Share the current draft") || strings.Contains(body, "Waiting for customer decision") ||
		!strings.Contains(body, "Time to first shared offer") {
		t.Fatal("an unshared replacement still left the operator waiting on the customer")
	}
}

func TestFirstOfferTurnaroundUsesRecordedStageTimes(t *testing.T) {
	submitted := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	page := triagePageData{
		pageData:       pageData{Lang: "da"},
		SharingEnabled: true,
		Requests:       []projectRequest{{Submitted: submitted}},
	}
	for _, trial := range []struct {
		age  time.Duration
		want string
	}{
		{-time.Second, ""},
		{0, "Under 1 min"},
		{29 * time.Minute, "29 min"},
		{62 * time.Minute, "1 t 02 min"},
		{51 * time.Hour, "2 d 3 t"},
	} {
		page.Visibility.FirstShared = submitted.Add(trial.age)
		if got := page.FirstOfferTurnaround(); got != trial.want {
			t.Errorf("first share after %v: got %q, want %q", trial.age, got, trial.want)
		}
	}
}

package identity

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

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

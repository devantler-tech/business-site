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
	const shareTime = `<time datetime="2026-10-01T12:00:00.000123Z">2026-10-01 14:00 CEST</time>`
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
	shareTime := `<time datetime="` + shared.UTC().Format(time.RFC3339Nano) + `">` +
		shared.In(copenhagen).Format("2006-01-02 15:04 MST") + `</time>`
	for lang, copy := range map[string]struct{ status, timing, firstShare string }{
		"en": {"Waiting for customer decision", "Time between milestones", "Time to first shared offer"},
		"da": {"Afventer kundens svar", "Tid mellem milepæle", "Tid til første delte tilbud"},
	} {
		status, body, _ := b.request(http.MethodGet, "/portal/operator/requests/"+proposalRequestID+"?lang="+lang, nil, "")
		if status != http.StatusOK || !strings.Contains(body, copy.status) ||
			!strings.Contains(body, shareTime) {
			t.Fatalf("%s follow-up did not show the actual share time and customer wait: %d", lang, status)
		}
		before, after, found := strings.Cut(body, "<details class=\"request-timing\">\n<summary>"+copy.timing+"</summary>")
		timings, rest, closed := strings.Cut(after, "</details>")
		if !found || !closed || !strings.Contains(before, `id="project"`) ||
			!strings.Contains(rest, `id="offer-editor-title"`) ||
			!strings.Contains(timings, "<dt>"+copy.firstShare+"</dt>") {
			t.Fatalf("%s timing must be available in a closed disclosure on Project before the editor", lang)
		}
	}
	draft := proposalForm(t, b)
	draft.Set("expected_version", "1")
	draft.Set("scope", "A different fictional scope")
	saveFixtureProposal(t, b, draft)
	body := mustPage(t, b, "/portal/operator/requests/"+proposalRequestID+"?lang=en")
	if !strings.Contains(body, "Share version 2 for review") || !strings.Contains(body, "Waiting for customer decision") ||
		!strings.Contains(body, shareTime) || !strings.Contains(body, "Time to first shared offer") {
		t.Fatal("the private draft hid the active offer or its share time")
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

func TestOperatorSeesHowLongTheSharedOfferTookToBecomeAnOrder(t *testing.T) {
	b := billingFixture(t)
	placeInvoiceOrder(t, b)
	clientPath := "/portal/requests/" + proposalRequestID
	if body := mustPage(t, b, clientPath+"?lang=en"); strings.Contains(body, "offer-to-order") {
		t.Fatal("the customer sees internal offer timing")
	}
	b.signOut()
	b.as("proposal-operator")
	b.finish(b.start())
	for lang, label := range map[string]string{
		"en": "Shared offer to order", "da": "Fra delt tilbud til bestilling",
	} {
		status, body, _ := b.request(http.MethodGet, "/portal/operator/requests/"+proposalRequestID+"?lang="+lang, nil, "")
		if status != http.StatusOK || strings.Count(body, `id="offer-to-order"`) != 1 ||
			!strings.Contains(body, "<dt>"+label+"</dt>") {
			t.Fatalf("%s operator page did not show how long the recorded order took: %d", lang, status)
		}
	}
}

func TestOfferToOrderTurnaroundUsesTheRecordedShareForTheOrder(t *testing.T) {
	shared := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for _, trial := range []struct {
		name   string
		change func(*triagePageData)
		want   string
	}{
		{name: "matched accepted offer", want: "2 h 15 min"},
		{name: "different acceptance", change: func(p *triagePageData) { p.Order.Acceptance = "missing" }},
		{name: "different sharing event", change: func(p *triagePageData) { p.Acceptances[1].Event = 2 }},
		{name: "different offer version", change: func(p *triagePageData) { p.Order.Version = 1 }},
		{name: "order before acceptance", change: func(p *triagePageData) { p.Order.Placed = shared }},
		{name: "billing paused", change: func(p *triagePageData) { p.BillingEnabled = false }},
	} {
		t.Run(trial.name, func(t *testing.T) {
			page := triagePageData{
				SharingEnabled: true,
				BillingEnabled: true,
				Visibility: proposalVisibility{
					FirstShared: shared.Add(-48 * time.Hour),
					Active:      3,
					Shared: map[int]*proposalShare{
						1: {Event: 1, Recorded: shared.Add(-48 * time.Hour)},
						2: {Event: 3, Recorded: shared},
						3: {Event: 5, Recorded: shared.Add(96 * time.Hour)},
					},
				},
				Acceptances: []proposalAcceptance{
					{ID: "previous", Event: 1, Recorded: shared.Add(-24 * time.Hour), Proposal: projectProposal{Version: 1}},
					{ID: "ordered", Event: 3, Recorded: shared.Add(time.Hour), Proposal: projectProposal{Version: 2}},
				},
				Order: &projectOrder{Acceptance: "ordered", Version: 2, Placed: shared.Add(2*time.Hour + 15*time.Minute)},
			}
			if trial.change != nil {
				trial.change(&page)
			}
			if got := page.OfferToOrderTurnaround(); got != trial.want {
				t.Fatalf("order timing = %q, want %q", got, trial.want)
			}
		})
	}
}

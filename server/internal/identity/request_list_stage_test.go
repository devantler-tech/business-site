package identity

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestRequestListStagesHonorRequestAvailability(t *testing.T) {
	b := acceptanceFixture(t)
	requests := []projectRequest{{ID: proposalRequestID}}
	acceptanceFlags(t, b, true, false, true, true, false, false)
	stages, err := b.svc.readRequestStages(t.Context(), "private-client-key", requests)
	if !errors.Is(err, ErrDenied) || stages != nil {
		t.Fatal("closed requests gate released list stages")
	}
}

func TestCustomerRequestListShowsRecordedStage(t *testing.T) {
	t.Run("declined offer", func(t *testing.T) {
		b := acceptanceFixture(t)
		form := acceptanceForm(t, b)
		path := "/portal/requests/" + proposalRequestID + "/proposal-decline"
		if status, _, _ := b.request(http.MethodPost, path, form, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("decline returned %d", status)
		}
		assertRequestListStage(t, b, "en", "Proposal declined")
		assertRequestListStage(t, b, "da", "Tilbud afvist")

		customer := b.client
		triageSignIn(t, b, "request-stage-operator", "operator-workspace", "operator")
		saveVisibility(t, b, visibilityForm(t, b, "1", "1", "1", "withdraw"))
		operator := b.client
		b.client = customer
		assertRequestListStage(t, b, "en", "Proposal withdrawn")
		assertRequestListStage(t, b, "da", "Tilbud trukket tilbage")
		details := mustPage(t, b, "/portal/requests/"+proposalRequestID+"?lang=en")
		if !strings.Contains(details, "<h2>Proposal withdrawn</h2>") {
			t.Fatal("the request details did not show the withdrawn offer")
		}

		b.client = operator
		saveFixtureProposal(t, b, proposalForm(t, b))
		saveVisibility(t, b, visibilityForm(t, b, "2", "2", "2", "share"))
		b.client = customer
		assertRequestListStage(t, b, "en", "Proposal ready for review")
	})
	t.Run("proposal", func(t *testing.T) {
		b := acceptanceFixture(t)
		assertRequestListStage(t, b, "en", "Proposal ready for review")
		assertRequestListStage(t, b, "da", "Tilbud klar til gennemgang")

		form := acceptanceForm(t, b)
		if status, _, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/proposal-acceptance", form, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("acceptance returned %d", status)
		}
		assertRequestListStage(t, b, "en", "Proposal accepted")
		assertRequestListStage(t, b, "da", "Tilbud accepteret")

		customer := b.client
		triageSignIn(t, b, "request-stage-operator", "operator-workspace", "operator")
		draft := proposalForm(t, b)
		draft.Set("scope", "Revised fictional scope")
		saveFixtureProposal(t, b, draft)
		operator := b.client
		b.client = customer
		assertRequestListStage(t, b, "en", "Proposal accepted")
		assertRequestListStage(t, b, "da", "Tilbud accepteret")

		b.client = operator
		saveVisibility(t, b, visibilityForm(t, b, "1", "2", "2", "share"))

		b.client = customer
		assertRequestListStage(t, b, "en", "Proposal ready for review")

		acceptanceFlags(t, b, true, true, true, true, false, false)
		assertRequestListStage(t, b, "en", "Request received")

		triageSignIn(t, b, "separate-list-client", "separate-list-workspace", "client")
		status, body, _ := b.request(http.MethodGet, "/portal/requests?lang=en", nil, "")
		if status != http.StatusOK || strings.Contains(body, proposalRequestID) || strings.Contains(body, "Proposal accepted") {
			t.Errorf("another workspace received the request or its stage: status %d", status)
		}
	})
	t.Run("order", func(t *testing.T) {
		b, _, _ := danishOrderFixture(t)
		assertRequestListStage(t, b, "en", "Order recorded")
		assertRequestListStage(t, b, "da", "Bestilling registreret")

		withdraw(t, b)
		assertRequestListStage(t, b, "en", "Order withdrawn")
		assertRequestListStage(t, b, "da", "Fortrydelse registreret")
	})
}

func assertRequestListStage(t *testing.T, b *browserFixture, lang, label string) {
	t.Helper()
	status, body, headers := b.request(http.MethodGet, "/portal/requests?lang="+lang, nil, "")
	if status != http.StatusOK || headers.Get("Cache-Control") != "no-store" {
		t.Fatalf("%s list returned %d or lost private caching", lang, status)
	}
	_, after, found := strings.Cut(body, `href="/portal/requests/`+proposalRequestID+"?lang="+lang+`"`)
	row, _, closed := strings.Cut(after, "</li>")
	if !found || !closed || !strings.Contains(row, `class="request-list-status">`+label+`</span>`) {
		t.Errorf("%s request list is missing its %q status", lang, label)
	}
	if strings.Contains(body, "A fictional first iteration") || strings.Contains(body, "Revised fictional scope") {
		t.Error("proposal content appeared in the request list")
	}
}

func TestCustomerRequestStatusFollowsTheCurrentRevision(t *testing.T) {
	for _, tc := range []struct {
		name          string
		previousLabel string
		previousEvent string
	}{
		{name: "declined", previousLabel: "Proposal declined", previousEvent: "1"},
		{name: "withdrawn", previousLabel: "Proposal withdrawn", previousEvent: "2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := acceptanceFixture(t)
			path := "/portal/requests/" + proposalRequestID
			customer := b.client

			triageSignIn(t, b, "request-revision-stage-operator", "operator-workspace", "operator")
			operator := b.client
			if tc.name == "withdrawn" {
				saveVisibility(t, b, visibilityForm(t, b, "1", "1", "1", "withdraw"))
			}
			b.client = customer
			if tc.name == "declined" {
				if status, _, _ := b.request(http.MethodPost, path+"/proposal-decline", acceptanceForm(t, b), b.site.URL); status != http.StatusSeeOther {
					t.Fatalf("decline returned %d", status)
				}
			}
			assertRequestListStage(t, b, "en", tc.previousLabel)

			edit := path + "/edit"
			if status, _, _ := b.request(http.MethodPost, edit, revisionForm(t, b, edit), b.site.URL); status != http.StatusSeeOther {
				t.Fatalf("revision returned %d", status)
			}
			for _, translation := range []struct{ lang, label string }{
				{"en", "Request updated"},
				{"da", "Forespørgsel ændret"},
			} {
				assertRequestListStage(t, b, translation.lang, translation.label)
				details := mustPage(t, b, path+"?lang="+translation.lang)
				if !strings.Contains(details, "<h2>"+translation.label+"</h2>") {
					t.Errorf("%s request details did not show %q", translation.lang, translation.label)
				}
			}

			b.client = operator
			draft := proposalForm(t, b)
			draft.Set("request_revision", "1")
			saveFixtureProposal(t, b, draft)
			saveVisibility(t, b, visibilityForm(t, b, tc.previousEvent, "2", "2", "share"))
			b.client = customer
			assertRequestListStage(t, b, "en", "Proposal ready for review")
		})
	}
}

// TestOrderShowsACompletedProject covers the home page, the request list and the order page.
func TestOrderShowsACompletedProject(t *testing.T) {
	b, _, _ := danishOrderFixture(t)
	if _, err := b.pool.Exec(t.Context(), `INSERT INTO portal_order_completions(order_id,operator_issuer,operator_subject)
 SELECT id,'https://fixture.invalid','fixture-operator' FROM portal_orders`); err != nil {
		t.Fatal(err)
	}
	for lang, label := range map[string]string{"en": "Delivered, hosting runs", "da": "Leveret, hosting kører"} {
		assertRequestListStage(t, b, lang, label)
		for _, path := range []string{"/portal/", "/portal/requests/" + proposalRequestID} {
			page := mustPage(t, b, path+"?lang="+lang)
			if !strings.Contains(page, label) || strings.Contains(page, "Order recorded") || strings.Contains(page, "Bestilling registreret") {
				t.Errorf("%s in %s does not show delivery with running hosting", path, lang)
			}
		}
	}
}

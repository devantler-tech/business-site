package identity

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

func signUpLimitRequest() projectRequest {
	return projectRequest{Key: secret(), Product: "website", Title: "A bakery website", Brief: "Opening hours and prices"}
}

// markSignedUp makes the fixture's workspace one that its customer opened.
func markSignedUp(t *testing.T) {
	t.Helper()
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_workspace_settings(workspace_id,display_name,signed_up_at) VALUES('private-client-key','Ada Example',now())
 ON CONFLICT(workspace_id) DO UPDATE SET signed_up_at=excluded.signed_up_at`)
}

func TestNewCustomerCanHaveThreeOpenRequests(t *testing.T) {
	b := cancellationFixture(t) // It has one open request.
	p := enroll(t, b.svc, b.f, "new-customer", "private-client-key", "client")
	markSignedUp(t)
	var last projectRequest
	for open := 2; open <= signUpRequestLimit; open++ {
		last = signUpLimitRequest()
		if _, err := b.svc.persistRequest(t.Context(), p, last, nil); err != nil {
			t.Fatalf("request %d was refused: %v", open, err)
		}
	}
	next := signUpLimitRequest()
	if _, err := b.svc.persistRequest(t.Context(), p, next, nil); !errors.Is(err, errSignUpRequestLimit) {
		t.Fatalf("request %d: %v", signUpRequestLimit+1, err)
	}
	if _, err := b.svc.persistRequest(t.Context(), p, last, nil); err != nil {
		t.Errorf("sending a saved request again gives no receipt: %v", err)
	}
	c, err := b.svc.readCancellation(t.Context(), p, proposalRequestID, "en", nil)
	if err == nil {
		err = b.svc.cancelRequest(t.Context(), p, proposalRequestID, "en", c.Key, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.svc.persistRequest(t.Context(), p, next, nil); err != nil {
		t.Errorf("the closed request still counts: %v", err)
	}
}

func TestInvitedCustomerHasNoLimitOfThree(t *testing.T) {
	b := cancellationFixture(t)
	p := enroll(t, b.svc, b.f, "invited-customer", "private-client-key", "client")
	for range signUpRequestLimit + 1 {
		if _, err := b.svc.persistRequest(t.Context(), p, signUpLimitRequest(), nil); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFirstOrderEndsTheNewCustomerLimit(t *testing.T) {
	b := billingFixture(t)
	p := enroll(t, b.svc, b.f, "new-customer", "private-client-key", "client")
	markSignedUp(t)
	for range signUpRequestLimit - 1 {
		if _, err := b.svc.persistRequest(t.Context(), p, signUpLimitRequest(), nil); err != nil {
			t.Fatal(err)
		}
	}
	next := signUpLimitRequest()
	if _, err := b.svc.persistRequest(t.Context(), p, next, nil); !errors.Is(err, errSignUpRequestLimit) {
		t.Fatalf("before the order: %v", err)
	}
	fundFixtureRequest(t, proposalRequestID)
	// The rule for hosting customers answers now, like in every other workspace.
	if _, err := b.svc.persistRequest(t.Context(), p, next, nil); !errors.Is(err, errRequestInProgress) {
		t.Errorf("after the order: %v", err)
	}
}

func TestNewCustomerReadsWhyARequestWasRefused(t *testing.T) {
	b := cancellationFixture(t)
	markSignedUp(t)
	for lang, want := range map[string]string{
		"en": "You can have 3 open requests at a time until your first order.",
		"da": "Du kan have 3 åbne forespørgsler ad gangen, indtil du har bestilt noget.",
	} {
		p := enroll(t, b.svc, b.f, "fills-"+lang, "private-client-key", "client")
		for {
			if _, err := b.svc.persistRequest(t.Context(), p, signUpLimitRequest(), nil); errors.Is(err, errSignUpRequestLimit) {
				break
			} else if err != nil {
				t.Fatal(err)
			}
		}
		form := requestForm(t, b)
		form.Set("lang", lang)
		status, page, _ := b.request(http.MethodPost, "/portal/requests", form, b.site.URL)
		if status != http.StatusConflict || !strings.Contains(page, want) || !strings.Contains(page, form.Get("brief")) {
			t.Errorf("%s: %d, and the page doesn't explain it or lost the text", lang, status)
		}
	}
}

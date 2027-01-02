package identity

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

// signUpLimitRequest is a request of its own: the same words again would be a second send.
func signUpLimitRequest() projectRequest {
	key := secret()
	return projectRequest{Key: key, Product: "website", Title: "A bakery website " + key, Brief: "Opening hours and prices"}
}

// markSignedUp makes the fixture's workspace one that its customer opened.
func markSignedUp(t *testing.T, workspace string) {
	t.Helper()
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_workspaces(id) VALUES($1) ON CONFLICT DO NOTHING`, workspace)
	fixtureExec(t, owner, `INSERT INTO portal_workspace_settings(workspace_id,display_name,signed_up_at) VALUES($1,'Ada Example',now())
 ON CONFLICT(workspace_id) DO UPDATE SET signed_up_at=excluded.signed_up_at`, workspace)
}

func TestNewCustomerCanHaveThreeOpenRequests(t *testing.T) {
	b := cancellationFixture(t) // It has one open request.
	p := enroll(t, b.svc, b.f, "new-customer", "private-client-key", "client")
	markSignedUp(t, "private-client-key")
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
	markSignedUp(t, "private-client-key")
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
	markSignedUp(t, "private-client-key")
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
		if status != http.StatusConflict || !strings.Contains(page, want) || !strings.Contains(page, form.Get("brief")) || !strings.Contains(page, `data-unsaved="true"`) {
			t.Errorf("%s: %d, and the page doesn't explain it, lost the text or doesn't say it is unsaved", lang, status)
		}
	}
}

// Agents only work on projects that somebody ordered, paid for and approved.
func TestNewCustomersRequestStartsNoWork(t *testing.T) {
	q := newQueueFixture(t)
	p := enroll(t, q.svc, q.f, "new-customer", "new-workspace", "client")
	markSignedUp(t, "new-workspace")
	saved, err := q.svc.persistRequest(t.Context(), p, signUpLimitRequest(), nil)
	if err != nil {
		t.Fatal(err)
	}
	q.target(t, saved.ID, fixtureRepository+"-new")
	if _, err := q.svc.prepareWorkApproval(t.Context(), q.operator, saved.ID); err == nil {
		t.Error("work without an order can be approved")
	}
	// The queue is open: it serves the project that has all of it, and nothing more.
	q.release(t, q.claims(t, proposalRequestID, ""), "ready")
	q.idle(t, "a new customer's request")
}

func TestOperatorFindsRequestsFromNewCustomers(t *testing.T) {
	b := signUpFixture(t, noAccounts)
	const inbox = "/portal/operator/requests?lang=en"
	flags := func(signUp bool) {
		setFixturePortalFlags(t, b, []string{"portal-identity", "portal-requests", "portal-triage", "portal-sign-up"}, []any{true, true, true, signUp})
	}
	flags(true)
	seedTriageRequest(t, b, thirdFixtureRequest, "From a new customer", otherSent)
	fixtureExec(t, b.pool, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief,submitted_at)
 VALUES($1,'invited-workspace',$1,'app','From an invited customer','Fictional brief',$2)`, otherFixtureRequest, otherSent)
	markSignedUp(t, "private-client-key")
	triageSignIn(t, b, "inbox-operator", "operator-workspace", "operator")
	page := mustPage(t, b, inbox)
	if strings.Count(page, "<span>New customer</span>") != 1 || !strings.Contains(page, "From an invited customer") {
		t.Error("the inbox doesn't mark exactly the new customer's request")
	}
	page = mustPage(t, b, inbox+"&offer=new-customer")
	if !strings.Contains(page, "From a new customer") || strings.Contains(page, "From an invited customer") {
		t.Error("the filter doesn't show exactly the new customer's request")
	}
	fixtureExec(t, migrationDB(t), archiveListedProject, thirdFixtureRequest)
	if strings.Contains(mustPage(t, b, inbox+"&offer=new-customer"), "From a new customer") {
		t.Error("a closed project still counts as a new customer's request")
	}
	// Nobody needs the choice before sign-up opens.
	flags(false)
	if strings.Contains(mustPage(t, b, inbox), "new-customer") {
		t.Error("the filter is shown while sign-up is off")
	}
}

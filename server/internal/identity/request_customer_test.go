package identity

// cspell:words bageri hvem spørger

import (
	"errors"
	"strings"
	"testing"
)

func TestAProjectThatWaitsSaysWhoIsAsking(t *testing.T) {
	b := sharingFixture(t)
	const detail = "/portal/operator/requests/" + proposalRequestID
	if strings.Contains(mustPage(t, b, detail+"?lang=en"), "request-customer") {
		t.Error("the page shows the customer while the setting is off")
	}
	customerIntroductionFlags(t, b, true)
	if page := mustPage(t, b, detail+"?lang=en"); !strings.Contains(page, "Who is asking?") || !strings.Contains(page, "We don’t know yet: name, email address, what they do.") {
		t.Error("the page does not say what is missing about a customer from before the question")
	}

	fixtureExec(t, migrationDB(t), `INSERT INTO portal_contacts(client_id,name,email,company,revision,billing_country,cvr,street,zip,city)
 VALUES('private-client-key','Ada <b>Example</b>','ada@example.invalid','Et bageri',1,'DK','12345678','Testvej 1','1000','Testby')`)
	page := mustPage(t, b, detail+"?lang=en")
	for _, shown := range []string{"Name: Ada &lt;b&gt;Example&lt;/b&gt;", "Company: Et bageri", "CVR: 12345678", "Email: ada@example.invalid", "We don’t know yet: what they do."} {
		if !strings.Contains(page, shown) {
			t.Errorf("the project page does not show %q", shown)
		}
	}
	if !strings.Contains(mustPage(t, b, detail+"?lang=da"), "Hvem spørger?") {
		t.Error("the Danish page does not say who asks")
	}

	// Sharing the offer is the approval. Nothing else is asked first.
	saveVisibility(t, b, visibilityForm(t, b, "0", "1", "1", "share"))
	if strings.Contains(mustPage(t, b, detail+"?lang=en"), "request-customer") {
		t.Error("a project with a shared offer still waits for the operator")
	}
}

func TestOnlyAnOperatorReadsWhoIsAsking(t *testing.T) {
	b := sharingFixture(t)
	client := enroll(t, b.svc, b.f, "other-customer", "private-client-key", "client")
	if got, err := b.svc.readRequestCustomer(t.Context(), client, projectRequest{ID: proposalRequestID}, "en"); !errors.Is(err, ErrDenied) || got != nil {
		t.Fatalf("a customer read %+v: %v", got, err)
	}
}

func TestAClosedRequestIsNotLookedAt(t *testing.T) {
	b := sharingFixture(t)
	customerIntroductionFlags(t, b, true)
	triageSignIn(t, b, "waiting-customer", "private-client-key", "client")
	for _, closed := range []bool{false, true} {
		if closed {
			fixtureExec(t, migrationDB(t), `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject) VALUES($1,'private-client-key','i','s')`, proposalRequestID)
		}
		if waits := strings.Contains(mustPage(t, b, "/portal/requests/"+proposalRequestID+"?lang=en"), "We look at your project first"); waits == closed {
			t.Errorf("a request with closed=%t says that we look at it first: %t", closed, waits)
		}
	}
}

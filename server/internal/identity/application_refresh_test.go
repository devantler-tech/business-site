package identity

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

const (
	refreshedApplicationTitle   = "KHoist handbook"
	refreshedApplicationAddress = "https://handbook.example.test/"
)

func refreshedApplicationFile() string {
	original := internalApplications[0]
	return strings.NewReplacer(original.Title, refreshedApplicationTitle, original.Address, refreshedApplicationAddress).Replace(khoistApplicationFile)
}

func registerApplicationForRefresh(t *testing.T) (*browserFixture, internalRegistration) {
	t.Helper()
	b := registrationFixture(t)
	grantCompanyWorkspaceFixture(t)
	allowOrderConfirmation(t, b)
	registerFromFile(t, b, khoistApplicationFile, 1)
	state := registered(t, b)
	if state.Order == "" || state.Acceptance == "" || !state.TakenOver {
		t.Fatal("the application did not complete its initial registration")
	}
	return b, state
}

type applicationCommercialRecords struct {
	Request, Order, Acceptance, Proposal string
}

func readApplicationCommercialRecords(t *testing.T, b *browserFixture, id string) applicationCommercialRecords {
	t.Helper()
	var records applicationCommercialRecords
	var requests, orders, acceptances, proposals, ended int
	err := b.pool.QueryRow(t.Context(), `SELECT to_jsonb(q)::text,to_jsonb(o)::text,to_jsonb(a)::text,to_jsonb(p)::text,
 (SELECT count(*) FROM portal_requests WHERE client_id=q.client_id),
 (SELECT count(*) FROM portal_orders WHERE client_id=q.client_id),
 (SELECT count(*) FROM portal_proposal_acceptances WHERE client_id=q.client_id),
 (SELECT count(*) FROM portal_proposals WHERE client_id=q.client_id),
 (SELECT count(*) FROM portal_order_ends WHERE order_id=o.id)+
 (SELECT count(*) FROM portal_order_withdrawals WHERE order_id=o.id)+
 (SELECT count(*) FROM portal_request_closures WHERE (request_id,client_id)=(q.id,q.client_id))
 FROM portal_requests q JOIN portal_orders o ON (o.request_id,o.client_id)=(q.id,q.client_id)
 JOIN portal_proposal_acceptances a ON (a.id,a.request_id,a.client_id)=(o.acceptance_id,q.id,q.client_id)
 JOIN portal_proposals p ON (p.request_id,p.client_id,p.version)=(a.request_id,a.client_id,a.proposal_version)
 WHERE q.id=$1`, id).Scan(&records.Request, &records.Order, &records.Acceptance, &records.Proposal,
		&requests, &orders, &acceptances, &proposals, &ended)
	if err != nil {
		t.Fatal(err)
	}
	if requests != 1 || orders != 1 || acceptances != 1 || proposals != 1 || ended != 0 {
		t.Fatalf("expected one open order for the original request and offer: requests=%d orders=%d acceptances=%d proposals=%d ended=%d",
			requests, orders, acceptances, proposals, ended)
	}
	return records
}

func checkApplicationRequestDetails(t *testing.T, b *browserFixture, path, title, brief string) {
	t.Helper()
	page := mustPage(t, b, path+"?lang=en")
	if !strings.Contains(page, "<h1>"+title+"</h1>") || !strings.Contains(page, `<dd class="request-brief">`+brief+`</dd>`) {
		t.Errorf("the request page %s did not show %q and its current brief", path, title)
	}
}

func TestInternalOrderRegistrationRefreshesApplicationDetails(t *testing.T) {
	b, state := registerApplicationForRefresh(t)
	before := readApplicationCommercialRecords(t, b, state.Request)
	operatorPath := "/portal/operator/requests/" + state.Request
	original := internalApplications[0]
	checkApplicationRequestDetails(t, b, operatorPath, original.Title, original.brief())
	stale := workNativeForm(t, mustPage(t, b, operatorPath+"?edit=project&lang=en"), "requests/"+state.Request+"/edit")
	stale.Set("title", "An outdated title")

	registerFromFile(t, b, refreshedApplicationFile(), 2)
	if code, _, _ := b.request(http.MethodPost, operatorPath+"/edit", stale, b.site.URL); code != http.StatusConflict {
		t.Errorf("an old editor overwrote the registered application title: %d", code)
	}
	brief := internalApplicationBrief + "\n\n" + refreshedApplicationAddress
	checkApplicationRequestDetails(t, b, operatorPath, refreshedApplicationTitle, brief)
	if after := readApplicationCommercialRecords(t, b, state.Request); after != before {
		t.Error("refresh changed the original request, order, acceptance or accepted proposal")
	}

	const overview = "/portal/operator?lang=en"
	if status, _, _ := b.request(http.MethodPost, companyEnterPath+"?lang=en", url.Values{
		"csrf_token": {b.csrf(overview)},
	}, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the operator could not open the company workspace: %d", status)
	}
	companyPath := "/portal/requests/" + state.Request
	checkApplicationRequestDetails(t, b, companyPath, refreshedApplicationTitle, brief)

	registerFromFile(t, b, "applications: []\n", 1)
	checkApplicationRequestDetails(t, b, companyPath, refreshedApplicationTitle, brief)
	if after := readApplicationCommercialRecords(t, b, state.Request); after != before {
		t.Error("removing the declaration changed the original request, order, acceptance or accepted proposal")
	}
}

func TestInternalOrderRegistrationKeepsApplicationDetailsWhenDeclarationMoves(t *testing.T) {
	b, state := registerApplicationForRefresh(t)
	before := readApplicationCommercialRecords(t, b, state.Request)
	const otherRepository = "devantler-tech/another-application"
	applications, mistakes := readApplicationFiles(t.Context(), fixtureFiles{
		names: []string{otherRepository},
		files: map[string]string{otherRepository: refreshedApplicationFile()},
	})
	if len(mistakes) != 0 || len(applications) != 1 || applications[0].Repository != otherRepository {
		t.Fatal("the fixture did not read the moved declaration")
	}
	if err := b.svc.registerInternalApplications(t.Context(), applications); err != nil && !errors.Is(err, errRegistrationWaits) {
		t.Fatal(err)
	}
	original := internalApplications[0]
	checkApplicationRequestDetails(t, b, "/portal/operator/requests/"+state.Request, original.Title, original.brief())
	if after := readApplicationCommercialRecords(t, b, state.Request); after != before || registered(t, b).Repository != original.Repository {
		t.Error("the moved declaration changed the original registration")
	}
}

func TestInternalOrderRegistrationKeepsApplicationDetailsAfterManualTakeover(t *testing.T) {
	b, operator, application, state := orderedRegistration(t)
	if err := b.svc.recordProjectRepository(t.Context(), operator, state.Request, application.Repository, nil); err != nil {
		t.Fatal(err)
	}
	path := "/portal/operator/requests/" + state.Request
	form := workNativeForm(t, mustPage(t, b, path+"?lang=en"), "closeout")
	form.Set("delivery_evidence", "The operator took over this application.")
	form.Set("outcome", "complete")
	if status, _, _ := b.request(http.MethodPost, path+"/closeout", form, b.site.URL); status != http.StatusSeeOther || !registered(t, b).TakenOver {
		t.Fatalf("the operator could not record the takeover: %d", status)
	}

	registerFromFile(t, b, refreshedApplicationFile(), 1)
	checkApplicationRequestDetails(t, b, path, application.Title, application.brief())
}

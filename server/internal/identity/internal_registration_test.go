package identity

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

// internalApplications is what khoistApplicationFile lists.
var internalApplications = []internalApplication{{Key: "khoist-documentation", Title: "KHoist documentation", Product: "website",
	Address: "https://khoist.devantler.tech/", Repository: "devantler-tech/khoist", Pace: "pace-slow"}}

func registrationFlags(t *testing.T, b *browserFixture, registration bool) {
	t.Helper()
	// The settings of the real portal, where a company order goes through a Stripe test checkout.
	names := append(acceptanceFlagNames(), "portal-project-progress", "portal-invoice-billing", "portal-delivery-window",
		"portal-review-preferences", "portal-review-invitations", "portal-internal-ordering", "portal-company-stripe-test", "portal-internal-registration")
	values := make([]any, len(names))
	for i := range values {
		values[i] = true
	}
	values[len(values)-1] = registration
	setFixturePortalFlags(t, b, names, values)
}

func registrationFixture(t *testing.T) *browserFixture {
	t.Helper()
	b := newCompanyOperatorFixture(t)
	b.svc.RequireCompanyStripeCheckout()
	registrationFlags(t, b, true)
	return b
}

// allowOrderConfirmation gives the terms, the mail sender and the company's address.
func allowOrderConfirmation(t *testing.T, b *browserFixture) {
	t.Helper()
	confirmationFixture(t, b)
	fixtureExec(t, b.pool, `INSERT INTO portal_workspaces(id) VALUES ('devantler-tech') ON CONFLICT DO NOTHING`)
	fixtureExec(t, b.pool, `INSERT INTO portal_contacts(client_id,name,email,revision) VALUES('devantler-tech','Fictional Company','company@example.invalid',1)`)
}

// registered reads the one registration, or an empty one.
func registered(t *testing.T, b *browserFixture) internalRegistration {
	t.Helper()
	state, err := b.svc.readInternalRegistration(t.Context(), internalApplications[0])
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func expectRegistration(t *testing.T, b *browserFixture, want error) {
	t.Helper()
	if err := b.svc.registerInternalApplications(t.Context(), internalApplications); !errors.Is(err, want) || (err == nil) != (want == nil) {
		t.Fatalf("the registration gave %v, want %v", err, want)
	}
}

// requestedRegistration stops the registration after its first step.
func requestedRegistration(t *testing.T, b *browserFixture) (operator, client Principal, application internalApplication, state internalRegistration) {
	t.Helper()
	grantCompanyWorkspaceFixture(t)
	application = internalApplications[0]
	operator, client, err := b.svc.internalRegistrationActors(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := b.svc.requestInternalApplication(t.Context(), application); err != nil {
		t.Fatal(err)
	}
	return operator, client, application, registered(t, b)
}

// orderedRegistration stops the registration after its order.
func orderedRegistration(t *testing.T) (*browserFixture, Principal, internalApplication, internalRegistration) {
	t.Helper()
	b := registrationFixture(t)
	operator, client, application, state := requestedRegistration(t, b)
	allowOrderConfirmation(t, b)
	if err := b.svc.orderInternalApplication(t.Context(), operator, client, application, state); err != nil {
		t.Fatal(err)
	}
	return b, operator, application, registered(t, b)
}

// registerFromFile lets the running portal read KHoist's file that many times.
func registerFromFile(t *testing.T, b *browserFixture, content string, times int) {
	t.Helper()
	run, stop := context.WithCancel(t.Context())
	defer stop()
	reads := 0
	if err := b.svc.LinkApplicationFiles(fixtureFiles{
		names: []string{"devantler-tech/khoist"},
		files: map[string]string{"devantler-tech/khoist": content},
		read: func() {
			if reads++; reads > times {
				stop()
			}
		},
	}); err != nil {
		t.Fatal(err)
	}
	b.svc.RunInternalRegistration(run, time.Millisecond)
}

func TestInternalOrderRegistersAnApplicationWithoutAnyoneOrCost(t *testing.T) {
	b := registrationFixture(t)
	allowOrderConfirmation(t, b)

	expectRegistration(t, b, errRegistrationWaits) // no approval of the company workspace
	if err := GrantCompanyWorkspace(t.Context(), migrationDB(t)); err != nil {
		t.Fatal(err)
	}
	registrationFlags(t, b, false)
	expectRegistration(t, b, errRegistrationWaits)
	if registered(t, b).Request != "" {
		t.Fatal("the registration started while it was off")
	}
	registrationFlags(t, b, true)
	// The portal reads the file again and again, so the second time nothing is new.
	registerFromFile(t, b, khoistApplicationFile, 2)
	state := registered(t, b)
	if state.Order == "" || !state.TakenOver || state.Repository != "devantler-tech/khoist" {
		t.Fatalf("the application is not registered: %+v", state)
	}
	expectRegistration(t, b, nil)
	if again := registered(t, b); again != state {
		t.Fatalf("a second run changed the registration: %+v", again)
	}

	var requests, orders, payments int
	if err := b.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_requests),
 (SELECT count(*) FROM portal_orders WHERE collection='internal' AND NOT company_test_checkout AND one_time_minor=0 AND monthly_minor=80000),
 (SELECT count(*) FROM portal_order_charges)+(SELECT count(*) FROM portal_card_checkouts)+(SELECT count(*) FROM portal_company_stripe_checkouts)+
 (SELECT count(*) FROM portal_numina_contacts)+(SELECT count(*) FROM portal_launch_places)`).Scan(&requests, &orders, &payments); err != nil ||
		requests != 1 || orders != 1 || payments != 0 {
		t.Fatalf("expected one free order: requests=%d orders=%d payments=%d err=%v", requests, orders, payments, err)
	}
	var invitations int
	if err := migrationDB(t).QueryRow(t.Context(), `SELECT count(*) FROM portal_review_invitation_queue`).Scan(&invitations); err != nil || invitations != 0 {
		t.Fatalf("the company is asked to review itself: %d, %v", invitations, err)
	}

	page := mustPage(t, b, "/portal/operator/requests/"+state.Request+"?lang=en")
	for _, want := range []string{"KHoist documentation", "Taken over by Devantler Tech", "devantler-tech/khoist"} {
		if !strings.Contains(page, want) {
			t.Errorf("the operator's page lacks %q", want)
		}
	}
	const overview = "/portal/operator?lang=en"
	if status, _, _ := b.request(http.MethodPost, companyEnterPath+"?lang=en", url.Values{"csrf_token": {b.csrf(overview)}}, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the operator could not open the company workspace: %d", status)
	}
	page = mustPage(t, b, "/portal/requests/"+state.Request+"?lang=en")
	for _, want := range []string{"0 DKK to pay", "Slow"} {
		if !strings.Contains(page, want) {
			t.Errorf("the company's page lacks %q", want)
		}
	}
	if strings.Contains(page, "checkout.stripe.com") || strings.Contains(page, "company-checkout") {
		t.Error("the company is asked to pay")
	}

	// From the next month, a feature request for the application has the Pace.
	feature := secret()
	fixtureExec(t, b.pool, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief,project_order_id)
 VALUES($1,'devantler-tech',$1,'website','A feature','A feature for the documentation',$2)`, feature, state.Order)
	var tier string
	if err := migrationDB(t).QueryRow(t.Context(), `SELECT tier FROM portal_pace_funding($1,'devantler-tech',$2)`,
		feature, firstOfNextMonth(time.Now()).AddDate(0, 0, 3)).Scan(&tier); err != nil || tier != "slow" {
		t.Fatalf("the application's Pace is %q: %v", tier, err)
	}
}

func TestInternalOrderRegistrationContinuesAfterAnInterruption(t *testing.T) {
	b := registrationFixture(t)
	grantCompanyWorkspaceFixture(t)
	// Without terms and a mail sender, no order can be confirmed.
	expectRegistration(t, b, errOrderConfirmation)
	state := registered(t, b)
	if state.Acceptance == "" || state.Order != "" {
		t.Fatalf("the registration did not stop before its order: %+v", state)
	}
	allowOrderConfirmation(t, b)
	expectRegistration(t, b, nil)
	after := registered(t, b)
	if after.Request != state.Request || after.Acceptance != state.Acceptance || after.Order == "" || !after.TakenOver {
		t.Fatalf("the registration did not continue: %+v, then %+v", state, after)
	}
}

func TestInternalOrderRegistrationLeavesWhatAPersonDecided(t *testing.T) {
	b := registrationFixture(t)
	grantCompanyWorkspaceFixture(t)
	expectRegistration(t, b, errOrderConfirmation)
	allowOrderConfirmation(t, b)
	id := registered(t, b).Request
	operator, _, err := b.svc.internalRegistrationActors(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := b.svc.persistVisibilityChecked(t.Context(), operator, id, visibilityDecision{
		Action: "withdraw", ExpectedEvent: 1, Proposal: 1, ExpectedProposal: 1, Key: secret(),
	}, nil); err != nil {
		t.Fatal(err)
	}
	expectRegistration(t, b, errRegistrationWaits)
	if state := registered(t, b); state.Order != "" || state.Event != 2 {
		t.Fatalf("a withdrawn offer was ordered: %+v", state)
	}
	fixtureExec(t, b.pool, `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject) VALUES($1,'devantler-tech',$2,$3)`,
		id, operator.issuer, operator.subject)
	expectRegistration(t, b, nil)
	if state := registered(t, b); state.Order != "" || !state.Closed {
		t.Fatalf("a closed project was ordered: %+v", state)
	}
}

func TestInternalOrderRegistrationAcceptsOnlyItsOwnOffer(t *testing.T) {
	b := registrationFixture(t)
	operator, client, application, before := requestedRegistration(t, b)
	offer, _ := runningApplicationProposal(projectRequest{Product: application.Product, Title: application.Title}, "en", false)
	for version := range 2 {
		offer.Key, offer.Expected = secret(), version
		if err := b.svc.persistProposal(t.Context(), operator, before.Request, offer); err != nil {
			t.Fatal(err)
		}
		if err := b.svc.persistVisibilityChecked(t.Context(), operator, before.Request, visibilityDecision{
			Action: "share", ExpectedEvent: version, Proposal: version + 1, ExpectedProposal: version + 1, Key: secret(),
		}, nil); err != nil {
			t.Fatal(err)
		}
	}
	// What the registration read before a person shared the second version.
	before.Proposal, before.Event = 1, 1
	if err := b.svc.orderInternalApplication(t.Context(), operator, client, application, before); !errors.Is(err, errRegistrationWaits) {
		t.Fatalf("the registration went on with another offer: %v", err)
	}
	if state := registered(t, b); state.Acceptance != "" || state.Order != "" || state.Event != 2 || !state.Changed {
		t.Fatalf("an offer that a person shared was accepted: %+v", state)
	}
}

func TestInternalOrderRegistrationNeverSharesAPersonsDraft(t *testing.T) {
	b := registrationFixture(t)
	operator, _, application, before := requestedRegistration(t, b)
	allowOrderConfirmation(t, b)
	offer, _ := runningApplicationProposal(projectRequest{Product: application.Product, Title: application.Title}, "en", false)
	offer.Key = secret()
	if err := b.svc.persistProposal(t.Context(), operator, before.Request, offer); err != nil {
		t.Fatal(err)
	}
	expectRegistration(t, b, errRegistrationWaits)
	if state := registered(t, b); state.Event != 0 || state.Acceptance != "" || state.Order != "" {
		t.Fatalf("the registration went on with a person's draft: %+v", state)
	}
}

func TestInternalOrderRegistrationStopsWhenItIsTurnedOff(t *testing.T) {
	b := registrationFixture(t)
	operator, client, application, state := requestedRegistration(t, b)
	allowOrderConfirmation(t, b)
	order := func() error {
		return b.svc.orderInternalApplication(t.Context(), operator, client, application, state)
	}
	repository := func() error {
		return b.svc.recordProjectRepository(t.Context(), operator, state.Request, application.Repository, b.svc.firstRepository(state.Request))
	}
	takeover := func() error {
		return b.svc.takeOverInternalApplication(t.Context(), operator, application, state.Request)
	}
	for _, step := range []struct {
		name string
		take func() error
	}{{"order", order}, {"repository", repository}, {"takeover", takeover}} {
		before := registered(t, b)
		registrationFlags(t, b, false)
		if err := step.take(); !errors.Is(err, errRegistrationWaits) {
			t.Fatalf("%s: the registration went on while it was off: %v", step.name, err)
		}
		if after := registered(t, b); after != before {
			t.Fatalf("%s: the registration wrote while it was off: %+v", step.name, after)
		}
		registrationFlags(t, b, true)
		if err := step.take(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
	}
	if state := registered(t, b); state.Order == "" || state.Repository == "" || !state.TakenOver {
		t.Fatalf("the application is not registered: %+v", state)
	}
}

func TestInternalOrderRegistrationHoldsTheOperatorsMembership(t *testing.T) {
	b := registrationFixture(t)
	grantCompanyWorkspaceFixture(t)
	operator, _, err := b.svc.internalRegistrationActors(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	expectRegistration(t, b, errOrderConfirmation)
	allowOrderConfirmation(t, b)
	before := registered(t, b)
	// The registration goes on with its order, which needs this project's row and,
	// by itself, holds only the company's own customer.
	project := beginFixtureTransaction(t.Context(), t, migrationDB(t))
	fixtureExec(t, project, `SELECT 1 FROM portal_requests WHERE id=$1 FOR UPDATE`, before.Request)
	result := make(chan error, 1)
	go func() { result <- b.svc.registerInternalApplications(t.Context(), internalApplications) }()
	waitForFixtureDatabaseLock(t.Context(), t, migrationDB(t), `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid)))`,
		project.Conn().PgConn().PID())

	revocation := beginFixtureTransaction(t.Context(), t, b.pool)
	fixtureExec(t, revocation, `SET LOCAL lock_timeout='200ms'`)
	_, err = revocation.Exec(t.Context(), `UPDATE portal_memberships SET revoked=true WHERE issuer=$1 AND subject=$2`, operator.issuer, operator.subject)
	requireLeaseDatabaseError(t, err, "55P03")

	if err := project.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if state := registered(t, b); !state.TakenOver {
		t.Fatalf("the application is not registered: %+v", state)
	}
}

func TestInternalOrderRegistrationKeepsTheRepositoryAPersonChose(t *testing.T) {
	b, operator, application, state := orderedRegistration(t)
	const chosen = "devantler-tech/chosen-by-a-person"
	if err := b.svc.recordProjectRepository(t.Context(), operator, state.Request, chosen, nil); err != nil {
		t.Fatal(err)
	}
	// The registration read the project before that choice.
	if err := b.svc.recordProjectRepository(t.Context(), operator, state.Request, application.Repository, b.svc.firstRepository(state.Request)); !errors.Is(err, errRegistrationWaits) {
		t.Fatalf("the registration replaced the repository: %v", err)
	}
	expectRegistration(t, b, nil)
	if state := registered(t, b); state.Repository != chosen || !state.TakenOver {
		t.Fatalf("the choice was not kept: %+v", state)
	}
}

func TestInternalOrderRegistrationWaitsWhileSomeoneWorksOnTheProject(t *testing.T) {
	b, _, _, state := orderedRegistration(t)
	tx := beginFixtureTransaction(t.Context(), t, migrationDB(t))
	const unguarded = withoutSelection + `, DISABLE TRIGGER portal_admit_active_work_lease`
	fixtureExec(t, tx, unguarded)
	fixtureExec(t, tx, `INSERT INTO portal_work_leases(class,request_id,client_id,order_id,addon_id,charge_period,queue_revision,actor_key,submission_key,acquired_at,expires_at)
 VALUES('pace',$1,'devantler-tech',$2,'pace-slow',to_char(now(),'YYYY-MM'),0,repeat('a',64),$3,now(),now()+interval '1 hour')`,
		state.Request, state.Order, secret())
	fixtureExec(t, tx, strings.ReplaceAll(unguarded, "DISABLE", "ENABLE"))
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	expectRegistration(t, b, errRegistrationWaits)
	if registered(t, b).TakenOver {
		t.Fatal("the application was taken over while someone worked on it")
	}
}

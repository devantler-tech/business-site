package identity

import (
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
)

const applicationSwitch = "portal-application-suggestions"

func fileChoiceFlags() map[string]memprovider.InMemoryFlag {
	flags := automaticFlags()
	for _, key := range append(acceptanceFlagNames(), "portal-delivery-window", "portal-review-preferences", "portal-review-invitations", "portal-internal-ordering", "portal-company-stripe-test", "portal-internal-registration", applicationSwitch) {
		flags[key] = memprovider.InMemoryFlag{Key: key, State: memprovider.Enabled, DefaultVariant: "on", Variants: map[string]any{"on": true}}
	}
	return flags
}

func fileChoiceFixture(t *testing.T) (*reportFixture, Principal, internalApplication) {
	t.Helper()
	b := registrationFixture(t)
	grantCompanyWorkspaceFixture(t)
	allowOrderConfirmation(t, b)
	setEligibilityFlags(t, b, fileChoiceFlags())
	installSuggestionFixture(t, b.svc)
	op, p, err := b.svc.internalRegistrationActors(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	q := &queueFixture{b, migrationDB(t), op, fixtureWorker(b, "fictional-builder")}
	return &reportFixture{q, "", "", fixtureWorker(b, "fictional-reader")}, p, internalApplication{Key: "atlas", Title: "Atlas guide", Product: "website", Repository: "devantler-tech/fictional-atlas", Address: "https://atlas.example.invalid/", Pace: "pace-slow", Suggestions: applicationSuggestions{Enabled: true, Automatic: true}}
}

func registerChoices(t *testing.T, r *reportFixture, a internalApplication) internalRegistration {
	t.Helper()
	ctx := t.Context()
	if err := r.svc.registerInternalApplications(ctx, []internalApplication{a}); err != nil {
		t.Fatal("registration", err)
	}
	state, err := r.svc.readInternalRegistration(ctx, a)
	if err != nil || !state.TakenOver || state.Repository != a.Repository {
		t.Fatal("missing registration", state, err)
	}
	return state
}

func readChoices(t *testing.T, r *reportFixture, p Principal, id string) suggestionPanel {
	t.Helper()
	panel, err := r.svc.readSuggestions(t.Context(), p, id)
	if err != nil {
		t.Fatal("application panel", err)
	}
	return panel
}

func TestSuggestionLeaseApplicationFileOwnsChoices(t *testing.T) {
	r, p, a := fileChoiceFixture(t)
	ctx := t.Context()
	setEligibilityFlags(t, r.browserFixture, without(fileChoiceFlags(), applicationSwitch))
	state := registerChoices(t, r, a)
	if panel := readChoices(t, r, p, state.Request); panel.Event != 0 || panel.Visible() {
		t.Fatal("registration changed choices with the switch off")
	}
	setEligibilityFlags(t, r.browserFixture, fileChoiceFlags())
	registerChoices(t, r, a)
	read := func() suggestionPanel { return readChoices(t, r, p, state.Request) }
	panel := read()
	if !panel.Automatic || !panel.Enabled || panel.SourceRepository != a.Repository || panel.SourcePace != "pace-slow" {
		t.Fatalf("missing file choices: %+v", panel)
	}
	registerChoices(t, r, a)
	if read().Event != panel.Event {
		t.Fatal("reread renewed permission")
	}
	for _, action := range []string{"disable", "ask"} {
		if r.svc.answerSuggestion(ctx, p, state.Request, panel.Event, action, "", nil) == nil {
			t.Fatal("a button overrode the file", action)
		}
	}
	a.Suggestions.Automatic = false
	a.Pace = "pace-fast"
	registerChoices(t, r, a)
	if panel = read(); !panel.Enabled || panel.Automatic || panel.SourcePace != a.Pace {
		t.Fatalf("file change ignored: %+v", panel)
	}
	a.Suggestions.Enabled = false
	registerChoices(t, r, a)
	if panel = read(); panel.Enabled || panel.Automatic {
		t.Fatal("disabled declaration still effective")
	}
	var n int
	if err := r.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM portal_order_charges)+(SELECT count(*) FROM portal_card_checkouts)
 +(SELECT count(*) FROM portal_invoices)+(SELECT count(*) FROM portal_company_stripe_checkouts)`).Scan(&n); err != nil || n != 0 {
		t.Fatal("a choice created a charge", n, err)
	}
}

func TestSuggestionLeaseApplicationAfterPayingWork(t *testing.T) {
	now := time.Now()
	app := queuedFeature("application", "fast", now.Add(-30*24*time.Hour), now, 0)
	app.Suggestion, app.Client = true, operatorWorkspace
	customer := queuedFeature("customer", "slow", now, now, 0)
	customer.Suggestion = true
	expectOrder(t, "customer application", now, workSettings{}, app, customer)
}

func TestSuggestionEligibilityApplicationCannotUseCustomerRepository(t *testing.T) {
	r, _, a := fileChoiceFixture(t)
	fixtureExec(t, r.owner, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief)
 VALUES($1,'fictional-customer',$1,'website','Visitor guide','A visitor guide')`, otherFixtureRequest)
	r.target(t, otherFixtureRequest, a.Repository)
	err := r.svc.registerInternalApplications(t.Context(), []internalApplication{a})
	if !errors.Is(err, errRepositoryRefused) {
		t.Fatal("repository conflict", err)
	}
	var recorded bool
	if err = r.pool.QueryRow(t.Context(), "SELECT EXISTS(SELECT 1 FROM portal_suggestion_events)").Scan(&recorded); err != nil {
		t.Fatal(err)
	}
	if recorded {
		t.Fatal("a customer repository turned suggestions on")
	}
}

func beginApplicationSuggestion(t *testing.T, r *reportFixture, p Principal, a internalApplication) (internalRegistration, *workLease) {
	t.Helper()
	state := registerChoices(t, r, a)
	ctx := t.Context()
	fixtureExec(t, r.owner, `UPDATE portal_orders SET monthly_from=date_trunc('month',now())::date,placed_at=now()-interval '2 months' WHERE id=$1`, state.Order)
	confirmSharedProject(t, r.queueFixture)
	panel := readChoices(t, r, p, state.Request)
	if !panel.Paid || !panel.Enabled || panel.Automatic != a.Suggestions.Automatic {
		t.Fatalf("company grant unavailable: %+v", panel)
	}
	r.idle(t, "registration review")
	item, err := r.svc.nextWorkReview(ctx, r.reader, admitted)
	if err != nil || item == nil {
		t.Fatal("review missing", err)
	}
	if err = r.svc.recordWorkReview(ctx, r.reader, workReviewVerdict{item.Token, "feature", "", "Within scope."}, admitted); err != nil {
		t.Fatal("review", err)
	}
	build := r.claim(t)
	if build == nil || build.Suggestion == nil || build.Suggestion.Project != state.Request {
		t.Fatalf("application build missing: %+v", build)
	}
	return state, build
}

func releaseApplicationPreview(t *testing.T, r *reportFixture, build *workLease) {
	t.Helper()
	offer := safeAutomaticOffer(t, r, build, "menu")
	if err := r.svc.releaseWork(t.Context(), r.worker, offer, admitted); err != nil {
		t.Fatal("preview", err)
	}
}

func TestSuggestionLeaseDeliveryApplicationLiveAndUndo(t *testing.T) {
	r, p, a := fileChoiceFixture(t)
	ctx := t.Context()
	state, build := beginApplicationSuggestion(t, r, p, a)
	setEligibilityFlags(t, r.browserFixture, without(fileChoiceFlags(), applicationSwitch))
	r.refuses(t, "file switch off", workStopped, build)
	setEligibilityFlags(t, r.browserFixture, fileChoiceFlags())
	releaseApplicationPreview(t, r, build)
	publish := r.claim(t)
	if publish == nil || publish.Suggestion == nil || !publish.Suggestion.Automatic {
		t.Fatal("automatic release missing")
	}
	publishSuggestion(t, r, publish)
	panel := readChoices(t, r, p, state.Request)
	if len(panel.Items) != 1 || panel.Items[0].State != "live" {
		t.Fatal("missing delivery")
	}
	if err := r.svc.answerSuggestion(ctx, p, state.Request, panel.Event, "undo", strconv.FormatInt(panel.Items[0].WorkEvent, 10), nil); err != nil {
		t.Fatal("undo", err)
	}
	if panel = readChoices(t, r, p, state.Request); panel.Items[0].State != "undo" || panel.Items[0].URL == "" {
		t.Fatal("missing work to undo the change")
	}
}

func TestSuggestionReviewApplicationAskFirst(t *testing.T) {
	r, p, a := fileChoiceFixture(t)
	ctx := t.Context()
	state, build := beginApplicationSuggestion(t, r, p, a)
	a.Suggestions.Automatic = false
	registerChoices(t, r, a)
	releaseApplicationPreview(t, r, build)
	r.idle(t, "file asks for a decision")
	panel := readChoices(t, r, p, state.Request)
	if !panel.Enabled || panel.Automatic || len(panel.Items) != 1 || panel.Items[0].State != "ready" {
		t.Fatal("the file did not ask")
	}
	if err := r.svc.answerSuggestion(ctx, p, state.Request, panel.Event, "accept", "", nil); err != nil {
		t.Fatal("yes", err)
	}
	publish := r.claim(t)
	if publish == nil || publish.Suggestion == nil || publish.Suggestion.Automatic || publish.Suggestion.Step != "publish" {
		t.Fatal("manual release missing")
	}
	publishSuggestion(t, r, publish)
	if readChoices(t, r, p, state.Request).Items[0].State != "live" {
		t.Fatal("missing manual delivery")
	}
}

func TestSuggestionEligibilityApplicationFileStopsWork(t *testing.T) {
	r, p, a := fileChoiceFixture(t)
	state, build := beginApplicationSuggestion(t, r, p, a)
	releaseApplicationPreview(t, r, build)
	publish := r.claim(t)
	if publish == nil || publish.Suggestion == nil || !publish.Suggestion.Automatic {
		t.Fatal("release missing")
	}
	a.Suggestions = applicationSuggestions{}
	registerChoices(t, r, a)
	r.refuses(t, "file now says no", workStopped, publish)
	if readChoices(t, r, p, state.Request).Enabled {
		t.Fatal("enabled after file opt out")
	}
}

func TestSuggestionFundingApplicationTimeIsSeparate(t *testing.T) {
	r, p, a := fileChoiceFixture(t)
	state, build := beginApplicationSuggestion(t, r, p, a)
	ctx := t.Context()
	now := time.Now().In(copenhagen)
	at := time.Date(now.Year(), now.Month()+1, 1, 0, 0, 0, 0, copenhagen).Add(-time.Microsecond)
	trial(t, r.owner, func(tx pgx.Tx) {
		var seconds int64
		left := func() int64 {
			if err := tx.QueryRow(ctx, `SELECT extract(epoch FROM public.portal_suggestion_window($1,$2)-$2::timestamptz)::bigint`, build.Request, at).Scan(&seconds); err != nil {
				t.Fatal(err)
			}
			return seconds
		}
		before := left()
		if before <= 0 {
			t.Fatal("no time for this application")
		}
		// Work never overlaps, and on the last evening of a month the build above is still going on then.
		start := at.Add(-3 * time.Hour)
		if now.Add(12 * time.Hour).After(start) {
			start = now.Add(-4 * time.Hour)
		}
		fixtureExec(t, tx, withoutSelection+`, DISABLE TRIGGER portal_assign_work_lease_fence, DISABLE TRIGGER portal_admit_active_work_lease`)
		fixtureExec(t, tx, `INSERT INTO portal_work_leases
 (fence,turn,class,request_id,client_id,order_id,addon_id,charge_period,queue_revision,actor_key,submission_key,acquired_at,expires_at)
 VALUES(100,100,'pace',$1,$2,$3,'pace-slow',$4,0,repeat('b',64),$5,$6,$7)`,
			state.Request, operatorWorkspace, state.Order, monthPeriod(now), secret(), start, start.Add(3*time.Hour))
		if left() != before {
			t.Fatal("unrelated time used this allowance")
		}
	})
	a.Pace = "pace-fast"
	registerChoices(t, r, a)
	var tier string
	var price int64
	if err := r.owner.QueryRow(ctx, `SELECT tier,price FROM portal_application_budget($1,statement_timestamp())`, state.Request).Scan(&tier, &price); err != nil {
		t.Fatal(err)
	}
	addon, _ := findAddon(a.Pace)
	if tier != "fast" || price != addon.Price*100 {
		t.Fatal("wrong file tier or value", tier, price)
	}
}

func TestSuggestionLeaseApplicationMailWaitsForReader(t *testing.T) {
	r, p, a := fileChoiceFixture(t)
	a.Suggestions.Automatic = false
	state, build := beginApplicationSuggestion(t, r, p, a)
	ctx := t.Context()
	releaseApplicationPreview(t, r, build)
	send := func(want int) {
		t.Helper()
		if err := r.svc.SendQueuedMail(ctx); err != nil {
			t.Fatal(err)
		}
		var count int
		if err := r.owner.QueryRow(ctx, `SELECT count(*) FROM portal_work_notices WHERE request_id=$1 AND kind='suggestion' AND sent_at IS NOT NULL`, state.Request).Scan(&count); err != nil || count != want {
			t.Fatal("notices", count, err)
		}
	}
	off := without(fileChoiceFlags(), applicationSwitch)
	setEligibilityFlags(t, r.browserFixture, off)
	send(0)
	setEligibilityFlags(t, r.browserFixture, fileChoiceFlags())
	send(1)
	ageSuggestionPreview(t, r, 336)
	setEligibilityFlags(t, r.browserFixture, off)
	send(1)
	setEligibilityFlags(t, r.browserFixture, fileChoiceFlags())
	send(2)
	ageSuggestionPreview(t, r, 720)
	setEligibilityFlags(t, r.browserFixture, off)
	send(2)
	var expired bool
	if err := r.owner.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM portal_suggestion_events WHERE state='withdrawn')`).Scan(&expired); err != nil || expired {
		t.Fatal("expiry ran while off", err)
	}
	setEligibilityFlags(t, r.browserFixture, fileChoiceFlags())
	send(2)
	registerChoices(t, r, a)
	if readChoices(t, r, p, state.Request).Enabled {
		t.Fatal("identical file undid a pause")
	}
}

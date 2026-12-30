package identity

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
)

// releaseFeature releases what the operator has just read.
func (q *queueFixture) releaseFeature(t *testing.T, want, feature string, text int) {
	t.Helper()
	var word string
	if err := q.pool.QueryRow(t.Context(), `SELECT public.portal_release_pace_feature($1,$2,$3,$4::uuid,$5,$6,$7,'unchanged')`,
		feature, q.operator.issuer, q.operator.subject, q.operator.membershipIncarnation,
		q.latest(t, feature, nil), text, secret()).Scan(&word); err != nil || word != want {
		t.Fatalf("the release of a feature answered %q, want %q: %v", word, want, err)
	}
}

// reviseFeature is the customer's own edit of a sent feature.
func (q *queueFixture) reviseFeature(t *testing.T, feature string, revision int) {
	t.Helper()
	fixtureExec(t, q.owner, `INSERT INTO portal_request_revisions(request_id,client_id,revision,submission_key,client_incarnation,product,title,brief,request_hosting,request_pace,request_addons)
 SELECT q.id,q.client_id,$2,$3,(SELECT m.incarnation FROM portal_memberships m WHERE m.client_id=q.client_id AND m.role='client' AND NOT m.revoked LIMIT 1),
 q.product,q.title,'Another fictional brief','','','{}' FROM portal_requests q WHERE q.id=$1`, feature, revision, secret())
}

// paceCustomer has a paid pace and one project. It returns the paying order.
func (q *queueFixture) paceCustomer(t *testing.T, workspace, tier string, unit int64) string {
	t.Helper()
	now := time.Now()
	project := secret()
	q.project(t, project, workspace, now.AddDate(0, -2, 0))
	q.target(t, project, fixtureRepository)
	var order string
	if err := q.owner.QueryRow(t.Context(), `UPDATE portal_orders SET monthly_minor=9900+$2::bigint,monthly_from='2026-02-01',placed_at='2026-01-15T12:00:00Z'
 WHERE request_id=$1 RETURNING id`, project, unit).Scan(&order); err != nil {
		t.Fatal(err)
	}
	fixtureExec(t, q.owner, `INSERT INTO portal_order_addons(order_id,addon_id,kind,quantity,unit_minor) VALUES($1,$2,'monthly',1,$3)`, order, "pace-"+tier, unit)
	seedPaceSettlement(t, q.browserFixture, order, monthPeriod(currentMonth(now)), now.Add(-time.Hour), 9900+unit)
	return order
}

func (q *queueFixture) feature(t *testing.T, order string, sent time.Time) string {
	t.Helper()
	id := secret()
	fixtureExec(t, q.owner, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief,submitted_at,project_order_id)
 SELECT $1,client_id,$1,'website','Fictional feature','Fictional brief',$3,id FROM portal_orders WHERE id=$2`, id, order, sent)
	return id
}

func paceQueueFlags() map[string]memprovider.InMemoryFlag {
	flags := queueFlags()
	for _, key := range []string{"portal-pace-work", "portal-pace-unattended"} {
		flags[key] = memprovider.InMemoryFlag{Key: key, State: memprovider.Enabled, DefaultVariant: "on", Variants: map[string]any{"on": true}}
	}
	return flags
}

func newPaceQueueFixture(t *testing.T) *queueFixture {
	t.Helper()
	b, operator := approvalFixture(t)
	setEligibilityFlags(t, b, paceQueueFlags())
	return &queueFixture{b, migrationDB(t), operator, fixtureWorker(b, "fictional-pace-worker")}
}

// A busy queue must still select an included fix when a full workspace
// of paid features is also eligible.
func TestWorkLeasePaceSharesTheBoundedQueueWithFixes(t *testing.T) {
	q, maintenance, fix := newFixQueueFixture(t)
	setEligibilityFlags(t, q.browserFixture, paceQueueFlags())
	manyFixes(t, q, maintenance.period, workListed-paceRequestLimit-1)
	order := q.paceCustomer(t, "mixed-queue-workspace", "fast", 300_000)
	for i := range paceRequestLimit {
		feature := q.feature(t, order, time.Now().Add(-time.Duration(i+1)*time.Hour))
		q.releaseFeature(t, "recorded", feature, 0)
	}
	q.claims(t, proposalRequestID, fix)
}

// Competing customers go through the call that a worker uses.
func TestWorkLeaseServesReleasedPaceFeaturesInOrder(t *testing.T) {
	q := newPaceQueueFixture(t)
	now := time.Now()
	slow := q.feature(t, q.paceCustomer(t, "slow-customer", "slow", 50_000), now.Add(-5*time.Hour))
	medium := q.feature(t, q.paceCustomer(t, "medium-customer", "medium", 150_000), now.Add(-4*time.Hour))
	fastOrder := q.paceCustomer(t, "fast-customer", "fast", 300_000)
	unread := q.feature(t, fastOrder, now.Add(-3*time.Hour))
	fast := q.feature(t, fastOrder, now.Add(-2*time.Hour))
	q.idle(t, "a feature that nobody released")
	for _, feature := range []string{slow, medium, fast} {
		q.releaseFeature(t, "recorded", feature, 0)
	}

	setEligibilityFlags(t, q.browserFixture, without(paceQueueFlags(), "portal-pace-work"))
	q.idle(t, "a feature without Pace work enabled")
	setEligibilityFlags(t, q.browserFixture, without(paceQueueFlags(), "portal-pace-unattended"))
	q.idle(t, "a released feature without unattended work enabled")
	setEligibilityFlags(t, q.browserFixture, without(paceQueueFlags(), "portal-proposals"))
	if q.svc.workClassReady(t.Context(), workFeature) {
		t.Fatal("features are open while the operator cannot review them")
	}
	setEligibilityFlags(t, q.browserFixture, paceQueueFlags())

	for _, feature := range []string{fast, medium, slow} {
		q.release(t, q.claims(t, feature, ""), "operator")
	}
	q.idle(t, "a held or unreleased feature")
	var worked int64
	if err := q.pool.QueryRow(t.Context(), `SELECT worked FROM public.portal_pace_work_facts($1,clock_timestamp())`, unread).Scan(&worked); err != nil || worked <= 0 {
		t.Fatalf("the customer's worked time is %d: %v", worked, err)
	}
	q.releaseFeature(t, "recorded", unread, 0)
	q.claims(t, unread, "")
}

func TestWorkLeasePaceReleaseLapses(t *testing.T) {
	q := newPaceQueueFixture(t)
	ctx := t.Context()
	order := q.paceCustomer(t, "fictional-customer", "slow", 50_000)
	feature := q.feature(t, order, time.Now().Add(-time.Hour))
	q.releaseFeature(t, "recorded", feature, 0)

	// A hold that is resumed keeps the release.
	q.decide(t, "recorded", feature, nil, "held", "operator", nil)
	q.idle(t, "a held feature")
	q.releaseFeature(t, "conflict", feature, 0)
	q.decide(t, "recorded", feature, nil, "resumed", nil, nil)
	lease := q.renew(t, q.claims(t, feature, ""))

	// Another text stops the running work and needs the operator again. Until then the
	// worker keeps the text that the operator read.
	const revised = "Another fictional brief"
	q.reviseFeature(t, feature, 1)
	if got, err := q.svc.currentWork(ctx, q.worker, admitted); err != nil || got == nil || got.Brief != "Fictional brief" {
		t.Fatalf("a restarted worker was given %+v: %v", got, err)
	}
	q.refuses(t, "the customer changed the text", workStopped, lease)
	q.releaseFeature(t, "conflict", feature, 0)
	q.releaseFeature(t, "recorded", feature, 1)
	if lease = q.renew(t, lease); lease.Brief != revised {
		t.Fatalf("the released text was not given to the worker: %q", lease.Brief)
	}

	released := func(tx pgx.Tx) (holds bool) {
		t.Helper()
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM portal_requests f
 CROSS JOIN LATERAL public.portal_pace_work_candidate(f.id,f.client_id,clock_timestamp()) WHERE f.id=$1)`, feature).Scan(&holds); err != nil {
			t.Fatal(err)
		}
		return holds
	}
	// The operator read a text, so another Pace needs no other click.
	trial(t, q.owner, func(tx pgx.Tx) {
		fixtureExec(t, tx, `UPDATE portal_order_addons SET addon_id='pace-medium' WHERE order_id=$1`, order)
		if !released(tx) {
			t.Error("another Pace ended the release")
		}
	})
	for what, change := range map[string]string{
		"a disputed month":    `INSERT INTO portal_charge_reversals(order_id,period,reason,reference) SELECT order_id,period,'disputed','du_fixture_release' FROM portal_order_charges WHERE order_id=$1 AND period<>'acceptance'`,
		"a departed operator": `UPDATE portal_memberships SET revoked=true WHERE role='operator' AND EXISTS(SELECT 1 FROM portal_orders WHERE id=$1)`,
		"a withdrawn feature": `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject) SELECT f.id,f.client_id,'i','s' FROM portal_requests f WHERE f.project_order_id=$1`,
	} {
		trial(t, q.owner, func(tx pgx.Tx) {
			if !released(tx) {
				t.Fatalf("the feature was not released before %s", what)
			}
			fixtureExec(t, tx, change, order)
			if released(tx) {
				t.Errorf("%s kept the release", what)
			}
		})
	}
	q.renew(t, lease)
}

func TestWorkFundingPaceFactsFollowTheUnbrokenMonths(t *testing.T) {
	q := newPaceQueueFixture(t)
	order := q.paceCustomer(t, "fictional-customer", "slow", 50_000)
	feature := q.feature(t, order, time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC))
	at := time.Date(2026, 6, 20, 12, 0, 0, 0, time.UTC)
	day := func(month time.Month, day int) time.Time { return time.Date(2026, month, day, 9, 0, 0, 0, time.UTC) }
	expect := func(what string, since time.Time) {
		t.Helper()
		var tier, month string
		var price, worked int64
		var net bool
		var paid time.Time
		if err := q.pool.QueryRow(t.Context(), `SELECT tier,price_minor,net,paid_since,month,worked FROM public.portal_pace_work_facts($1,$2)`, feature, at).
			Scan(&tier, &price, &net, &paid, &month, &worked); err != nil {
			t.Fatal(what, err)
		}
		if tier != "slow" || price != 50_000 || net || !paid.Equal(since) || month != "2026-06" || worked != 0 {
			t.Errorf("%s: %s %d %t since %s in %s, worked %d", what, tier, price, net, paid, month, worked)
		}
	}
	seedPaceSettlement(t, q.browserFixture, order, "2026-06", day(time.June, 2), 59_900)
	expect("the first paid month", day(time.June, 2))
	seedPaceSettlement(t, q.browserFixture, order, "2026-05", day(time.May, 3), 59_900)
	expect("two months in a row", day(time.May, 3))
	seedPaceSettlement(t, q.browserFixture, order, "2026-03", day(time.March, 3), 59_900)
	expect("a month without payment", day(time.May, 3))
	seedPaceSettlement(t, q.browserFixture, order, "2026-04", day(time.April, 20), 59_900)
	expect("a month paid after the days of grace", day(time.April, 20))
	fixtureExec(t, q.owner, `INSERT INTO portal_charge_reversals(order_id,period,reason,reference) VALUES($1,'2026-05','disputed','du_fixture_facts')`, order)
	expect("a disputed month", day(time.June, 2))

	// An upgrade that started early and was withdrawn: the higher bill still pays for Slow.
	change := secret()
	fixtureExec(t, q.owner, `INSERT INTO portal_pace_agreements (id,order_id,addon_id,addon_minor,monthly_minor,effective_month,
 accepted_at,early_start_at,issuer,subject,lang,review_sha256,terms_sha256,recipient,mail_subject,mail_body,notice_required)
 VALUES ($1,$2,'pace-medium',150000,159900,'2026-06-01','2026-05-25T12:00:00Z','2026-05-25T12:00:00Z',
 'https://fixture.invalid','fixture-customer','en',repeat('a',64),repeat('b',64),'customer@example.invalid','Fixture','Fixture',true)`, change, order)
	fixtureExec(t, q.owner, `INSERT INTO portal_pace_withdrawals(id,change_id,withdrawn_at,issuer,subject,recipient,mail_subject,mail_body)
 VALUES($1,$2,$3,'https://fixture.invalid','fixture-customer','customer@example.invalid','Fixture','Fixture')`, secret(), change, day(time.June, 5))
	fixtureExec(t, q.owner, `UPDATE portal_order_charges SET gross_minor=159900,net_minor=127920,vat_minor=31980 WHERE order_id=$1 AND period='2026-06'`, order)
	expect("a withdrawn upgrade", day(time.June, 2))
}

func TestWorkLeasePaceFactsBecomeFunding(t *testing.T) {
	tier, month, price, used, vat, reverse, paid := "slow", "2026-06", int64(50_000), int64(1_500_000), false, true, otherSent
	facts := queuedPace{tier: &tier, month: &month, price: &price, used: &used, net: &vat, paid: &paid}
	want := workPace{Name: "slow", NetMinor: 40_000, Paid: paid, Month: month, Used: 1500 * time.Millisecond}
	approved := otherSent
	if item := (queuedWork{class: workFeature, approved: &approved, pace: facts}).item(); item.Pace != want || !item.Approved.IsZero() || !item.Open {
		t.Errorf("a feature reads %+v", item)
	}
	facts.net = &reverse
	if got := facts.funding().NetMinor; got != price {
		t.Errorf("a price without VAT became %d", got)
	}
	price = 50_001
	facts.net = &vat
	if got := facts.funding().NetMinor; got != 0 {
		t.Errorf("a price that VAT does not divide became %d", got)
	}
	facts.paid = nil
	if facts.known() || facts.funding() != (workPace{}) {
		t.Error("an incomplete funding was read")
	}
}

func TestWorkReviewOperatorReleasesAPaceFeature(t *testing.T) {
	q, feature := unreleasedPaceFeature(t, "pace-release-operator")
	b := q.browserFixture
	path := "/portal/operator/requests/" + feature
	action := path + "/pace-release"
	assertPaceQueueCandidate(t, b, feature, 0)
	for lang, words := range map[string][]string{
		"en": {">Release for work at the current hosting price<", "Wait if hosting would cost more.", "You approve neither price nor size."},
		"da": {">Frigiv til arbejde med den nuværende pris for hosting<", "Vent, hvis hosting bliver dyrere.", "Du godkender hverken pris eller omfang."},
	} {
		page := mustPage(t, b, path+"?lang="+lang)
		if !strings.Contains(page, `<button type="submit" name="hosting" value="unchanged" aria-describedby="pace-release-note">`) {
			t.Error("only the release button should confirm the hosting price is unchanged")
		}
		for _, word := range words {
			if !strings.Contains(page, word) {
				t.Errorf("the %s page does not say %q", lang, word)
			}
		}
	}
	form := workNativeForm(t, mustPage(t, b, path+"?lang=en"), "pace-release")
	post := func(want int) {
		t.Helper()
		if status, _, _ := b.request(http.MethodPost, action, form, b.site.URL); status != want {
			t.Fatalf("the release returned %d, want %d", status, want)
		}
	}
	post(http.StatusBadRequest)
	form.Set("hosting", "increase")
	post(http.StatusBadRequest)
	form.Add("hosting", "unchanged")
	post(http.StatusBadRequest)
	assertPaceQueueCandidate(t, b, feature, 0)
	form.Set("hosting", "unchanged")
	q.reviseFeature(t, feature, 1)
	post(http.StatusConflict)
	assertPaceQueueCandidate(t, b, feature, 0)
	form = workNativeForm(t, mustPage(t, b, path+"?lang=en"), "pace-release")
	form.Set("hosting", "unchanged")
	post(http.StatusSeeOther)
	post(http.StatusSeeOther)
	assertPaceQueueCandidate(t, b, feature, 1)
	var releases int
	if err := q.owner.QueryRow(t.Context(), `SELECT count(*) FROM portal_pace_releases
 WHERE request_id=$1 AND request_revision=1 AND hosting_assessment='unchanged' AND work_event=0`, feature).Scan(&releases); err != nil || releases != 1 {
		t.Fatalf("a repeated release was recorded %d times: %v", releases, err)
	}
	for lang, word := range map[string]string{"en": "Released for work", "da": "Frigivet til arbejde"} {
		if page := mustPage(t, b, path+"?lang="+lang); !strings.Contains(page, word) || strings.Contains(page, "/pace-release\"") {
			t.Errorf("the %s page does not show the release", lang)
		}
	}
	form.Set("text", "-1")
	post(http.StatusBadRequest)
	form.Set("text", "1")
	q.decide(t, "recorded", feature, nil, "held", "hosting-price", nil)
	q.decide(t, "recorded", feature, nil, "resumed", nil, nil)
	post(http.StatusConflict)
	if page := mustPage(t, b, path+"?lang=en"); strings.Contains(page, "Released for work") || strings.Contains(page, "/pace-release\"") ||
		!strings.Contains(page, "Waiting for the customer to approve the hosting price") {
		t.Error("a generic resume stood in for a customer's acceptance of a price increase")
	}
	q.reviseFeature(t, feature, 2)
	post(http.StatusConflict)
	q.releaseFeature(t, "conflict", feature, 2)
	assertPaceQueueCandidate(t, b, feature, 0)

	triageSignIn(t, b, "pace-release-customer", "private-client-key", "client")
	if status, _, _ := b.request(http.MethodPost, action, form, b.site.URL); status == http.StatusSeeOther {
		t.Fatal("a customer could release a feature")
	}
	customer := authenticateExistingMember(t, b, "pace-release-customer")
	var word string
	if err := b.pool.QueryRow(t.Context(), `SELECT public.portal_release_pace_feature($1,$2,$3,$4::uuid,0,1,$5,'unchanged')`,
		feature, customer.issuer, customer.subject, customer.membershipIncarnation, secret()).Scan(&word); err != nil || word != "denied" {
		t.Fatalf("a customer's release answered %q: %v", word, err)
	}
	var visible int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM public.portal_pace_release_state($1,$2,$3,$4::uuid)`,
		feature, customer.issuer, customer.subject, customer.membershipIncarnation).Scan(&visible); err != nil || visible != 0 {
		t.Fatalf("a customer read the release state: %d, %v", visible, err)
	}
	if _, err := b.pool.Exec(t.Context(), `SELECT 1 FROM portal_pace_releases`); err == nil {
		t.Fatal("the runtime can read the releases without the functions")
	}
}

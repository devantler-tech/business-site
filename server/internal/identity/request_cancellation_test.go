package identity

import (
	"context"
	"errors"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// bothWaiting is true once two calls wait for the same request.
const bothWaiting = `SELECT count(*)=2 FROM pg_locks WHERE locktype='advisory' AND database=(SELECT oid FROM pg_database WHERE datname=current_database()) AND classid=1869820518 AND objid=hashtext($1)::oid AND objsubid=2 AND NOT granted`

// inOrder lets two calls wait for the same request, the first one first, and then lets
// both go on.
func inOrder(ctx context.Context, t *testing.T, owner *pgxpool.Pool, first, second func()) {
	t.Helper()
	lock := blockFixtureProposalWrite(ctx, t, owner)
	go first()
	waitForFixtureProposalWrite(ctx, t, owner, proposalRequestID)
	go second()
	waitForFixtureDatabaseLock(ctx, t, owner, bothWaiting, proposalRequestID)
	if err := lock.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

const cancellationPath = "/portal/requests/" + proposalRequestID + "/cancellation"

var cancellationKey = regexp.MustCompile(`name="notice" value="([0-9a-f]{64})"`)

func cancellationFlags(t *testing.T, b *browserFixture, cancellation, billing any) {
	t.Helper()
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-request-cancellation", "portal-invoice-billing"),
		[]any{true, true, true, true, true, true, cancellation, billing})
}

// cancellationFixture is signed in as a customer whose request has a shared quote.
func cancellationFixture(t *testing.T) *browserFixture {
	t.Helper()
	b := acceptanceFixture(t)
	cancellationFlags(t, b, true, nil)
	return b
}

func cancellationPage(t *testing.T, b *browserFixture, lang string) string {
	t.Helper()
	status, body, h := b.request(http.MethodGet, cancellationPath+"?lang="+lang, nil, "")
	if status != http.StatusOK || h.Get("Cache-Control") != "no-store" {
		t.Fatalf("the cancellation page returned %d", status)
	}
	return body
}

func cancellationForm(t *testing.T, body string) url.Values {
	t.Helper()
	key, csrf := cancellationKey.FindStringSubmatch(body), csrfInput.FindStringSubmatch(body)
	lang := regexp.MustCompile(`name="lang" value="(en|da)"`).FindStringSubmatch(body)
	if len(key) != 2 || len(csrf) != 2 || len(lang) != 2 {
		t.Fatal("the cancellation page has no form")
	}
	return url.Values{"csrf_token": {html.UnescapeString(csrf[1])}, "lang": {lang[1]}, "notice": {key[1]}, "confirm": {"yes"}}
}

func (b *browserFixture) cancel(t *testing.T, form url.Values, want int) string {
	t.Helper()
	status, body, h := b.request(http.MethodPost, cancellationPath, form, b.site.URL)
	if status != want {
		t.Fatalf("the cancellation answered %d, not %d", status, want)
	}
	if want == http.StatusSeeOther && h.Get("Location") != "/portal/requests/"+proposalRequestID+"?lang="+form.Get("lang") {
		t.Fatalf("the cancellation leads to %q", h.Get("Location"))
	}
	return body
}

func wantCancellations(t *testing.T, want int) {
	t.Helper()
	var count int
	if err := migrationDB(t).QueryRow(t.Context(), `SELECT count(*) FROM portal_request_closures`).Scan(&count); err != nil || count != want {
		t.Fatalf("%d closures are recorded, not %d: %v", count, want, err)
	}
}

// The page names what cancelling means for this request, in both languages. Nothing
// is ticked, the box and the button are apart, and it all works without a script.
func TestRequestCancellationShowsWhatItMeans(t *testing.T) {
	b := cancellationFixture(t)
	for _, stage := range []struct{ en, da string }{
		{"The quote (version 1) can no longer be accepted or ordered", "Tilbuddet (version 1) kan ikke længere accepteres eller bestilles"},
		{"Your acceptance of the quote (version 1) lapses", "Din accept af tilbuddet (version 1) bortfalder"},
		{"We will not assess it further or send you a quote", "Vi vurderer den ikke videre og sender dig ikke et tilbud"},
	} {
		for lang, want := range map[string][]string{
			"en": {stage.en, "nothing to pay and nothing to get back", "can&#39;t be undone", "leaves the list of your requests", "I understand this and want to cancel the request", "Keep the request", "Cancel this request?"},
			"da": {stage.da, "intet at betale og intet at få tilbage", "kan ikke fortrydes", "forsvinder fra listen", "Jeg forstår dette og vil annullere forespørgslen", "Behold forespørgslen", "Annuller forespørgslen?"},
		} {
			body := cancellationPage(t, b, lang)
			for _, text := range append(want, "Fictional proposal request", `type="checkbox" name="confirm" value="yes" required aria-describedby="cancellation-notice"`, `<button class="end-service" type="submit">`) {
				if !strings.Contains(body, text) {
					t.Fatalf("the %s page does not say %q", lang, text)
				}
			}
			if strings.Contains(body, " checked") || strings.Contains(body, "onclick") {
				t.Fatalf("the %s page answers for the customer", lang)
			}
		}
		if stage.en[:4] == "The " {
			b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/proposal-acceptance", acceptanceForm(t, b), b.site.URL)
		} else if _, err := migrationDB(t).Exec(t.Context(), `DELETE FROM portal_proposal_acceptances; DELETE FROM portal_proposal_reviews; DELETE FROM portal_proposal_visibility; DELETE FROM portal_proposals`); err != nil {
			t.Fatal(err)
		}
	}
	wantCancellations(t, 0)
}

// Nothing is cancelled without the box, or for a text that no longer applies, or
// from a form that is not this one. The record holds exactly what was agreed to.
func TestRequestCancellationNeedsTheBoxAndTheShownText(t *testing.T) {
	b := cancellationFixture(t)
	operator := enroll(t, b.svc, b.f, "cancellation-operator", "operator-workspace", "operator")
	form := cancellationForm(t, cancellationPage(t, b, "da"))

	unticked := cloneValues(form)
	unticked.Del("confirm")
	if body := b.cancel(t, unticked, http.StatusBadRequest); !strings.Contains(body, "Sæt kryds i feltet") || !strings.Contains(body, form.Get("notice")) {
		t.Fatal("a form without the box is not shown again")
	}
	for name, value := range map[string]string{"client_id": "private-client-key", "confirm": "no", "notice": "short", "order": secret()} {
		forged := cloneValues(form)
		forged.Set(name, value)
		b.cancel(t, forged, http.StatusBadRequest)
	}
	twice := cloneValues(form)
	twice.Add("confirm", "yes")
	b.cancel(t, twice, http.StatusBadRequest)
	forged := cloneValues(form)
	forged.Set("csrf_token", "invalid")
	b.cancel(t, forged, http.StatusForbidden)
	if status, _, _ := b.request(http.MethodPost, cancellationPath, form, "https://other.example.invalid"); status != http.StatusForbidden {
		t.Fatal("a foreign origin was admitted")
	}
	// The text of the other language was not shown, and neither was any other key.
	for name, value := range map[string]string{"lang": "en", "notice": strings.Repeat("0", 64)} {
		other := cloneValues(form)
		other.Set(name, value)
		if body := b.cancel(t, other, http.StatusConflict); !strings.Contains(body, "Read it again") && !strings.Contains(body, "Læs den igen") {
			t.Fatalf("a changed %s is not explained", name)
		}
	}
	wantCancellations(t, 0)

	// The quote is withdrawn while the page is open. The customer reads it again.
	if err := b.svc.persistVisibilityChecked(t.Context(), operator, proposalRequestID, visibilityDecision{ExpectedEvent: 1, ExpectedProposal: 1, Proposal: 1, Action: "withdraw", Key: secret()}, nil); err != nil {
		t.Fatal(err)
	}
	body := b.cancel(t, form, http.StatusConflict)
	wantCancellations(t, 0)
	form = cancellationForm(t, body)
	b.cancel(t, form, http.StatusSeeOther)
	// A repeat changes nothing, whatever it carries.
	b.cancel(t, form, http.StatusSeeOther)
	form.Set("notice", strings.Repeat("f", 64))
	b.cancel(t, form, http.StatusSeeOther)
	if status, _, _ := b.request(http.MethodGet, cancellationPath, nil, ""); status != http.StatusSeeOther {
		t.Fatalf("the page of a cancelled request returned %d", status)
	}
	wantCancellations(t, 1)
	var issuer, subject, notice string
	var operators int
	if err := migrationDB(t).QueryRow(t.Context(), `SELECT client_issuer,client_subject,agreed_notice,num_nonnulls(operator_issuer,operator_subject) FROM portal_request_closures WHERE (request_id,client_id)=($1,'private-client-key')`,
		proposalRequestID).Scan(&issuer, &subject, &notice, &operators); err != nil {
		t.Fatal(err)
	}
	if issuer != b.f.issuer || subject != "consent-client" || operators != 0 || notice != strings.Join(cancellationNotice("da", 0, false), "\n") {
		t.Fatalf("the record names %q %q and holds %q", issuer, subject, notice)
	}
}

// openClasses names the kinds of work that the queue may still do for the request.
func openClasses(t *testing.T) (open string) {
	t.Helper()
	if err := migrationDB(t).QueryRow(t.Context(), `SELECT COALESCE(string_agg(class,',' ORDER BY class),'') FROM unnest(ARRAY['project','maintenance','pace']) class
 WHERE public.portal_work_item_open(class,$1,'private-client-key',NULL)`, proposalRequestID).Scan(&open); err != nil {
		t.Fatal(err)
	}
	return open
}

// A newer draft is the operator's own until it is shared. The page speaks of the quote
// that the customer has, and each decision to share or withdraw one asks them again.
func TestRequestCancellationFollowsTheSharedQuote(t *testing.T) {
	b, p, review := preparedConsentFixture(t, "cancellation-with-draft")
	cancellationFlags(t, b, true, nil)
	ctx := t.Context()
	operator := enroll(t, b.svc, b.f, "cancellation-operator", "operator-workspace", "operator")
	inspect := func(want string) string {
		t.Helper()
		c, err := b.svc.readCancellation(ctx, p, proposalRequestID, "en", nil)
		if err != nil || !strings.Contains(c.Notice[0], want) {
			t.Fatalf("the page says %q, not %q: %v", c.Notice, want, err)
		}
		return c.Key
	}
	decide := func(d visibilityDecision) {
		t.Helper()
		d.Key = secret()
		if err := b.svc.persistVisibilityChecked(ctx, operator, proposalRequestID, d, nil); err != nil {
			t.Fatal(err)
		}
	}
	draft := review.Proposal
	shown := inspect("The quote (version 1)")
	for version := 1; version <= 2; version++ {
		draft.Key, draft.Expected = secret(), version
		if err := b.svc.persistProposal(ctx, operator, proposalRequestID, draft); err != nil {
			t.Fatal(err)
		}
		if key := inspect("The quote (version 1)"); key != shown {
			t.Fatal("a draft that nobody shared asked the customer again")
		}
	}
	decide(visibilityDecision{ExpectedEvent: 1, ExpectedProposal: 3, Proposal: 1, Action: "withdraw"})
	withdrawn := inspect("We will not assess it further")
	decide(visibilityDecision{ExpectedEvent: 2, ExpectedProposal: 3, Proposal: 2, Action: "share"})
	shared := inspect("The quote (version 2)")
	decide(visibilityDecision{ExpectedEvent: 3, ExpectedProposal: 3, Proposal: 2, Action: "withdraw"})
	// The words are those of the first withdrawal. What happened in between is not.
	again := inspect("We will not assess it further")
	for _, stale := range []string{shown, withdrawn, shared} {
		if err := b.svc.cancelRequest(ctx, p, proposalRequestID, "en", stale, nil); stale == again || !errors.Is(err, errCancellationChanged) {
			t.Fatal("an answer to an earlier page was taken", err)
		}
	}
	decide(visibilityDecision{ExpectedEvent: 4, ExpectedProposal: 3, Proposal: 3, Action: "share"})
	accepted, err := b.svc.prepareProposalReview(ctx, p, proposalRequestID)
	if err == nil {
		_, err = b.svc.acceptProposalChecked(ctx, p, proposalRequestID, accepted.Key, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	key := inspect("Your acceptance of the quote (version 3) lapses")
	if err := b.svc.cancelRequest(ctx, p, proposalRequestID, "en", key, nil); err != nil {
		t.Fatal(err)
	}
	wantCancellations(t, 1)
}

// A cancelled request can't be quoted, accepted or ordered, and it moves out of the
// customer's list. The operator and the client-work queue both see it.
func TestRequestCancellationEndsTheRequest(t *testing.T) {
	b := cancellationFixture(t)
	ctx := t.Context()
	operator := enroll(t, b.svc, b.f, "cancellation-operator", "operator-workspace", "operator")
	other := enroll(t, b.svc, b.f, "cancellation-colleague", "private-client-key", "client")
	review, err := b.svc.prepareProposalReview(ctx, other, proposalRequestID)
	if err != nil {
		t.Fatal(err)
	}
	if _, body, _ := b.request(http.MethodGet, "/portal/requests/"+proposalRequestID, nil, ""); !strings.Contains(body, `href="`+cancellationPath+`?lang=en"`) {
		t.Fatal("the request has no link to cancel it")
	}
	b.cancel(t, cancellationForm(t, cancellationPage(t, b, "en")), http.StatusSeeOther)

	for lang, want := range map[string][]string{"en": {"Request cancelled", "You cancelled this request on", "You owe nothing for it."}, "da": {"Forespørgsel annulleret", "Du annullerede forespørgslen den", "Du skylder ikke noget for den."}} {
		status, body, _ := b.request(http.MethodGet, "/portal/requests/"+proposalRequestID+"?lang="+lang, nil, "")
		if status != http.StatusOK {
			t.Fatalf("the cancelled request returned %d", status)
		}
		for _, text := range append(want, "Fictional proposal request") {
			if !strings.Contains(body, text) {
				t.Fatalf("the %s request does not say %q", lang, text)
			}
		}
		for _, text := range []string{"shared-proposal", "proposal-review", "/cancellation", "A fictional first iteration", "portal-order"} {
			if strings.Contains(body, text) {
				t.Fatalf("the %s request still shows %q", lang, text)
			}
		}
	}
	for lang, want := range map[string][2]string{"en": {"You have no current requests.", "Cancelled requests (1)"}, "da": {"Du har ingen aktuelle forespørgsler.", "Annullerede forespørgsler (1)"}} {
		_, body, _ := b.request(http.MethodGet, "/portal/requests?lang="+lang, nil, "")
		if !strings.Contains(body, want[0]) || !strings.Contains(body, want[1]) || strings.Count(body, "/portal/requests/"+proposalRequestID+"?lang="+lang) != 1 {
			t.Fatalf("the %s list is wrong", lang)
		}
	}

	proposal := review.Proposal
	proposal.Key, proposal.Expected = secret(), 1
	if err := b.svc.persistProposal(ctx, operator, proposalRequestID, proposal); !errors.Is(err, errProposalConflict) {
		t.Fatal("a new quote was not refused", err)
	}
	if _, err := b.svc.prepareProposalReview(ctx, other, proposalRequestID); !errors.Is(err, errProposalConflict) {
		t.Fatal("a review was not refused", err)
	}
	if _, err := b.svc.acceptProposalChecked(ctx, other, proposalRequestID, review.Key, nil); !errors.Is(err, errProposalConflict) {
		t.Fatal("an acceptance was not refused", err)
	}
	// Withdrawing a quote stays possible. Sharing one does not.
	if err := b.svc.persistVisibilityChecked(ctx, operator, proposalRequestID, visibilityDecision{ExpectedEvent: 1, ExpectedProposal: 1, Proposal: 1, Action: "withdraw", Key: secret()}, nil); err != nil {
		t.Fatal("the quote can't be withdrawn", err)
	}
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_proposals(request_id,client_id,version,expected_version,submission_key,operator_issuer,operator_subject,scope,deliverables,currency,one_time_minor,monthly_minor,one_time_terms,monthly_terms)
 SELECT request_id,client_id,2,1,$1,operator_issuer,operator_subject,'Another scope of the operator',deliverables,currency,one_time_minor,monthly_minor,one_time_terms,monthly_terms FROM portal_proposals`, secret())
	if err := b.svc.persistVisibilityChecked(ctx, operator, proposalRequestID, visibilityDecision{ExpectedEvent: 2, ExpectedProposal: 2, Proposal: 2, Action: "share", Key: secret()}, nil); !errors.Is(err, errProposalConflict) {
		t.Fatal("a quote was shared for a cancelled request", err)
	}

	if open := openClasses(t); open != "" {
		t.Fatalf("the queue may still work on a cancelled request: %s", open)
	}
	triageSignIn(t, b, "cancellation-inbox", "operator-workspace", "operator")
	_, detail, _ := b.request(http.MethodGet, "/portal/operator/requests/"+proposalRequestID, nil, "")
	if !strings.Contains(detail, "Another scope of the operator") || strings.Contains(detail, `name="action" value="share"`) || strings.Contains(detail, `name="scope"`) || strings.Contains(detail, "Save generated draft") {
		t.Error("the operator may still quote or share, or can't read what was quoted")
	}
	for path, want := range map[string]map[string]string{
		"/portal/operator/requests":                      {"en": "Cancelled by the customer", "da": "Annulleret af kunden"},
		"/portal/operator/requests/" + proposalRequestID: {"en": "It can no longer be quoted or ordered.", "da": "Den kan ikke længere tilbydes eller bestilles."},
	} {
		for lang, text := range want {
			if status, body, _ := b.request(http.MethodGet, path+"?lang="+lang, nil, ""); status != http.StatusOK || !strings.Contains(body, text) {
				t.Fatalf("the operator's %s page does not say %q", lang, text)
			}
		}
	}
}

// An accepted quote can't be ordered once its request is cancelled, not even from an
// order form that was already open. The release of cancellations changes none of it.
func TestRequestCancellationRefusesTheOpenOrderForm(t *testing.T) {
	b := billingFixture(t)
	cancellationFlags(t, b, true, true)
	order := orderForm(t, b, "en")
	b.cancel(t, cancellationForm(t, cancellationPage(t, b, "en")), http.StatusSeeOther)
	for _, release := range []any{true, false} {
		cancellationFlags(t, b, release, true)
		if status, _, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/orders", order, b.site.URL); status != http.StatusConflict {
			t.Fatalf("the open order form answered %d", status)
		}
		if _, body, _ := b.request(http.MethodGet, "/portal/requests/"+proposalRequestID, nil, ""); !strings.Contains(body, "Request cancelled") || strings.Contains(body, `id="portal-order"`) {
			t.Fatal("the cancelled request offers an order")
		}
	}
	var orders int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_orders`).Scan(&orders); err != nil || orders != 0 {
		t.Fatal("a cancelled request was ordered", err)
	}
}

// A request that was ordered, or that the operator closed, is not cancelled here.
func TestRequestCancellationLeavesOrdersAndClosedRequestsAlone(t *testing.T) {
	for _, taken := range []string{"ordered", "closed"} {
		b := billingFixture(t)
		cancellationFlags(t, b, true, true)
		form, closures := cancellationForm(t, cancellationPage(t, b, "en")), 0
		if taken == "ordered" {
			fundFixtureRequest(t, proposalRequestID)
		} else {
			closures = 1
			operator := enroll(t, b.svc, b.f, "cancellation-operator", "operator-workspace", "operator")
			if err := b.svc.closeRequest(t.Context(), operator, proposalRequestID); err != nil {
				t.Fatal(err)
			}
		}
		// The refusal is for the session that asked, like any other answer.
		p := enroll(t, b.svc, b.f, "refused-"+taken, "private-client-key", "client")
		signedOut := func(context.Context, pgx.Tx, string) error { return ErrDenied }
		for _, asked := range []struct {
			check workResponseCheck
			want  error
		}{{nil, errProposalConflict}, {signedOut, ErrDenied}} {
			_, read := b.svc.readCancellation(t.Context(), p, proposalRequestID, "en", asked.check)
			write := b.svc.cancelRequest(t.Context(), p, proposalRequestID, "en", form.Get("notice"), asked.check)
			if !errors.Is(read, asked.want) || !errors.Is(write, asked.want) {
				t.Errorf("the %s request answered %v and %v, not %v", taken, read, write, asked.want)
			}
		}
		if body := b.cancel(t, form, http.StatusConflict); !strings.Contains(body, "can&#39;t be cancelled here") && !strings.Contains(body, "can't be cancelled here") {
			t.Fatalf("the %s request is not explained", taken)
		}
		if status, _, _ := b.request(http.MethodGet, cancellationPath, nil, ""); status != http.StatusConflict {
			t.Fatalf("the page of the %s request returned %d", taken, status)
		}
		// Whether the page shows billing decides nothing here.
		for _, billing := range []any{true, false} {
			cancellationFlags(t, b, true, billing)
			if _, body, _ := b.request(http.MethodGet, "/portal/requests/"+proposalRequestID, nil, ""); strings.Contains(body, "/cancellation") {
				t.Fatalf("the %s request offers a cancellation with billing %v", taken, billing)
			}
		}
		wantCancellations(t, closures)
	}
}

// Only a current member of the request's own workspace cancels it, while the release
// is on and the request pages are.
func TestRequestCancellationIsTheCustomersOwn(t *testing.T) {
	b := cancellationFixture(t)
	form := cancellationForm(t, cancellationPage(t, b, "en"))
	for _, off := range []any{nil, false, "true"} {
		cancellationFlags(t, b, off, nil)
		b.cancel(t, form, http.StatusNotFound)
		if status, _, _ := b.request(http.MethodGet, cancellationPath, nil, ""); status != http.StatusNotFound {
			t.Fatalf("the closed page returned %d", status)
		}
		if _, body, _ := b.request(http.MethodGet, "/portal/requests/"+proposalRequestID, nil, ""); strings.Contains(body, "/cancellation") {
			t.Fatal("the closed release offers a cancellation")
		}
	}
	names := append(acceptanceFlagNames(), "portal-request-cancellation")
	setFixturePortalFlags(t, b, names, []any{true, false, true, true, true, true, true})
	b.cancel(t, form, http.StatusNotFound)
	cancellationFlags(t, b, true, nil)
	for _, reader := range []struct {
		subject, client, role string
		status                int
	}{{"cancellation-other", "another-workspace", "client", 404}, {"cancellation-operator", "operator-workspace", "operator", 403}, {"cancellation-inside", "private-client-key", "operator", 403}} {
		triageSignIn(t, b, reader.subject, reader.client, reader.role)
		own := cloneValues(form)
		own.Set("csrf_token", b.csrf("/portal/"))
		b.cancel(t, own, reader.status)
		if status, body, _ := b.request(http.MethodGet, cancellationPath, nil, ""); status != reader.status || strings.Contains(body, "Fictional proposal request") {
			t.Fatalf("%s reads the page: %d", reader.subject, status)
		}
	}
	for _, id := range []string{secret(), "short"} {
		if status, _, _ := b.request(http.MethodGet, "/portal/requests/"+id+"/cancellation", nil, ""); status != http.StatusForbidden {
			t.Fatalf("a missing request answered an operator with %d", status)
		}
	}
	triageSignIn(t, b, "cancellation-colleague", "private-client-key", "client")
	for _, id := range []string{secret(), "short"} {
		if status, _, _ := b.request(http.MethodGet, "/portal/requests/"+id+"/cancellation", nil, ""); status != http.StatusNotFound {
			t.Fatalf("a missing request answered %d", status)
		}
	}
	wantCancellations(t, 0)
	b.cancel(t, cancellationForm(t, cancellationPage(t, b, "en")), http.StatusSeeOther)
	wantCancellations(t, 1)
}

// A cancellation that waited is judged after its wait: by the membership, the release
// and the sign-in as they are then.
func TestRequestCancellationRechecksAccessAfterWaiting(t *testing.T) {
	for _, change := range []string{"revocation", "release", "expiry", "session"} {
		for _, read := range []bool{true, false} {
			b := cancellationFixture(t)
			ctx, stop := context.WithTimeout(t.Context(), 8*time.Second)
			p := enroll(t, b.svc, b.f, "waiting-cancellation", "private-client-key", "client")
			c, err := b.svc.readCancellation(ctx, p, proposalRequestID, "en", nil)
			if err != nil {
				t.Fatal(err)
			}
			if change == "expiry" {
				p.expires = time.Now().Add(400 * time.Millisecond)
			}
			var check workResponseCheck
			var signedOut atomic.Bool
			if change == "session" {
				check = func(context.Context, pgx.Tx, string) error {
					if signedOut.Load() {
						return ErrDenied
					}
					return nil
				}
			}
			owner := migrationDB(t)
			lock := blockFixtureProposalWrite(ctx, t, owner)
			done := make(chan error, 1)
			go func() {
				if read {
					_, err := b.svc.readCancellation(ctx, p, proposalRequestID, "en", check)
					done <- err
					return
				}
				done <- b.svc.cancelRequest(ctx, p, proposalRequestID, "en", c.Key, check)
			}()
			waitForFixtureProposalWrite(ctx, t, owner, proposalRequestID)
			switch change {
			case "revocation":
				fixtureExec(t, owner, `UPDATE portal_memberships SET revoked=true WHERE subject='waiting-cancellation'`)
			case "release":
				cancellationFlags(t, b, false, nil)
			case "expiry":
				time.Sleep(time.Until(p.expires) + 10*time.Millisecond)
			case "session":
				signedOut.Store(true)
			}
			if err := lock.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if err := <-done; !errors.Is(err, ErrDenied) {
				t.Fatalf("after %s (read %t) the answer is %v", change, read, err)
			}
			stop()
			wantCancellations(t, 0)
		}
	}
}

// secondQuote saves a second version and returns the decision to share it.
func secondQuote(t *testing.T, b *browserFixture, operator Principal) visibilityDecision {
	t.Helper()
	d := projectProposal{Key: secret(), Expected: 1, Scope: "A second scope", Deliverables: "Second deliverables", Currency: "DKK", OneTimeMinor: 100000, OneTimeTerms: "Once", MonthlyTerms: "None"}
	if err := b.svc.persistProposal(t.Context(), operator, proposalRequestID, d); err != nil {
		t.Fatal(err)
	}
	return visibilityDecision{ExpectedEvent: 1, ExpectedProposal: 2, Proposal: 2, Action: "share", Key: secret()}
}

// Whichever comes first stands, and the other one is refused: an acceptance, an order,
// a newly shared quote and a closure by the operator, each against a cancellation. A
// draft is refused after one, and before it changes nothing.
func TestRequestCancellationRacesEndInOneOfTheTwo(t *testing.T) {
	for _, rival := range []string{"accept", "order", "quote", "share", "close"} {
		for _, first := range []bool{true, false} {
			t.Run(rival+map[bool]string{true: "/cancelled-first", false: "/rival-first"}[first], func(t *testing.T) {
				var b *browserFixture
				if rival == "order" {
					b = billingFixture(t)
				} else {
					b = cancellationFixture(t)
				}
				cancellationFlags(t, b, true, true)
				ctx, stop := context.WithTimeout(t.Context(), 8*time.Second)
				defer stop()
				owner := migrationDB(t)
				p := enroll(t, b.svc, b.f, "racing-cancellation", "private-client-key", "client")
				operator := enroll(t, b.svc, b.f, "racing-operator", "operator-workspace", "operator")
				c, err := b.svc.readCancellation(ctx, p, proposalRequestID, "en", nil)
				if err != nil {
					t.Fatal(err)
				}
				var act func() error
				switch rival {
				case "accept":
					review, err := b.svc.prepareProposalReview(ctx, p, proposalRequestID)
					if err != nil {
						t.Fatal(err)
					}
					act = func() error {
						_, err := b.svc.acceptProposalChecked(ctx, p, proposalRequestID, review.Key, nil)
						return err
					}
				case "order":
					form, _ := orderFormFields(t, b, "en")
					act = func() error {
						_, err := b.svc.placeOrder(ctx, p, proposalRequestID, form.Get("acceptance"), "invoice", true, false, false, nil, mailContext{Lang: "en", TermsHash: form.Get("terms_hash"), Portal: b.site.URL, TermsAccepted: true}, appointmentOrderSelection{})
						return err
					}
				case "quote":
					d := projectProposal{Key: secret(), Expected: 1, Scope: "Another scope", Deliverables: "Other deliverables", Currency: "DKK", OneTimeMinor: 100000, MonthlyMinor: 0, OneTimeTerms: "Once", MonthlyTerms: "None"}
					act = func() error { return b.svc.persistProposal(ctx, operator, proposalRequestID, d) }
				case "share":
					d := secondQuote(t, b, operator)
					act = func() error { return b.svc.persistVisibilityChecked(ctx, operator, proposalRequestID, d, nil) }
				case "close":
					act = func() error { return b.svc.closeRequest(ctx, operator, proposalRequestID) }
				}
				cancelled, rivalled := make(chan error, 1), make(chan error, 1)
				calls := []func(){func() { cancelled <- b.svc.cancelRequest(ctx, p, proposalRequestID, "en", c.Key, nil) }, func() { rivalled <- act() }}
				if !first {
					calls[0], calls[1] = calls[1], calls[0]
				}
				inOrder(ctx, t, owner, calls[0], calls[1])
				gotCancelled, gotRival := <-cancelled, <-rivalled
				var byCustomer, other int
				if err := owner.QueryRow(ctx, `SELECT (SELECT count(*) FROM portal_request_closures WHERE client_subject IS NOT NULL),
 (SELECT count(*) FROM portal_proposal_acceptances WHERE $1='accept')+(SELECT count(*) FROM portal_orders)+(SELECT count(*) FROM portal_proposals WHERE version=2 AND $1='quote')+(SELECT count(*) FROM portal_proposal_visibility WHERE event=2)+(SELECT count(*) FROM portal_request_closures WHERE operator_subject IS NOT NULL)`, rival).Scan(&byCustomer, &other); err != nil {
					t.Fatal(err)
				}
				// The operator's closure of a cancelled request is a repeat: it changes nothing.
				refused := errors.Is(gotRival, errProposalConflict) || (rival == "close" && gotRival == nil)
				if first && (gotCancelled != nil || !refused || byCustomer != 1 || other != 0) {
					t.Fatalf("cancelled first: %v and %v, %d cancellations and %d of the rival", gotCancelled, gotRival, byCustomer, other)
				}
				// A draft that nobody shared takes nothing from the customer's answer.
				changed, kept := errors.Is(gotCancelled, errCancellationChanged) || errors.Is(gotCancelled, errProposalConflict), 0
				if rival == "quote" {
					changed, kept = gotCancelled == nil, 1
				}
				if !first && (gotRival != nil || !changed || byCustomer != kept || other != 1) {
					t.Fatalf("%s first: %v and %v, %d cancellations and %d of the rival", rival, gotRival, gotCancelled, byCustomer, other)
				}
			})
		}
	}
}

// A quote under review shows no form once its request is cancelled meanwhile.
func TestRequestCancellationReachesTheOpenReview(t *testing.T) {
	b := cancellationFixture(t)
	form := acceptanceReviewForm(t, b)
	pause := installCompletedRead(t, b, "INSERT INTO portal_proposal_reviews")
	pause.blockAt = 1
	resume := onceRelease(pause.release)
	t.Cleanup(resume)
	type answer struct {
		status int
		body   string
	}
	done := make(chan answer, 1)
	go func() {
		status, body, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/proposal-review", form, b.site.URL)
		done <- answer{status, body}
	}()
	select {
	case <-pause.blocked:
	case got := <-done:
		t.Fatalf("the review ended before its pause: %d", got.status)
	case <-time.After(8 * time.Second):
		t.Fatal("the review did not reach its pause")
	}
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_request_closures(request_id,client_id,client_issuer,client_subject,agreed_notice) VALUES($1,'private-client-key','i','s','n')`, proposalRequestID)
	resume()
	if got := <-done; got.status != http.StatusConflict || strings.Contains(got.body, "Confirm this proposal") {
		t.Errorf("the review of a cancelled request answered %d", got.status)
	}
}

// Two cancellations of one request record one, with the first one's customer.
func TestRequestCancellationIsRecordedOnce(t *testing.T) {
	b := cancellationFixture(t)
	ctx, stop := context.WithTimeout(t.Context(), 8*time.Second)
	defer stop()
	owner, results := migrationDB(t), make(chan error, 2)
	var calls []func()
	for _, subject := range []string{"cancels-first", "cancels-second"} {
		p := enroll(t, b.svc, b.f, subject, "private-client-key", "client")
		c, err := b.svc.readCancellation(ctx, p, proposalRequestID, "en", nil)
		if err != nil {
			t.Fatal(err)
		}
		calls = append(calls, func() { results <- b.svc.cancelRequest(ctx, p, proposalRequestID, "en", c.Key, nil) })
	}
	inOrder(ctx, t, owner, calls[0], calls[1])
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal("one of two cancellations was refused", err)
		}
	}
	wantCancellations(t, 1)
	var subject string
	if err := owner.QueryRow(ctx, `SELECT client_subject FROM portal_request_closures`).Scan(&subject); err != nil || subject != "cancels-first" {
		t.Errorf("the record names %q: %v", subject, err)
	}
}

// A cancelled request is no longer the one request in progress of a hosted customer.
func TestRequestCancellationFreesTheNextRequest(t *testing.T) {
	b := billingFixture(t)
	fundFixtureRequest(t, proposalRequestID)
	cancellationFlags(t, b, true, true)
	operator := enroll(t, b.svc, b.f, "cancellation-operator", "operator-workspace", "operator")
	if err := b.svc.closeRequest(t.Context(), operator, proposalRequestID); err != nil {
		t.Fatal(err)
	}
	p := enroll(t, b.svc, b.f, "hosted-customer", "private-client-key", "client")
	next := projectRequest{Key: secret(), Product: "website", Title: "A second project", Brief: "A second brief"}
	saved, err := b.svc.persistRequest(t.Context(), p, next, nil)
	if err != nil {
		t.Fatal(err)
	}
	third := projectRequest{Key: secret(), Product: "website", Title: "A third project", Brief: "A third brief"}
	if _, err := b.svc.persistRequest(t.Context(), p, third, nil); !errors.Is(err, errRequestInProgress) {
		t.Fatal("a second open request was not refused", err)
	}
	c, err := b.svc.readCancellation(t.Context(), p, saved.ID, "en", nil)
	if err == nil {
		err = b.svc.cancelRequest(t.Context(), p, saved.ID, "en", c.Key, nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.svc.persistRequest(t.Context(), p, third, nil); err != nil {
		t.Fatal("the cancelled request still counts", err)
	}
}

// Every closure names exactly one side, and a customer's holds what they agreed to.
// The web login can still neither change nor remove one.
func TestRequestCancellationStorageNamesOneSide(t *testing.T) {
	b := cancellationFixture(t)
	insert := func(values string) error {
		_, err := b.pool.Exec(t.Context(), `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject,client_issuer,client_subject,agreed_notice) VALUES($1,'private-client-key',`+values+`)`, proposalRequestID)
		return err
	}
	for _, values := range []string{
		`NULL,NULL,NULL,NULL,NULL`, `'i','s','i','s','text'`, `'i',NULL,NULL,NULL,NULL`, `NULL,'s',NULL,NULL,NULL`, `NULL,NULL,'i','s',NULL`,
		`NULL,NULL,'i',NULL,'text'`, `NULL,NULL,NULL,'s','text'`, `'i','s',NULL,NULL,'text'`, `'i','s','i',NULL,NULL`, `NULL,NULL,'i','s',' '`, `NULL,NULL,'i','s',repeat('a',2001)`,
	} {
		if err := insert(values); err == nil {
			t.Fatalf("a closure by %s was recorded", values)
		}
	}
	for _, values := range []string{`'i','s',NULL,NULL,NULL`, `NULL,NULL,'i','s',repeat('a',2000)`} {
		if err := insert(values); err != nil {
			t.Fatalf("a closure by %s was refused: %v", values, err)
		}
		for _, statement := range []string{`UPDATE portal_request_closures SET agreed_notice='other'`, `DELETE FROM portal_request_closures`} {
			if _, err := b.pool.Exec(t.Context(), statement); err == nil {
				t.Fatalf("the web login may run %q", statement)
			}
		}
		fixtureExec(t, migrationDB(t), `DELETE FROM portal_request_closures`)
	}
}

// An upgrade keeps the operator's closures as they are.
func TestRequestCancellationUpgradeKeepsClosures(t *testing.T) {
	_ = cancellationFixture(t)
	owner := migrationDB(t)
	rewindRequestCancellationsFixture(t, owner)
	fixtureExec(t, owner, `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject) VALUES($1,'private-client-key','i','s')`, proposalRequestID)
	read := func() (row string) {
		if err := owner.QueryRow(t.Context(), `SELECT (request_id,client_id,operator_issuer,operator_subject,closed_at)::text FROM portal_request_closures`).Scan(&row); err != nil {
			t.Fatal(err)
		}
		return row
	}
	before := read()
	if err := MigrateWithRuntimeRole(t.Context(), owner, "portal_runtime"); err != nil {
		t.Fatal(err)
	}
	if after := read(); after != before {
		t.Fatalf("the upgrade changed %s to %s", before, after)
	}
}

// The customer's membership is held from its check to the commit, so a removal waits
// for the answer instead of crossing it.
func TestRequestCancellationHoldsTheMembership(t *testing.T) {
	b := cancellationFixture(t)
	owner := migrationDB(t)
	p := enroll(t, b.svc, b.f, "held-cancellation", "private-client-key", "client")
	check := func(ctx context.Context, _ pgx.Tx, _ string) error {
		return pgx.BeginFunc(ctx, owner, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout='100ms'`); err != nil {
				return err
			}
			var pgErr *pgconn.PgError
			if _, err := tx.Exec(ctx, `UPDATE portal_memberships SET revoked=true WHERE subject='held-cancellation'`); !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
				t.Errorf("a removal crossed the answer: %v", err)
			}
			return pgx.ErrTxClosed
		})
	}
	_, read := b.svc.readCancellation(t.Context(), p, proposalRequestID, "en", check)
	c, err := b.svc.readCancellation(t.Context(), p, proposalRequestID, "en", nil)
	if err != nil {
		t.Fatal(err)
	}
	write := b.svc.cancelRequest(t.Context(), p, proposalRequestID, "en", c.Key, check)
	if read == nil || write == nil {
		t.Fatal("an answer was given past a failed check")
	}
	wantCancellations(t, 0)
}

// wantOnlyCancelled expects each list to hold every request once, and only this one
// as cancelled.
func wantOnlyCancelled(t *testing.T, b *browserFixture, p, operator Principal, id string) {
	t.Helper()
	own, err := b.svc.readRequests(t.Context(), p, "")
	if err != nil {
		t.Fatal(err)
	}
	// The operator reads the cancelled ones under Closed.
	var inbox []projectRequest
	for _, closed := range []bool{false, true} {
		rows, err := b.svc.readTriage(t.Context(), operator, "", triageCursor{}, triageListQuery{ClosedOnly: closed})
		if err != nil {
			t.Fatal(err)
		}
		inbox = append(inbox, rows...)
	}
	for list, rows := range map[string][]projectRequest{"customer's": own, "operator's": inbox} {
		seen := map[string]bool{}
		for _, d := range rows {
			if seen[d.ID] || (d.Cancelled() != nil) != (d.ID == id) {
				t.Errorf("the %s list is wrong about %q", list, d.Title)
			}
			seen[d.ID] = true
		}
		if len(seen) != 3 {
			t.Errorf("the %s list holds %d requests", list, len(seen))
		}
	}
}

// What was read on one request's page agrees to nothing on another's, even where the
// words are the same. A closed release doesn't even wait for a busy request.
func TestRequestCancellationIsForOneRequest(t *testing.T) {
	b := cancellationFixture(t)
	p := enroll(t, b.svc, b.f, "two-requests", "private-client-key", "client")
	operator := enroll(t, b.svc, b.f, "two-requests-operator", "operator-workspace", "operator")
	keys := map[string]string{}
	for _, title := range []string{"First", "Second"} {
		saved, err := b.svc.persistRequest(t.Context(), p, projectRequest{Key: secret(), Product: "website", Title: title, Brief: "A brief"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		c, err := b.svc.readCancellation(t.Context(), p, saved.ID, "en", nil)
		if err != nil {
			t.Fatal(err)
		}
		keys[saved.ID] = c.Key
	}
	for id := range keys {
		for other, key := range keys {
			if err := b.svc.cancelRequest(t.Context(), p, id, "en", key, nil); id != other && !errors.Is(err, errCancellationChanged) {
				t.Fatal("the page of another request was accepted", err)
			}
			if id == other {
				wantOnlyCancelled(t, b, p, operator, id)
				fixtureExec(t, migrationDB(t), `DELETE FROM portal_request_closures`)
			}
		}
	}

	ctx, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	lock := blockFixtureProposalWrite(ctx, t, migrationDB(t))
	cancellationFlags(t, b, false, nil)
	if _, err := b.svc.readCancellation(ctx, p, proposalRequestID, "en", nil); !errors.Is(err, ErrDenied) {
		t.Fatal("a closed release waited for the request", err)
	}
	if err := lock.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// The operator's own closure is no cancellation: what was quoted can still be used.
func TestRequestCancellationLeavesTheOperatorsClosureAlone(t *testing.T) {
	b, p, review := preparedConsentFixture(t, "closed-by-operator")
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject) VALUES($1,'private-client-key','i','s')`, proposalRequestID)
	if _, err := b.svc.acceptProposalChecked(t.Context(), p, proposalRequestID, review.Key, nil); err != nil {
		t.Fatal("the shared quote was refused", err)
	}
	if open := openClasses(t); open != "maintenance" {
		t.Errorf("the operator's closure leaves %q open", open)
	}
	if _, body, _ := b.request(http.MethodGet, "/portal/requests?lang=en", nil, ""); strings.Contains(body, "Cancelled requests") {
		t.Fatal("the customer's list calls it cancelled")
	}
}

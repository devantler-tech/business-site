package identity

// cspell:words tabindex

import (
	"context"
	"errors"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
)

// acceptanceFlags configures the six independent SDK gates in their fixed order.
func acceptanceFlags(t *testing.T, b *browserFixture, values ...any) {
	t.Helper()
	setFixturePortalFlags(t, b, acceptanceFlagNames(), values)
}

// acceptanceFlagNames returns a fresh gate list so fixtures cannot mutate others.
func acceptanceFlagNames() []string {
	return []string{"portal-identity", "portal-requests", "portal-triage", "portal-proposals", "portal-proposal-sharing", "portal-proposal-acceptance"}
}

// acceptanceMemoryFlags provides the ordinary enabled provider around wait controls.
func acceptanceMemoryFlags() map[string]memprovider.InMemoryFlag {
	flags := map[string]memprovider.InMemoryFlag{}
	for _, name := range acceptanceFlagNames() {
		flags[name] = memprovider.InMemoryFlag{State: memprovider.Enabled, DefaultVariant: "on", Variants: map[string]any{"on": true}}
	}
	return flags
}

// installAcceptanceWait releases blocked requests before fixture-server cleanup.
func installAcceptanceWait(t *testing.T, b *browserFixture, provider openfeature.FeatureProvider, channel chan struct{}) func() {
	t.Helper()
	var once sync.Once
	release := func() { once.Do(func() { close(channel) }) }
	t.Cleanup(release)
	if err := b.flags.SetProviderAndWait(t.Context(), provider); err != nil {
		t.Fatal(err)
	}
	return release
}

type lateAcceptanceProvider struct {
	openfeature.FeatureProvider
	reads            atomic.Int32
	blocked, release chan struct{}
}

// BooleanEvaluation pauses the final POST display check, retaining SDK behavior.
func (p *lateAcceptanceProvider) BooleanEvaluation(ctx context.Context, key string, fallback bool, evaluation openfeature.FlattenedContext) openfeature.BoolResolutionDetail {
	if key == "portal-proposal-acceptance" && p.reads.Add(1) == 4 {
		close(p.blocked)
		select {
		case <-p.release:
		case <-ctx.Done():
		}
	}
	return p.FeatureProvider.BooleanEvaluation(ctx, key, fallback, evaluation)
}

// TestAcceptanceReviewRechecksMembershipAfterFinalSDKWait denies post-wait revocation.
func TestAcceptanceReviewRechecksMembershipAfterFinalSDKWait(t *testing.T) {
	b := acceptanceFixture(t)
	form := acceptanceReviewForm(t, b)
	provider := &lateAcceptanceProvider{FeatureProvider: memprovider.NewInMemoryProvider(acceptanceMemoryFlags()), blocked: make(chan struct{}), release: make(chan struct{})}
	release := installAcceptanceWait(t, b, provider, provider.release)
	result := make(chan string, 1)
	go func() {
		_, body, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/proposal-review", form, b.site.URL)
		result <- body
	}()
	select {
	case <-provider.blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("final display SDK checkpoint not reached")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := b.svc.Revoke(ctx, b.f.issuer, "consent-client"); err != nil {
		t.Fatal(err)
	}
	release()
	select {
	case body := <-result:
		if strings.Contains(body, "A fictional first iteration") || strings.Contains(body, "context_key") {
			t.Fatal("revoked client received private review after final SDK wait")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("review did not complete")
	}
}

// TestAcceptanceRejectsForgedFormsAndOtherClients exercises actual scoped handlers.
func TestAcceptanceRejectsForgedFormsAndOtherClients(t *testing.T) {
	b := acceptanceFixture(t)
	f := acceptanceForm(t, b)
	path := "/portal/requests/" + proposalRequestID + "/proposal-acceptance"
	for name, value := range map[string]string{"client_id": "different-client", "role": "operator", "proposal_version": "2", "content_hash": "forged", "confirm": "no", "context_key": "invalid", "scope": "replacement", "one_time_minor": "0"} {
		g := cloneValues(f)
		g.Set(name, value)
		if status, _, _ := b.request("POST", path, g, b.site.URL); status != 400 {
			t.Fatalf("forged %s admitted: %d", name, status)
		}
	}
	g := cloneValues(f)
	g.Add("confirm", "yes")
	if status, _, _ := b.request("POST", path, g, b.site.URL); status != 400 {
		t.Fatal("duplicate confirmation admitted")
	}
	for _, tc := range []struct{ subject, client, role string }{{"consent-other", "different-client", "client"}, {"consent-operator", "private-client-key", "operator"}, {"consent-same-client-actor", "private-client-key", "client"}} {
		triageSignIn(t, b, tc.subject, tc.client, tc.role)
		g := cloneValues(f)
		g.Set("csrf_token", b.csrf("/portal/"))
		status, body, _ := b.request("POST", path, g, b.site.URL)
		if status == 200 || status == 303 || strings.Contains(body, "A fictional first iteration") {
			t.Fatal("another client, operator or actor replayed consent")
		}
	}
	assertAcceptanceCount(t, b, 0)
}

// assertAcceptanceCount observes the durable ledger rather than a response claim.
func fixtureAcceptanceID(t *testing.T, b *browserFixture) string {
	t.Helper()
	var id string
	if err := b.pool.QueryRow(t.Context(), `SELECT id FROM portal_proposal_acceptances WHERE request_id=$1`, proposalRequestID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func assertAcceptanceCount(t *testing.T, b *browserFixture, want int) {
	t.Helper()
	var count int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_proposal_acceptances`).Scan(&count); err != nil || count != want {
		t.Fatalf("consent ledger count=%d want=%d error=%v", count, want, err)
	}
}

// TestAcceptanceIndependentSDKGatesAndNativeCSRF retains every gate and CSRF refusal.
func TestAcceptanceIndependentSDKGatesAndNativeCSRF(t *testing.T) {
	b := acceptanceFixture(t)
	f := acceptanceForm(t, b)
	path := "/portal/requests/" + proposalRequestID + "/proposal-acceptance"
	for gate := range 6 {
		for _, off := range []any{nil, false, "true"} {
			values := []any{true, true, true, true, true, true}
			values[gate] = off
			acceptanceFlags(t, b, values...)
			for _, route := range []string{path, "/portal/requests/" + proposalRequestID + "/proposal-review"} {
				if status, _, _ := b.request("POST", route, f, b.site.URL); status != 404 {
					t.Fatalf("gate %d closed POST=%d", gate, status)
				}
			}
			_, body, _ := b.request("GET", "/portal/requests/"+proposalRequestID, nil, "")
			if strings.Contains(body, "Review before accepting") || strings.Contains(body, "Acceptance recorded") {
				t.Fatal("closed gate exposed consent UI")
			}
		}
	}
	acceptanceFlags(t, b, true, true, true, true, true, true)
	g := cloneValues(f)
	g.Set("csrf_token", "invalid")
	if status, _, _ := b.request("POST", path, g, b.site.URL); status != 403 {
		t.Fatal("forged CSRF admitted")
	}
	if status, _, _ := b.request("POST", path, f, "https://other.example.invalid"); status != 403 {
		t.Fatal("foreign origin admitted")
	}
	if status, _, _ := b.request("GET", path, nil, ""); status != 405 {
		t.Fatal("GET could mutate consent")
	}
	assertAcceptanceCount(t, b, 0)
}

// TestAcceptanceSDKErrorAndStaleDenyActualHandlers checks settled provider states.
func TestAcceptanceSDKErrorAndStaleDenyActualHandlers(t *testing.T) {
	for _, event := range []openfeature.EventType{openfeature.ProviderError, openfeature.ProviderStale} {
		t.Run(string(event), func(t *testing.T) {
			b := acceptanceFixture(t)
			f := acceptanceForm(t, b)
			client := b.flags.NewClient()
			requireFixtureSDKEvent(t, b.flags, client, acceptanceMemoryFlags(), event)
			if status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/proposal-acceptance", f, b.site.URL); status != 404 {
				t.Fatal("unhealthy SDK accepted consent")
			}
			assertAcceptanceCount(t, b, 0)
		})
	}
}

// TestAcceptanceContextsAreBoundedAndHistoricalRetriesSurviveReconnect distinguishes
// an original immutable decision from a rotated review or later proposal version.
func TestAcceptanceContextsAreBoundedAndHistoricalRetriesSurviveReconnect(t *testing.T) {
	b := acceptanceFixture(t)
	p := enroll(t, b.svc, b.f, "consent-direct", "private-client-key", "client")
	// Force sub-microsecond precision, rather than relying on host clock luck.
	p.expires = time.Now().Add(time.Minute).Truncate(time.Second).Add(123 * time.Nanosecond)
	first, err := b.svc.prepareProposalReview(t.Context(), p, proposalRequestID)
	if err != nil {
		t.Fatal(err)
	}
	again, err := b.svc.prepareProposalReview(t.Context(), p, proposalRequestID)
	if err != nil || first.Key != again.Key || !first.Expires.Equal(again.Expires) || first.Expires.After(p.expires) {
		t.Fatal("review reuse changed original deadline or binding", err)
	}
	if _, err := b.pool.Exec(t.Context(), `UPDATE portal_proposal_reviews SET expires_at=now()-interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	if _, err := b.svc.acceptProposalChecked(t.Context(), p, proposalRequestID, first.Key, nil); !errors.Is(err, errProposalConflict) {
		t.Fatal("expired context admitted", err)
	}
	rotated, err := b.svc.prepareProposalReview(t.Context(), p, proposalRequestID)
	if err != nil || rotated.Key == first.Key {
		t.Fatal("expired review did not rotate", err)
	}
	saved, err := b.svc.acceptProposalChecked(t.Context(), p, proposalRequestID, rotated.Key, nil)
	if err != nil {
		t.Fatal(err)
	}
	op := enroll(t, b.svc, b.f, "consent-revision-operator", "operator-workspace", "operator")
	d := rotated.Proposal
	d.Key, d.Expected, d.Scope = secret(), 1, "Fictional unpublished replacement scope"
	if err := b.svc.persistProposal(t.Context(), op, proposalRequestID, d); err != nil {
		t.Fatal(err)
	}
	pool := b.reconnect(t.Context())
	svc := New(pool, b.f.broker, b.flags.NewClient())
	retry, err := svc.acceptProposalChecked(t.Context(), p, proposalRequestID, rotated.Key, nil)
	if err != nil || retry.ID != saved.ID || !retry.Recorded.Equal(saved.Recorded) {
		t.Fatal("reconnect changed the original receipt", err)
	}
	rows, canAccept, err := svc.readProposalAcceptances(t.Context(), p, proposalRequestID)
	if err != nil || canAccept || len(rows) != 1 || !rows[0].Current || rows[0].Proposal.Scope != rotated.Proposal.Scope {
		t.Fatal("the private draft displaced the current acceptance", err)
	}
	status, body, _ := b.request("GET", "/portal/requests/"+proposalRequestID, nil, "")
	if status != 200 || strings.Contains(body, d.Scope) || strings.Contains(body, "Version 2") || strings.Contains(body, "Review before accepting") {
		t.Fatal("unpublished draft leaked through consent state")
	}
	assertAcceptanceCount(t, b, 1)
}

// TestAcceptanceRealConcurrentDuplicatesAndOfferChanges observes both
// real database lock orders and exactly-once receipt identity for duplicate retries.
func TestAcceptanceRealConcurrentDuplicatesAndOfferChanges(t *testing.T) {
	for _, change := range []string{"draft", "share", "withdrawal"} {
		for _, consentFirst := range []bool{true, false} {
			t.Run(change+map[bool]string{true: "/consent-first", false: "/change-first"}[consentFirst], func(t *testing.T) {
				b, p, review := preparedConsentFixture(t, "race-consent-client")
				op := enroll(t, b.svc, b.f, "race-consent-operator", "operator-workspace", "operator")
				draft := review.Proposal
				draft.Key, draft.Expected, draft.Scope = secret(), 1, "Fictional replacement"
				if change == "share" {
					if err := b.svc.persistProposal(t.Context(), op, proposalRequestID, draft); err != nil {
						t.Fatal(err)
					}
				}
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				migrator := migrationDB(t)
				lock := blockFixtureProposalWrite(ctx, t, migrator)
				consent, mutate := make(chan error, 1), make(chan error, 1)
				accept := func() {
					_, err := b.svc.acceptProposalChecked(ctx, p, proposalRequestID, review.Key, nil)
					consent <- err
				}
				changeProposal := func() {
					switch change {
					case "draft":
						mutate <- b.svc.persistProposal(ctx, op, proposalRequestID, draft)
					case "share":
						mutate <- b.svc.persistVisibilityChecked(ctx, op, proposalRequestID, visibilityDecision{ExpectedEvent: 1, ExpectedProposal: 2, Proposal: 2, Action: "share", Key: secret()}, nil)
					default:
						mutate <- b.svc.persistVisibilityChecked(ctx, op, proposalRequestID, visibilityDecision{ExpectedEvent: 1, ExpectedProposal: 1, Proposal: 1, Action: "withdraw", Key: secret()}, nil)
					}
				}
				if consentFirst {
					go accept()
				} else {
					go changeProposal()
				}
				waitForFixtureProposalWrite(ctx, t, migrator, proposalRequestID)
				if consentFirst {
					go changeProposal()
				} else {
					go accept()
				}
				waitForFixtureDatabaseLock(ctx, t, migrator, `SELECT count(*)=2 FROM pg_locks WHERE locktype='advisory' AND database=(SELECT oid FROM pg_database WHERE datname=current_database()) AND classid=1869820518 AND objid=hashtext($1)::oid AND objsubid=2 AND NOT granted`, proposalRequestID)
				if err := lock.Commit(ctx); err != nil {
					t.Fatal(err)
				}
				if err := <-mutate; err != nil {
					t.Fatal("competing operator mutation failed", err)
				}
				err := <-consent
				wantConsent := consentFirst || change == "draft"
				if (wantConsent && err != nil) || (!wantConsent && !errors.Is(err, errProposalConflict)) {
					t.Fatal("serialization admitted stale consent or lost first decision", err)
				}
				want := 0
				if wantConsent {
					want = 1
				}
				assertAcceptanceCount(t, b, want)
				rows, canAccept, err := b.svc.readProposalAcceptances(ctx, p, proposalRequestID)
				current := len(rows) == 1 && rows[0].Current
				if err != nil || canAccept != (change == "share") || current != (change == "draft") {
					t.Fatal("the original decision no longer matches the active share", err)
				}
			})
		}
	}
	b := acceptanceFixture(t)
	p := enroll(t, b.svc, b.f, "duplicate-consent-client", "private-client-key", "client")
	review, err := b.svc.prepareProposalReview(t.Context(), p, proposalRequestID)
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		receipt proposalAcceptance
		err     error
	}
	results := make(chan result, 2)
	for range 2 {
		go func() {
			d, err := b.svc.acceptProposalChecked(t.Context(), p, proposalRequestID, review.Key, nil)
			results <- result{d, err}
		}()
	}
	a, c := <-results, <-results
	if a.err != nil || c.err != nil || a.receipt.ID != c.receipt.ID || !a.receipt.Recorded.Equal(c.receipt.Recorded) {
		t.Fatal("concurrent identical decisions did not share original receipt")
	}
	assertAcceptanceCount(t, b, 1)
}

// TestAcceptanceRechecksAccessAndGatesAfterWaiting closes authority during lock waits.
func TestAcceptanceRechecksAccessAndGatesAfterWaiting(t *testing.T) {
	for _, operation := range []string{"review", "accept"} {
		for _, change := range []string{"revocation", "rebind", "role", "flag", "expiry", "cancel"} {
			t.Run(operation+"/"+change, func(t *testing.T) {
				b, p, review := preparedConsentFixture(t, "waiting-consent-client")
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				migrator := migrationDB(t)
				lock := blockFixtureProposalWrite(ctx, t, migrator)
				if change == "expiry" {
					p.expires = time.Now().Add(time.Second)
				}
				result := make(chan error, 1)
				go func() {
					if operation == "review" {
						_, err := b.svc.prepareProposalReview(ctx, p, proposalRequestID)
						result <- err
					} else {
						_, err := b.svc.acceptProposalChecked(ctx, p, proposalRequestID, review.Key, nil)
						result <- err
					}
				}()
				waitForFixtureProposalWrite(ctx, t, migrator, proposalRequestID)
				switch change {
				case "revocation":
					revokeFixtureAccess(ctx, t, b, p.subject)
				case "rebind":
					alterFixturePrincipal(ctx, t, b, p, change)
				case "role":
					if _, err := b.pool.Exec(ctx, `UPDATE portal_memberships SET role='operator' WHERE subject=$1`, p.subject); err != nil {
						t.Fatal(err)
					}
				case "flag":
					acceptanceFlags(t, b, true, true, true, true, true, false)
				case "expiry":
					waitForFixtureExpiry(ctx, t, p.expires)
				case "cancel":
					cancel()
				}
				if err := lock.Commit(t.Context()); err != nil {
					t.Fatal(err)
				}
				if err := <-result; err == nil {
					t.Fatal("in-flight closure admitted consent")
				}
				assertAcceptanceCount(t, b, 0)
			})
		}
	}
}

// TestAcceptanceStorageDenialAndV9PreserveHistory retains fail-closed storage and
// unchanged earlier migrations through actual disposable schema reconstruction.
func TestAcceptanceStorageDenialAndV9PreserveHistory(t *testing.T) {
	b := acceptanceFixture(t)
	f := acceptanceForm(t, b)
	migrator := migrationDB(t)
	for _, table := range []string{"portal_proposal_reviews", "portal_proposal_acceptances"} {
		for _, privilege := range []string{"SELECT", "INSERT"} {
			if table == "portal_proposal_reviews" && privilege == "INSERT" {
				continue
			}
			if _, err := migrator.Exec(t.Context(), "REVOKE "+privilege+" ON "+table+" FROM portal_runtime"); err != nil {
				t.Fatal(err)
			}
			status, _, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/proposal-acceptance", f, b.site.URL)
			if _, err := migrator.Exec(t.Context(), "GRANT "+privilege+" ON "+table+" TO portal_runtime"); err != nil {
				t.Fatal(err)
			}
			if status != 503 {
				t.Fatalf("storage denial masked: %s %s status=%d", table, privilege, status)
			}
		}
	}
	assertAcceptanceCount(t, b, 0)
	var before string
	if err := migrator.QueryRow(t.Context(), `SELECT string_agg(version::text||checksum,',' ORDER BY version) FROM portal_schema_version WHERE version<=8`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	rewindAcceptanceFixture(t, migrator)
	for range 2 {
		if err := Migrate(t.Context(), migrator); err != nil {
			t.Fatal(err)
		}
	}
	var after string
	var preserved bool
	if err := migrator.QueryRow(t.Context(), `SELECT string_agg(version::text||checksum,',' ORDER BY version) FROM portal_schema_version WHERE version<=8`).Scan(&after); err != nil || after != before {
		t.Fatal("v9 changed previous checksums", err)
	}
	if err := migrator.QueryRow(t.Context(), `SELECT EXISTS(SELECT 1 FROM portal_proposals WHERE request_id=$1 AND version=1) AND EXISTS(SELECT 1 FROM portal_proposal_visibility WHERE request_id=$1 AND event=1)`, proposalRequestID).Scan(&preserved); err != nil || !preserved {
		t.Fatal("v9 lost proposal/sharing history", err)
	}
}

// acceptanceFixture shares a fictional proposal before signing in its own client.
func acceptanceFixture(t *testing.T) *browserFixture {
	t.Helper()
	return acceptanceFixtureForDraft(t, sharingFixture(t))
}

func acceptanceFixtureForDraft(t *testing.T, b *browserFixture) *browserFixture {
	t.Helper()
	saveVisibility(t, b, visibilityForm(t, b, "0", "1", "1", "share"))
	acceptanceFlags(t, b, true, true, true, true, true, true)
	triageSignIn(t, b, "consent-client", "private-client-key", "client")
	return b
}

// preparedConsentFixture creates a real actor-bound review for direct race controls.
func preparedConsentFixture(t *testing.T, subject string) (*browserFixture, Principal, proposalReview) {
	t.Helper()
	b := acceptanceFixture(t)
	p := enroll(t, b.svc, b.f, subject, "private-client-key", "client")
	review, err := b.svc.prepareProposalReview(t.Context(), p, proposalRequestID)
	if err != nil {
		t.Fatal(err)
	}
	return b, p, review
}

// acceptanceReviewForm uses a real session CSRF token without browser-supplied scope.
func acceptanceReviewForm(t *testing.T, b *browserFixture) url.Values {
	t.Helper()
	return url.Values{"csrf_token": {b.csrf("/portal/contact")}, "lang": {"en"}}
}

// acceptanceForm obtains the context and CSRF token from the actual review response.
func acceptanceForm(t *testing.T, b *browserFixture) url.Values {
	t.Helper()
	status, body, _ := b.request("POST", "/portal/requests/"+proposalRequestID+"/proposal-review", acceptanceReviewForm(t, b), b.site.URL)
	key := regexp.MustCompile(`name="context_key" value="([^"]+)"`).FindStringSubmatch(body)
	csrf := csrfInput.FindStringSubmatch(body)
	if status != 200 || len(key) != 2 || len(csrf) != 2 || !strings.Contains(body, "Confirm this proposal") {
		t.Fatalf("client review status=%d, want native exact-proposal confirmation", status)
	}
	return url.Values{"csrf_token": {html.UnescapeString(csrf[1])}, "context_key": {key[1]}, "confirm": {"yes"}, "lang": {"en"}}
}

func TestCustomerSeesTheOfferReviewBeforeTheOriginalRequest(t *testing.T) {
	b := acceptanceFixture(t)
	path := "/portal/requests/" + proposalRequestID
	for _, trial := range []struct{ lang, stage, intake, button string }{
		{"en", "Proposal ready for review", "Tell us what you would like to build", "Review before accepting"},
		{"da", "Tilbud klar til gennemgang", "Fortæl os, hvad du gerne vil bygge", "Gennemgå før accept"},
	} {
		document := mustPage(t, b, path+"?lang="+trial.lang)
		_, body, found := strings.Cut(document, `<main id="main" tabindex="-1">`)
		body, _, _ = strings.Cut(body, "</main>")
		action := `action="` + path + `/proposal-review"`
		stage, review := strings.Index(body, trial.stage), strings.Index(body, action)
		const originalRequest = `<details class="offer-original-request">`
		offer, original := strings.Index(body, `id="shared-proposal"`), strings.Index(body, originalRequest)
		if !found || !strings.Contains(body, "<h1>Fictional proposal request</h1>") || strings.Contains(body, trial.intake) ||
			stage < 0 || review <= stage || offer <= review || original <= offer || strings.Count(body, action) != 1 {
			t.Errorf("%s offer should show the project, one review action and the offer before the original request", trial.lang)
		}
		if review < 0 {
			t.Fatalf("%s offer has no review action", trial.lang)
		}
		form, _, _ := strings.Cut(body[review:], "</form>")
		csrf := csrfInput.FindStringSubmatch(form)
		if len(csrf) != 2 || !strings.Contains(form, trial.button) {
			t.Fatalf("%s review action has no native submit or CSRF token", trial.lang)
		}
		values := url.Values{"lang": {trial.lang}, "csrf_token": {html.UnescapeString(csrf[1])}}
		status, candidate, _ := b.request("POST", path+"/proposal-review", values, b.site.URL)
		if status != 200 || !strings.Contains(candidate, "A fictional first iteration") || !strings.Contains(candidate, `name="context_key"`) {
			t.Errorf("%s review did not open the shared version for confirmation: %d", trial.lang, status)
		}
		offer = strings.Index(candidate, `id="shared-proposal"`)
		accept := strings.Index(candidate, `action="`+path+`/proposal-acceptance"`)
		decline := strings.Index(candidate, `action="`+path+`/proposal-decline"`)
		original = strings.Index(candidate, originalRequest)
		if offer < 0 || accept <= offer || decline <= offer || original <= accept || original <= decline ||
			strings.Count(candidate, originalRequest) != 1 {
			t.Errorf("%s review should place the exact offer and both decisions before the original request", trial.lang)
		}
	}
}

// TestAcceptanceActualReviewConfirmationAndReceipt covers localized durable retries.
func TestAcceptanceActualReviewConfirmationAndReceipt(t *testing.T) {
	b := acceptanceFixture(t)
	f := acceptanceForm(t, b)
	path := "/portal/requests/" + proposalRequestID + "/proposal-acceptance"
	for range 2 {
		status, _, h := b.request("POST", path, f, b.site.URL)
		if status != 303 || h.Get("Location") != "/portal/requests/"+proposalRequestID+"?lang=en" {
			t.Fatalf("acceptance/retry=%d", status)
		}
	}
	for _, trial := range []struct{ lang, heading, intake, waitingForAgreement string }{
		{"en", "Acceptance recorded", "Tell us what you would like to build", "Scope and price must be agreed"},
		{"da", "Accept registreret", "Fortæl os, hvad du gerne vil bygge", "En aftale om omfang og pris er nødvendig"},
	} {
		status, body, h := b.request("GET", "/portal/requests/"+proposalRequestID+"?lang="+trial.lang, nil, "")
		_, contents, hasMain := strings.Cut(body, `<main id="main" tabindex="-1">`)
		contents, _, _ = strings.Cut(contents, "</main>")
		receipt := strings.Index(contents, trial.heading+" — Version 1</h2>")
		original := strings.Index(contents, `<details class="offer-original-request">`)
		if status != 200 || !hasMain || receipt < 0 || !strings.Contains(contents, "A fictional first iteration") || h.Get("Cache-Control") != "no-store" {
			t.Fatalf("durable %s receipt unavailable", trial.lang)
		}
		projectHeading := strings.Contains(contents, "<h1>Fictional proposal request</h1>")
		hasIntakeCopy := strings.Contains(contents, trial.intake)
		hasWaitingCopy := strings.Contains(contents, trial.waitingForAgreement)
		if strings.Count(contents, "A fictional first iteration") != 1 || strings.Contains(contents, `id="shared-proposal"`) ||
			strings.Contains(contents, "<h2>"+requestStage("proposal-accepted").Label(trial.lang)+"</h2>") {
			t.Errorf("%s receipt repeats the offer or its status", trial.lang)
		}
		if !projectHeading || original <= receipt || hasIntakeCopy || hasWaitingCopy {
			t.Fatalf("%s receipt layout: project heading %t, receipt at %d, original request at %d, intake copy %t, waiting copy %t",
				trial.lang, projectHeading, receipt, original, hasIntakeCopy, hasWaitingCopy)
		}
	}
	var count int
	if err := b.pool.QueryRow(b.f.ctx, `SELECT count(*) FROM portal_proposal_acceptances`).Scan(&count); err != nil || count != 1 {
		t.Fatal("acceptance retry did not preserve exactly one receipt", err)
	}
}

func TestOfferReviewKeepsWorkspaceContext(t *testing.T) {
	b := acceptanceFixture(t)
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_workspaces(id) VALUES ('private-client-key') ON CONFLICT DO NOTHING`)
	fixtureExec(t, owner, `INSERT INTO portal_workspace_settings(workspace_id,display_name) VALUES ('private-client-key','First Studio')`)
	for _, trial := range []struct{ lang, workspace, oneTime, monthly, scope string }{
		{"en", "Workspace", "One-time price", "Monthly price", "Scope"},
		{"da", "Arbejdsområde", "Engangspris", "Månedspris", "Omfang"},
	} {
		lang := trial.lang
		request := acceptanceReviewForm(t, b)
		request.Set("lang", lang)
		status, body, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/proposal-review", request, b.site.URL)
		workspace := strings.Index(body, `<p class="client-workspace">`+trial.workspace+` <strong>First Studio</strong></p>`)
		confirm := strings.Index(body, `id="confirm-proposal"`)
		navigation := `href="/portal/requests?lang=` + lang + `" aria-current="location"`
		if !strings.Contains(body, navigation) {
			t.Errorf("the %s offer review does not give the customer a link back to Requests", lang)
		}
		if status != http.StatusOK || workspace < 0 || confirm < workspace {
			t.Errorf("the %s offer review returned %d or did not keep the workspace visible before confirmation", lang, status)
		}
		oneTime := strings.Index(body, "<dt>"+trial.oneTime+"</dt>")
		monthly := strings.Index(body, "<dt>"+trial.monthly+"</dt>")
		scope := strings.Index(body, "<dt>"+trial.scope+"</dt>")
		if oneTime < 0 || monthly <= oneTime || scope <= monthly || confirm <= scope {
			t.Errorf("the %s offer review must show both prices before scope and confirmation", lang)
		}
	}
}

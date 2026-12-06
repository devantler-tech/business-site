package identity

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/devantler-tech/business-site/server/internal/zitadel"
)

func TestOperatorWritesStopBeforeUnrecordedProviderEffects(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	creates := inviteDirectory(t, b, false, false, nil)
	form := invitationForm(b)
	restoreAudit := pauseOperatorAudit(t)
	status, _, _ := b.request("POST", operatorAPIRoot+"/invitations", form, b.site.URL)
	count := b.invitationCount()
	if status != 503 || creates.Load() != 0 || count != 0 {
		t.Fatalf("unrecorded write had effects: status=%d providerCreates=%d invitations=%d", status, creates.Load(), count)
	}
	restoreAudit()
	status, _, _ = b.request("POST", operatorAPIRoot+"/invitations", form, b.site.URL)
	count = b.invitationCount()
	if status != 200 || creates.Load() != 1 || count != 1 {
		t.Fatalf("recorded write positive control failed: status=%d providerCreates=%d invitations=%d", status, creates.Load(), count)
	}
}

func inviteDirectory(t *testing.T, b *browserFixture, existing, fail bool, wait func(), removed ...bool) *atomic.Int32 {
	t.Helper()
	creates := new(atomic.Int32)
	matches := []map[string]any{}
	if existing {
		matches = append(matches, map[string]any{"userId": "customer-42", "details": map[string]string{"resourceOwner": "customers"}, "human": map[string]any{"email": map[string]string{"email": "ada@example.test"}}})
	}
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-zitadel-orgid") != "customers" {
			t.Error("provider organization missing")
			w.WriteHeader(403)
			return
		}
		if fail {
			w.WriteHeader(503)
			return
		}
		if wait != nil && r.Method != http.MethodGet {
			wait()
		}
		switch r.URL.Path {
		case "/v2/users":
			if err := json.NewEncoder(w).Encode(map[string]any{"result": matches}); err != nil {
				t.Error(err)
			}
		case "/management/v1/users/human":
			creates.Add(1)
			_, _ = fmt.Fprint(w, `{"userId":"customer-42","details":{"resourceOwner":"customers"}}`)
		case "/v2/users/customer-42":
			if len(removed) > 0 && removed[0] {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = fmt.Fprint(w, `{"user":{"userId":"customer-42","details":{"resourceOwner":"customers"},"human":{}}}`)
		default:
			t.Error("unexpected provider route")
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(s.Close)
	c, err := zitadel.New(s.URL, "customers", func() (string, error) { return "fixture-token", nil }, s.Client())
	if err != nil {
		t.Fatal(err)
	}
	if err := b.svc.LinkCustomerDirectory(c); err != nil {
		t.Fatal(err)
	}
	return creates
}

func invitationForm(b *browserFixture) url.Values {
	return url.Values{"name": {"Ada Lovelace"}, "email": {"ada@example.test"}, "workspace": {"client-b"}, "csrf_token": {b.csrf("/portal/operator/invitations/new")}}
}

func TestOperatorInvitationErrorReturnsToTheForm(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	form := invitationForm(b)
	form.Set("name", "Ada")
	for _, trial := range []struct{ lang, title, hint string }{
		{"en", "Invitation not sent", "already has access to that workspace"},
		{"da", "Invitationen blev ikke sendt", "allerede har adgang til arbejdsområdet"},
	} {
		t.Run(trial.lang, func(t *testing.T) {
			path := operatorAPIRoot + "/invitations?focus=workspace&lang=" + trial.lang
			request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, b.site.URL+path, strings.NewReader(form.Encode()))
			if err != nil {
				t.Fatal(err)
			}
			request.Header.Set("Accept", "text/html")
			request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			request.Header.Set("Origin", b.site.URL)
			response, err := b.client.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = response.Body.Close() }()
			body, err := io.ReadAll(response.Body)
			if err != nil || response.StatusCode != http.StatusBadRequest {
				t.Fatalf("invalid invitation returned %d: %v", response.StatusCode, err)
			}
			for _, want := range []string{"<h1>" + trial.title + "</h1>", trial.hint, `href="/portal/operator/invitations/new?lang=` + trial.lang + `"`} {
				if !strings.Contains(string(body), want) {
					t.Errorf("invitation error did not show %q", want)
				}
			}
		})
	}
}

func TestOperatorInvitesCustomerAndFirstSignInNeedsNoCode(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(fmt.Sprint(existing), func(t *testing.T) {
			b := newOperatorBrowserFixture(t)
			creates := inviteDirectory(t, b, existing, false, nil)
			status, body, _ := b.request("POST", operatorAPIRoot+"/invitations", invitationForm(b), b.site.URL)
			if status != 200 || !strings.Contains(body, `"workspace":"client-b"`) {
				t.Fatalf("invite failed: status=%d", status)
			}
			if (existing && creates.Load() != 0) || (!existing && creates.Load() != 1) {
				t.Fatal("customer identity was duplicated")
			}
			if got := b.auditRows(); got[len(got)-1] != "operator invitations.create allowed" {
				t.Fatalf("invitation was not audited: %q", got)
			}
			b.signOut()
			b.as(customeridentity.DexSubject("customer-42", customeridentity.ZitadelConnectorID))
			b.finish(b.start())
			status, body, _ = b.request("GET", "/portal/", nil, "")
			if status != 200 || !strings.Contains(body, "client-b") {
				t.Fatalf("first sign-in did not accept bound invitation: %d", status)
			}
		})
	}
}

func TestOperatorInviteProviderErrorsRecordNoInvitation(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	inviteDirectory(t, b, false, true, nil)
	status, _, _ := b.request("POST", operatorAPIRoot+"/invitations", invitationForm(b), b.site.URL)
	count := b.invitationCount()
	if status != 503 || count != 0 {
		t.Fatalf("provider error persisted an invitation: status=%d rows=%d", status, count)
	}
}

func TestOperatorInviteRejectsAccountRemovedAfterLookup(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	inviteDirectory(t, b, true, false, nil, true)
	status, _, _ := b.request("POST", operatorAPIRoot+"/invitations", invitationForm(b), b.site.URL)
	if status != http.StatusServiceUnavailable || b.invitationCount() != 0 {
		t.Fatalf("invitation outlived the account it named: status=%d", status)
	}
}

type pausedInvitationVerification struct {
	CustomerDirectory
	started, resume chan struct{}
}

func (p pausedInvitationVerification) VerifyUser(ctx context.Context, id string) error {
	close(p.started)
	select {
	case <-p.resume:
		return p.CustomerDirectory.VerifyUser(ctx, id)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestProviderVerificationKeepsOnlyTheInvitationIdentityLocked(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	b.invite("existing-invitation", "client-b", "client")
	inviteDirectory(t, b, true, false, nil)
	pause := pausedInvitationVerification{b.svc.customers, make(chan struct{}), make(chan struct{})}
	if err := b.svc.LinkCustomerDirectory(pause); err != nil {
		t.Fatal(err)
	}
	form := invitationForm(b)
	statuses := make(chan int, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		status, _, _ := b.request("POST", operatorAPIRoot+"/invitations", form, b.site.URL)
		statuses <- status
	}()
	resume := onceRelease(pause.resume)
	retainOperatorWorker(t, resume, done)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	select {
	case <-pause.started:
	case <-ctx.Done():
		t.Fatal("the invitation did not reach exact account verification")
	}
	subject := customeridentity.DexSubject("customer-42", customeridentity.ZitadelConnectorID)
	probe := beginFixtureTransaction(ctx, t, b.pool)
	var identityFree, workspaceFree bool
	if err := probe.QueryRow(ctx, `SELECT
 pg_try_advisory_xact_lock($1::int,hashtext($2 || ' ' || $3)),
 pg_try_advisory_xact_lock($4::int,hashtext($5))`,
		identityLock, b.f.issuer, subject, workspaceLock, form.Get("workspace")).Scan(&identityFree, &workspaceFree); err != nil {
		t.Fatal(err)
	}
	if err := probe.Rollback(ctx); err != nil || identityFree || !workspaceFree {
		t.Fatalf("provider verification must block removal of only the same account: identity free=%t workspace free=%t: %v", identityFree, workspaceFree, err)
	}
	closeWorkspace := url.Values{"workspace": {"client-b"}, "confirm": {"client-b"}, "csrf_token": {form.Get("csrf_token")}}
	if status, _, _ := b.request("POST", operatorAPIRoot+"/workspaces/delete", closeWorkspace, b.site.URL); status != http.StatusOK {
		t.Fatalf("workspace closure was refused while verification waited: %d", status)
	}
	resume()
	select {
	case status := <-statuses:
		if status != http.StatusServiceUnavailable || b.invitationCount() != 1 {
			t.Fatalf("verification could reopen the closed workspace: %d", status)
		}
	case <-ctx.Done():
		t.Fatal("the invitation did not finish after verification")
	}
}

func TestConcurrentOperatorInvitesHaveOnePendingInvitation(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	inviteDirectory(t, b, true, false, nil)
	form := invitationForm(b)
	migrator := migrationDB(t)
	holder := beginFixtureTransaction(t.Context(), t, migrator)
	subject := customeridentity.DexSubject("customer-42", customeridentity.ZitadelConnectorID)
	if err := lockIdentity(t.Context(), holder, b.f.issuer, subject); err != nil {
		t.Fatal(err)
	}
	resume := sync.OnceFunc(func() {
		fresh, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = holder.Rollback(fresh)
	})
	statuses := make(chan int, 2)
	done := make(chan struct{})
	var workers sync.WaitGroup
	workers.Add(2)
	for range 2 {
		go func() {
			defer workers.Done()
			s, _, _ := b.request("POST", operatorAPIRoot+"/invitations", form, b.site.URL)
			statuses <- s
		}()
	}
	go func() { workers.Wait(); close(done) }()
	retainOperatorWorker(t, resume, done)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	waitForFixtureDatabaseLock(ctx, t, migrator, `SELECT count(*)=2 FROM pg_locks WHERE locktype='advisory' AND database=(SELECT oid FROM pg_database WHERE datname=current_database()) AND classid=$1::oid AND objid=hashtext($2 || ' ' || $3)::oid AND objsubid=2 AND NOT granted`, identityLock, b.f.issuer, subject)
	resume()
	a, c := <-statuses, <-statuses
	count := b.invitationCount()
	if count != 1 || (a != 200 && c != 200) || (a == 200 && c == 200) {
		t.Fatalf("concurrent invitation was not single-use: statuses=%d,%d rows=%d", a, c, count)
	}
}

func TestOperatorInviteRequiresCurrentAuthorityAfterProviderWait(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	var revoked atomic.Bool
	inviteDirectory(t, b, true, false, func() {
		if revoked.CompareAndSwap(false, true) {
			if _, err := b.pool.Exec(t.Context(), `DELETE FROM portal_sessions`); err != nil {
				t.Error(err)
			}
		}
	})
	status, _, _ := b.request("POST", operatorAPIRoot+"/invitations", invitationForm(b), b.site.URL)
	count := b.invitationCount()
	if status != 503 || count != 0 {
		t.Fatalf("expired operator persisted an invitation: status=%d rows=%d", status, count)
	}
}

func TestOperatorInviteValidatesBeforeProviderAndRetainsCSRF(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	creates := inviteDirectory(t, b, false, false, nil)
	for field, value := range map[string]string{"name": "Ada", "email": "Ada <ada@example.test>", "workspace": operatorWorkspace, "csrf_token": "invalid"} {
		form := invitationForm(b)
		form.Set(field, value)
		status, _, _ := b.request("POST", operatorAPIRoot+"/invitations", form, b.site.URL)
		want := 400
		if field == "csrf_token" {
			want = 403
		}
		if status != want || creates.Load() != 0 {
			t.Fatalf("invalid %s reached provider: status=%d", field, status)
		}
	}
}

func TestCustomerCannotInviteAnotherWorkspace(t *testing.T) {
	b := newBrowserFixture(t)
	creates := inviteDirectory(t, b, false, false, nil)
	b.finish(b.startInvited("client-a", "client-a", "client"))
	form := url.Values{"name": {"Ada Lovelace"}, "email": {"ada@example.test"}, "workspace": {"client-b"}, "csrf_token": {b.csrf("/portal/contact")}}
	status, _, _ := b.request("POST", operatorAPIRoot+"/invitations", form, b.site.URL)
	if status != 403 || creates.Load() != 0 {
		t.Fatalf("customer invited another workspace: %d", status)
	}
	if got := b.auditRows(); got[len(got)-1] != "other invitations.create refused" {
		t.Fatal("refusal was not audited")
	}
}

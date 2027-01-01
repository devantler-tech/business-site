package identity

// cspell:words beholde planlagt

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
)

type expiryDirectory struct {
	*fixtureAccountDeletion
	email, language string
	unverified      bool
	reads           int
}

func (d *expiryDirectory) Account(ctx context.Context, id string) (customeridentity.Account, error) {
	d.reads++
	a, err := d.fixtureAccountDeletion.Account(ctx, id)
	a.Email, a.PreferredLanguage, a.EmailVerified = d.email, d.language, !d.unverified
	return a, err
}

func (d *expiryDirectory) DeleteCustomerAccount(ctx context.Context, target CustomerDeletionTarget, warned string, allowed func() bool) error {
	if d.effects == 0 && (d.email != warned || d.unverified) {
		return ErrDenied
	}
	return d.fixtureAccountDeletion.DeleteCustomerAccount(ctx, target, warned, allowed)
}

var expiryFlags = []string{"portal-identity", "portal-account-expiry", "portal-account-expiry-warning", "portal-account-expiry-receipt"}

func expiryFixture(t *testing.T) (*browserFixture, *expiryDirectory, *fakeMailer) {
	t.Helper()
	b := newBrowserFixture(t)
	b.svc = New(b.pool, &Broker{issuer: retentionIssuer, verifier: b.f.broker.verifier}, b.svc.flags)
	d := &expiryDirectory{fixtureAccountDeletion: &fixtureAccountDeletion{journal: &fixtureDeletionJournal{}, current: fixtureDeletionTarget("former")},
		email: "former@example.invalid"}
	if b.svc.LinkOperators([]string{signInFixtureSubject("operator")}) != nil || b.svc.LinkCustomerDirectory(d) != nil || b.svc.LinkCustomerAccountDeletion(d, d.journal) != nil {
		t.Fatal("expiry fixture")
	}
	setFixturePortalFlags(t, b, expiryFlags, []any{true, true, true, true})
	return b, d, mailFixture(t, b)
}

func TestAccountExpiryAfterLastCopenhagenDay(t *testing.T) {
	b, d, m := expiryFixture(t)
	ctx := t.Context()
	// The stored instant falls just after local midnight, across the spring clock change.
	deadline := time.Date(2026, 3, 29, 22, 10, 0, 0, time.UTC)
	subject := signInFixtureSubject("former")
	closeFixtureAccount(t, b.pool, subject, deadline.Add(-720*time.Hour))
	run := func(at time.Time) {
		t.Helper()
		if err := b.svc.processAccountExpiries(ctx, m, at); err != nil {
			t.Fatal(err)
		}
	}
	run(deadline.AddDate(0, 0, -8))
	if d.reads != 0 {
		t.Fatal("too early")
	}
	run(deadline.AddDate(0, 0, -7).Add(time.Hour))
	run(deadline.AddDate(0, 0, -7).Add(time.Hour))
	run(time.Date(2026, 3, 30, 21, 59, 59, 0, time.UTC))
	messages := m.messages()
	if len(messages) != 1 || messages[0].To != d.email || d.calls != 0 || fixtureCount(t, "portal_customer_deletions") != 0 {
		t.Fatalf("before expiry: %+v", messages)
	}
	for _, part := range []string{"2026-03-31", "no longer be able to sign in", "ned@devantler.tech", "invitation"} {
		if !strings.Contains(messages[0].Body, part) {
			t.Errorf("warning missing %q", part)
		}
	}
	run(time.Date(2026, 3, 30, 22, 0, 0, 0, time.UTC))
	deliverFixtureMail(t, b, m)
	messages = m.messages()
	if len(messages) != 2 || messages[1].To != d.email || messages[0].ID == messages[1].ID || d.calls != 1 || d.effects != 1 || d.journal.confirmed != d.current {
		t.Fatalf("after expiry: %+v", messages)
	}
	for _, part := range []string{"deleted", "no longer sign in", "new invitation", "new account", "ned@devantler.tech"} {
		if !strings.Contains(messages[1].Body, part) {
			t.Errorf("receipt missing %q", part)
		}
	}
	var cleared bool
	if err := b.pool.QueryRow(ctx, `SELECT r.recipient IS NULL AND r.state='sent' AND d.confirmed_at IS NOT NULL
 FROM portal_account_expiry_receipts r JOIN portal_customer_deletions d USING(issuer,subject)`).Scan(&cleared); err != nil || !cleared {
		t.Fatal("missing confirmation or retained address", err)
	}
}

func TestAccountExpiryNeedsNoticeAndStillUnusedAccess(t *testing.T) {
	b, d, m := expiryFixture(t)
	ctx := t.Context()
	now := time.Now().In(copenhagen)
	subject := signInFixtureSubject("former")
	closeFixtureAccount(t, b.pool, subject, now.AddDate(0, 0, -60))
	for _, values := range [][]any{{true, nil, true, true}, {true, true, "true", true}, {true, true, true, false}, {false, true, true, true}} {
		setFixturePortalFlags(t, b, expiryFlags, values)
		deliverFixtureMail(t, b, m)
	}
	if d.reads != 0 {
		t.Fatal("incomplete gates reached the directory")
	}
	setFixturePortalFlags(t, b, expiryFlags, []any{true, true, true, true})
	d.language = "da-DK"
	m.fail = true
	if err := b.svc.SendQueuedMail(ctx); !errors.Is(err, errAccountExpiry) {
		t.Fatalf("warning failure: %v", err)
	}
	m.fail = false
	deliverFixtureMail(t, b, m)
	if len(m.messages()) != 0 || d.calls != 0 {
		t.Fatal("ignored retry delay or deleted without warning")
	}
	fixtureExec(t, migrationDB(t), `UPDATE portal_account_expiry_warnings SET retry_at=now()`)
	messages := deliverFixtureMail(t, b, m)
	if len(messages) != 1 || !strings.Contains(messages[0].Body, retentionLastDay(now.AddDate(0, 0, 7))) || !strings.Contains(messages[0].Body, "beholde kontoen") {
		t.Fatalf("late notice: %+v", messages)
	}
	if err := b.svc.Invite(ctx, Invitation{retentionIssuer, subject, "client-b", "client", now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	run := func() {
		t.Helper()
		if err := b.svc.processAccountExpiries(ctx, m, now.AddDate(0, 0, 8)); err != nil {
			t.Fatal(err)
		}
	}
	run()
	fixtureExec(t, b.pool, `UPDATE portal_invitations SET revoked=true WHERE subject=$1`, subject)
	fixtureExec(t, b.pool, `INSERT INTO portal_memberships(issuer,subject,client_id,role,revoked) VALUES ($1,$2,'client-b','client',true)`, retentionIssuer, subject)
	run()
	fixtureExec(t, b.pool, `UPDATE portal_memberships SET revoked=false WHERE subject=$1`, subject)
	run()
	fixtureExec(t, b.pool, `DELETE FROM portal_memberships WHERE subject=$1`, subject)
	run() // Latest deletion lacks a closure. The old warning no longer applies.
	if d.calls != 0 || len(m.messages()) != 1 || fixtureCount(t, "portal_customer_deletions") != 0 {
		t.Fatal("new access or missing closure ignored")
	}
}

func TestAccountExpiryRetriesOnlyItsOwnConfirmedRemoval(t *testing.T) {
	b, d, m := expiryFixture(t)
	ctx := t.Context()
	owner := migrationDB(t)
	now := time.Now()
	closeFixtureAccount(t, b.pool, signInFixtureSubject("former"), now.AddDate(-4, 0, 0))
	d.language = "da"
	if err := b.svc.processAccountExpiries(ctx, m, now.AddDate(0, 0, -10)); err != nil {
		t.Fatal(err)
	}
	d.journal.confirmErr = errors.New("private journal failure")
	failure := func() {
		t.Helper()
		if err := b.svc.SendQueuedMail(ctx); err == nil || err.Error() != errAccountExpiry.Error() {
			t.Fatalf("expected sanitized error: %v", err)
		}
		fixtureExec(t, owner, `UPDATE portal_account_expiry_receipts SET retry_at=now()`)
	}
	d.journal.err = errors.New("intent unavailable")
	failure()
	d.journal.err = nil
	d.email = "changed@example.invalid"
	failure()
	if d.effects != 0 || len(m.messages()) != 1 {
		t.Fatal("removed an identity with a different address")
	}
	d.email = "former@example.invalid"
	failure()
	if d.effects != 1 || len(m.messages()) != 1 {
		t.Fatal("confirmation sent before journal confirmation")
	}
	if _, err := PurgeExpiredClients(ctx, owner, now); err != nil || fixtureCount(t, "portal_account_expiry_warnings") != 1 {
		t.Fatal("lost the pending removal during history cleanup", err)
	}
	d.journal.confirmErr = nil
	m.fail = true
	failure()
	m.fail = false
	messages := deliverFixtureMail(t, b, m)
	deliverFixtureMail(t, b, m)
	if d.effects != 1 || d.calls != 2 || d.reads != 2 || len(messages) != 2 || len(m.messages()) != 2 || messages[1].To != d.email || !strings.Contains(messages[1].Body, "ny invitation") {
		t.Fatalf("failed recovery: %+v", m.messages())
	}
	if _, err := PurgeExpiredClients(ctx, owner, now); err != nil || fixtureCount(t, "portal_account_expiry_warnings") != 0 {
		t.Fatal("confirmed removal kept expired history", err)
	}
}

func TestAccountExpiryHoldsUncertainMail(t *testing.T) {
	for _, receipt := range []bool{false, true} {
		b, d, m := expiryFixture(t)
		now := time.Now()
		closeFixtureAccount(t, b.pool, signInFixtureSubject("former"), now.AddDate(0, 0, -55))
		if receipt {
			if err := b.svc.processAccountExpiries(t.Context(), m, now.AddDate(0, 0, -10)); err != nil {
				t.Fatal(err)
			}
		}
		lost := &unconfirmedMailer{}
		run := func() error { return b.svc.processAccountExpiries(t.Context(), lost, now) }
		if !errors.Is(run(), errAccountExpiry) {
			t.Fatal("unconfirmed mail appeared accepted")
		}
		if err := run(); err != nil || lost.attempts != 1 || (d.effects == 1) != receipt {
			t.Fatal("uncertain submission was retried or authorized deletion", err)
		}
	}
}

func TestAccountExpiryRequiresTheCurrentVerifiedAddress(t *testing.T) {
	b, d, m := expiryFixture(t)
	owner := migrationDB(t)
	now := time.Now().In(copenhagen)
	subject := signInFixtureSubject("former")
	closeFixtureAccount(t, b.pool, subject, now.AddDate(0, 0, -45))
	d.unverified = true
	if err := b.svc.SendQueuedMail(t.Context()); !errors.Is(err, errAccountExpiry) || len(m.messages()) != 0 {
		t.Fatal("unverified account received mail", err)
	}
	fixtureExec(t, owner, `UPDATE portal_account_expiry_warnings SET retry_at=now()`)
	d.unverified = false
	first := deliverFixtureMail(t, b, m)
	if len(first) != 1 {
		t.Fatal("missing initial warning")
	}
	d.email = "changed@example.invalid"
	later := now.AddDate(0, 0, 7)
	for range 2 {
		if err := b.svc.processAccountExpiries(t.Context(), m, later); err != nil {
			t.Fatal(err)
		}
	}
	messages := m.messages()
	if d.calls != 0 || len(messages) != 2 || messages[1].To != d.email || !strings.Contains(messages[1].Body, retentionLastDay(later.AddDate(0, 0, 7))) {
		t.Fatal("the new address did not receive its own notice period")
	}
	rows, err := b.svc.customerAccountAccess(t.Context(), b.pool, []customeridentity.Account{{ID: "former"}}, "en")
	if err != nil || len(rows) != 1 || rows[0].ScheduledOn == nil || rows[0].ScheduledOn.Format(time.DateOnly) != retentionLastDay(later.AddDate(0, 0, 7)) {
		t.Fatal("operator date disagrees with warning", err)
	}
}

func TestAccountExpiryExcludesManualAndProtectedAccounts(t *testing.T) {
	b, d, m := expiryFixture(t)
	now := time.Now()
	for _, id := range []string{"operator", "other-issuer", "manual", "staff", "returned"} {
		closeFixtureAccount(t, b.pool, signInFixtureSubject(id), now.AddDate(0, 0, -40))
	}
	fixtureExec(t, b.pool, `INSERT INTO portal_memberships(issuer,subject,client_id,role)
 VALUES('https://other.invalid',$1,'client-a','client'),($2,$3,$4,'operator'),($2,$5,'client-b','client')`,
		signInFixtureSubject("other-issuer"), retentionIssuer, signInFixtureSubject("staff"), operatorWorkspace, signInFixtureSubject("returned"))
	fixtureExec(t, b.pool, `DELETE FROM portal_memberships WHERE role='operator'`)
	fixtureExec(t, b.pool, `INSERT INTO portal_customer_deletions(issuer,subject,provider_organization,provider_created_at)
 VALUES($1,$2,'test-org','2026-01-01T00:00:00Z')`, retentionIssuer, signInFixtureSubject("manual"))
	fixtureExec(t, b.pool, `INSERT INTO portal_invitations(token_digest,issuer,subject,client_id,role,expires_at)
 VALUES($1,$2,$3,'client-a','client',now()-interval '45 days')`, digest(secret()), retentionIssuer, signInFixtureSubject("unused"))
	deliverFixtureMail(t, b, m)
	if d.reads != 0 || d.calls != 0 || len(m.messages()) != 0 {
		t.Fatal("protected account reached the provider")
	}
}

func TestAccountExpirySerializesWorkersAndShowsThePromisedDate(t *testing.T) {
	b, d, m := expiryFixture(t)
	ctx := t.Context()
	subject := signInFixtureSubject("former")
	today := time.Now().In(copenhagen)
	closeFixtureAccount(t, b.pool, subject, today.AddDate(0, 0, -55))
	// Two replicas can both see the same work before either takes the account lock.
	run := func(at time.Time) {
		t.Helper()
		results := make(chan error, 2)
		for range 2 {
			go func() { results <- b.svc.processAccountExpiries(ctx, m, at) }()
		}
		for range 2 {
			if err := <-results; err != nil {
				t.Error(err)
			}
		}
	}
	run(today)
	if d.reads != 1 || len(m.messages()) != 1 {
		t.Fatal("duplicate account warning")
	}
	rows, err := b.svc.customerAccountAccess(ctx, b.pool, []customeridentity.Account{{ID: "former"}}, "en")
	if err != nil || len(rows) != 1 {
		t.Fatal("missing account", err)
	}
	setFixturePortalFlags(t, b, expiryFlags, []any{true, false, true, true})
	for lang, label := range map[string]string{"en": "Scheduled deletion", "da": "Planlagt sletning"} {
		var page strings.Builder
		data := customerAccountsPage{pageData: pageData{Lang: lang}, AutomaticExpiry: b.svc.accountExpiryReady(ctx), ToDelete: rows}
		if err := browserPage.ExecuteTemplate(&page, "accounts-to-delete", data); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(page.String(), label) || !strings.Contains(page.String(), retentionLastDay(today.AddDate(0, 0, 7))) {
			t.Fatal("missing promised date", lang)
		}
	}
	fixtureExec(t, b.pool, `INSERT INTO portal_operator_mails(kind,subject,due_on)
 SELECT 'sign-in-due',$1,(remove_by AT TIME ZONE 'Europe/Copenhagen')::date FROM portal_customer_account_closures`, subject)
	conn, err := b.pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	due, err := b.svc.dueSignIns(ctx, conn.Conn())
	conn.Release()
	if err != nil || len(due.Subjects) != 0 {
		t.Fatal("asked the operator to delete before the promised date", err)
	}
	setFixturePortalFlags(t, b, expiryFlags, []any{true, true, true, true})
	run(today.AddDate(0, 0, 7))
	if d.calls != 1 || len(m.messages()) != 2 {
		t.Fatal("duplicate removal or receipt")
	}
}

package identity

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5/pgxpool"
)

type reviewDispatchDirectory struct {
	managementDirectory
	read func(context.Context, string) (customeridentity.Account, error)
}

func (d *reviewDispatchDirectory) Account(ctx context.Context, id string) (customeridentity.Account, error) {
	return d.read(ctx, id)
}

const (
	reviewTestDestination = "fixture+business@invite.trustpilot.com"
	reviewTestRecipient   = "ordering-customer@example.invalid"
)

func reviewDispatchFixture(t *testing.T) (*browserFixture, *pgxpool.Pool, string, string, func()) {
	t.Helper()
	b := acceptanceFixture(t)
	subject := customeridentity.DexSubject("fixture-review-customer", customeridentity.ZitadelConnectorID)
	b.signOut()
	triageSignIn(t, b, subject, "private-client-key", "client")
	if status, _, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/proposal-acceptance", acceptanceForm(t, b), b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the customer could not accept the proposal: %d", status)
	}
	billingFlags(t, b, true)
	confirmationFixture(t, b)
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_contacts(client_id,name,email,revision,billing_country,street,zip,city)
 VALUES('private-client-key','Unrelated contact','other@example.invalid',1,'DK','Testvej 1','1000','Testby')`)
	placeInvoiceOrder(t, b)
	b.signOut()
	triageSignIn(t, b, "handoff-operator", "operator-workspace", "operator")
	seedProjectHandoffReady(t, owner)
	names := append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress", "portal-review-preferences",
		"portal-review-invitations", "portal-review-invitation-dispatch")
	values := []any{true, true, true, true, true, true, true, true, true, true, false}
	setFixturePortalFlags(t, b, names, values)
	path := "/portal/operator/requests/" + proposalRequestID
	form := projectHandoffForm(t, b, path, mustPage(t, b, path))
	if status, _, _ := b.request(http.MethodPost, path+"/handoff", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("the handoff returned %d", status)
	}
	var reference string
	if err := owner.QueryRow(t.Context(), `SELECT reference::text FROM portal_review_invitation_queue WHERE subject=$1`,
		subject).Scan(&reference); err != nil {
		t.Fatal(err)
	}
	return b, owner, subject, reference, func() {
		values[len(values)-1] = true
		setFixturePortalFlags(t, b, names, values)
	}
}

func reviewDispatchAccount(id string) (customeridentity.Account, error) {
	if id != "fixture-review-customer" {
		return customeridentity.Account{}, ErrDenied
	}
	return customeridentity.Account{ID: id, Profile: customeridentity.Profile{Email: reviewTestRecipient, EmailVerified: true}}, nil
}

func linkReviewDispatchDirectory(t *testing.T, b *browserFixture, read func(context.Context, string) (customeridentity.Account, error)) {
	t.Helper()
	if err := b.svc.LinkCustomerDirectory(&reviewDispatchDirectory{read: read}); err != nil {
		t.Fatal(err)
	}
}

func TestReviewDispatchHoldsAnUnconfirmedSubmission(t *testing.T) {
	b, _, _, reference, enable := reviewDispatchFixture(t)
	linkReviewDispatchDirectory(t, b, func(_ context.Context, id string) (customeridentity.Account, error) {
		return reviewDispatchAccount(id)
	})
	var attempts int
	send := func(_ context.Context, to, accountEmail, id, locale string) error {
		attempts++
		if to != reviewTestDestination || accountEmail != reviewTestRecipient || id != reference || locale != "en-GB" {
			t.Fatal("the trigger did not use the verified ordering account and stable reference")
		}
		return mail.ErrDeliveryUnconfirmed
	}
	if err := b.svc.SendQueuedReviewInvitations(t.Context(), reviewTestDestination, send); err != nil || attempts != 0 {
		t.Fatalf("the default-off worker attempted to send: %d, %v", attempts, err)
	}
	enable()
	if err := b.svc.SendQueuedReviewInvitations(t.Context(), reviewTestDestination, send); !errors.Is(err, mail.ErrDeliveryUnconfirmed) {
		t.Fatalf("the worker did not report an unconfirmed submission: %v", err)
	}
	if err := b.svc.SendQueuedReviewInvitations(t.Context(), reviewTestDestination, send); err != nil || attempts != 1 {
		t.Fatalf("the worker replayed an unconfirmed submission: %d, %v", attempts, err)
	}
}

func TestReviewDispatchRetriesOnlyAfterDefinitiveRefusal(t *testing.T) {
	b, owner, _, reference, enable := reviewDispatchFixture(t)
	linkReviewDispatchDirectory(t, b, func(_ context.Context, id string) (customeridentity.Account, error) {
		account, err := reviewDispatchAccount(id)
		account.PreferredLanguage = "da-DK"
		return account, err
	})
	enable()
	var attempts int
	send := func(_ context.Context, to, accountEmail, id, locale string) error {
		attempts++
		if to != reviewTestDestination || accountEmail != reviewTestRecipient || id != reference || locale != "da-DK" {
			t.Fatal("the retry changed the invitation details")
		}
		if attempts == 1 {
			return mail.ErrReviewInvitationRefused
		}
		return nil
	}
	if err := b.svc.SendQueuedReviewInvitations(t.Context(), reviewTestDestination, send); !errors.Is(err, mail.ErrReviewInvitationRefused) {
		t.Fatalf("the worker did not report a definite refusal: %v", err)
	}
	if err := b.svc.SendQueuedReviewInvitations(t.Context(), reviewTestDestination, send); err != nil || attempts != 1 {
		t.Fatalf("the worker retried before the delay elapsed: %d, %v", attempts, err)
	}
	fixtureExec(t, owner, `UPDATE portal_review_invitation_queue SET retry_at = clock_timestamp() WHERE reference=$1::uuid`, reference)
	if err := b.svc.SendQueuedReviewInvitations(t.Context(), reviewTestDestination, send); err != nil || attempts != 2 {
		t.Fatalf("the worker did not retry after the delay: %d, %v", attempts, err)
	}
	var submitted bool
	if err := owner.QueryRow(t.Context(), `SELECT submitted_at IS NOT NULL AND attempt_count = 2
 FROM portal_review_invitation_queue WHERE reference=$1::uuid`, reference).Scan(&submitted); err != nil || !submitted {
		t.Fatalf("the SMTP acceptance was not recorded: %t, %v", submitted, err)
	}
	if err := b.svc.SendQueuedReviewInvitations(t.Context(), reviewTestDestination, send); err != nil || attempts != 2 {
		t.Fatalf("the worker replayed a submitted invitation: %d, %v", attempts, err)
	}
}

func TestReviewDispatchRespectsOptOutAfterListingCandidates(t *testing.T) {
	b, owner, subject, reference, enable := reviewDispatchFixture(t)
	var read bool
	linkReviewDispatchDirectory(t, b, func(_ context.Context, id string) (customeridentity.Account, error) {
		read = true
		fixtureExec(t, owner, `INSERT INTO portal_review_invitation_opt_outs(issuer,subject) VALUES($1,$2)`,
			b.svc.broker.issuer, subject)
		return reviewDispatchAccount(id)
	})
	enable()
	send := func(context.Context, string, string, string, string) error {
		t.Fatal("the worker tried to submit an invitation after the customer opted out")
		return nil
	}
	if err := b.svc.SendQueuedReviewInvitations(t.Context(), reviewTestDestination, send); err != nil || !read {
		t.Fatalf("the worker did not reach the simulated concurrent opt-out: %t, %v", read, err)
	}
	var attempts int
	if err := owner.QueryRow(t.Context(), `SELECT attempt_count FROM portal_review_invitation_queue
 WHERE reference=$1::uuid`, reference).Scan(&attempts); err != nil || attempts != 0 {
		t.Fatalf("the worker recorded an attempt for an opted-out customer: %d, %v", attempts, err)
	}
}

func TestReviewDispatchSkipsStaleDeliveries(t *testing.T) {
	for _, trial := range []struct {
		name          string
		expectedReads int
	}{
		{name: "expired before listing"},
		{name: "expired during account lookup", expectedReads: 1},
	} {
		t.Run(trial.name, func(t *testing.T) {
			b, owner, _, reference, enable := reviewDispatchFixture(t)
			ageDelivery := func() {
				fixtureExec(t, owner, `WITH dated_handoff AS (
 UPDATE portal_project_handoffs h
 SET verified_at = clock_timestamp() - interval '24 hours'
 FROM portal_review_invitation_queue q
 WHERE q.reference=$1::uuid AND h.finished_event=q.handoff_event
 RETURNING h.finished_event, h.verified_at
)
UPDATE portal_review_invitation_queue q SET verified_at=h.verified_at
FROM dated_handoff h WHERE q.handoff_event=h.finished_event`, reference)
			}
			if trial.expectedReads == 0 {
				ageDelivery()
			}
			var reads int
			linkReviewDispatchDirectory(t, b, func(_ context.Context, id string) (customeridentity.Account, error) {
				reads++
				if trial.expectedReads != 0 {
					ageDelivery()
				}
				return reviewDispatchAccount(id)
			})
			enable()
			var submissions int
			send := func(context.Context, string, string, string, string) error {
				submissions++
				return nil
			}
			if err := b.svc.SendQueuedReviewInvitations(t.Context(), reviewTestDestination, send); err != nil {
				t.Fatal(err)
			}
			if reads != trial.expectedReads || submissions != 0 {
				t.Errorf("expired invitation used the directory %d times and submitted %d messages", reads, submissions)
			}
			var preserved bool
			if err := owner.QueryRow(t.Context(), `SELECT attempt_count=0 AND attempt_started_at IS NULL AND submitted_at IS NULL
 FROM portal_review_invitation_queue WHERE reference=$1::uuid`, reference).Scan(&preserved); err != nil || !preserved {
				t.Fatalf("the expired invitation did not preserve the unsent suppression record: %t, %v", preserved, err)
			}
		})
	}
}

func TestReviewDispatchDefersAnUnavailableAddressWithoutSpendingAnAttempt(t *testing.T) {
	b, owner, _, reference, enable := reviewDispatchFixture(t)
	var lookups int
	linkReviewDispatchDirectory(t, b, func(context.Context, string) (customeridentity.Account, error) {
		lookups++
		return customeridentity.Account{}, ErrDenied
	})
	enable()
	send := func(context.Context, string, string, string, string) error {
		t.Fatal("the worker attempted to submit an invitation without a verified address")
		return nil
	}
	if err := b.svc.SendQueuedReviewInvitations(t.Context(), reviewTestDestination, send); err == nil {
		t.Fatal("the worker did not report the failed directory lookup")
	}
	if err := b.svc.SendQueuedReviewInvitations(t.Context(), reviewTestDestination, send); err != nil || lookups != 1 {
		t.Fatalf("the unavailable address immediately returned to the front of the queue: %d lookups, %v", lookups, err)
	}
	var deferred bool
	if err := owner.QueryRow(t.Context(), `SELECT attempt_count = 0 AND retry_at > clock_timestamp()
 FROM portal_review_invitation_queue WHERE reference=$1::uuid`, reference).Scan(&deferred); err != nil || !deferred {
		t.Fatalf("the unavailable address spent an SMTP attempt or was not deferred: %t, %v", deferred, err)
	}
}

func TestReviewDispatchSubmitsOnceWhenTwoWorkersSeeTheSameCandidate(t *testing.T) {
	b, _, _, _, enable := reviewDispatchFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	pending := make(chan struct{}, 2)
	proceed := make(chan struct{})
	linkReviewDispatchDirectory(t, b, func(ctx context.Context, id string) (customeridentity.Account, error) {
		pending <- struct{}{}
		select {
		case <-ctx.Done():
			return customeridentity.Account{}, ctx.Err()
		case <-proceed:
			return reviewDispatchAccount(id)
		}
	})
	enable()
	var attempts atomic.Int32
	send := func(context.Context, string, string, string, string) error {
		attempts.Add(1)
		return nil
	}
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- b.svc.SendQueuedReviewInvitations(ctx, reviewTestDestination, send) }()
	}
	for range 2 {
		select {
		case <-pending:
		case <-ctx.Done():
			t.Fatal("both workers did not load the same candidate")
		}
	}
	close(proceed)
	for range 2 {
		select {
		case err := <-results:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal("the invitation workers did not finish")
		}
	}
	if count := attempts.Load(); count != 1 {
		t.Fatalf("the workers submitted %d copies of the invitation", count)
	}
}

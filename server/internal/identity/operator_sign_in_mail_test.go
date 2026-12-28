package identity

// cspell:words adgang adgange lukkede slettes

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/jackc/pgx/v5/pgxpool"
)

const signInDueSubject = "Lukkede adgange skal slettes"

type signInMailFixture struct {
	*browserFixture
	mailer    *fakeMailer
	directory []string
	reads     int
	broken    bool
}

func newSignInMailFixture(t *testing.T, directory ...string) *signInMailFixture {
	t.Helper()
	b, m := emptyOperatorMailFixture(t)
	f := &signInMailFixture{browserFixture: b, mailer: m, directory: directory}
	// The mail worker must manage with the one connection that it holds.
	config := b.pool.Config()
	config.MaxConns, config.MinConns, config.MinIdleConns = 1, 0, 0
	single, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(single.Close)
	b.svc.pool = single
	if err := b.svc.LinkCustomerDirectory(&accountListDirectory{list: func(uint64) ([]customeridentity.Account, bool, error) {
		f.reads++
		if f.broken {
			return nil, false, ErrDenied
		}
		var accounts []customeridentity.Account
		for _, id := range f.directory {
			accounts = append(accounts, customeridentity.Account{ID: id, Profile: customeridentity.Profile{Name: "Fictional " + id, Email: id + "@example.invalid"}})
		}
		return accounts, false, nil
	}}); err != nil {
		t.Fatal(err)
	}
	return f
}

func signInFixtureSubject(id string) string {
	return customeridentity.DexSubject(id, customeridentity.ZitadelConnectorID)
}

func (f *signInMailFixture) join(t *testing.T, id string) {
	t.Helper()
	fixtureExec(t, f.pool, `INSERT INTO portal_memberships(issuer,subject,client_id,role) VALUES($1,$2,'client-a','client')`, f.f.issuer, signInFixtureSubject(id))
}

// leave ends a membership that many days ago. The sign-in's last day is 30 days later.
func (f *signInMailFixture) leave(t *testing.T, id string, days int) {
	t.Helper()
	fixtureExec(t, f.pool, `DELETE FROM portal_memberships WHERE issuer=$1 AND subject=$2`, f.f.issuer, signInFixtureSubject(id))
	today := time.Now().In(copenhagen)
	noon := time.Date(today.Year(), today.Month(), today.Day()-days, 12, 0, 0, 0, copenhagen)
	fixtureExec(t, migrationDB(t), `UPDATE portal_membership_transitions SET recorded_at=$2 WHERE subject=$1`, signInFixtureSubject(id), noon)
}

// restart forgets when the directory was last read, as a new process does.
func (f *signInMailFixture) restart(t *testing.T) {
	t.Helper()
	f.svc.signInMailChecked.Store(nil)
	deliverFixtureMail(t, f.browserFixture, f.mailer)
}

func (f *signInMailFixture) assertBodies(t *testing.T, want ...string) {
	t.Helper()
	assertOperatorSubjects(t, f.mailer, slices.Repeat([]string{signInDueSubject}, len(want))...)
	for i, message := range f.mailer.messages() {
		if !strings.HasPrefix(message.Body, want[i]) || !strings.HasSuffix(message.Body, "/operator/customer-accounts?lang=da\n") {
			t.Errorf("email %d says %q, want %q", i+1, message.Body, want[i])
		}
		if all := strings.ToLower(message.ID + message.Subject + message.Body); strings.Contains(all, "fictional") || strings.Contains(all, "example.invalid") {
			t.Errorf("email %d contains something about a customer", i+1)
		}
	}
}

func TestTheOperatorIsEmailedOnceAboutEachClosedSignInThatIsDue(t *testing.T) {
	f := newSignInMailFixture(t, "gone", "last-day", "later", "member", "back", "requested", "past-operator", "unknown")
	for _, id := range []string{"gone", "last-day", "later", "member", "back", "requested"} {
		f.join(t, id)
	}
	f.leave(t, "gone", 45)
	f.leave(t, "last-day", 30)
	f.leave(t, "later", 28)
	f.leave(t, "back", 45)
	f.join(t, "back")
	f.leave(t, "requested", 45)
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_customer_deletions(issuer,subject,provider_organization,provider_created_at) VALUES($1,$2,'test-org',now())`,
		f.f.issuer, signInFixtureSubject("requested"))
	fixtureExec(t, f.pool, `INSERT INTO portal_memberships(issuer,subject,client_id,role) VALUES($1,$2,$3,'operator')`, f.f.issuer, signInFixtureSubject("past-operator"), operatorWorkspace)
	f.leave(t, "past-operator", 45)

	const two, one = "2 lukkede adgange til portalen skal slettes nu.", "En lukket adgang til portalen skal slettes nu."
	for range 3 {
		deliverFixtureMail(t, f.browserFixture, f.mailer)
	}
	if f.reads != 1 {
		t.Errorf("the directory was read %d times within an hour", f.reads)
	}
	f.assertBodies(t, two)
	f.restart(t)
	f.assertBodies(t, two)

	f.leave(t, "later", 30)
	f.restart(t)
	f.assertBodies(t, two, one)
	// Somebody who comes back and leaves again has a new last day.
	f.join(t, "gone")
	f.leave(t, "gone", 31)
	f.restart(t)
	f.restart(t)
	f.assertBodies(t, two, one, one)
}

func TestSignInMailLeavesOutSomebodyWhoCameBackBeforeTheRetry(t *testing.T) {
	f := newSignInMailFixture(t, "gone")
	f.join(t, "gone")
	f.leave(t, "gone", 45)
	f.mailer.fail = true
	if err := f.svc.SendQueuedMail(t.Context()); err == nil {
		t.Fatal("a refused email was not reported")
	}
	f.mailer.fail = false
	retry := func() {
		t.Helper()
		endReportMailWait(t)
		deliverFixtureMail(t, f.browserFixture, f.mailer)
		f.assertBodies(t)
	}
	f.join(t, "gone")
	retry()
	// Somebody who has left again has 30 more days.
	f.leave(t, "gone", 1)
	retry()
}

func TestSignInMailRetriesOnlyADefiniteFailure(t *testing.T) {
	f := newSignInMailFixture(t, "gone")
	f.join(t, "gone")
	f.leave(t, "gone", 45)
	assertRetriesOnlyADefiniteFailure(t, f.browserFixture, f.mailer)
}

func TestAnUnreadableDirectoryHoldsUpNoOtherEmail(t *testing.T) {
	f := newSignInMailFixture(t)
	f.broken = true
	seedWorkspaceRequest(t, "invited-workspace")
	if err := f.svc.SendQueuedMail(t.Context()); err == nil {
		t.Error("the unreadable directory was not reported")
	}
	assertOperatorSubjects(t, f.mailer, "Ny forespørgsel i portalen")
}

func TestRetentionDeletesSignInMailsWithThePersonsHistory(t *testing.T) {
	f := newSignInMailFixture(t, "gone")
	f.join(t, "gone")
	f.leave(t, "gone", 45)
	deliverFixtureMail(t, f.browserFixture, f.mailer)
	f.assertBodies(t, "En lukket adgang til portalen skal slettes nu.")
	owner := migrationDB(t)
	left := func() (rows int) {
		t.Helper()
		if _, err := PurgeExpiredClients(context.Background(), owner, time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := owner.QueryRow(t.Context(), `SELECT count(*) FROM portal_operator_mails`).Scan(&rows); err != nil {
			t.Fatal(err)
		}
		return rows
	}
	if rows := left(); rows != 1 {
		t.Errorf("%d records are left while the portal still knows the person", rows)
	}
	f.leave(t, "gone", 4*366)
	if rows := left(); rows != 0 {
		t.Errorf("%d records are left after the person's history", rows)
	}
}

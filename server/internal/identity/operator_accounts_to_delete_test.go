package identity

// cspell:words overskredet tjek kundes

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
)

var accountToDelete = regexp.MustCompile(`(?s)<strong>([^<]+)</strong>.*?<span class="operator-workspace-counts">(.*?)<span class="operator-workspace-chevron"`)

// accountsToDelete returns what the Customers page lists, as "name: text".
func accountsToDelete(t *testing.T, page string) []string {
	t.Helper()
	_, section, found := strings.Cut(page, `<section class="operator-panel" aria-labelledby="accounts-to-delete">`)
	if !found {
		t.Fatal("the page has no list of accounts to delete")
	}
	section, _, _ = strings.Cut(section, "</section>")
	var out []string
	for _, row := range accountToDelete.FindAllStringSubmatch(section, -1) {
		text := regexp.MustCompile(`<[^>]*>`).ReplaceAllString(row[2], " ")
		out = append(out, row[1]+": "+strings.Join(strings.Fields(text), " "))
	}
	return out
}

type accountListDirectory struct {
	auditNameDirectory
	list func(uint64) ([]customeridentity.Account, bool, error)
}

func (d *accountListDirectory) ListAccounts(_ context.Context, offset uint64) ([]customeridentity.Account, bool, error) {
	return d.list(offset)
}

func TestCustomersPageListsTheSignInAccountsToDelete(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	subject := func(id string) string {
		return customeridentity.DexSubject(id, customeridentity.ZitadelConnectorID)
	}
	directory := []string{"operator", "closed", "suspended", "member", "moved", "invited-again", "expired", "withdrawn", "unknown", "former", "returned", "removed-again",
		"past-operator", "internal", "elsewhere", "requested"}
	// More than one directory page, so an account on a later page must be found too.
	for i := range customeridentity.AccountPageSize {
		id := fmt.Sprintf("active-%02d", i)
		directory = append([]string{id}, directory...)
		fixtureExec(t, b.pool, `INSERT INTO portal_memberships(issuer,subject,client_id,role) VALUES($1,$2,'client-a','client')`, b.f.issuer, subject(id))
	}
	// The last account of the first page is read twice, and must be listed once.
	directory = slices.Insert(directory, customeridentity.AccountPageSize-1, "boundary")
	var beforeRead func(offset uint64) error
	read := func(directory []string, offset uint64) ([]customeridentity.Account, bool, error) {
		end := min(int(offset)+customeridentity.AccountPageSize, len(directory))
		var page []customeridentity.Account
		for _, id := range directory[offset:end] {
			page = append(page, customeridentity.Account{ID: id, Profile: customeridentity.Profile{Name: id, Email: id + "@example.test"}})
		}
		return page, end < len(directory), nil
	}
	if err := b.svc.LinkCustomerDirectory(&accountListDirectory{list: func(offset uint64) ([]customeridentity.Account, bool, error) {
		if beforeRead != nil {
			if err := beforeRead(offset); err != nil {
				return nil, false, err
			}
		}
		return read(directory, offset)
	}, auditNameDirectory: auditNameDirectory{search: func(_ context.Context, _ string, offset uint64) ([]customeridentity.Account, bool, error) {
		// People see the directory by name, which can change between two pages.
		return read(slices.Sorted(slices.Values(directory)), offset)
	}}}); err != nil {
		t.Fatal(err)
	}
	member := func(id, workspace string, revoked bool) {
		fixtureExec(t, b.pool, `INSERT INTO portal_memberships(issuer,subject,client_id,role,revoked) VALUES($1,$2,$3,'client',$4)`, b.f.issuer, subject(id), workspace, revoked)
	}
	now := time.Now()
	invitation := func(id, workspace string, expires time.Time, revoked bool) {
		fixtureExec(t, b.pool, `INSERT INTO portal_invitations(token_digest,issuer,subject,client_id,role,expires_at,revoked) VALUES($1,$2,$3,$4,'client',$5,$6)`,
			digest(secret()), b.f.issuer, subject(id), workspace, expires, revoked)
	}
	leave := func(id, workspace string) {
		fixtureExec(t, b.pool, `DELETE FROM portal_memberships WHERE issuer=$1 AND subject=$2 AND client_id=$3`, b.f.issuer, subject(id), workspace)
	}
	const day = 24 * time.Hour
	fixtureExec(t, b.pool, `INSERT INTO portal_memberships(issuer,subject,client_id,role) VALUES($1,$2,$3,'operator')`, b.f.issuer, subject("operator"), operatorWorkspace)
	// Removed in the portal, which records the closure.
	for id, ago := range map[string]string{"closed": "120 hours", "removed-again": "960 hours"} {
		member(id, "client-a", false)
		form := url.Values{"subject": {subject(id)}, "workspace": {"client-a"}, "csrf_token": {b.csrf("/portal/operator/customers")}}
		if status, _, _ := b.request(http.MethodPost, operatorAPIRoot+"/members/remove", form, b.site.URL); status != http.StatusOK {
			t.Fatalf("removing %s returned %d", id, status)
		}
		fixtureExec(t, migrationDB(t), `UPDATE portal_customer_account_closures c SET closed_at=closed_at-$2::interval,remove_by=remove_by-$2::interval
 FROM portal_membership_transitions h WHERE h.incarnation=c.membership_event AND h.subject=$1`, subject(id), ago)
		fixtureExec(t, migrationDB(t), `UPDATE portal_membership_transitions SET recorded_at=recorded_at-$2::interval WHERE subject=$1`, subject(id), ago)
	}
	// A member again, and then removed without a new closure.
	member("removed-again", "client-a", false)
	leave("removed-again", "client-a")
	member("suspended", "client-a", true)
	invitation("suspended", "client-b", now.Add(-day), false)
	member("member", "client-a", false)
	member("moved", "client-a", false)
	member("moved", "client-b", false)
	leave("moved", "client-a")
	invitation("invited-again", "client-a", now.Add(-2*day), false)
	invitation("invited-again", "client-b", now.Add(2*day), false)
	invitation("expired", "client-a", now.Add(-40*day), false)
	invitation("withdrawn", "client-a", now.Add(3*day), true)
	member("former", "client-a", false)
	leave("former", "client-a")
	// A later invitation does not postpone the day that a customer's removal set.
	member("returned", "client-a", false)
	leave("returned", "client-a")
	fixtureExec(t, migrationDB(t), `UPDATE portal_membership_transitions SET recorded_at=recorded_at-interval '240 hours' WHERE subject=$1`, subject("returned"))
	invitation("returned", "client-a", now.Add(-time.Minute), false)
	// Never listed: a former operator, somebody invited to the internal workspace, a person
	// that another sign-in service also knows, and a deletion that is already under way.
	fixtureExec(t, b.pool, `INSERT INTO portal_memberships(issuer,subject,client_id,role) VALUES($1,$2,$3,'operator')`, b.f.issuer, subject("past-operator"), operatorWorkspace)
	leave("past-operator", operatorWorkspace)
	invitation("internal", operatorWorkspace, now.Add(-40*day), false)
	fixtureExec(t, b.pool, `INSERT INTO portal_memberships(issuer,subject,client_id,role) VALUES('https://other.example.test',$1,'client-a','client')`, subject("elsewhere"))
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_customer_deletions(issuer,subject,provider_organization,provider_created_at) VALUES($1,$2,'test-org',now())`, b.f.issuer, subject("requested"))

	date := func(at time.Time) string { return at.In(copenhagen).Format(time.DateOnly) }
	want := func(undated, overdue, last string) []string {
		return []string{
			"boundary: " + undated,
			"unknown: " + undated,
			"expired: " + overdue + " " + last + " " + date(now.Add(-10*day)),
			"returned: " + last + " " + date(now.Add(20*day)),
			"closed: " + last + " " + date(now.Add(25*day)),
			"withdrawn: " + last + " " + date(now.Add(26*day)),
			"removed-again: " + last + " " + date(now.Add(30*day)),
			"former: " + last + " " + date(now.Add(30*day)),
		}
	}
	english := mustPage(t, b, customerAccountsPath+"?lang=en")
	if got := accountsToDelete(t, english); !slices.Equal(got, want("No date. First check that it is a customer's.", "Overdue", "Last day")) {
		t.Errorf("English list: %q", got)
	}
	danish := mustPage(t, b, customerAccountsPath+"?lang=da")
	if got := accountsToDelete(t, danish); !slices.Equal(got, want("Ingen dato. Tjek først, at kontoen er en kundes.", "Overskredet", "Sidste dag")) {
		t.Errorf("Danish list: %q", got)
	}
	for _, other := range []string{"&page=2", "&q=former"} {
		if strings.Contains(mustPage(t, b, customerAccountsPath+"?lang=en"+other), `id="accounts-to-delete"`) {
			t.Errorf("%s repeats the list", other)
		}
	}

	// A list that could be incomplete is not shown, but the customers and the search are.
	unavailable := func(reason string) {
		t.Helper()
		page := mustPage(t, b, customerAccountsPath+"?lang=en")
		if !strings.Contains(page, "The list could not be loaded.") || strings.Contains(page, "No accounts to delete.") ||
			len(accountsToDelete(t, page)) != 0 || !strings.Contains(page, `name="q"`) || !strings.Contains(page, "active-24") {
			t.Errorf("%s: the page did not keep only the customers and the search", reason)
		}
	}
	beforeRead = func(offset uint64) error {
		if offset > 0 {
			return ErrDenied
		}
		return nil
	}
	unavailable("a later page fails")
	complete := directory
	beforeRead = func(offset uint64) error {
		if offset > 0 {
			directory = complete[1:]
		}
		return nil
	}
	unavailable("an account is deleted during the read")
	beforeRead, directory = nil, complete

	// Once the sign-in service has deleted the accounts, nothing is left to do.
	directory = slices.DeleteFunc(directory, func(id string) bool {
		return slices.Contains([]string{"boundary", "unknown", "closed", "expired", "withdrawn", "former", "returned", "removed-again"}, id)
	})
	empty := mustPage(t, b, customerAccountsPath+"?lang=en")
	if got := accountsToDelete(t, empty); len(got) != 0 || !strings.Contains(empty, "No accounts to delete.") {
		t.Errorf("deleted accounts are still listed: %q", got)
	}
}

package identity

import (
	"context"
	"fmt"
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

func TestCustomersPageListsTheSignInAccountsToDelete(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	subject := func(id string) string {
		return customeridentity.DexSubject(id, customeridentity.ZitadelConnectorID)
	}
	directory := []string{"suspended", "member", "moved", "invited-again", "expired", "withdrawn", "unknown", "former", "returned"}
	// More than one directory page, so an account on a later page must be found too.
	for i := range customeridentity.AccountPageSize {
		id := fmt.Sprintf("active-%02d", i)
		directory = append([]string{id}, directory...)
		fixtureExec(t, b.pool, `INSERT INTO portal_memberships(issuer,subject,client_id,role) VALUES($1,$2,'client-a','client')`, b.f.issuer, subject(id))
	}
	if err := b.svc.LinkCustomerDirectory(&auditNameDirectory{search: func(_ context.Context, _ string, offset uint64) ([]customeridentity.Account, bool, error) {
		end := min(int(offset)+customeridentity.AccountPageSize, len(directory))
		var page []customeridentity.Account
		for _, id := range directory[offset:end] {
			page = append(page, customeridentity.Account{ID: id, Profile: customeridentity.Profile{Name: id, Email: id + "@example.test"}})
		}
		return page, end < len(directory), nil
	}}); err != nil {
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

	date := func(at time.Time) string { return at.In(copenhagen).Format(time.DateOnly) }
	want := func(undated, overdue, last string) []string {
		return []string{
			"unknown: " + undated,
			"expired: " + overdue + " " + last + " " + date(now.Add(-10*day)),
			"returned: " + last + " " + date(now.Add(20*day)),
			"withdrawn: " + last + " " + date(now.Add(26*day)),
			"former: " + last + " " + date(now.Add(30*day)),
		}
	}
	english := mustPage(t, b, customerAccountsPath+"?lang=en")
	if got := accountsToDelete(t, english); !slices.Equal(got, want("No date. Delete it now.", "Overdue", "Last day")) {
		t.Errorf("English list: %q", got)
	}
	danish := mustPage(t, b, customerAccountsPath+"?lang=da")
	if got := accountsToDelete(t, danish); !slices.Equal(got, want("Ingen dato. Slet den nu.", "Overskredet", "Sidste dag")) {
		t.Errorf("Danish list: %q", got)
	}
	for _, other := range []string{"&page=2", "&q=former"} {
		if strings.Contains(mustPage(t, b, customerAccountsPath+"?lang=en"+other), `id="accounts-to-delete"`) {
			t.Errorf("%s repeats the list", other)
		}
	}

	// Once the sign-in service has deleted the accounts, nothing is left to do.
	directory = slices.DeleteFunc(directory, func(id string) bool {
		return slices.Contains([]string{"unknown", "expired", "withdrawn", "former", "returned"}, id)
	})
	empty := mustPage(t, b, customerAccountsPath+"?lang=en")
	if got := accountsToDelete(t, empty); len(got) != 0 || !strings.Contains(empty, "No accounts to delete.") {
		t.Errorf("deleted accounts are still listed: %q", got)
	}
}

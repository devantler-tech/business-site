package identity

// cspell:words forespørgsel forespørgsler kunde kunder oprettet sig sendt

import (
	"strings"
	"testing"
)

const newCustomerSubject = "Nye kunder i portalen"

func seedWorkspaceRequest(t *testing.T, workspace string) string {
	t.Helper()
	id := secret()
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief) VALUES($1,$2,$1,'app','Fictional title','Fictional brief')`, id, workspace)
	return id
}

func operatorBodies(m *fakeMailer) string {
	var all strings.Builder
	for _, message := range m.messages() {
		if message.To == operatorFixtureAddress {
			all.WriteString(message.Body)
		}
	}
	return all.String()
}

func TestNewCustomersShareOneEmailAnHour(t *testing.T) {
	b, m := emptyOperatorMailFixture(t)
	deliverTwice := func() {
		t.Helper()
		for range 2 { // The second run finds nothing new.
			deliverFixtureMail(t, b, m)
		}
	}
	markSignedUp(t, "ws-first")
	markSignedUp(t, "ws-second")
	seedWorkspaceRequest(t, "ws-first")
	seedWorkspaceRequest(t, "ws-first")
	deliverTwice()
	assertOperatorSubjects(t, m, newCustomerSubject)

	late := seedWorkspaceRequest(t, "ws-second")
	deliverTwice()
	assertOperatorSubjects(t, m, newCustomerSubject) // It waits until an hour after the last email.
	endReportMailWait(t)
	deliverTwice()
	assertOperatorSubjects(t, m, newCustomerSubject, newCustomerSubject)

	endReportMailWait(t)
	markSignedUp(t, "ws-third")
	deliverTwice()
	assertOperatorSubjects(t, m, newCustomerSubject, newCustomerSubject, newCustomerSubject)

	all := operatorBodies(m)
	for _, want := range []string{
		"2 nye kunder har oprettet sig. Nye kunder har sendt 2 forespørgsler. Log ind", "/operator/requests?lang=da&offer=new-customer\n",
		"En ny kunde har sendt en forespørgsel. Log ind", "/operator/requests/" + late + "?lang=da\n",
		"En ny kunde har oprettet sig. Log ind", "/operator/customers?lang=da\n",
	} {
		if strings.Count(all, want) != 1 {
			t.Errorf("the emails do not say %q once", want)
		}
	}
	// A request's own ID is in capitals, so it can hold "ADA" by chance.
	if strings.Contains(strings.ToLower(all), "fictional") || strings.Contains(all, "Ada") || strings.Contains(all, "ada") {
		t.Error("an email contains something from a customer")
	}
}

func TestInvitedCustomersKeepOneEmailForEachRequest(t *testing.T) {
	b, m := emptyOperatorMailFixture(t)
	seedWorkspaceRequest(t, "invited-workspace")
	seedWorkspaceRequest(t, "invited-workspace")
	markSignedUp(t, "ws-old")
	fixtureExec(t, migrationDB(t), `UPDATE portal_workspace_settings SET signed_up_at=clock_timestamp()-interval '8 days'`)
	project := seedWorkspaceRequest(t, "ws-old")
	fixtureExec(t, migrationDB(t), `UPDATE portal_requests SET started_by_operator=true WHERE id=$1`, project)
	deliverFixtureMail(t, b, m)
	assertOperatorSubjects(t, m, "Ny forespørgsel i portalen", "Ny forespørgsel i portalen")
}

func TestARequestIsAnnouncedOnceAlsoAfterTheFirstOrder(t *testing.T) {
	b, m := operatorMailFixture(t)
	markSignedUp(t, "private-client-key")
	deliverFixtureMail(t, b, m)
	assertOperatorSubjects(t, m, newCustomerSubject, "Et tilbud er accepteret")
	fundFixtureRequest(t, proposalRequestID)
	deliverFixtureMail(t, b, m)
	assertOperatorSubjects(t, m, newCustomerSubject, "Et tilbud er accepteret", "Ny bestilling i portalen")
}

func TestNewCustomerMailRetriesOnlyADefiniteFailure(t *testing.T) {
	b, m := emptyOperatorMailFixture(t)
	markSignedUp(t, "ws-first")
	assertRetriesOnlyADefiniteFailure(t, b, m)

	fixtureExec(t, migrationDB(t), `DELETE FROM portal_workspace_settings; DELETE FROM portal_workspaces WHERE id='ws-first'`)
	var left int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_operator_mails`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d rows are left after the workspace: %v", left, err)
	}
}

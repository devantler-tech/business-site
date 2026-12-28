package identity

// cspell:words bageri bygges

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const repositoryPath = progressOperatorPath + "/repository"

// projectRepositories lists every entry for the fixture's project, oldest first.
func projectRepositories(t *testing.T) string {
	t.Helper()
	var entries string
	if err := migrationDB(t).QueryRow(t.Context(), `SELECT coalesce(string_agg(repository,' ' ORDER BY seq),'') FROM portal_work_targets
 WHERE request_id=$1 AND client_id='private-client-key' AND operator_subject NOT IN ('','operator')`, proposalRequestID).Scan(&entries); err != nil {
		t.Fatal(err)
	}
	return entries
}

// deliveredWithoutRepository has a delivered project that nobody recorded a repository
// for, with the operator signed in. It also returns the customer's browser.
func deliveredWithoutRepository(t *testing.T) (*browserFixture, *http.Client) {
	t.Helper()
	b, _ := projectCodeFixture(t, true)
	fixtureExec(t, migrationDB(t), `DELETE FROM portal_work_targets`)
	customer := b.client
	triageSignIn(t, b, "repository-operator", "operator-workspace", "operator")
	return b, customer
}

func submitRepository(t *testing.T, b *browserFixture, name string) int {
	t.Helper()
	form := workNativeForm(t, mustPage(t, b, progressOperatorPath+"?lang=en"), "repository")
	form.Set("repository", name)
	status, _, _ := b.request(http.MethodPost, repositoryPath, form, b.site.URL)
	return status
}

func TestOperatorRecordsAndCorrectsTheProjectRepository(t *testing.T) {
	b, customer := deliveredWithoutRepository(t)
	if page := mustPage(t, b, progressOperatorPath+"?lang=en"); !strings.Contains(page, "Agents can’t start on the project") {
		t.Error("the page does not say that the repository is missing")
	}
	if page := mustPage(t, b, progressOperatorPath+"?lang=da"); !strings.Contains(page, "Projektets repository") || !strings.Contains(page, "Gem repository") {
		t.Error("the Danish page does not offer the form")
	}
	for _, name := range []string{
		"devantler-tech/fictional-bakery", "fictional-bakery", // The same one again changes nothing.
		"https://github.com/devantler-tech/fictional-project.git", " https://github.com/devantler-tech/fictional-project/ ",
	} {
		if status := submitRepository(t, b, name); status != http.StatusSeeOther {
			t.Fatalf("%q returned %d", name, status)
		}
	}
	if got := projectRepositories(t); got != "devantler-tech/fictional-bakery devantler-tech/fictional-project" {
		t.Errorf("recorded %q", got)
	}
	if page := mustPage(t, b, progressOperatorPath+"?lang=en"); !strings.Contains(page, `value="devantler-tech/fictional-project"`) {
		t.Error("the page does not show the repository that counts now")
	}
	b.client = customer
	page := mustPage(t, b, codeCustomerPath+"?lang=en")
	if !strings.Contains(page, codeOffer) {
		t.Error("the customer can't download the code of the recorded repository")
	}
	if strings.Contains(page, "/repository") || strings.Contains(page, "devantler-tech/fictional-project") {
		t.Error("the customer sees the repository")
	}
}

func TestARepositoryThatCannotBelongToTheProjectIsRefused(t *testing.T) {
	b, _ := deliveredWithoutRepository(t)
	for _, name := range []string{
		"", "devantler-tech", "devantler-tech/", "https://github.com/devantler-tech/", "another-owner/project", "https://example.com/devantler-tech/project",
		"Fictional-Project", "../platform", "fictional project", strings.Repeat("a", 101),
	} {
		if status := submitRepository(t, b, name); status != http.StatusConflict {
			t.Errorf("%q returned %d", name, status)
		}
	}
	form := workNativeForm(t, mustPage(t, b, progressOperatorPath+"?lang=en"), "repository")
	form.Set("client_id", "other-workspace")
	if status, _, _ := b.request(http.MethodPost, repositoryPath, form, b.site.URL); status != http.StatusBadRequest {
		t.Errorf("an unknown field returned %d", status)
	}
	if got := projectRepositories(t); got != "" {
		t.Errorf("a refused form recorded %q", got)
	}
}

// addOtherCustomersProject adds a project that belongs to another customer.
func addOtherCustomersProject(t *testing.T, owner *pgxpool.Pool) {
	t.Helper()
	fixtureExec(t, owner, `INSERT INTO portal_workspaces(id) VALUES('other-workspace') ON CONFLICT DO NOTHING`)
	fixtureExec(t, owner, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief,submitted_at)
 VALUES($1,'other-workspace',$1,'website','Other site','Fictional request',clock_timestamp())`, otherFixtureRequest)
}

func TestAnotherCustomersRepositoryIsRefusedUntilItIsCorrected(t *testing.T) {
	b, customer := deliveredWithoutRepository(t)
	owner := migrationDB(t)
	addOtherCustomersProject(t, owner)
	other := func(repository string) {
		fixtureExec(t, owner, `INSERT INTO portal_work_targets(request_id,client_id,repository,operator_issuer,operator_subject)
 VALUES($1,'other-workspace',$2,'fixture','operator')`, otherFixtureRequest, repository)
	}
	other("devantler-tech/fictional-project")
	if status := submitRepository(t, b, "fictional-project"); status != http.StatusConflict {
		t.Fatalf("another customer's repository returned %d", status)
	}
	// It was recorded there by mistake, so the correction frees it.
	other("devantler-tech/other-project")
	if status := submitRepository(t, b, "fictional-project"); status != http.StatusSeeOther {
		t.Fatalf("the freed repository returned %d", status)
	}
	b.client = customer
	if !strings.Contains(mustPage(t, b, codeCustomerPath+"?lang=en"), codeOffer) {
		t.Error("the earlier mistake still keeps the customer from their code")
	}
}

func TestTwoCustomersCannotGetTheSameRepositoryAtOnce(t *testing.T) {
	b, _ := deliveredWithoutRepository(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	owner := migrationDB(t)
	addOtherCustomersProject(t, owner)
	form := workNativeForm(t, mustPage(t, b, progressOperatorPath+"?lang=en"), "repository")
	form.Set("repository", "fictional-project")
	// Another operator has just recorded it for the other customer, and hasn't committed yet.
	const repository = "devantler-tech/fictional-project"
	first, err := owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Rollback(ctx) }()
	if _, err := first.Exec(ctx, `SELECT pg_advisory_xact_lock($1,hashtext($2))`, projectRepositoryLock, repository); err != nil {
		t.Fatal(err)
	}
	if _, err := first.Exec(ctx, `INSERT INTO portal_work_targets(request_id,client_id,repository,operator_issuer,operator_subject)
 VALUES($1,'other-workspace',$2,'fixture','operator')`, otherFixtureRequest, repository); err != nil {
		t.Fatal(err)
	}
	second := make(chan int, 1)
	go func() {
		status, _, _ := b.request(http.MethodPost, repositoryPath, form, b.site.URL)
		second <- status
	}()
	waitForFixtureDatabaseLock(ctx, t, b.pool, `SELECT EXISTS(SELECT 1 FROM pg_locks WHERE locktype='advisory'
 AND database=(SELECT oid FROM pg_database WHERE datname=current_database()) AND classid=$2::oid
 AND objid=hashtext($1)::oid AND objsubid=2 AND NOT granted)`, repository, projectRepositoryLock)
	if err := first.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if status := <-second; status != http.StatusConflict {
		t.Errorf("the second entry returned %d", status)
	}
	if got := projectRepositories(t); got != "" {
		t.Errorf("both customers have the repository: %q", got)
	}
}

func TestOnlyAnOperatorRecordsARepositoryAndOnlyForOpenProjects(t *testing.T) {
	b, customer := deliveredWithoutRepository(t)
	form := workNativeForm(t, mustPage(t, b, progressOperatorPath+"?lang=en"), "repository")
	form.Set("repository", "fictional-project")
	operator := b.client
	b.client = customer
	own := url.Values{"csrf_token": {b.csrf(codeTokenPath)}, "lang": {"en"}, "repository": {"fictional-project"}}
	if status, _, _ := b.request(http.MethodPost, repositoryPath, own, b.site.URL); status != http.StatusForbidden && status != http.StatusNotFound {
		t.Errorf("the customer's form returned %d", status)
	}
	b.client = operator
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_workspaces(id) VALUES('private-client-key') ON CONFLICT DO NOTHING`)
	fixtureExec(t, owner, `INSERT INTO portal_workspace_settings(workspace_id,display_name,closed_at) VALUES('private-client-key','Fictional customer',clock_timestamp())
 ON CONFLICT (workspace_id) DO UPDATE SET closed_at=excluded.closed_at`)
	if status, _, _ := b.request(http.MethodPost, repositoryPath, form, b.site.URL); status == http.StatusSeeOther {
		t.Error("a closed workspace got a repository")
	}
	if got := projectRepositories(t); got != "" {
		t.Errorf("a refused form recorded %q", got)
	}
}

package identity

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

const clientHostingRead = "public.portal_client_hosting_periods"

type clientHostingFixture struct {
	*includedTaskFixture
	path string
}

// newClientHostingFixture is signed in as the customer who accepted the proposal.
func newClientHostingFixture(t *testing.T) *clientHostingFixture {
	t.Helper()
	return &clientHostingFixture{newIncludedTaskFixture(t), "/portal/requests/" + proposalRequestID}
}

func (b *clientHostingFixture) show(t *testing.T, lang string) string {
	t.Helper()
	status, page, _ := b.request(http.MethodGet, b.path+"?lang="+lang, nil, "")
	if status != http.StatusOK {
		t.Fatalf("the request page returned %d", status)
	}
	return page
}

func (b *clientHostingFixture) customer(t *testing.T) (subject string) {
	t.Helper()
	if err := b.owner.QueryRow(t.Context(), `SELECT subject FROM portal_memberships WHERE incarnation=$1::uuid`, b.acceptor(t)).Scan(&subject); err != nil {
		t.Fatal(err)
	}
	return subject
}

func TestPrivateClientHostingShowsOwnPeriodsAndTasks(t *testing.T) {
	b := newClientHostingFixture(t)
	if page := b.show(t, "en"); !strings.Contains(page, "Hosting and routine maintenance") || strings.Contains(page, "Included tasks") {
		t.Fatal("the page does not show the agreed period alone")
	}

	valid, revoked := secret(), secret()
	b.authorize(t, "recorded", b.operator, valid, b.period, 1, "bug-fix", "First line\n<b>second</b>")
	b.authorize(t, "recorded", b.operator, revoked, b.period, 1, "upkeep", "A withdrawn task")
	b.revoke(t, "recorded", b.operator, revoked)
	for lang, want := range map[string][]string{
		"en": {"Hosting period (Danish time)", "Included tasks", "Bug fix", "Routine upkeep", "Included</", "Withdrawn"},
		"da": {"Hostingperiode (dansk tid)", "Inkluderede opgaver", "Fejlrettelse", "Løbende vedligeholdelse", "Inkluderet</", "Tilbagekaldt"},
	} {
		page := b.show(t, lang)
		for _, text := range append(want, b.start.In(copenhagen).Format("2006-01-02 15:04"), b.end.In(copenhagen).Format("2006-01-02 15:04"), "First line\n&lt;b&gt;second&lt;/b&gt;", "A withdrawn task") {
			if !strings.Contains(page, text) {
				t.Fatalf("the %s page does not say %q", lang, text)
			}
		}
		if strings.Contains(page, "<b>second") || strings.Contains(page, valid) || strings.Contains(page, b.period) || strings.Contains(page, b.operator) {
			t.Fatalf("the %s page shows markup or operator records", lang)
		}
		if strings.Index(page, `data-included-state="valid"`) > strings.Index(page, `data-included-state="absent"`) {
			t.Fatalf("the %s page hides the task that still counts", lang)
		}
	}

	// The customer sees the recorded state of their period, and a correction ends
	// its tasks.
	for revision, state := range []string{"disputed", "cancelled"} {
		b.want(t, "recorded", b.operator, b.period, revision+1, state, b.start, b.end)
		label := map[string]string{"disputed": "· Disputed", "cancelled": "· Cancelled"}[state]
		if page := b.show(t, "en"); !strings.Contains(page, label) || !strings.Contains(page, "Ended") || strings.Contains(page, `data-included-state="valid"`) {
			t.Fatalf("the %s period is shown wrongly", state)
		}
	}

	// A period that ended is no longer listed, and its tasks remain as history.
	past := time.Now().UTC().Truncate(time.Microsecond)
	b.want(t, "recorded", b.operator, b.period, 3, "agreed", b.start, past)
	if page := b.show(t, "en"); !strings.Contains(page, "There is no current hosting period") || strings.Contains(page, "Hosting and routine maintenance") || !strings.Contains(page, "Included tasks") {
		t.Fatal("the ended period is shown wrongly")
	}
}

// Each release setting closes its own part, and a project without hosting shows none.
func TestPrivateClientHostingFollowsItsReleases(t *testing.T) {
	b := newClientHostingFixture(t)
	b.authorize(t, "recorded", b.operator, secret(), b.period, 1, "upkeep", includedTask)
	for _, off := range []any{false, nil, "true"} {
		b.enable(t, true, off)
		if page := b.show(t, "en"); !strings.Contains(page, "Agreed maintenance") || strings.Contains(page, includedTask) {
			t.Fatalf("the closed task release %v is wrong", off)
		}
		b.enable(t, off, true)
		if page := b.show(t, "en"); strings.Contains(page, "client-hosting") {
			t.Fatalf("the closed hosting release %v shows hosting", off)
		}
	}
	b.enable(t, true, true)
	b.exec(t, `DELETE FROM portal_maintenance_authorizations`)
	b.exec(t, `DELETE FROM portal_hosting_period_heads`)
	if page := b.show(t, "en"); strings.Contains(page, "client-hosting") {
		t.Fatal("a project without hosting shows an empty section")
	}

	// The reader asks for its releases itself, after any other page check.
	customer := Principal{issuer: b.f.issuer, subject: b.customer(t), membershipIncarnation: b.acceptor(t), audience: b.svc.broker.clientID, expires: b.end}
	if _, err := b.svc.readClientHosting(t.Context(), customer, proposalRequestID, true); err != nil {
		t.Fatal("the open releases refuse the customer", err)
	}
	for _, closed := range [][2]bool{{false, true}, {true, false}} {
		b.enable(t, closed[0], closed[1])
		if _, err := b.svc.readClientHosting(t.Context(), customer, proposalRequestID, true); !errors.Is(err, ErrDenied) {
			t.Fatalf("closed releases %v answer %v", closed, err)
		}
	}
}

// Only a current member of the project's own workspace reads it, even with another
// customer's exact project, and the web login still reads neither ledger.
func TestPrivateClientHostingStaysWithItsWorkspace(t *testing.T) {
	b := newClientHostingFixture(t)
	b.authorize(t, "recorded", b.operator, secret(), b.period, 1, "upkeep", includedTask)
	acceptor := b.acceptor(t)
	count := func(project, subject, incarnation string) (periods, tasks int) {
		if err := b.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM public.portal_client_hosting_periods($1,$2,$3,$4::uuid,101)),
 (SELECT count(*) FROM public.portal_client_maintenance_authorizations($1,$2,$3,$4::uuid,101))`,
			project, b.f.issuer, subject, incarnation).Scan(&periods, &tasks); err != nil {
			t.Fatal(err)
		}
		return periods, tasks
	}
	subject := b.customer(t)
	if periods, tasks := count(proposalRequestID, subject, acceptor); periods != 1 || tasks != 1 {
		t.Fatalf("the customer reads %d periods and %d tasks", periods, tasks)
	}
	var stranger, colleague string
	b.exec(t, `INSERT INTO portal_memberships(issuer,subject,client_id,role) VALUES($1,'another-customer','another-workspace','client'),($1,'colleague',$2,'operator')`, b.f.issuer, b.workspace)
	if err := b.owner.QueryRow(t.Context(), `SELECT max(incarnation::text) FILTER (WHERE subject='another-customer'),max(incarnation::text) FILTER (WHERE subject='colleague') FROM portal_memberships`).Scan(&stranger, &colleague); err != nil {
		t.Fatal(err)
	}
	for name, caller := range map[string][3]string{
		"another customer":    {proposalRequestID, "another-customer", stranger},
		"a borrowed subject":  {proposalRequestID, subject, stranger},
		"the operator":        {proposalRequestID, "proposal-operator", b.operator},
		"not a customer":      {proposalRequestID, "colleague", colleague},
		"a borrowed identity": {proposalRequestID, "another-customer", acceptor},
		"an unknown project":  {secret(), subject, acceptor},
	} {
		if periods, tasks := count(caller[0], caller[1], caller[2]); periods+tasks != 0 {
			t.Fatalf("%s reads %d periods and %d tasks", name, periods, tasks)
		}
	}
	// Ending a membership also renews its incarnation, so neither one reads on.
	var ended string
	if err := b.owner.QueryRow(t.Context(), `UPDATE portal_memberships SET revoked=true WHERE incarnation=$1::uuid RETURNING incarnation::text`, acceptor).Scan(&ended); err != nil || ended == acceptor {
		t.Fatalf("end the membership: %v", err)
	}
	for _, incarnation := range []string{acceptor, ended} {
		if periods, tasks := count(proposalRequestID, subject, incarnation); periods+tasks != 0 {
			t.Fatal("an ended membership still reads the project")
		}
	}
	for _, statement := range []string{`SELECT 1 FROM portal_hosting_period_revisions`, `SELECT 1 FROM portal_maintenance_authorizations`} {
		var refused *pgconn.PgError
		if _, err := b.pool.Exec(t.Context(), statement); !errors.As(err, &refused) || refused.Code != "42501" {
			t.Fatalf("the web login reads %q: %v", statement, err)
		}
	}
}

// Access or a session that ends after the page read its records shows none of
// them, on the list, on a request and on its hosting.
func TestPrivateClientRequestPagesRecheckAfterReading(t *testing.T) {
	const clientRequestRead = "AND ($4='' OR q.id=$4) AND ($5='' OR m.incarnation::text=$5)"
	for _, page := range []struct{ name, read, path string }{
		{"list", clientRequestRead, "/portal/requests"},
		{"request", clientRequestRead, "/portal/requests/" + proposalRequestID},
		{"hosting", clientHostingRead, "/portal/requests/" + proposalRequestID},
	} {
		for _, ended := range []string{"membership", "session", "hosting release", "task release"} {
			if page.name != "hosting" && strings.HasSuffix(ended, "release") {
				continue
			}
			t.Run(page.name+" after the "+ended+" ended", func(t *testing.T) {
				b := newClientHostingFixture(t)
				b.authorize(t, "recorded", b.operator, secret(), b.period, 1, "upkeep", includedTask)
				var title string
				if err := b.owner.QueryRow(t.Context(), `SELECT title FROM portal_requests WHERE id=$1`, proposalRequestID).Scan(&title); err != nil {
					t.Fatal(err)
				}
				customer := b.customer(t)
				pause := installCompletedRead(t, b.browserFixture, page.read)
				resume := onceRelease(pause.release)
				defer resume()
				status, body := 0, ""
				done := make(chan struct{})
				go func() {
					defer close(done)
					status, body, _ = b.request(http.MethodGet, page.path, nil, "")
				}()
				select {
				case <-pause.blocked:
				case <-done:
					t.Fatalf("the page returned %d before the private read checkpoint", status)
				case <-time.After(5 * time.Second):
					t.Fatal("the page did not reach the private read checkpoint")
				}
				switch ended {
				case "membership":
					revokeFixtureAccess(t.Context(), t, b.browserFixture, customer)
				case "session":
					b.exec(t, `DELETE FROM portal_sessions`)
				default:
					b.enable(t, ended == "task release", ended == "hosting release")
				}
				resume()
				select {
				case <-done:
				case <-time.After(5 * time.Second):
					t.Fatal("the page did not respond after access changed")
				}
				if status != http.StatusForbidden || strings.Contains(body, title) || strings.Contains(body, includedTask) {
					t.Fatalf("the late page returned %d", status)
				}
			})
		}
	}
}

func TestPrivateClientHostingSaysWhenTheListIsShortened(t *testing.T) {
	b := newClientHostingFixture(t)
	for _, extra := range []int{0, 1} {
		b.exec(t, `DELETE FROM portal_maintenance_authorizations`)
		b.exec(t, `INSERT INTO portal_maintenance_authorizations(request_id,client_id,authorization_id,period_id,revision,kind,task,operator_incarnation)
 SELECT $1,$2,upper(substr(translate(md5($3||n::text),'0189','AAAA'),1,26)),$3,1,'upkeep','Fictional upkeep',$4::uuid FROM generate_series(1,$5::int) n`,
			proposalRequestID, b.workspace, b.period, b.operator, includedTasksListed+extra)
		page := b.show(t, "en")
		if n := strings.Count(page, "Fictional upkeep"); n != includedTasksListed || strings.Contains(page, "Only 100 tasks") != (extra == 1) {
			t.Fatalf("%d tasks are shown, or the notice is wrong", n)
		}
	}
}

// Every state a customer can meet has its own words in both languages, on a page
// whose links stay valid.
func TestPrivateClientHostingNamesEveryState(t *testing.T) {
	at := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	hosting := &clientHosting{More: true}
	for _, state := range []string{"agreed", "cancelled", "disputed"} {
		hosting.Periods = append(hosting.Periods, clientHostingPeriod{State: state, Scope: "Fictional maintenance", StartsAt: at, EndsAt: at.Add(time.Hour)})
	}
	for _, kind := range includedTaskKinds {
		for _, state := range []string{"valid", "paused", "unavailable", "absent"} {
			hosting.Tasks = append(hosting.Tasks, includedTaskRow{Kind: kind, Task: "Fictional task", State: state, Recorded: at})
		}
	}
	hosting.Tasks = append(hosting.Tasks, includedTaskRow{Kind: "upkeep", Task: "Fictional task", State: "absent", Recorded: at, Revoked: &at})
	for lang, want := range map[string][]string{
		"en": {"· Cancelled", "· Disputed", "Included<", "On hold<", "Cannot be confirmed right now<", "Ended<", "Withdrawn <", "Optimization<", "Accessibility<", "Bug fix<", "Routine upkeep<", "Only 100 tasks"},
		"da": {"· Opsagt", "· Bestridt", "Inkluderet<", "På pause<", "Kan ikke bekræftes lige nu<", "Ophørt<", "Tilbagekaldt <", "Optimering<", "Tilgængelighed<", "Fejlrettelse<", "Løbende vedligeholdelse<", "Kun 100 opgaver"},
	} {
		uri := "/portal/requests/" + proposalRequestID + "?lang=" + lang
		page := (&browser{}).requestPage(httptest.NewRequest(http.MethodGet, "https://portal.example.invalid"+uri, nil), "receipt", projectRequest{ID: proposalRequestID, Product: "website", Submitted: at}, nil, "")
		page.Hosting = hosting
		var markup strings.Builder
		if err := browserPage.ExecuteTemplate(&markup, "requests.html", page); err != nil {
			t.Fatal(err)
		}
		if _, _, err := validateRenderedLinks(linkPage{uri, markup.String()}); err != nil {
			t.Fatalf("the %s page: %v", lang, err)
		}
		for _, text := range want {
			if !strings.Contains(markup.String(), text) {
				t.Fatalf("the %s page never says %q", lang, text)
			}
		}
	}
}

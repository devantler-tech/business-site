package identity

// cspell:words koden zipball

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/projectcode"
)

const (
	codeCustomerPath = "/portal/requests/" + proposalRequestID
	codeRevision     = "0123456789abcdef0123456789abcdef01234567"
	codeOffer        = `id="project-code"`
	codeTokenPath    = "/portal/?lang=en"
)

// fakeProjectCode answers every export with the same archive.
type fakeProjectCode struct {
	exports []string
	during  func() // runs while the code is being packed
	err     error
}

func (f *fakeProjectCode) Export(_ context.Context, repository string) ([]byte, string, error) {
	f.exports = append(f.exports, repository)
	if f.during != nil {
		f.during()
	}
	return []byte("fictional zip"), codeRevision, f.err
}

func setCodeFlags(t *testing.T, b *browserFixture, on bool) {
	t.Helper()
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress", "portal-project-code"),
		[]any{true, true, true, true, true, true, true, true, on})
}

// projectCodeFixture has a project with a recorded repository and a signed-in customer.
func projectCodeFixture(t *testing.T, delivered bool) (*browserFixture, *fakeProjectCode) {
	t.Helper()
	code := &fakeProjectCode{}
	return browserWithProjectCode(t, delivered, code), code
}

func browserWithProjectCode(t *testing.T, delivered bool, code ProjectCode) *browserFixture {
	t.Helper()
	b := billingFixture(t)
	if err := b.svc.LinkProjectCode(code); err != nil {
		t.Fatal(err)
	}
	placeInvoiceOrder(t, b)
	customer := b.client
	b.client = triageSignIn(t, b, "code-operator", "operator-workspace", "operator")
	setCodeFlags(t, b, true)
	seedProjectHandoffReady(t, migrationDB(t))
	if delivered {
		confirmProjectHandoff(t, b, "/portal/operator/requests/"+proposalRequestID)
	}
	b.client = customer
	return b
}

func requestCode(t *testing.T, b *browserFixture, token string) (int, string, http.Header) {
	t.Helper()
	form := url.Values{"csrf_token": {token}, "lang": {"en"}}
	return b.request(http.MethodPost, codeCustomerPath+"/code", form, b.site.URL)
}

func codeDownloads(t *testing.T) int {
	t.Helper()
	var count int
	if err := migrationDB(t).QueryRow(t.Context(), `SELECT count(*) FROM portal_code_downloads`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestCustomerDownloadsTheCodeOfADeliveredProject(t *testing.T) {
	b, code := projectCodeFixture(t, true)
	form := workNativeForm(t, mustPage(t, b, codeCustomerPath+"?lang=en"), "code")
	if page := mustPage(t, b, codeCustomerPath+"?lang=da"); !strings.Contains(page, "Hent koden") {
		t.Error("the Danish page does not offer the code")
	}
	status, body, header := b.request(http.MethodPost, codeCustomerPath+"/code", form, b.site.URL)
	if status != http.StatusOK || body != "fictional zip" || header.Get("Content-Type") != "application/zip" ||
		header.Get("Content-Disposition") != `attachment; filename="fictional-project.zip"` {
		t.Fatalf("the download returned %d %v", status, header)
	}
	if len(code.exports) != 1 || code.exports[0] != "devantler-tech/fictional-project" {
		t.Errorf("exported %v", code.exports)
	}
	var recorded bool
	if err := migrationDB(t).QueryRow(t.Context(), `SELECT count(*)=1 AND bool_and(request_id=$1 AND client_id='private-client-key'
 AND repository='devantler-tech/fictional-project' AND revision=$2 AND client_subject<>'') FROM portal_code_downloads`,
		proposalRequestID, codeRevision).Scan(&recorded); err != nil || !recorded {
		t.Errorf("the download was not recorded: %v", err)
	}
	form.Set("repository", "devantler-tech/another-project")
	if status, _, _ := b.request(http.MethodPost, codeCustomerPath+"/code", form, b.site.URL); status != http.StatusBadRequest {
		t.Errorf("an unknown field returned %d", status)
	}
	if status, _, _ := b.request(http.MethodGet, codeCustomerPath+"/code", nil, ""); status == http.StatusOK {
		t.Error("the code can be reached with a link")
	}
	if count := codeDownloads(t); count != 1 || len(code.exports) != 1 {
		t.Errorf("%d downloads and %d exports after the refused requests", count, len(code.exports))
	}
}

func TestCustomerDownloadsOnlyTheProjectFiles(t *testing.T) {
	const repository = "devantler-tech/fictional-project"
	const root = "fictional-project/"
	const sourceRoot = "devantler-tech-fictional-project-0123456/"
	const readme = "Fictional project\n"
	const source = "package main\n"

	var upstream bytes.Buffer
	writer := zip.NewWriter(&upstream)
	for _, entry := range []struct{ name, contents string }{
		{sourceRoot + "app/main.go", source},
		{sourceRoot + ".github/workflows/release.yaml", "infrastructure fixture"},
		{sourceRoot + "deploy/deployment.yaml", "platform fixture"},
		{sourceRoot + ".claude/skills/example/SKILL.md", "automation fixture"},
		{sourceRoot + "README.md", readme},
	} {
		file, err := writer.Create(entry.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(file, entry.contents); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/"+repository+"/commits/HEAD":
			_, _ = io.WriteString(w, codeRevision)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/"+repository+"/zipball/"+codeRevision:
			_, _ = w.Write(upstream.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(api.Close)
	client, err := projectcode.New(api.URL, func(context.Context) (string, error) {
		return "fictional-project-read", nil
	}, api.Client())
	if err != nil {
		t.Fatal(err)
	}

	b := browserWithProjectCode(t, true, client)
	token := b.csrf(codeTokenPath)
	status, body, header := requestCode(t, b, token)
	if status != http.StatusOK || header.Get("Content-Type") != "application/zip" {
		t.Fatalf("the download returned status %d and type %q", status, header.Get("Content-Type"))
	}
	archive, err := zip.NewReader(strings.NewReader(body), int64(len(body)))
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ name, contents string }{
		{root + "README.md", readme},
		{root + "app/main.go", source},
	}
	if len(archive.File) != len(want) {
		t.Fatalf("the archive contains %d files, want %d", len(archive.File), len(want))
	}
	for i, file := range archive.File {
		if file.Name != want[i].name {
			t.Fatalf("archive entry %d is %q, want %q", i, file.Name, want[i].name)
		}
		data, err := fs.ReadFile(archive, file.Name)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != want[i].contents {
			t.Errorf("incorrect contents for %q", file.Name)
		}
	}
	if status, repeat, _ := requestCode(t, b, token); status != http.StatusOK || repeat != body {
		t.Errorf("a repeated download returned %d and an archive of %d bytes, want the same archive", status, len(repeat))
	}
	if count := codeDownloads(t); count != 2 {
		t.Errorf("recorded %d downloads, want 2", count)
	}
}

func TestCodeIsOfferedOnlyToTheProjectsCustomer(t *testing.T) {
	for name, change := range map[string]func(*testing.T, *browserFixture){
		"switched off": func(t *testing.T, b *browserFixture) { setCodeFlags(t, b, false) },
		"another customer": func(t *testing.T, b *browserFixture) {
			triageSignIn(t, b, "other-customer", "other-workspace", "client")
		},
		"signed out": func(_ *testing.T, b *browserFixture) { b.signOut() },
		"a removed member": func(t *testing.T, _ *browserFixture) {
			fixtureExec(t, migrationDB(t), `UPDATE portal_memberships SET revoked=true WHERE client_id='private-client-key'`)
		},
		"a partial delivery": func(t *testing.T, _ *browserFixture) {
			fixtureExec(t, migrationDB(t), `UPDATE portal_project_handoffs SET outcome='partial'`)
		},
		"a repository without a project": func(t *testing.T, _ *browserFixture) {
			fixtureExec(t, migrationDB(t), `DELETE FROM portal_work_targets`)
		},
		"a repository that two workspaces share": func(t *testing.T, _ *browserFixture) {
			owner := migrationDB(t)
			fixtureExec(t, owner, `INSERT INTO portal_workspaces(id) VALUES('other-workspace') ON CONFLICT DO NOTHING`)
			fixtureExec(t, owner, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief,submitted_at)
 VALUES($1,'other-workspace',$1,'website','Other site','Fictional request',clock_timestamp())`, otherFixtureRequest)
			fixtureExec(t, owner, `INSERT INTO portal_work_targets(request_id,client_id,repository,operator_issuer,operator_subject)
 VALUES($1,'other-workspace','devantler-tech/fictional-project','fixture','operator')`, otherFixtureRequest)
		},
	} {
		t.Run(name, func(t *testing.T) {
			b, code := projectCodeFixture(t, true)
			token := b.csrf(codeTokenPath)
			change(t, b)
			if name == "another customer" {
				token = b.csrf(codeTokenPath)
			}
			if _, page, _ := b.request(http.MethodGet, codeCustomerPath+"?lang=en", nil, ""); strings.Contains(page, codeOffer) {
				t.Error("the page offers the code")
			}
			if status, body, _ := requestCode(t, b, token); status == http.StatusOK || strings.Contains(body, "fictional zip") {
				t.Errorf("the download returned %d", status)
			}
			if len(code.exports) != 0 || codeDownloads(t) != 0 {
				t.Error("the refused download reached the code")
			}
		})
	}
	t.Run("before the delivery", func(t *testing.T) {
		b, code := projectCodeFixture(t, false)
		token := b.csrf(codeTokenPath)
		if strings.Contains(mustPage(t, b, codeCustomerPath+"?lang=en"), codeOffer) {
			t.Error("the page offers unfinished work")
		}
		if status, _, _ := requestCode(t, b, token); status != http.StatusNotFound || len(code.exports) != 0 {
			t.Errorf("the download returned %d", status)
		}
	})
}

func TestCodeIsNotSentWhenAccessEndsOrTheExportFails(t *testing.T) {
	b, code := projectCodeFixture(t, true)
	token := b.csrf(codeTokenPath)
	code.err = errors.New("fictional outage")
	status, body, _ := requestCode(t, b, token)
	if status != http.StatusServiceUnavailable || !strings.Contains(body, "The code could not be downloaded") || strings.Contains(body, "fictional") {
		t.Errorf("a failed export returned %d", status)
	}
	code.err = nil
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_code_downloads(request_id,client_id,client_issuer,client_subject,repository,revision,downloaded_at)
 SELECT $1,'private-client-key','fixture','customer','devantler-tech/fictional-project',$2,clock_timestamp()-interval '1 hour' FROM generate_series(1,10)`,
		proposalRequestID, codeRevision)
	if status, body, _ := requestCode(t, b, token); status != http.StatusTooManyRequests || !strings.Contains(body, "Try again tomorrow") {
		t.Errorf("the eleventh download returned %d", status)
	}
	fixtureExec(t, owner, `UPDATE portal_code_downloads SET downloaded_at=clock_timestamp()-interval '25 hours'`)
	code.during = func() {
		fixtureExec(t, owner, `UPDATE portal_memberships SET revoked=true WHERE client_id='private-client-key'`)
	}
	if status, body, _ := requestCode(t, b, token); status == http.StatusOK || strings.Contains(body, "fictional zip") {
		t.Errorf("a member removed during the export got %d", status)
	}
	if count := codeDownloads(t); count != 10 {
		t.Errorf("%d downloads are recorded", count)
	}
}

func TestCodeIsNotSentToAReplacedSession(t *testing.T) {
	b, code := projectCodeFixture(t, true)
	d := serviceDecisionFixture{b: b, subject: "consent-client"}
	key, replacement := serviceSessionKey(b), replacementServiceSession(t, d)
	token := b.csrf(codeTokenPath)
	code.during = func() {
		changeServiceDecisionSession(t.Context(), t, d, key, "replacement", replacement)
	}
	if status, body, _ := requestCode(t, b, token); status == http.StatusOK || strings.Contains(body, "fictional zip") {
		t.Errorf("the replaced session got %d", status)
	}
	if len(code.exports) != 1 || codeDownloads(t) != 0 {
		t.Errorf("%d exports and %d recorded downloads", len(code.exports), codeDownloads(t))
	}
}

// A workspace stays open while its customer can still collect a project's code (#901).
func TestWorkspaceStaysOpenUntilTheCodeIsCollected(t *testing.T) {
	const later = `UPDATE portal_project_handoffs SET verified_at=verified_at-interval '31 days'`
	collect := func(when string) string {
		return `INSERT INTO portal_code_downloads(request_id,client_id,client_issuer,client_subject,repository,revision,downloaded_at)
 SELECT request_id,client_id,'fixture','customer','devantler-tech/fictional-project','` + codeRevision + `',verified_at+interval '` + when + `' FROM portal_project_handoffs`
	}
	for name, trial := range map[string]struct {
		change string
		off    bool
		want   int
	}{
		"not collected":                 {want: http.StatusConflict},
		"collected before the delivery": {change: collect("-1 hour"), want: http.StatusConflict},
		"collected":                     {change: collect("0 hours"), want: http.StatusOK},
		"31 days after the delivery":    {change: later, want: http.StatusOK},
		"partly delivered":              {change: `UPDATE portal_project_handoffs SET outcome='partial'`, want: http.StatusOK},
		"without a repository":          {change: `DELETE FROM portal_work_targets`, want: http.StatusOK},
		"download switched off":         {off: true, want: http.StatusOK},
		"paused after workspace close":  {change: archiveWorkspaceForReminder, off: true, want: http.StatusConflict},
		"paused after project close":    {change: archiveDeliveredProject, off: true, want: http.StatusConflict},
		"collected before pause":        {change: collect("0 hours") + ";" + archiveDeliveredProject, off: true, want: http.StatusOK},
	} {
		t.Run(name, func(t *testing.T) {
			b, _ := projectCodeFixture(t, true)
			owner := migrationDB(t)
			// The hosting ended long ago, so only the code can keep the workspace open.
			fixtureExec(t, owner, `INSERT INTO portal_order_ends(order_id,last_month,source) SELECT id,date '2020-01-01','stripe' FROM portal_orders`)
			if trial.change != "" {
				fixtureExec(t, owner, trial.change)
			}
			b.signOut()
			configureOperatorBrowser(t, b)
			setCodeFlags(t, b, !trial.off)
			form := url.Values{"workspace": {"private-client-key"}, "confirm": {"private-client-key"}, "csrf_token": {b.csrf("/portal/")}}
			status, body, _ := b.request(http.MethodPost, operatorAPIRoot+"/workspaces/delete", form, b.site.URL)
			if status != trial.want {
				t.Fatalf("deleting the workspace returned %d, not %d", status, trial.want)
			}
			if status == http.StatusConflict && !strings.Contains(body, "the code of a finished project") {
				t.Error("the answer doesn't say what to wait for")
			}
			var member bool
			if err := owner.QueryRow(t.Context(), `SELECT EXISTS(SELECT 1 FROM portal_memberships WHERE client_id='private-client-key' AND NOT revoked)`).Scan(&member); err != nil || member != (trial.want == http.StatusConflict) {
				t.Errorf("the customer's access is %t: %v", member, err)
			}
		})
	}
}

// A deletion waits for a delivery that is being stored, and then keeps the workspace open.
func TestWorkspaceDeletionWaitsForADelivery(t *testing.T) {
	b, _ := projectCodeFixture(t, false)
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_order_ends(order_id,last_month,source) SELECT id,date '2020-01-01','stripe' FROM portal_orders`)
	b.signOut()
	configureOperatorBrowser(t, b)
	setCodeFlags(t, b, true)
	path := "/portal/operator/requests/" + proposalRequestID
	delivery := projectHandoffForm(t, b, path, mustPage(t, b, path))
	deletion := url.Values{"workspace": {"private-client-key"}, "confirm": {"private-client-key"}, "csrf_token": {b.csrf("/portal/")}}
	pause := installCompletedRead(t, b, "portal_confirm_project_handoff")
	resume := onceRelease(pause.release)
	defer resume()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	send := func(path string, form url.Values) <-chan int {
		answered := make(chan int, 1)
		go func() {
			status, _, _ := b.request(http.MethodPost, path, form, b.site.URL)
			answered <- status
		}()
		return answered
	}
	delivered := send(path+"/handoff", delivery)
	select {
	case <-pause.blocked:
	case <-ctx.Done():
		t.Fatal("the delivery did not reach the database")
	}
	deleted := send(operatorAPIRoot+"/workspaces/delete", deletion)
	waitForWorkspaceLock(ctx, t, b, deleted)
	resume()
	if status := <-delivered; status != http.StatusSeeOther {
		t.Errorf("the delivery returned %d", status)
	}
	if status := <-deleted; status != http.StatusConflict {
		t.Errorf("deleting the workspace returned %d", status)
	}
}

func fixtureCodeOwed(t *testing.T, b *browserFixture) bool {
	t.Helper()
	tx, err := b.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer rollbackProposalWrite(t.Context(), tx)
	owed, err := b.svc.codeStillOwed(t.Context(), tx, "private-client-key")
	if err != nil {
		t.Fatal(err)
	}
	return owed
}

// The end of the hosting starts the 30 days again.
func TestTheEndOfHostingGivesTimeToCollectTheCode(t *testing.T) {
	b, _ := projectCodeFixture(t, true)
	owner := migrationDB(t)
	fixtureExec(t, owner, `UPDATE portal_project_handoffs SET verified_at=verified_at-interval '90 days'`)
	if fixtureCodeOwed(t, b) {
		t.Error("the delivery is long ago, and nothing else gives more time")
	}
	fixtureExec(t, owner, `INSERT INTO portal_order_ends(order_id,last_month,source) SELECT id,date_trunc('month',now())::date,'stripe' FROM portal_orders`)
	if !fixtureCodeOwed(t, b) {
		t.Error("the hosting ends this month, and the code can no longer be collected")
	}
}

// Hosting by invoice ends at midnight in Copenhagen, and hosting by card at midnight UTC. A download
// between the two is after the end of the first and before the end of the second.
func TestTheLastHourOfHostingFollowsThePaymentMethod(t *testing.T) {
	b, _ := projectCodeFixture(t, true)
	owner := migrationDB(t)
	month := billingMonth("invoice", time.Now())
	fixtureExec(t, owner, `INSERT INTO portal_order_ends(order_id,last_month,source) SELECT id,$1::date,'stripe' FROM portal_orders`, month)
	fixtureExec(t, owner, `INSERT INTO portal_code_downloads(request_id,client_id,client_issuer,client_subject,repository,revision,downloaded_at)
 VALUES($1,'private-client-key','fixture','customer','devantler-tech/fictional-project',$2,$3)`,
		proposalRequestID, codeRevision, month.AddDate(0, 1, 0).Add(-30*time.Minute))
	for collection, want := range map[string]bool{"invoice": false, "card": true} {
		fixtureExec(t, owner, `UPDATE portal_orders SET collection=$1`, collection)
		if owed := fixtureCodeOwed(t, b); owed != want {
			t.Errorf("%s: the code waits for the customer = %t, want %t", collection, owed, want)
		}
	}
}

// The first order ended long ago, and a new order for the same project hosts it until this month ends.
func TestTheEndOfMovedHostingGivesTimeToCollectTheCode(t *testing.T) {
	code := &collectionFixture{}
	b := browserWithProjectCode(t, true, code)
	owner := migrationDB(t)
	order := orderID(t, b)
	customer := b.client
	b.client = triageSignIn(t, b, "moved-operator", "operator-workspace", "operator")
	operator := b.client
	q := &queueFixture{browserFixture: b, owner: owner, operator: authenticateExistingMember(t, b, "moved-operator")}
	next := secret()
	q.project(t, next, "private-client-key", time.Now())
	q.target(t, next, "devantler-tech/fictional-project")
	b.client = customer
	month := billingMonth("invoice", time.Now())
	fixtureExec(t, owner, `UPDATE portal_project_handoffs SET verified_at=verified_at-interval '180 days'`)
	fixtureExec(t, owner, `UPDATE portal_orders SET placed_at=$1 WHERE id=$2`, month.AddDate(0, -5, 0), order)
	fixtureExec(t, owner, `UPDATE portal_orders SET placed_at=$1 WHERE request_id=$2`, month.AddDate(0, -4, 1), next)
	fixtureExec(t, owner, `INSERT INTO portal_order_ends(order_id,last_month,source,operator_issuer,operator_subject)
 SELECT id,CASE WHEN id=$1 THEN $2::date ELSE $3::date END,'operator','i','s' FROM portal_orders`, order, month.AddDate(0, -4, 0), month)
	for _, handover := range []bool{false, true} {
		collectionFlags(t, b, handover)
		for path, session := range map[string]*http.Client{progressOperatorPath: operator, codeCustomerPath: customer} {
			b.client = session
			page := mustPage(t, b, path+"?lang=en")
			if !strings.Contains(page, "Delivered, hosting runs") || !strings.Contains(page, "through "+monthPeriod(month)) ||
				strings.Contains(page, "Next payment") || strings.Contains(page, "Code handover incomplete") {
				t.Errorf("%s: wrong final month after hosting moved, handover enabled=%t", path, handover)
			}
		}
		b.client = customer
		if !fixtureCodeOwed(t, b) {
			t.Errorf("project handover %t: the hosting ends this month, and the code can no longer be collected", handover)
		}
	}
	// The new order, not the original handoff, sets the full collection period.
	checkPeriod := func(ends time.Time, running bool) {
		t.Helper()
		stages, err := b.svc.readRequestStages(t.Context(), "private-client-key", []projectRequest{{ID: proposalRequestID}})
		if err != nil || (stages[proposalRequestID] == "order-hosted") != running {
			t.Fatalf("moved hosting stage is %s, running=%t: %v", stages[proposalRequestID], running, err)
		}
		until := time.Date(ends.Year(), ends.Month()+1, 1, 0, 0, 0, 0, copenhagen).Add(30 * 24 * time.Hour)
		for path, session := range map[string]*http.Client{progressOperatorPath: operator, codeCustomerPath: customer} {
			b.client = session
			page := mustPage(t, b, path+"?lang=en")
			if strings.Contains(page, "Next payment") != ends.After(month) || ends.After(month) && !strings.Contains(page, renewalLabel(ends, "en")) ||
				strings.Contains(page, until.UTC().Format("2006-01-02T15:04:05Z")) == running ||
				strings.Contains(page, "no download deadline") != running ||
				strings.Contains(page, "Delivered, hosting runs") != running {
				t.Errorf("%s shows the wrong collection period for moved hosting, running=%t", path, running)
			}
		}
		b.client = customer
	}
	// Check the precise deadline after the new order ends, then restore its notice.
	last := month.AddDate(0, -1, 0)
	const moveEnd = "UPDATE portal_order_ends SET last_month=$1 WHERE order_id IN (SELECT id FROM portal_orders WHERE request_id=$2)"
	fixtureExec(t, owner, moveEnd, last, next)
	checkPeriod(last, false)
	later := month.AddDate(0, 1, 0)
	fixtureExec(t, owner, moveEnd, later, next)
	checkPeriod(later, true)
	fixtureExec(t, owner, moveEnd, month, next)
	// An earlier download cannot shorten those 30 days.
	collectDeliveredCode(t, b)
	checkPeriod(month, true)
	until := time.Date(month.Year(), month.Month()+1, 1, 0, 0, 0, 0, copenhagen).Add(30 * 24 * time.Hour)
	if !fixtureCodeOwed(t, b) {
		t.Error("a download while hosting runs cannot end collection")
	}
	// Only a download of the whole collection counts after that.
	for _, receipt := range []struct {
		columns string
		owed    bool
	}{{"NULL,NULL", true}, {"'{}',false", false}} {
		fixtureExec(t, owner, `INSERT INTO portal_code_downloads(request_id,client_id,client_issuer,client_subject,repository,revision,downloaded_at,work_revisions,work_omitted)
 VALUES($1,'private-client-key','fixture','customer','devantler-tech/fictional-project',$2,$3,`+receipt.columns+")",
			proposalRequestID, codeRevision, until.AddDate(0, 0, -29))
		if owed := fixtureCodeOwed(t, b); owed != receipt.owed {
			t.Errorf("after a download with the receipt %s, the code waits = %t", receipt.columns, owed)
		}
	}
}

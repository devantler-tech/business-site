package identity

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/open-feature/go-sdk/openfeature"
	"github.com/open-feature/go-sdk/openfeature/memprovider"
)

const workRevision = "1111111111111111111111111111111111111111"

type collectionFixture struct {
	fakeProjectCode
	paid    []string
	pulls   []int
	omitted bool
}

func (f *collectionFixture) ExportWithWork(ctx context.Context, repository string, paid []string, pulls []int) ([]byte, string, []string, bool, error) {
	f.paid, f.pulls = paid, pulls
	data, revision, err := f.Export(ctx, repository)
	if len(paid) == 0 {
		return data, revision, nil, f.omitted, err
	}
	return data, revision, []string{workRevision}, f.omitted, err
}

func collectionFlags(t *testing.T, b *browserFixture, on bool) {
	t.Helper()
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress", "portal-project-code", "portal-project-handover"),
		[]any{true, true, true, true, true, true, true, true, true, on})
}

func paidCollection(t *testing.T) (*browserFixture, *collectionFixture) {
	t.Helper()
	code := &collectionFixture{}
	b := browserWithProjectCode(t, false, code)
	fake, cfg := newFakeNumina(t)
	paidInvoiceOrder(t, b, fake, cfg)
	collectionFlags(t, b, true)
	return b, code
}

const withdrawProject = "UPDATE portal_orders SET early_start_at=placed_at; INSERT INTO portal_order_withdrawals(order_id,client_issuer,client_subject) SELECT id,client_issuer,client_subject FROM portal_orders"

const endProject = "INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject) SELECT request_id,client_id,'fixture','operator' FROM portal_orders"
const currentFixtureBillingMonth = `date_trunc('month',now() AT TIME ZONE (CASE WHEN ` + renewsInUTC + ` THEN 'UTC' ELSE 'Europe/Copenhagen' END))::date`

func TestCodeCollectionStartsWhenPaidWorkStops(t *testing.T) {
	for name, stop := range map[string]string{
		"closed":        endProject,
		"withdrawn":     withdrawProject,
		"hosting ended": "INSERT INTO portal_order_ends(order_id,last_month,source) SELECT id,date_trunc('month',now())-interval '1 month','stripe' FROM portal_orders",
		"customer ended hosting earlier": `INSERT INTO portal_order_ends(order_id,last_month,source,operator_issuer,operator_subject)
 SELECT id,(date_trunc('month',now())+interval '6 months')::date,'operator','fixture','operator' FROM portal_orders;
 INSERT INTO portal_earlier_order_ends(order_id,original_source,original_last_month,last_month,client_issuer,client_subject,client_confirmation)
 SELECT order_id,source,last_month,(date_trunc('month',now())-interval '1 month')::date,'fixture','client','Agreed' FROM portal_order_ends`,
		"completion": "INSERT INTO portal_order_completions(order_id,operator_issuer,operator_subject) SELECT id,'fixture','operator' FROM portal_orders",
	} {
		t.Run(name, func(t *testing.T) {
			b, code := paidCollection(t)
			if status, _, _ := requestCode(t, b, b.csrf(codeTokenPath)); status != http.StatusNotFound {
				t.Fatal("work in progress was offered", status)
			}
			owner := migrationDB(t)
			fixtureExec(t, owner, stop)
			collectionFlags(t, b, false)
			if status, _, _ := requestCode(t, b, b.csrf(codeTokenPath)); status != http.StatusNotFound {
				t.Fatal("collection was not switched off", status)
			}
			collectionFlags(t, b, true)
			if !strings.Contains(mustPage(t, b, codeCustomerPath+"?lang=en"), codeOffer) {
				t.Fatal("no download when paid work stopped")
			}
			if status, _, _ := requestCode(t, b, b.csrf(codeTokenPath)); status != http.StatusOK {
				t.Fatal("stopped project could not be collected", status)
			}
			if !slices.Equal(code.paid, []string{proposalRequestID}) || !slices.Equal(code.pulls, []int{42}) {
				t.Fatal("missing paid project or its reported change")
			}
			var recorded bool
			if err := owner.QueryRow(t.Context(), "SELECT revision=$1 AND work_revisions=ARRAY[$2::text] AND NOT work_omitted FROM portal_code_downloads", codeRevision, workRevision).Scan(&recorded); err != nil || !recorded {
				t.Fatal("missing archive receipt", err)
			}
		})
	}
}

func TestCodeCollectionRechecksThePaidWork(t *testing.T) {
	b, code := paidCollection(t)
	owner := migrationDB(t)
	fixtureExec(t, owner, endProject)
	form := workNativeForm(t, mustPage(t, b, codeCustomerPath+"?lang=da"), "code")
	code.during = func() { collectionFlags(t, b, false) }
	denied := func() {
		t.Helper()
		status, body, _ := b.request(http.MethodPost, codeCustomerPath+"/code", form, b.site.URL)
		if status == http.StatusOK || strings.Contains(body, "fictional zip") || codeDownloads(t) != 0 {
			t.Fatal("sent or recorded a download after access changed", status)
		}
	}
	denied()
	collectionFlags(t, b, true)
	code.during = func() {
		fixtureExec(t, owner, `UPDATE portal_work_events SET reference='https://github.com/devantler-tech/fictional-project/pull/43' WHERE kind='ready'`)
	}
	denied()
	code.during = func() {
		fixtureExec(t, owner, `UPDATE portal_memberships SET revoked=true WHERE client_id='private-client-key'`)
	}
	denied()
	if len(code.exports) != 3 {
		t.Fatal("the test did not reach all three export checks")
	}
}

func TestCodeCollectionProtectsAStoppedWorkspace(t *testing.T) {
	b, code := paidCollection(t)
	owner := migrationDB(t)
	fixtureExec(t, owner, endProject)
	customer := b.client
	operator := triageSignIn(t, b, "collection-operator", "operator-workspace", "operator")
	verify := func(owed bool, want string) {
		t.Helper()
		tx, err := b.pool.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer rollbackProposalWrite(t.Context(), tx)
		if got, err := b.svc.codeStillOwed(t.Context(), tx, "private-client-key"); err != nil || got != owed {
			t.Fatalf("collection wait = %v, want %v (%v)", got, owed, err)
		}
		b.client = operator
		if body := mustPage(t, b, progressOperatorPath+"?lang=en"); !strings.Contains(body, want) || strings.Contains(body, codeOffer) {
			t.Fatalf("unexpected operator handover state, expected %q", want)
		}
		b.client = customer
	}
	verify(true, "ready to download")
	for _, omitted := range []bool{true, false} {
		code.omitted = omitted
		collectDeliveredCode(t, b)
		if omitted {
			verify(true, "left out")
		} else {
			verify(false, "Code handed over")
		}
	}
	fixtureExec(t, owner, `INSERT INTO portal_order_ends(order_id,last_month,source) SELECT o.id,`+currentFixtureBillingMonth+`,'stripe' FROM portal_orders o`)
	verify(true, "ready to download")
	fixtureExec(t, owner, `DELETE FROM portal_order_ends;
 DELETE FROM portal_code_downloads;
 UPDATE portal_request_closures SET closed_at=now()-interval '31 days'`)
	verify(false, "ready to download")
	collectDeliveredCode(t, b)
}

func TestCodeCollectionOnlyForThePaidProject(t *testing.T) {
	b, code := paidCollection(t)
	owner := migrationDB(t)
	fixtureExec(t, owner, endProject)
	addOtherCustomersProject(t, owner)
	fixtureExec(t, owner, `INSERT INTO portal_work_targets(request_id,client_id,repository,operator_issuer,operator_subject)
 VALUES($1,'other-workspace','devantler-tech/fictional-project','fixture','operator')`, otherFixtureRequest)
	denied := func() {
		t.Helper()
		if status, _, _ := requestCode(t, b, b.csrf(codeTokenPath)); status == http.StatusOK || len(code.exports) != 0 || codeDownloads(t) != 0 {
			t.Fatal("unexpected project download", status)
		}
	}
	denied()
	// The other project moves on. Until work was done for it here, that was only a mistake.
	fixtureExec(t, owner, `INSERT INTO portal_work_targets(request_id,client_id,repository,operator_issuer,operator_subject)
 VALUES($1,'other-workspace','devantler-tech/other-project','fixture','operator')`, otherFixtureRequest)
	if !strings.Contains(mustPage(t, b, codeCustomerPath+"?lang=en"), codeOffer) {
		t.Fatal("a corrected mistake still keeps the customer from their code")
	}
	tx := beginFixtureTransaction(t.Context(), t, owner)
	const unguarded = withoutSelection + `, DISABLE TRIGGER portal_admit_active_work_lease`
	fixtureExec(t, tx, unguarded)
	fixtureExec(t, tx, `INSERT INTO portal_work_leases(class,request_id,client_id,order_id,addon_id,charge_period,repository,queue_revision,actor_key,submission_key,acquired_at,expires_at)
 VALUES('pace',$1,'other-workspace','fictional-order','pace-slow','2026-03','devantler-tech/fictional-project',0,repeat('a',64),$2,now(),now()+interval '1 hour')`, otherFixtureRequest, secret())
	fixtureExec(t, tx, strings.ReplaceAll(unguarded, "DISABLE", "ENABLE"))
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	denied()
	fixtureExec(t, owner, `DELETE FROM portal_work_leases WHERE client_id='other-workspace'`)
	fixtureExec(t, owner, `DELETE FROM portal_work_targets WHERE client_id='other-workspace'`)
	customer := b.client
	b.client = triageSignIn(t, b, "other-collection", "other-workspace", "client")
	denied()
	b.client = customer
	fixtureExec(t, owner, `UPDATE portal_order_charges SET state='booked',settled_at=NULL`)
	denied()
}

// Nothing was made for an order that was withdrawn before the work could start.
func TestCodeCollectionNeedsAnEarlyStartAfterAWithdrawal(t *testing.T) {
	b, code := paidCollection(t)
	fixtureExec(t, migrationDB(t), withdrawProject+"; UPDATE portal_orders SET early_start_at=NULL")
	if status, _, _ := requestCode(t, b, b.csrf(codeTokenPath)); status == http.StatusOK || len(code.exports) != 0 {
		t.Fatal("a withdrawal that owes nothing gave a download", status)
	}
}

func TestCodeCollectionCanSupplyAMissingRepositoryAfterClosure(t *testing.T) {
	b, _ := paidCollection(t)
	fixtureExec(t, migrationDB(t), endProject+"; DELETE FROM portal_work_targets")
	customer := b.client
	b.client = triageSignIn(t, b, "stopped-project-operator", "operator-workspace", "operator")
	if status := submitRepository(t, b, "fictional-project"); status != http.StatusSeeOther {
		t.Fatal("could not supply a missing repository", status)
	}
	b.client = customer
	collectDeliveredCode(t, b)
}

// handoverOffAtCommit answers yes to the first question after the form was opened.
type handoverOffAtCommit struct {
	openfeature.FeatureProvider
	opened atomic.Bool
	reads  atomic.Int32
}

func (p *handoverOffAtCommit) BooleanEvaluation(ctx context.Context, flag string, fallback bool, data openfeature.FlattenedContext) openfeature.BoolResolutionDetail {
	if flag == "portal-project-handover" && p.opened.Load() {
		return openfeature.BoolResolutionDetail{Value: p.reads.Add(1) == 1}
	}
	return p.FeatureProvider.BooleanEvaluation(ctx, flag, fallback, data)
}

func TestCodeCollectionOffAtCommitKeepsAClosedProjectClosed(t *testing.T) {
	b, _ := paidCollection(t)
	fixtureExec(t, migrationDB(t), endProject+"; DELETE FROM portal_work_targets")
	flags := map[string]memprovider.InMemoryFlag{}
	for _, key := range append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress", "portal-project-code", "portal-project-handover") {
		flags[key] = memprovider.InMemoryFlag{Key: key, State: memprovider.Enabled, DefaultVariant: "on", Variants: map[string]any{"on": true}}
	}
	p := &handoverOffAtCommit{FeatureProvider: memprovider.NewInMemoryProvider(flags)}
	if err := b.flags.SetProviderAndWait(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	b.client = triageSignIn(t, b, "stopped-project-operator", "operator-workspace", "operator")
	form := workNativeForm(t, mustPage(t, b, progressOperatorPath+"?lang=en"), "repository")
	form.Set("repository", "fictional-project")
	p.opened.Store(true)
	status, _, _ := b.request(http.MethodPost, repositoryPath, form, b.site.URL)
	if got := projectRepositories(t); status == http.StatusSeeOther || got != "" || p.reads.Load() < 2 {
		t.Fatalf("a repository was recorded after the handover was turned off: %d, %q, %d reads", status, got, p.reads.Load())
	}
}

func TestCodeCollectionAfterPartialDelivery(t *testing.T) {
	b, code := paidCollection(t)
	customer := b.client
	b.client = triageSignIn(t, b, "partial-operator", "operator-workspace", "operator")
	form := projectHandoffForm(t, b, progressOperatorPath, mustPage(t, b, progressOperatorPath))
	form.Set("outcome", "partial")
	recordProjectHandoffAndRetry(t, b, progressOperatorPath, form)
	fixtureExec(t, migrationDB(t), lastHostingMonth)
	assertCloseReason(t, b, "")
	b.client = customer
	collectDeliveredCode(t, b)
	if !slices.Equal(code.pulls, []int{42}) {
		t.Error("missing the partial delivery's requested change")
	}
}

// Hosting that moves to a new order keeps the project's repository (BILLING.md).
func TestCodeCollectionAfterHostingMovesToANewOrder(t *testing.T) {
	b, _ := paidCollection(t)
	owner := migrationDB(t)
	fixtureExec(t, owner, endProject)
	fixtureExec(t, owner, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief,submitted_at)
 SELECT $1::text,client_id,$1::text,'website','Hosting','Fictional request',clock_timestamp() FROM portal_requests WHERE id=$2`, otherFixtureRequest, proposalRequestID)
	fixtureExec(t, owner, `INSERT INTO portal_work_targets(request_id,client_id,repository,operator_issuer,operator_subject)
 SELECT id,client_id,'devantler-tech/fictional-project','fixture','operator' FROM portal_requests WHERE id=$1`, otherFixtureRequest)
	if status, _, _ := requestCode(t, b, b.csrf(codeTokenPath)); status != http.StatusOK {
		t.Fatal("the customer's own new order keeps the code back", status)
	}
}

// Card orders renew at midnight UTC and invoices at midnight in Copenhagen.
func TestCodeCollectionStartsWhenThePaidHostingEnds(t *testing.T) {
	b, _ := paidCollection(t)
	owner := migrationDB(t)
	fixtureExec(t, owner, "INSERT INTO portal_order_ends(order_id,last_month,source) SELECT id,'2026-06-01','stripe' FROM portal_orders")
	for collection, zone := range map[string]*time.Location{"invoice": copenhagen, "card": time.UTC} {
		fixtureExec(t, owner, "UPDATE portal_orders SET collection=$1", collection)
		var from time.Time
		if err := b.pool.QueryRow(t.Context(), `SELECT a.collect_from FROM portal_requests q JOIN portal_memberships m ON m.client_id=q.client_id AND m.role='client' AND NOT m.revoked
 CROSS JOIN LATERAL public.portal_project_collection(q.id,q.client_id,m.issuer,m.subject,m.incarnation,false) a WHERE q.id=$1`, proposalRequestID).Scan(&from); err != nil {
			t.Fatal(err)
		}
		if want := time.Date(2026, time.July, 1, 0, 0, 0, 0, zone); !from.Equal(want) {
			t.Errorf("%s: collection starts %s, want %s", collection, from.UTC(), want.UTC())
		}
	}
}

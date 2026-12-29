package identity

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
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

const endProject = "INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject) SELECT request_id,client_id,'fixture','operator' FROM portal_orders"

func TestCodeCollectionStartsWhenPaidWorkStops(t *testing.T) {
	for name, stop := range map[string]string{
		"closed":        endProject,
		"withdrawn":     "INSERT INTO portal_order_withdrawals(order_id,client_issuer,client_subject) SELECT id,client_issuer,client_subject FROM portal_orders",
		"hosting ended": "INSERT INTO portal_order_ends(order_id,last_month,source) SELECT id,date_trunc('month',now())-interval '1 month','stripe' FROM portal_orders",
		"completion":    "INSERT INTO portal_order_completions(order_id,operator_issuer,operator_subject) SELECT id,'fixture','operator' FROM portal_orders",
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
	fixtureExec(t, owner, `DELETE FROM portal_work_targets WHERE client_id='other-workspace'`)
	customer := b.client
	b.client = triageSignIn(t, b, "other-collection", "other-workspace", "client")
	denied()
	b.client = customer
	fixtureExec(t, owner, `UPDATE portal_order_charges SET state='booked',settled_at=NULL`)
	denied()
}

func TestCodeCollectionAfterPartialDelivery(t *testing.T) {
	b, code := paidCollection(t)
	customer := b.client
	b.client = triageSignIn(t, b, "partial-operator", "operator-workspace", "operator")
	form := projectHandoffForm(t, b, progressOperatorPath, mustPage(t, b, progressOperatorPath))
	form.Set("outcome", "partial")
	recordProjectHandoffAndRetry(t, b, progressOperatorPath, form)
	b.client = customer
	collectDeliveredCode(t, b)
	if !slices.Equal(code.pulls, []int{42}) {
		t.Error("missing the partial delivery's requested change")
	}
}

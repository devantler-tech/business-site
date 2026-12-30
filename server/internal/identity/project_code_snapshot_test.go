package identity

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/projectcode"
)

const stoppedRevision = "2222222222222222222222222222222222222222"

const endHosting = "INSERT INTO portal_order_ends(order_id,last_month,source) SELECT id,date_trunc('month',now())-interval '1 month','stripe' FROM portal_orders"

// stoppedProject answers with the revision its default branch has at the moment.
type stoppedProject struct {
	collectionFixture
	head     string
	reads    int
	problem  error
	exported []projectcode.Selection
}

func (f *stoppedProject) SelectWork(_ context.Context, _ string, paid []string, pulls []int) (projectcode.Selection, error) {
	f.reads++
	f.paid, f.pulls = paid, pulls
	if f.during != nil {
		f.during()
	}
	return projectcode.Selection{Revision: f.head, Work: []projectcode.Work{{Revision: workRevision, Purpose: "fix", Review: true}}}, f.problem
}

func (f *stoppedProject) ExportSelection(_ context.Context, _ string, selection projectcode.Selection) ([]byte, []string, bool, error) {
	f.exported = append(f.exported, selection)
	return []byte("fictional zip"), []string{selection.Work[0].Revision}, selection.Omitted, nil
}

func snapshotFlags(t *testing.T, b *browserFixture, on bool) {
	t.Helper()
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing", "portal-project-progress", "portal-project-code", "portal-project-handover", "portal-project-snapshot"),
		[]any{true, true, true, true, true, true, true, true, true, true, on})
}

func stoppedCollection(t *testing.T) (*browserFixture, *stoppedProject) {
	t.Helper()
	code := &stoppedProject{head: stoppedRevision}
	b := browserWithProjectCode(t, false, code)
	fake, cfg := newFakeNumina(t)
	paidInvoiceOrder(t, b, fake, cfg)
	snapshotFlags(t, b, true)
	return b, code
}

// recordStop runs the job twice, as two replicas or a restart would.
func recordStop(t *testing.T, b *browserFixture) {
	t.Helper()
	for range 2 {
		if err := b.svc.recordCodeSnapshots(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

func snapshots(t *testing.T) (count int) {
	t.Helper()
	if err := migrationDB(t).QueryRow(t.Context(), `SELECT count(*) FROM portal_code_snapshots`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestStoppedProjectKeepsItsCode(t *testing.T) {
	b, code := stoppedCollection(t)
	recordStop(t, b)
	if code.reads != 0 {
		t.Fatal("recorded a project that hasn't stopped")
	}
	owner := migrationDB(t)
	fixtureExec(t, owner, endProject)
	recordStop(t, b)
	if code.reads != 0 {
		t.Fatal("recorded a project whose hosting still runs")
	}
	fixtureExec(t, owner, endHosting)
	snapshotFlags(t, b, false)
	recordStop(t, b)
	if code.reads != 0 {
		t.Fatal("recorded a project while the setting is off")
	}
	snapshotFlags(t, b, true)
	recordStop(t, b)
	if code.reads != 1 || snapshots(t) != 1 || !slices.Equal(code.paid, []string{proposalRequestID}) || !slices.Equal(code.pulls, []int{42}) {
		t.Fatalf("one stop gave %d reads for %v and %v", code.reads, code.paid, code.pulls)
	}

	// The default branch moves on. The customer still gets the code from the stop.
	code.head = codeRevision
	collectDeliveredCode(t, b)
	want := projectcode.Selection{Revision: stoppedRevision, Work: []projectcode.Work{{Revision: workRevision, Purpose: "fix", Review: true}}}
	if len(code.exports) != 0 || len(code.exported) != 1 || code.exported[0].Revision != want.Revision || !slices.Equal(code.exported[0].Work, want.Work) {
		t.Fatalf("the download didn't use the recorded revisions: %+v", code.exported)
	}
	var recorded bool
	if err := owner.QueryRow(t.Context(), "SELECT revision=$1 AND work_revisions=ARRAY[$2::text] AND NOT work_omitted FROM portal_code_downloads", stoppedRevision, workRevision).Scan(&recorded); err != nil || !recorded {
		t.Fatal("the receipt doesn't name the recorded revisions", err)
	}

	// Another stop starts a new period, with the code from that day.
	fixtureExec(t, owner, `UPDATE portal_request_closures SET closed_at=closed_at-interval '1 hour'`)
	recordStop(t, b)
	if code.reads != 2 || snapshots(t) != 2 {
		t.Fatalf("a later stop gave %d reads and %d records", code.reads, snapshots(t))
	}
	collectDeliveredCode(t, b)
	if len(code.exported) != 2 || code.exported[1].Revision != codeRevision {
		t.Fatal("the later stop doesn't have its own code")
	}
}

func TestStoppedProjectIsReadAgainAfterAProblem(t *testing.T) {
	b, code := stoppedCollection(t)
	owner := migrationDB(t)
	fixtureExec(t, owner, endProject+"; "+endHosting)
	code.problem = projectcode.ErrUnavailable
	if err := b.svc.recordCodeSnapshots(t.Context()); !errors.Is(err, projectcode.ErrUnavailable) || snapshots(t) != 0 {
		t.Fatal("a failed read was recorded or hidden", err)
	}
	// Until something is recorded, the customer can download as before.
	if status, _, _ := requestCode(t, b, b.csrf(codeTokenPath)); status != http.StatusOK || len(code.exports) != 1 {
		t.Fatal("a missing record stopped the download", status)
	}
	code.problem = nil
	// What the customer has paid for changes during the read, so the answer is for other work.
	code.during = func() {
		fixtureExec(t, owner, `UPDATE portal_work_events SET reference='https://github.com/devantler-tech/fictional-project/pull/43' WHERE kind='ready'`)
	}
	if err := b.svc.recordCodeSnapshots(t.Context()); err != nil || snapshots(t) != 0 {
		t.Fatal("recorded work that is no longer what the customer is owed", err)
	}
	code.during = nil
	recordStop(t, b)
	if snapshots(t) != 1 || !slices.Equal(code.pulls, []int{43}) {
		t.Fatal("the next run didn't record the project")
	}
}

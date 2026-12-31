package identity

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/workerapi"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// simulatedWorker works through the usual worker interface. Its repository is
// only this list of pull requests, so no real repository is involved.
type simulatedWorker struct {
	*mcp.ClientSession
	delivered []string
}

func (w *simulatedWorker) lease(t *testing.T, tool string, arguments any) *workerapi.Lease {
	t.Helper()
	result := workerMCPCall(t, w.ClientSession, tool, arguments)
	var got struct {
		Lease *workerapi.Lease `json:"lease"`
	}
	raw, err := json.Marshal(result.StructuredContent)
	if err != nil || result.IsError || json.Unmarshal(raw, &got) != nil {
		t.Fatalf("%s was refused: %+v", tool, result.Content)
	}
	return got.Lease
}

func (w *simulatedWorker) pickUp(t *testing.T) *workerapi.Lease {
	t.Helper()
	return w.lease(t, "work_claim", map[string]string{"key": secret()})
}

// deliver renews just before it opens the pull request, as every worker must.
func (w *simulatedWorker) deliver(t *testing.T, held *workerapi.Lease) (stopped *mcp.CallToolResult) {
	t.Helper()
	renewed := workerMCPCall(t, w.ClientSession, "work_renew", map[string]any{"fence": held.Fence, "event": held.Event, "key": secret()})
	if renewed.IsError {
		return renewed
	}
	held = w.lease(t, "work_current", struct{}{})
	w.delivered = append(w.delivered, held.Repository+": "+held.CustomerTitle)
	w.lease(t, "work_release", map[string]any{"fence": held.Fence, "event": held.Event, "key": secret(),
		"outcome": "ready", "note": "Fictional delivery", "reference": "https://github.com/" + held.Repository + "/pull/1"})
	return nil
}

// hold gives the work back for the operator, with one of the worker's own reasons.
func (w *simulatedWorker) hold(t *testing.T, held *workerapi.Lease, reason, note string) {
	t.Helper()
	w.lease(t, "work_release", map[string]any{"fence": held.Fence, "event": held.Event, "key": secret(), "outcome": reason, "note": note})
}

// newWorkRehearsal has one confirmed project, the operator's session and a worker.
func newWorkRehearsal(t *testing.T) (*queueFixture, *simulatedWorker) {
	t.Helper()
	q := sharedProjectFixture(t)
	confirmSharedProject(t, q)
	flags := agentHistoryFlags()
	flags["portal-invoice-billing"] = flags["portal-identity"]
	setEligibilityFlags(t, q.browserFixture, flags)
	registration := newWorkerPolicyFixture(t, "rehearsal-worker", workerClaimAction, workerCurrentAction, workerRenewAction, workerReleaseAction)
	if err := q.svc.LinkWorkers(registration.policy(t)); err != nil {
		t.Fatal(err)
	}
	return q, &simulatedWorker{ClientSession: workerMCPSession(t, q, registration.token(t, nil))}
}

// TestWorkLeasePauseRehearsal follows one fictional project through a pause, from
// the operator's form to the worker's next pickup, for the live rehearsal in #2203.
func TestWorkLeasePauseRehearsal(t *testing.T) {
	q, worker := newWorkRehearsal(t)
	b := q.browserFixture

	operator := b.client
	customer := triageSignIn(t, b, "rehearsal-customer", "private-client-key", "client")
	see := func(viewer *http.Client, path, want, never string) {
		t.Helper()
		b.client = viewer
		page := mustPage(t, b, path+"?lang=en")
		expectText(t, page, want)
		if strings.Contains(page, never) {
			t.Errorf("%s still shows %q", path, never)
		}
	}
	const customerPage = "/portal/requests/" + proposalRequestID
	const onHold, lift = "Work is on hold", "Lift this pause"
	decide := func(decision string) {
		t.Helper()
		b.client = operator
		form := workNativeForm(t, mustPage(t, b, archiveProjectPage+"?lang=en"), "work-pause")
		form.Set("decision", decision)
		if code, _, _ := b.request(http.MethodPost, archiveProjectPage+"/work-pause", form, b.site.URL); code != http.StatusSeeOther {
			t.Fatalf("the operator could not %s the project: %d", decision, code)
		}
	}

	first := worker.pickUp(t)
	if first == nil || first.Item != proposalRequestID {
		t.Fatalf("the worker did not get the project: %+v", first)
	}
	see(customer, customerPage, "Work in progress", onHold)
	see(operator, archiveProjectPage, "Work in progress", lift)

	decide("pause")
	see(customer, customerPage, onHold, "Work in progress")
	see(operator, archiveProjectPage, lift, "Waiting to start")
	if stopped := worker.deliver(t, first); stopped == nil {
		t.Fatal("the worker delivered during the pause")
	} else {
		expectWorkerMCPProblem(t, stopped, "lost")
	}
	if held := worker.lease(t, "work_current", struct{}{}); held != nil {
		t.Fatalf("the worker kept its window: %+v", held)
	}
	if next := worker.pickUp(t); next != nil {
		t.Fatalf("paused work was picked up: %+v", next)
	}

	b.client = operator
	const renamed = "Fictional bakery with a new name"
	edit := editProjectFields(t, b, "en")
	edit.Set("title", renamed)
	postProjectEdit(t, b, edit, http.StatusSeeOther)
	decide("continue")
	see(customer, customerPage, "Waiting to start", onHold)
	see(operator, archiveProjectPage, "Waiting to start", lift)

	second := worker.pickUp(t)
	if second == nil || second.Item != proposalRequestID || second.Fence <= first.Fence {
		t.Fatalf("the worker did not get the project after the pause: %+v", second)
	}
	if second.CustomerTitle != renamed {
		t.Errorf("the worker got the old project name %q", second.CustomerTitle)
	}
	see(customer, customerPage, "Work in progress", onHold)
	if stopped := worker.deliver(t, second); stopped != nil {
		t.Fatalf("the delivery was refused: %+v", stopped.Content)
	}
	// Neither the window from before the pause nor another pickup delivers again.
	if worker.deliver(t, first) == nil || worker.pickUp(t) != nil {
		t.Error("the work was handed out again after its delivery")
	}
	if len(worker.delivered) != 1 || worker.delivered[0] != fixtureRepository+": "+renamed {
		t.Errorf("the repository recorded %q", worker.delivered)
	}
	see(customer, customerPage, "We’re reviewing the work", onHold)
	see(operator, archiveProjectPage, "https://github.com/"+fixtureRepository+"/pull/1", lift)
}

// TestWorkLeaseDecisionRehearsal holds one fictional project for the operator while
// the worker goes on with another customer's, for the live rehearsal in #2203.
func TestWorkLeaseDecisionRehearsal(t *testing.T) {
	const other, otherRepository = otherFixtureRequest, "devantler-tech/fictional-florist"
	const note = "The new shop needs a separately approved scope."
	q, worker := newWorkRehearsal(t)
	b := q.browserFixture
	q.project(t, other, "fictional-florist", time.Now())
	q.approve(t, other)
	q.confirm(t, other)
	q.target(t, other, otherRepository)

	// The operator's list names the held project and why, never the worker's note.
	needsDecision := func(want bool) {
		t.Helper()
		items := 0
		page := mustPage(t, b, "/portal/operator/requests?lang=en")
		if _, rest, found := strings.Cut(page, `id="work-attention-title"`); found {
			list, _, _ := strings.Cut(rest, "</section>")
			items = strings.Count(list, "<li>")
			if want {
				expectText(t, list, archiveProjectPage+"?lang=en#work-attention", "Money or terms")
			}
		}
		if (items == 1) != want || (items == 0) == want || strings.Contains(page, note) {
			t.Fatalf("the operator's list has %d items, want a decision: %t", items, want)
		}
	}

	held := worker.pickUp(t)
	if held == nil || held.Item != proposalRequestID {
		t.Fatalf("the worker did not get the oldest project: %+v", held)
	}
	needsDecision(false)
	worker.hold(t, held, "money", note)
	needsDecision(true)

	next := worker.pickUp(t)
	if next == nil || next.Item != other {
		t.Fatalf("the held project delayed the other one: %+v", next)
	}
	needsDecision(true)
	if stopped := worker.deliver(t, next); stopped != nil {
		t.Fatalf("the other project's delivery was refused: %+v", stopped.Content)
	}
	if early := worker.pickUp(t); early != nil {
		t.Fatalf("work was picked up before the decision: %+v", early)
	}
	needsDecision(true)

	page := mustPage(t, b, archiveProjectPage+"?lang=en")
	expectText(t, page, note)
	answer := workNativeForm(t, page, "work-answer")
	answer.Set("answer", "yes")
	// A second click on the same form is still one decision.
	for _, want := range []int{http.StatusSeeOther, http.StatusConflict} {
		if code, _, _ := b.request(http.MethodPost, archiveProjectPage+"/work-answer", answer, b.site.URL); code != want {
			t.Fatalf("the operator's answer returned %d, want %d", code, want)
		}
	}
	needsDecision(false)

	resumed := worker.pickUp(t)
	if resumed == nil || resumed.Item != proposalRequestID || resumed.Fence <= next.Fence {
		t.Fatalf("the worker did not get the project after the decision: %+v", resumed)
	}
	if stopped := worker.deliver(t, resumed); stopped != nil {
		t.Fatalf("the delivery after the decision was refused: %+v", stopped.Content)
	}
	if worker.deliver(t, held) == nil || worker.pickUp(t) != nil {
		t.Error("the work was handed out again after its delivery")
	}
	want := []string{otherRepository + ": " + next.CustomerTitle, fixtureRepository + ": " + held.CustomerTitle}
	if !slices.Equal(worker.delivered, want) {
		t.Errorf("the repositories recorded %q, want %q", worker.delivered, want)
	}
}

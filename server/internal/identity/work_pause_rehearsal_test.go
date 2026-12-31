package identity

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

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

// TestWorkLeasePauseRehearsal follows one fictional project through a pause, from
// the operator's form to the worker's next pickup, for the live rehearsal in #2203.
func TestWorkLeasePauseRehearsal(t *testing.T) {
	q := sharedProjectFixture(t)
	confirmSharedProject(t, q)
	b := q.browserFixture
	flags := agentHistoryFlags()
	flags["portal-invoice-billing"] = flags["portal-identity"]
	setEligibilityFlags(t, b, flags)
	registration := newWorkerPolicyFixture(t, "rehearsal-worker", workerClaimAction, workerCurrentAction, workerRenewAction, workerReleaseAction)
	if err := q.svc.LinkWorkers(registration.policy(t)); err != nil {
		t.Fatal(err)
	}
	worker := &simulatedWorker{ClientSession: workerMCPSession(t, q, registration.token(t, nil))}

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

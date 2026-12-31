package identity

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/open-feature/go-sdk/openfeature/memprovider"
)

func agentHistoryFlags() map[string]memprovider.InMemoryFlag {
	flags := paceQueueFlags()
	for _, key := range []string{"portal-agent-activity", "portal-project-progress", "portal-hosted-website-check"} {
		flags[key] = memprovider.InMemoryFlag{Key: key, State: memprovider.Enabled, DefaultVariant: "on", Variants: map[string]any{"on": true}}
	}
	return flags
}

func TestAgentHistoryFollowsTheOriginalProject(t *testing.T) {
	r := newReport(t, false)
	ctx := t.Context()
	const brief = "The contact form is broken."
	id := r.review(t, brief, "fix", "legal")
	setEligibilityFlags(t, r.browserFixture, agentHistoryFlags())
	read := func(lang, request string) *agentActivity {
		t.Helper()
		a, err := r.svc.readAgentActivity(ctx, r.operator, lang, request)
		if err != nil || a == nil {
			t.Fatal("missing history", err)
		}
		return a
	}
	overview := read("en", "")
	if len(overview.Needs) != 1 || overview.Needs[0].Request != id || len(overview.Projects) != 1 ||
		overview.Projects[0].Request != proposalRequestID || overview.Projects[0].Next != "Waiting for you" {
		t.Fatal("missing decision or duplicated project")
	}
	stop := overview.Needs[0].Stop
	if stop.Reason != "legal" || stop.Explanation != "Only the agreed website." || stop.Sequence < 1 {
		t.Fatal("lost the original question")
	}
	for lang, verdict := range map[string]string{"en": "Law or personal data", "da": "Lovgivning eller personoplysninger"} {
		events := read(lang, proposalRequestID).History
		var text strings.Builder
		for _, event := range events {
			if event.Date == "" {
				t.Fatal("missing event date")
			}
			text.WriteString(event.Text)
		}
		for _, want := range []string{brief, stop.Explanation, verdict} {
			if !strings.Contains(text.String(), want) {
				t.Fatalf("missing %s event %q", lang, want)
			}
		}
	}
	if len(read("en", thirdFixtureRequest).History) != 0 {
		t.Fatal("history crossed projects")
	}
	var leaked bool
	if err := r.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM public.portal_agent_history('',$1,$2,'00000000-0000-0000-0000-000000000000'))`,
		r.operator.issuer, r.operator.subject).Scan(&leaked); err != nil || leaked {
		t.Fatal("history requires the active operator membership", err)
	}
	setEligibilityFlags(t, r.browserFixture, without(agentHistoryFlags(), "portal-pace-unattended"))
	if r.svc.agentActivityCurrent(ctx, r.operator, overview) || len(read("en", "").Needs) != 0 {
		t.Fatal("stop survived its gate")
	}
	setEligibilityFlags(t, r.browserFixture, agentHistoryFlags())
	const reply = "Please use the shop number."
	r.answer(t, id, stop.Sequence, reply, "recorded")
	if len(read("en", "").Needs) != 0 || !strings.Contains(read("en", id).History[0].Text, reply) {
		t.Fatal("answer did not replace the question")
	}
	for _, gate := range []string{"portal-agent-activity", "portal-work-queue", "portal-triage"} {
		setEligibilityFlags(t, r.browserFixture, without(agentHistoryFlags(), gate))
		if a, err := r.svc.readAgentActivity(ctx, r.operator, "en", ""); a != nil || !errors.Is(err, ErrDenied) {
			t.Fatalf("read without %s", gate)
		}
	}
	setEligibilityFlags(t, r.browserFixture, agentHistoryFlags())
	machine := r.operator
	machine.viewer = &agentViewer{}
	if a, err := r.svc.readAgentActivity(ctx, machine, "en", ""); a != nil || !errors.Is(err, ErrDenied) {
		t.Fatal("machine read human decisions")
	}
	t.Run("cancelled change and withdrawn order", func(t *testing.T) {
		change := r.feature(t, r.order, time.Now().Add(-workWait-time.Hour))
		fixtureExec(t, r.owner, `INSERT INTO portal_request_closures(request_id,client_id,client_issuer,client_subject,agreed_notice)
 SELECT id,client_id,'fixture','client','Cancel' FROM portal_requests WHERE id=$1`, change)
		a, err := r.svc.readAgentActivity(ctx, r.operator, "en", "")
		if err != nil || len(a.Projects) != 1 || a.Projects[0].Request != proposalRequestID || a.Projects[0].Delayed {
			t.Fatal("cancelled change delayed the hosted project or removed it", err)
		}
		fixtureExec(t, r.owner, `INSERT INTO portal_order_withdrawals(order_id,client_issuer,client_subject)
 SELECT id,client_issuer,client_subject FROM portal_orders WHERE id=$1`, r.order)
		a, err = r.svc.readAgentActivity(ctx, r.operator, "en", "")
		if err != nil || len(a.Projects)+len(a.Needs) != 0 {
			t.Fatal("withdrawn order still needs work", err)
		}
		for _, request := range []string{change, proposalRequestID} {
			a, err = r.svc.readAgentActivity(ctx, r.operator, "en", request)
			if err != nil || len(a.History) == 0 {
				t.Fatal("history lost after cancellation or withdrawal", err)
			}
		}
	})
}

func (r *reportFixture) history(t *testing.T, request string) *agentActivity {
	t.Helper()
	a, err := r.svc.readAgentActivity(t.Context(), r.operator, "en", request)
	if err != nil || a == nil {
		t.Fatal("missing history", err)
	}
	return a
}

func TestAgentHistoryChecksWorkAndDelivery(t *testing.T) {
	r := newReport(t, false)
	id := r.review(t, "Repair the shop page.", "fix", "")
	setEligibilityFlags(t, r.browserFixture, agentHistoryFlags())
	fixtureExec(t, r.owner, `INSERT INTO portal_hosted_websites(request_id,client_id,address)
 SELECT request_id,client_id,'https://bakery.example.invalid' FROM portal_orders`)
	read := func(request string) *agentActivity { return r.history(t, request) }
	lease := r.claims(t, id, "")
	r.release(t, lease, "security")
	a := read("")
	if len(a.Needs) != 1 || a.Needs[0].Stop.Reason != "security" || len(a.Projects) != 1 ||
		a.Projects[0].Website != "https://bakery.example.invalid" {
		t.Fatal("the work or the live site is missing")
	}
	r.answer(t, id, a.Needs[0].Stop.Sequence, nil, "recorded")
	r.decide(t, "recorded", id, nil, "finished", nil, "Checked the shop page on a phone.")
	a = read("")
	if len(a.Needs) != 0 || a.Projects[0].Recent != "Fictional feature" {
		t.Fatal("no recent delivery", a.Projects[0].Recent)
	}
	events := read(proposalRequestID).History
	var timeline string
	for _, e := range events {
		timeline += " " + e.Text
	}
	for _, want := range []string{"Repair the shop page.", "Only the agreed website.", "An agent started work", "Fictional security", "You said yes", "Checked the shop page on a phone."} {
		if !strings.Contains(timeline, want) {
			t.Fatalf("missing history %q", want)
		}
	}
	r.setPause(t, id, "customer", true)
	if !read("").Projects[0].Paused || !strings.Contains(read(proposalRequestID).History[0].Text, "paused work") {
		t.Fatal("missing customer pause")
	}
	setEligibilityFlags(t, r.browserFixture, without(agentHistoryFlags(), "portal-hosted-website-check"))
	if r.svc.agentActivityCurrent(t.Context(), r.operator, a) || read("").Projects[0].Website != "" {
		t.Fatal("site survived closed switch")
	}
}

func TestAgentHistoryShowsWhyWorkWaits(t *testing.T) {
	now := time.Date(2026, 10, 26, 12, 0, 0, 0, time.UTC)
	for _, lang := range []string{"en", "da"} {
		f := agentFact{Kind: "delivered", Hosting: true}
		if state, _ := f.status(lang, true); state != requestStage("order-hosted").Label(lang) {
			t.Fatal("delivery hid active hosting")
		}
	}
	for _, tc := range []struct{ kind, reason, en, da string }{
		{"held", "customer", "Waiting for the customer", "Afventer kunden"},
		{"order", "payment", "Waiting for payment", "Afventer betaling"},
		{"stop", "legal", "Waiting for you", "Afventer dig"},
		{"task", "", "Waiting for capacity", "Afventer ledig tid"},
	} {
		for lang, want := range map[string]string{"en": tc.en, "da": tc.da} {
			for _, age := range []time.Duration{workWait - time.Second, workWait} {
				a := new(agentActivity)
				a.addProject([]agentFact{
					{Project: "site", Request: "recent", Kind: "finished", Title: "Price list", At: now.Add(-time.Hour), Observed: now},
					{Project: "site", Request: "waiting", Kind: tc.kind, Reason: tc.reason, Title: "Contact form", At: now.Add(-age), Observed: now},
					{Project: "site", Request: "old", Kind: "finished", Title: "Menu", At: now.Add(-workWait), Observed: now},
				}, lang)
				p := a.Projects[0]
				if p.Next != want || p.Delayed != (age >= workWait) || p.Recent != "Price list" || p.Now != "Contact form" {
					t.Fatalf("%s %s at %s: %+v", lang, tc.kind, age, p)
				}
			}
		}
	}
}

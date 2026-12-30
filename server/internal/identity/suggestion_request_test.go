package identity

import (
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// A suggestion borrows a feature ID so it can use the existing work queue.
// Its preview belongs on the project, even when the customer knows the ID.
func TestWorkLeaseSuggestionIsNotARequest(t *testing.T) {
	r, p := newSuggestion(t)
	ctx := t.Context()
	event := readySuggestion(t, r, p)
	var id, client string
	if err := r.owner.QueryRow(ctx, `SELECT feature,client_id FROM portal_suggestion_events WHERE seq=$1`, event).Scan(&id, &client); err != nil {
		t.Fatal(err)
	}
	selection := requestSelection{projectOrder: r.order, openOnly: true, limit: paceRequestLimit}
	for _, on := range []bool{false, true} {
		flags := suggestionFlags()
		flags["portal-request-cancellation"] = flags["portal-requests"]
		if !on {
			delete(flags, "portal-pace-suggestions")
			delete(flags, "portal-work-delivery")
		}
		setEligibilityFlags(t, r.browserFixture, flags)
		if !r.svc.cancellationReady(ctx) || r.svc.suggestionsReady(ctx) != on {
			t.Fatal("wrong switches")
		}
		open, err := r.svc.readRequestRows(ctx, p, "", selection)
		if err != nil || len(open) != 0 {
			t.Errorf("project lists %d open requests with suggestions %t: %v", len(open), on, err)
		}
		rows, err := r.svc.readRequests(ctx, p, "")
		if err != nil || len(rows) != 1 || rows[0].ID != proposalRequestID {
			t.Errorf("customer history with suggestions %t: %v", on, err)
		}
		rows, err = r.svc.readRequests(ctx, p, id)
		if !missingProjectRequest(id, rows, err) {
			t.Errorf("customer receipt exposed a preview with suggestions %t: %v", on, err)
		}
		rows, err = r.svc.readTriage(ctx, r.operator, "", triageCursor{}, triageListQuery{})
		if err != nil || len(rows) != 1 || rows[0].ID != proposalRequestID {
			t.Errorf("operator inbox with suggestions %t: %v", on, err)
		}
		rows, err = r.svc.readTriage(ctx, r.operator, id, triageCursor{}, triageListQuery{})
		if err != nil || len(rows) != 1 || rows[0].ID != id || rows[0].Editable {
			t.Errorf("maintainer needs read access to review stops: %v", err)
		}
		var finished, outstanding int
		if err := r.pool.QueryRow(ctx, paceUsageTotals(on), monthPeriod(time.Now().In(copenhagen)), client, 100+vatPercent).
			Scan(nil, nil, nil, &finished, &outstanding, nil); err != nil || finished != 0 || outstanding != 0 {
			t.Errorf("report counts %d finished and %d open requests: %v", finished, outstanding, err)
		}
		edit := projectRequest{ID: id, Key: secret(), Product: "website", Title: "Lunch menu", Brief: "Show the soup of the day."}
		if err := r.svc.persistRequestRevision(ctx, p, edit, nil); !errors.Is(err, errRequestConflict) {
			t.Errorf("edit by ID: %v", err)
		}
		if _, err := r.svc.readCancellation(ctx, p, id, "en", nil); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("cancellation form by ID: %v", err)
		}
		notice := requestCancellation{Notice: cancellationNotice("en", 0, false)}
		key := hex.EncodeToString(digest(id + "\n0\n" + notice.text()))
		if err := r.svc.cancelRequest(ctx, p, id, "en", key, nil); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("cancellation by ID: %v", err)
		}
		if err := r.svc.closeRequest(ctx, r.operator, id); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("operator close by ID: %v", err)
		}
	}
	// A customer asking for a change creates a real, editable feature request.
	suggestionChoice(t, r, p, event, "change", "Use our lunch menu.")
	rows, err := r.svc.readRequestRows(ctx, p, "", selection)
	if err != nil || len(rows) != 1 || rows[0].ID == id || !rows[0].Editable {
		t.Fatalf("missing customer request: %v", err)
	}
	request := rows[0]
	checkSuggestionIntake(t, r, p, client, id, request.ID)
	request.Key = secret()
	request.Brief = "Show the soup of the day."
	if err := r.svc.persistRequestRevision(ctx, p, request, nil); err != nil {
		t.Fatal(err)
	}
	c, err := r.svc.readCancellation(ctx, p, request.ID, "en", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.svc.cancelRequest(ctx, p, request.ID, "en", c.Key, nil); err != nil {
		t.Fatal(err)
	}
}

func checkSuggestionIntake(t *testing.T, r *reportFixture, p Principal, client, feature, request string) {
	t.Helper()
	ctx := t.Context()
	member := &supportMember{workspace: client, subject: p.subject, incarnation: p.membershipIncarnation}
	authority := &operatorAuthority{principal: r.operator, support: member}
	support, err := (&browser{foundation: r.svc}).supportRequests(ctx, authority, true)
	if err != nil || len(support) != 2 {
		t.Errorf("support sees %d requests: %v", len(support), err)
	}
	report := ReadWeeklyNumbers(ctx, r.owner, time.Now().AddDate(0, 0, 1))
	if !strings.Contains(report.String(), "\npace-requests 1 0\n") {
		t.Error("only the requested change counts towards weekly demand")
	}
	fixtureExec(t, r.pool, queueOperatorMail)
	var system, customer bool
	if err := r.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM portal_operator_mails WHERE kind='request' AND request_id=$1),
 EXISTS(SELECT 1 FROM portal_operator_mails WHERE kind='request' AND request_id=$2)`, feature, request).Scan(&system, &customer); err != nil || system || !customer {
		t.Errorf("only the customer request should notify the operator: %v", err)
	}
}

func TestWorkLeaseDeliverySuggestionKeepsDeliveryReceipt(t *testing.T) {
	r, p := newSuggestion(t)
	event := readySuggestion(t, r, p)
	suggestionChoice(t, r, p, event, "accept", "")
	lease := claimSuggestion(t, r, "publish")
	publishSuggestion(t, r, lease)
	ctx := t.Context()
	rows, err := r.svc.readRequests(ctx, p, lease.Request)
	if err != nil || len(rows) != 1 || rows[0].Editable {
		t.Fatal("delivery link must open a read-only receipt", err)
	}
	deliveries, err := r.svc.deliveryViews(ctx, p, lease.Request, lease.Client, "en", false)
	if err != nil || len(deliveries) != 1 {
		t.Fatal("missing delivery", err)
	}
	if err := r.svc.answerDelivery(ctx, p, lease.Request, deliveries[0].Event, projectFeedback{Answer: "problem", Details: "The menu is missing."}, nil); err != nil {
		t.Fatal(err)
	}
	// A live suggestion has no new worker turn. Reported problems go to
	// the maintainer through the same delivery list as other stopped work.
	attention, err := r.svc.deliveryViews(ctx, r.operator, "", "", "en", true)
	if err != nil || len(attention) != 1 || attention[0].Request != lease.Request || attention[0].State != "reopened" || !attention[0].CanFinish() {
		t.Fatal("missing reopened suggestion in delivery list", err)
	}
	if err := r.svc.decideDelivery(ctx, r.operator, lease.Request, attention[0].Event, "finish", nil); err != nil {
		t.Fatal(err)
	}
	if attention, err := r.svc.deliveryViews(ctx, r.operator, "", "", "en", true); err != nil || len(attention) != 0 {
		t.Fatal("finished item still needs attention", err)
	}
}

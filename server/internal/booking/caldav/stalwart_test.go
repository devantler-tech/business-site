package caldav

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/booking"
)

func TestStalwartAvailabilityRequiresEvidenceOfAccess(t *testing.T) {
	probeStart := time.Date(2026, 3, 29, 21, 15, 0, 0, time.UTC)
	probe := booking.Interval{Start: probeStart, End: probeStart.Add(15 * time.Minute)}
	starts := probeStart.AddDate(0, 0, 2)
	coverage := booking.Interval{Start: starts, End: starts.Add(time.Hour)}
	const knownBusy = `{"utcStart":"2026-03-29T21:15:00Z","utcEnd":"2026-03-29T21:30:00Z","busyStatus":"confirmed","event":null}`
	const outsideWorkingHours = `{"utcStart":"2026-03-29T21:14:59Z","utcEnd":"2026-03-29T21:30:01Z","busyStatus":"unavailable"}`
	const splitWorkingHours = `{"utcStart":"2026-03-29T21:20:00Z","utcEnd":"2026-03-29T21:30:01Z","busyStatus":"unavailable"},` +
		`{"utcStart":"2026-03-29T21:14:59Z","utcEnd":"2026-03-29T21:20:00Z","busyStatus":"confirmed"}`
	const overlap = `{"utcStart":"2026-03-31T21:00:00Z","utcEnd":"2026-03-31T21:30:00Z","busyStatus":"tentative"}`
	for _, trial := range []struct {
		name, proof, periods string
		want                 int
		unavailable          bool
	}{
		{name: "verified empty window", proof: knownBusy},
		{name: "outside working hours proves access", proof: outsideWorkingHours},
		{name: "overlapping event splits the unavailable period by status", proof: splitWorkingHours},
		{name: "gap in working hours proof", proof: strings.Replace(splitWorkingHours, "21:20:00Z", "21:20:01Z", 1), unavailable: true},
		{name: "incomplete working hours proof", proof: strings.Replace(outsideWorkingHours, "21:14:59Z", "21:15:01Z", 1), unavailable: true},
		{name: "busy period clipped to the selected window", proof: knownBusy, periods: overlap, want: 1},
		{name: "revoked share", unavailable: true},
		{name: "wrong evidence", proof: overlap, unavailable: true},
		{name: "unexpected event details", proof: knownBusy, periods: strings.Replace(overlap, `}`, `,"event":{"title":"private"}}`, 1), unavailable: true},
		{name: "invalid interval", proof: knownBusy, periods: strings.Replace(overlap, "21:30:00Z", "21:00:00Z", 1), unavailable: true},
	} {
		t.Run(trial.name, func(t *testing.T) {
			fixture := newCalendarTransportFixture(t, selectedCalendarHost, http.MethodPost, "/jmap")
			fixture.handler = func(w http.ResponseWriter, r *http.Request) {
				assertStalwartAvailabilityRequest(t, r, probe, coverage)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"methodResponses":[["Principal/getAvailability",{"list":[`+trial.proof+`]},"access-proof"],["Principal/getAvailability",{"list":[`+trial.periods+`]},"booking-window"]],"sessionState":"fictional"}`)
			}
			client, err := NewStalwart(StalwartConfig{
				Origin: "https://" + selectedCalendarHost, OwnedCalendar: "/calendars/owned/",
				AccountID: "portal-id", PrincipalID: "operator-id", AccessProof: probe,
			}, func(context.Context) (string, string, error) { return "fictional-user", "fictional-password", nil })
			if err != nil {
				t.Fatal("the selected provider was not configured", err)
			}
			client = withSourceNetwork(client, fixture.network)
			client.now = func() time.Time { return starts.Add(-time.Hour) }
			snapshot, err := client.Busy(t.Context(), coverage)
			if trial.unavailable {
				if !errors.Is(err, booking.ErrUnavailable) || snapshot.Complete || len(snapshot.Busy) != 0 {
					t.Fatal("unverified availability was returned as bookable")
				}
				return
			}
			if err != nil || !snapshot.Complete || snapshot.Coverage != coverage || len(snapshot.Busy) != trial.want {
				t.Fatalf("the proven window was not returned: periods=%d, error=%v", len(snapshot.Busy), err)
			}
			if trial.want == 1 && (!snapshot.Busy[0].Start.Equal(starts) || !snapshot.Busy[0].End.Equal(starts.Add(15*time.Minute))) {
				t.Fatal("the busy interval was not clipped to the requested window")
			}
		})
	}
}

func assertStalwartAvailabilityRequest(t *testing.T, r *http.Request, probe, coverage booking.Interval) {
	t.Helper()
	var request struct {
		Using       []string            `json:"using"`
		MethodCalls [][]json.RawMessage `json:"methodCalls"`
	}
	if r.Header.Get("Content-Type") != "application/json" || json.NewDecoder(r.Body).Decode(&request) != nil || len(request.MethodCalls) != 2 || len(request.Using) != 3 {
		t.Error("the provider was not asked for both availability windows")
		return
	}
	for i, call := range request.MethodCalls {
		if len(call) != 3 || string(call[0]) != `"Principal/getAvailability"` {
			t.Error("an unexpected JMAP method was sent")
			continue
		}
		var args map[string]any
		if json.Unmarshal(call[1], &args) != nil || args["accountId"] != "portal-id" || args["id"] != "operator-id" || args["showDetails"] != false || len(args) != 5 {
			t.Error("the request did not limit the provider to the selected principal and interval data")
		}
		window := []booking.Interval{{Start: probe.Start.Add(-time.Second), End: probe.End.Add(time.Second)}, coverage}[i]
		if args["utcStart"] != window.Start.Format(time.RFC3339) || args["utcEnd"] != window.End.Format(time.RFC3339) {
			t.Error("an unexpected range was sent to the provider")
		}
	}
}

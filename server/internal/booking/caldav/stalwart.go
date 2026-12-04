package caldav

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"time"

	"github.com/devantler-tech/business-site/server/internal/booking"
)

// StalwartConfig selects one operator principal and the service account's own
// calendar. AccessProof is a known busy interval in the selected shared calendar.
type StalwartConfig struct {
	Origin, OwnedCalendar  string
	AccountID, PrincipalID string
	AccessProof            booking.Interval
}

var jmapID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,255}$`)

const (
	stalwartMethod = "Principal/getAvailability"
	accessCall     = "access-proof"
	windowCall     = "booking-window"
	maxJMAPBody    = 1 << 20
)

type stalwartAvailability struct {
	account, principal string
	proof              booking.Interval
}

// NewStalwart binds a delegated account to the public provider's confined HTTPS
// transport. It performs no network or credential reads at construction time.
func NewStalwart(config StalwartConfig, credentials func(context.Context) (string, string, error)) (*Client, error) {
	duration := config.AccessProof.End.Sub(config.AccessProof.Start)
	if !jmapID.MatchString(config.AccountID) || !jmapID.MatchString(config.PrincipalID) || config.AccountID == config.PrincipalID ||
		config.AccessProof.Start.IsZero() || duration < time.Minute || duration > 30*time.Minute ||
		config.AccessProof.Start.Nanosecond() != 0 || config.AccessProof.End.Nanosecond() != 0 {
		return nil, booking.ErrUnavailable
	}
	client, err := New(Config{Origin: config.Origin, OwnedCalendar: config.OwnedCalendar, Calendars: []string{config.OwnedCalendar}}, credentials)
	if err != nil {
		return nil, err
	}
	client.stalwart = &stalwartAvailability{account: config.AccountID, principal: config.PrincipalID, proof: config.AccessProof}
	dialer := net.Dialer{Timeout: 5 * time.Second}
	return withSourceNetwork(client, sourceNetwork{
		resolve: func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		},
		dial: dialer.DialContext,
	}), nil
}

func (c *Client) stalwartBusy(ctx context.Context, client *http.Client, coverage booking.Interval, observed time.Time) ([]booking.Interval, error) {
	selection := c.stalwart
	// An access marker belongs in the past, outside the times offered to clients.
	if !selection.proof.End.Before(observed) {
		return nil, booking.ErrUnavailable
	}
	proofWindow := booking.Interval{Start: selection.proof.Start.Add(-time.Second), End: selection.proof.End.Add(time.Second)}
	data, err := json.Marshal(struct {
		Using       []string `json:"using"`
		MethodCalls [][3]any `json:"methodCalls"`
	}{
		Using:       []string{"urn:ietf:params:jmap:core", "urn:ietf:params:jmap:principals", "urn:ietf:params:jmap:principals:availability"},
		MethodCalls: [][3]any{selection.call(accessCall, proofWindow), selection.call(windowCall, coverage)},
	})
	if err != nil {
		return nil, booking.ErrUnavailable
	}
	request, err := c.sourceRequest(ctx, http.MethodPost, "/jmap", bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return nil, booking.ErrUnavailable
	}
	defer func() { _ = response.Body.Close() }()
	media, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || response.StatusCode != http.StatusOK {
		return nil, booking.ErrUnavailable
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxJMAPBody+1))
	if err != nil || len(body) > maxJMAPBody {
		return nil, booking.ErrUnavailable
	}
	results, err := readStalwartAvailability(body, proofWindow, coverage)
	if err != nil {
		return nil, err
	}
	proof := results[accessCall]
	if len(proof) != 1 || !proof[0].Start.Equal(selection.proof.Start) || !proof[0].End.Equal(selection.proof.End) {
		return nil, booking.ErrUnavailable
	}
	return results[windowCall], nil
}

func (s stalwartAvailability) call(id string, period booking.Interval) [3]any {
	start := period.Start.UTC().Truncate(time.Second)
	end := period.End.UTC().Truncate(time.Second)
	if end.Before(period.End) {
		end = end.Add(time.Second)
	}
	args := struct {
		Account     string `json:"accountId"`
		Principal   string `json:"id"`
		Start       string `json:"utcStart"`
		End         string `json:"utcEnd"`
		ShowDetails bool   `json:"showDetails"`
	}{Account: s.account, Principal: s.principal, Start: start.Format(time.RFC3339), End: end.Format(time.RFC3339)}
	return [3]any{stalwartMethod, args, id}
}

func readStalwartAvailability(body []byte, proof, coverage booking.Interval) (map[string][]booking.Interval, error) {
	var response struct {
		Calls [][]json.RawMessage `json:"methodResponses"`
	}
	if json.Unmarshal(body, &response) != nil || len(response.Calls) != 2 {
		return nil, booking.ErrUnavailable
	}
	windows := map[string]booking.Interval{accessCall: proof, windowCall: coverage}
	results := make(map[string][]booking.Interval, len(windows))
	for _, call := range response.Calls {
		var method, id string
		if len(call) != 3 || json.Unmarshal(call[0], &method) != nil || method != stalwartMethod || json.Unmarshal(call[2], &id) != nil {
			return nil, booking.ErrUnavailable
		}
		window, known := windows[id]
		if !known {
			return nil, booking.ErrUnavailable
		}
		periods, err := readStalwartPeriods(call[1], window)
		if err != nil {
			return nil, err
		}
		results[id] = periods
		delete(windows, id)
	}
	return results, nil
}

func readStalwartPeriods(data json.RawMessage, coverage booking.Interval) ([]booking.Interval, error) {
	var result struct {
		List []struct {
			Start   string          `json:"utcStart"`
			End     string          `json:"utcEnd"`
			Status  string          `json:"busyStatus"`
			Event   json.RawMessage `json:"event"`
			Account json.RawMessage `json:"accountId"`
		} `json:"list"`
	}
	if json.Unmarshal(data, &result) != nil || result.List == nil || len(result.List) > booking.MaxIntervals {
		return nil, booking.ErrUnavailable
	}
	periods := make([]booking.Interval, 0, len(result.List))
	for _, busy := range result.List {
		if !optionalNull(busy.Event) || !optionalNull(busy.Account) {
			return nil, booking.ErrUnavailable
		}
		switch busy.Status {
		case "", "confirmed", "tentative", "unavailable":
		default:
			return nil, booking.ErrUnavailable
		}
		start, startErr := time.Parse(time.RFC3339, busy.Start)
		end, endErr := time.Parse(time.RFC3339, busy.End)
		if startErr != nil || endErr != nil || start.UTC().Format(time.RFC3339) != busy.Start || end.UTC().Format(time.RFC3339) != busy.End || !start.Before(end) {
			return nil, booking.ErrUnavailable
		}
		if start.Before(coverage.Start) {
			start = coverage.Start
		}
		if end.After(coverage.End) {
			end = coverage.End
		}
		if start.Before(end) {
			periods = append(periods, booking.Interval{Start: start, End: end})
		}
	}
	return periods, nil
}

func optionalNull(value json.RawMessage) bool {
	return len(value) == 0 || bytes.Equal(value, []byte("null"))
}

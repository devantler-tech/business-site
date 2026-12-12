package google

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/booking"
)

const fakeCalendar = "fictional@example.invalid"

func testCredentials(t *testing.T) json.RawMessage {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(map[string]string{
		"type": "service_account", "client_email": "portal-calendar@fixture.iam.gserviceaccount.com", "private_key_id": "test-key",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"token_uri":   "https://oauth2.googleapis.com/token",
	})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

type responder func(*http.Request) (*http.Response, error)

func (r responder) RoundTrip(req *http.Request) (*http.Response, error) { return r(req) }

func jsonResponse(status int, content string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(content))}
}

func TestGoogleAvailabilityOnlyUsesSelectedCalendar(t *testing.T) {
	window := booking.Interval{Start: time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC), End: time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)}
	const envelope = `{"kind":"calendar#freeBusy","timeMin":"2026-12-12T09:00:00Z","timeMax":"2026-12-12T12:00:00Z","calendars":`
	credential := testCredentials(t)
	for _, trial := range []struct {
		name, response string
		status, busy   int
	}{
		{"busy", envelope + `{"fictional@example.invalid":{"busy":[{"start":"2026-12-12T10:00:00Z","end":"2026-12-12T11:00:00Z"}]}}}`, http.StatusOK, 1},
		{"free", envelope + `{"fictional@example.invalid":{"busy":[]}}}`, http.StatusOK, 0},
		{"access revoked", envelope + `{"fictional@example.invalid":{"errors":[{"reason":"notFound"}],"busy":[]}}}`, http.StatusOK, -1},
		{"missing selection", envelope + `{}}`, http.StatusOK, -1},
		{"incomplete data", envelope + `{"fictional@example.invalid":{}}}`, http.StatusOK, -1},
		{"incomplete coverage", strings.Replace(envelope, "T12:00", "T11:00", 1) + `{"fictional@example.invalid":{"busy":[]}}}`, http.StatusOK, -1},
		{"malformed interval", envelope + `{"fictional@example.invalid":{"busy":[{"start":"2026-12-12T11:00:00Z","end":"2026-12-12T10:00:00Z"}]}}}`, http.StatusOK, -1},
		{"unexpected calendar", envelope + `{"fictional@example.invalid":{"busy":[]},"another@example.invalid":{"busy":[]}}}`, http.StatusOK, -1},
		{"rate limit", `{"error":"private vendor details"}`, http.StatusTooManyRequests, -1},
	} {
		t.Run(trial.name, func(t *testing.T) {
			client, err := newBusy(fakeCalendar, credential)
			if err != nil {
				t.Fatal(err)
			}
			var calls int
			client.http.Transport = responder(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.Method != http.MethodPost {
					t.Fatal("only POST is needed")
				}
				if calls == 1 {
					assertAssertionDestination(t, req)
					return jsonResponse(http.StatusOK, `{"access_token":"fixture-token","token_type":"Bearer","expires_in":3600}`), nil
				}
				if calls != 2 || req.URL.String() != "https://www.googleapis.com/calendar/v3/freeBusy" ||
					req.Header.Get("Authorization") != "Bearer fixture-token" {
					t.Fatal("calendar token left the selected endpoint")
				}
				var request struct {
					TimeMin              time.Time
					TimeMax              time.Time
					CalendarExpansionMax int
					GroupExpansionMax    int
					Items                []struct{ ID string }
				}
				if json.NewDecoder(req.Body).Decode(&request) != nil || len(request.Items) != 1 || request.Items[0].ID != fakeCalendar ||
					request.CalendarExpansionMax != 1 || request.GroupExpansionMax != 1 ||
					!request.TimeMin.Equal(window.Start) || !request.TimeMax.Equal(window.End) {
					t.Fatal("query did not bind the exact calendar and time range")
				}
				return jsonResponse(trial.status, trial.response), nil
			})
			result, err := client.Busy(t.Context(), window)
			if trial.busy < 0 {
				if !errors.Is(err, booking.ErrUnavailable) || result.Complete {
					t.Fatal("an unavailable source must close booking")
				}
			} else if err != nil || !result.Complete || result.Coverage != window || len(result.Busy) != trial.busy {
				t.Fatal("valid Google availability was refused")
			}
			if calls != 2 {
				t.Fatal("availability must come from an authenticated Google result")
			}
		})
	}
}

func assertAssertionDestination(t *testing.T, req *http.Request) {
	t.Helper()
	if req.URL.String() != "https://oauth2.googleapis.com/token" || req.Header.Get("Authorization") != "" || req.ParseForm() != nil {
		t.Fatal("unexpected service-account token exchange")
	}
	parts := strings.Split(req.PostForm.Get("assertion"), ".")
	if len(parts) != 3 {
		t.Fatal("no signed service-account assertion")
	}
	claims, err := base64.RawURLEncoding.DecodeString(parts[1])
	var data struct {
		Aud, Scope, Sub string
	}
	if err != nil || json.Unmarshal(claims, &data) != nil || data.Sub != "" || data.Aud != req.URL.String() ||
		data.Scope != "https://www.googleapis.com/auth/calendar.events.freebusy" {
		t.Fatal("token exchange grants access beyond availability")
	}
}

func TestGoogleCalendarAcceptsOlderKeyMetadataWithThePinnedEndpoint(t *testing.T) {
	valid := testCredentials(t)
	older := json.RawMessage(strings.Replace(string(valid), "https://oauth2.googleapis.com/token", "https://accounts.google.com/o/oauth2/token", 1))
	client, err := newBusy(fakeCalendar, older)
	if err != nil {
		t.Fatal("an older Google service-account key was refused")
	}
	if client.auth.TokenURL != "https://oauth2.googleapis.com/token" {
		t.Fatal("key metadata changed the pinned token destination")
	}
}

func TestGoogleCalendarRefusesCredentialAndDestinationChanges(t *testing.T) {
	valid := testCredentials(t)
	for _, supplied := range []json.RawMessage{
		[]byte(strings.Replace(string(valid), "service_account", "authorized_user", 1)),
		[]byte(strings.Replace(string(valid), "https://oauth2.googleapis.com/token", "https://outside.example.invalid/token", 1)),
		[]byte(strings.Replace(string(valid), "BEGIN PRIVATE KEY", "BEGIN DATA", 1)),
	} {
		if _, err := NewBusy(fakeCalendar, supplied); !errors.Is(err, booking.ErrUnavailable) {
			t.Fatal("invalid credentials were admitted")
		}
	}
	if _, err := NewBusy("primary", valid); !errors.Is(err, booking.ErrUnavailable) {
		t.Fatal("primary calendar alias must be replaced with an explicit calendar ID")
	}
	client, err := newBusy(fakeCalendar, valid)
	if err != nil {
		t.Fatal(err)
	}
	target, err := http.NewRequestWithContext(context.Background(), http.MethodPost, "https://outside.example.invalid", nil)
	if err != nil || !errors.Is(client.http.CheckRedirect(target, nil), http.ErrUseLastResponse) {
		t.Fatal("token or calendar request could follow a redirect")
	}
}

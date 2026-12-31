package identity

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/alexedwards/scs/v2"
)

type contactResponse struct {
	status int
	body   string
}

func startContactRead(t *testing.T, b *browserFixture, release func()) <-chan contactResponse {
	t.Helper()
	result, _ := startBrowserRequest(t, b, http.MethodGet, "/portal/contact", nil, "", release)
	return result
}

// startBrowserRequest owns the HTTP worker until its selected wait releases.
func startBrowserRequest(t *testing.T, b *browserFixture, method, path string, form url.Values, origin string, release func()) (<-chan contactResponse, <-chan struct{}) {
	t.Helper()
	result := make(chan contactResponse, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		status, body, _ := b.request(method, path, form, origin)
		result <- contactResponse{status, body}
	}()
	t.Cleanup(func() {
		release()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Errorf("%s %s did not finish before fixture cleanup", method, path)
		}
	})
	return result, done
}

// TestContactResponseRequiresOriginalDurableSession changes the real session
// store after either the contact row or the final session snapshot is read.
// The request's SCS cache and a superseded snapshot are not authority.
func TestContactResponseRequiresOriginalDurableSession(t *testing.T) {
	for _, checkpoint := range []string{"contact", "durable"} {
		for _, change := range []string{"unchanged", "deleted", "expired", "replacement identity", "extended deadline", "corrupt data", "wrong expiry type", "retired session"} {
			t.Run(checkpoint+"/"+change, func(t *testing.T) {
				b := newBrowserFixture(t)
				b.finish(b.startInvited("client-a", "client-a", "client"))
				status, _, _ := b.request("POST", "/portal/contact", contactForm(b.csrf("/portal/contact"), "0", "Private Fictional Contact", "a@example.invalid", ""), b.site.URL)
				if status != http.StatusSeeOther {
					t.Fatal("fixture contact was not saved")
				}
				query := "coalesce(c.name"
				if checkpoint == "durable" {
					query = "SELECT data FROM portal_sessions"
				}
				pause := installCompletedRead(t, b, query)
				if checkpoint == "durable" {
					pause.blockAt = 2
				}
				b.mu.Lock()
				b.handler = browserHandler(t, b.svc, b.site.URL+"/portal/callback")
				b.mu.Unlock()
				release := onceRelease(pause.release)
				result := startContactRead(t, b, release)
				select {
				case <-pause.blocked:
				case <-time.After(5 * time.Second):
					t.Fatal("actual contact read did not reach checkpoint")
				}
				query = ""
				switch change {
				case "deleted":
					query = "DELETE FROM portal_sessions"
				case "expired":
					query = "UPDATE portal_sessions SET expiry=now()-interval '1 minute'"
				case "corrupt data":
					query = "UPDATE portal_sessions SET data=decode('00','hex')"
				}
				if query != "" {
					if _, err := b.pool.Exec(t.Context(), query); err != nil {
						t.Fatal("session control failed", err)
					}
				}
				if change == "replacement identity" || change == "extended deadline" || change == "wrong expiry type" || change == "retired session" {
					var data []byte
					if err := b.pool.QueryRow(t.Context(), `SELECT data FROM portal_sessions`).Scan(&data); err != nil {
						t.Fatal("session fixture read failed", err)
					}
					codec := scs.New().Codec
					deadline, values, err := codec.Decode(data)
					if err != nil {
						t.Fatal("maintained session decode failed", err)
					}
					switch change {
					case "replacement identity":
						// A valid replacement identity must not authorize the old buffer.
						_ = enroll(t, b.svc, b.f, "client-b", "client-b", "client")
						values["subject"] = "client-b"
					case "extended deadline":
						deadline = deadline.Add(time.Minute)
					case "retired session":
						values[previewSessionKey] = ""
					case "wrong expiry type":
						values["expires"] = "not an expiry"
					}
					data, err = codec.Encode(deadline, values)
					if err != nil {
						t.Fatal("maintained session encode failed", err)
					}
					if _, err = b.pool.Exec(t.Context(), `UPDATE portal_sessions SET data=$1`, data); err != nil {
						t.Fatal("session replacement failed", err)
					}
				}
				release()
				select {
				case got := <-result:
					if change == "unchanged" {
						if got.status != 200 || !strings.Contains(got.body, "Private Fictional Contact") {
							t.Fatal("unchanged session did not retain contact access")
						}
					} else if got.status != 503 || strings.Contains(got.body, "Private Fictional Contact") || strings.Contains(got.body, "a@example.invalid") {
						t.Errorf("%s session released stale contact data: status=%d", change, got.status)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("bounded contact response missing")
				}
				if change == "deleted" {
					var count int
					if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_sessions`).Scan(&count); err != nil || count != 0 {
						t.Fatal("read resurrected a deleted session", err)
					}
				}
			})
		}
	}
}

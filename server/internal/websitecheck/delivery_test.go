package websitecheck

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestDeliveryChecksTheSameCompleteLivePage(t *testing.T) {
	const page = "<p>Fictional menu</p>"
	for _, tc := range []struct {
		name, address, body, expected, kind string
		status                              int
		want                                bool
	}{
		{"same", site, page, page, "text/html; charset=utf-8", 200, true},
		{"downgrade", "http://example.invalid", page, page, "text/html", 200, false},
		{"redirect", site, page, page, "text/html", 302, false},
		{"partial", site, page, page, "text/html", 206, false},
		{"missing", site, page, page, "text/html", 404, false},
		{"wrong content type", site, page, page, "text/plain", 200, false},
		{"old content", site, page, "something else", "text/html", 200, false},
		{"offline", site, page, page, "text/html", 0, false},
		{"empty page", site, "", "", "text/html", 200, false},
		{"too large", site, strings.Repeat("x", pageLimit+1), strings.Repeat("x", pageLimit+1), "text/html", 200, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rt := responseFunc(func(r *http.Request) (*http.Response, error) {
				if deadline, ok := r.Context().Deadline(); !ok || time.Until(deadline) > 5*time.Second ||
					r.URL.String() != site || r.Method != http.MethodGet || r.Header.Get("Cache-Control") != "no-cache" {
					t.Error("expected a bounded GET of the signed HTTPS address")
				}
				if tc.status == 0 {
					return nil, errors.New("unavailable")
				}
				return &http.Response{StatusCode: tc.status,
					Header: http.Header{"Content-Type": {tc.kind}},
					Body:   io.NopCloser(strings.NewReader(tc.body))}, nil
			})
			hash := sha256.Sum256([]byte(tc.expected))
			if got := matches(t.Context(), rt, tc.address, hex.EncodeToString(hash[:])); got != tc.want {
				t.Errorf("got %t, want %t", got, tc.want)
			}
		})
	}
}

package websitecheck

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"mime"
	"net/http"
	"time"
)

// Matches compares a fresh GET of the exact signed address with the page
// the acceptance check saw. Redirects and partial responses are inconclusive.
func Matches(ctx context.Context, address, expected string) bool {
	return matches(ctx, publicTransport(), address, expected)
}

const pageLimit = 2 << 20

func matches(ctx context.Context, rt http.RoundTripper, address, expected string) bool {
	if !ValidAddress(address) || ctx.Err() != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return false
	}
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("Accept-Encoding", "identity")
	response, err := rt.RoundTrip(req)
	if err != nil {
		return false
	}
	kind, _, parseErr := mime.ParseMediaType(response.Header.Get("Content-Type"))
	hash := sha256.New()
	n, readErr := io.Copy(hash, io.LimitReader(response.Body, pageLimit+1))
	closeErr := response.Body.Close()
	return ctx.Err() == nil && readErr == nil && closeErr == nil &&
		response.StatusCode == http.StatusOK && parseErr == nil && kind == "text/html" &&
		response.Header.Get("Content-Encoding") == "" && n > 0 && n <= pageLimit &&
		hex.EncodeToString(hash.Sum(nil)) == expected
}

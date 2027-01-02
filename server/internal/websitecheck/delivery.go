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

// Page returns the complete page behind the address and its digest, read in the
// way that Matches reads it. Without a usable page there is no digest.
func Page(ctx context.Context, address string) (body []byte, sum string) {
	return page(ctx, publicTransport(), address)
}

const pageLimit = 2 << 20

func matches(ctx context.Context, rt http.RoundTripper, address, expected string) bool {
	_, sum := page(ctx, rt, address)
	return sum != "" && sum == expected
}

func page(ctx context.Context, rt http.RoundTripper, address string) (body []byte, sum string) {
	if !ValidAddress(address) || ctx.Err() != nil {
		return nil, ""
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, ""
	}
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("Accept-Encoding", "identity")
	response, err := rt.RoundTrip(req)
	if err != nil {
		return nil, ""
	}
	kind, _, parseErr := mime.ParseMediaType(response.Header.Get("Content-Type"))
	body, readErr := io.ReadAll(io.LimitReader(response.Body, pageLimit+1))
	closeErr := response.Body.Close()
	if ctx.Err() != nil || readErr != nil || closeErr != nil ||
		response.StatusCode != http.StatusOK || parseErr != nil || kind != "text/html" ||
		response.Header.Get("Content-Encoding") != "" || len(body) == 0 || len(body) > pageLimit {
		return nil, ""
	}
	hash := sha256.Sum256(body)
	return body, hex.EncodeToString(hash[:])
}

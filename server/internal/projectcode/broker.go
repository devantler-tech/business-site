package projectcode

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"time"
)

// maxBrokerAnswer bounds the broker's answer: one token in a small document.
const maxBrokerAnswer = 16 << 10

// Broker returns a source of GitHub tokens that asks our token broker for a new one each
// time. proof is the portal's own short-lived identity. What the token may read is the
// broker's reviewed policy with this name, never the portal's choice.
func Broker(base, policy string, proof func() (string, error), client *http.Client) (func(context.Context) (string, error), error) {
	origin, err := safeOrigin(base)
	if err != nil || policy == "" || proof == nil {
		return nil, ErrUnavailable
	}
	if client == nil {
		client = http.DefaultClient
	}
	bounded := *client
	bounded.Timeout = 30 * time.Second
	bounded.CheckRedirect = func(*http.Request, []*http.Request) error { return ErrUnavailable }
	address := origin + "/sts/exchange?" + url.Values{"scope": {"devantler-tech"}, "identity": {policy}}.Encode()
	return func(ctx context.Context) (string, error) {
		identity, err := proof()
		if err != nil || !credential(identity) {
			return "", ErrUnavailable
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
		if err != nil {
			return "", ErrUnavailable
		}
		req.Header.Set("Authorization", "Bearer "+identity)
		res, err := bounded.Do(req)
		if err != nil {
			return "", ErrUnavailable
		}
		defer func() { _ = res.Body.Close() }() // The bounded body is already read or refused.
		if res.StatusCode != http.StatusOK {
			return "", ErrUnavailable
		}
		body, err := io.ReadAll(io.LimitReader(res.Body, maxBrokerAnswer+1))
		var answer struct {
			Token string `json:"token"`
		}
		if err != nil || len(body) > maxBrokerAnswer || json.Unmarshal(body, &answer) != nil || !credential(answer.Token) {
			return "", ErrUnavailable
		}
		return answer.Token, nil
	}, nil
}

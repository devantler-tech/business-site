package projectcode

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBrokerExchangesTheIdentityForEachToken(t *testing.T) {
	proofs := []string{"first-proof", "second-proof"}
	broker := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/sts/exchange" || r.URL.RawQuery != "identity=portal-project-code&scope=devantler-tech" {
			t.Errorf("asked for %s?%s", r.URL.Path, r.URL.RawQuery)
		}
		_, _ = io.WriteString(w, `{"token":"token-for-`+strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")+`"}`)
	}))
	t.Cleanup(broker.Close)
	next := 0
	token, err := Broker(broker.URL, "portal-project-code", func() (string, error) { next++; return proofs[next-1], nil }, broker.Client())
	if err != nil {
		t.Fatal(err)
	}
	for _, proof := range proofs {
		if got, err := token(t.Context()); err != nil || got != "token-for-"+proof {
			t.Errorf("the exchange of %s gave %q, %v", proof, got, err)
		}
	}
}

func TestBrokerRefusesWhatIsNotAToken(t *testing.T) {
	proof := func() (string, error) { return "proof", nil }
	for name, answer := range map[string]http.HandlerFunc{
		"a refusal":        func(w http.ResponseWriter, _ *http.Request) { http.Error(w, `{"token":"x"}`, http.StatusForbidden) },
		"another document": func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `<html>`) },
		"no token":         func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{}`) },
		"two header lines": func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"token":"a\r\nb"}`) },
		"too much": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"token":"a"}`+strings.Repeat(" ", maxBrokerAnswer))
		},
		"a redirect": func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/elsewhere", http.StatusFound) },
	} {
		broker := httptest.NewTLSServer(answer)
		token, err := Broker(broker.URL, "portal-project-code", proof, broker.Client())
		if err != nil {
			t.Fatal(err)
		}
		if got, err := token(t.Context()); got != "" || !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s gave %q, %v", name, got, err)
		}
		broker.Close()
	}
	for _, trial := range []struct {
		base, policy string
		proof        func() (string, error)
	}{{"http://broker.example.com", "p", proof}, {"https://broker.example.com", "", proof}, {"https://broker.example.com", "p", nil}} {
		if _, err := Broker(trial.base, trial.policy, trial.proof, nil); !errors.Is(err, ErrUnavailable) {
			t.Errorf("%q with policy %q was accepted", trial.base, trial.policy)
		}
	}
	token, err := Broker("https://broker.example.com", "p", func() (string, error) { return "", nil }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := token(t.Context()); !errors.Is(err, ErrUnavailable) {
		t.Error("the broker was asked without an identity")
	}
}

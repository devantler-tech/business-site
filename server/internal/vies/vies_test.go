package vies

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCheckSeparatesAnswersFromSilence(t *testing.T) {
	for name, trial := range map[string]struct {
		status int
		body   string
		want   Result
		fails  bool
	}{
		"valid":             {200, `{"countryCode":"DE","vatNumber":"100","valid":true,"requestIdentifier":"WAPI1","name":" Example GmbH "}`, Result{Valid: true, Name: "Example GmbH", Reference: "WAPI1"}, false},
		"valid, no name":    {200, `{"countryCode":"DE","vatNumber":"100","valid":true,"name":"---"}`, Result{Valid: true}, false},
		"not valid":         {200, `{"countryCode":"DE","vatNumber":"100","valid":false}`, Result{}, false},
		"impossible":        {200, `{"actionSucceed":false,"errorWrappers":[{"error":"INVALID_INPUT"}]}`, Result{}, false},
		"country is silent": {200, `{"actionSucceed":false,"errorWrappers":[{"error":"MS_UNAVAILABLE"}]}`, Result{}, true},
		"our own number":    {200, `{"actionSucceed":false,"errorWrappers":[{"error":"INVALID_REQUESTER_INFO"}]}`, Result{}, true},
		"another number":    {200, `{"countryCode":"DE","vatNumber":"101","valid":true}`, Result{}, true},
		"no answer inside":  {200, `{"countryCode":"DE","vatNumber":"100"}`, Result{}, true},
		"server error":      {500, `{"countryCode":"DE","vatNumber":"100","valid":true}`, Result{}, true},
		"failed, no reason": {200, `{"actionSucceed":false,"countryCode":"DE","vatNumber":"100","valid":false}`, Result{}, true},
		"error, no answer":  {503, `{"actionSucceed":false,"errorWrappers":[{"error":"INVALID_INPUT"}]}`, Result{}, true},
		"not JSON":          {200, `<html>`, Result{}, true},
		"redirect":          {302, ``, Result{}, true},
		"redirect, answer":  {302, `{"actionSucceed":false,"errorWrappers":[{"error":"INVALID_INPUT"}]}`, Result{}, true},
		"refused request":   {400, `{"actionSucceed":false,"errorWrappers":[{"error":"INVALID_INPUT"}]}`, Result{}, false},
	} {
		t.Run(name, func(t *testing.T) {
			var asked map[string]string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/check-vat-number" || json.NewDecoder(r.Body).Decode(&asked) != nil {
					t.Error("unexpected request")
				}
				w.WriteHeader(trial.status)
				_, _ = w.Write([]byte(trial.body))
			}))
			defer server.Close()
			client, err := New(server.URL, "DK46830385", nil)
			if err != nil {
				t.Fatal(err)
			}
			got, err := client.Check(t.Context(), "DE100")
			if got != trial.want || errors.Is(err, ErrUnavailable) != trial.fails {
				t.Fatalf("got %+v, %v", got, err)
			}
			if asked["countryCode"] != "DE" || asked["vatNumber"] != "100" || asked["requesterMemberStateCode"] != "DK" || asked["requesterNumber"] != "46830385" {
				t.Fatalf("asked %v", asked)
			}
		})
	}
}

func TestMalformedNumbersAreNeverSent(t *testing.T) {
	client, err := New("http://127.0.0.1:1", "DK46830385", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, vat := range []string{"", "DE", "de100", "DE1 00", "DE1234567890123"} {
		if got, err := client.Check(t.Context(), vat); err != nil || got.Valid {
			t.Fatalf("%q gave %+v, %v", vat, got, err)
		}
	}
	if _, err := New("ftp://example.invalid", "DK46830385", nil); err == nil {
		t.Fatal("an unusable address was accepted")
	}
	if _, err := New(DefaultBaseURL, "", nil); err == nil {
		t.Fatal("a missing requester was accepted")
	}
}

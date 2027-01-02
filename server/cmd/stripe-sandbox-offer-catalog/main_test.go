package main

// cspell:words livemode

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testKey = "rk_test_cli_fixture"

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func writeKey(t *testing.T, data string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test-key")
	if err := os.WriteFile(path, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestInvalidInputsStopBeforeStripe(t *testing.T) {
	keyFile := writeKey(t, testKey, 0o600)
	exposed := writeKey(t, testKey, 0o644)
	live := writeKey(t, "rk_live_cli_fixture", 0o600)
	full := writeKey(t, "sk_test_cli_fixture", 0o600)
	multiline := writeKey(t, testKey+"\n\n", 0o600)
	escape := filepath.Join(t.TempDir(), "escaping-link")
	if err := os.Symlink(keyFile, escape); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name string
		args []string
	}{
		{"missing key option", []string{"--apply"}},
		{"missing key path", []string{"--test-key-file", "--apply"}},
		{"unknown flag", []string{"--test-key-file", keyFile, "--" + testKey}},
		{"positional value", []string{"--test-key-file", keyFile, testKey}},
		{"duplicate key option", []string{"--test-key-file", keyFile, "--test-key-file=" + keyFile}},
		{"duplicate apply option", []string{"--test-key-file", keyFile, "--apply", "--apply"}},
		{"apply with a value", []string{"--test-key-file", keyFile, "--apply=true"}},
		{"missing file", []string{"--test-key-file", keyFile + ".missing"}},
		{"directory", []string{"--test-key-file", filepath.Dir(keyFile)}},
		{"escaping link", []string{"--test-key-file", escape}},
		{"world-readable file", []string{"--test-key-file", exposed}},
		{"live key", []string{"--test-key-file", live}},
		{"unrestricted test key", []string{"--test-key-file", full}},
		{"multiline key", []string{"--test-key-file", multiline}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var output bytes.Buffer
			transport := transportFunc(func(*http.Request) (*http.Response, error) {
				t.Fatal("invalid inputs made a Stripe request")
				return nil, nil
			})
			err := run(t.Context(), tt.args, &output, transport)
			if err == nil || output.Len() != 0 {
				t.Fatal("expected refusal with no JSON output")
			}
			if strings.Contains(err.Error(), "_cli_fixture") || strings.Contains(err.Error(), keyFile) {
				t.Fatal("diagnostic exposed an input value")
			}
		})
	}
}

func TestPlanAndApplyOutput(t *testing.T) {
	keyFile := writeKey(t, testKey+"\r\n", 0o600)
	keyLink := filepath.Join(filepath.Dir(keyFile), "key-link")
	if err := os.Symlink(filepath.Base(keyFile), keyLink); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name       string
		args       []string
		wantAction string
		wantPosts  int
	}{
		{"plan", []string{"--test-key-file", keyLink}, "create", 0},
		{"apply", []string{"--apply", "--test-key-file=" + keyLink}, "created", 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var reads, writes int
			products := make(map[string][]byte)
			transport := transportFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Scheme != "https" || req.URL.Host != "api.stripe.com" || req.Header.Get("Authorization") != "Bearer "+testKey {
					t.Fatal("request did not use the restricted key and official Stripe endpoint")
				}
				if req.Method == http.MethodGet {
					reads++
					id, ok := strings.CutPrefix(req.URL.Path, "/v1/products/")
					if !ok || id == "" {
						t.Fatal("expected a product read")
					}
					if body, found := products[id]; found {
						return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body))}, nil
					}
					return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"resource_missing"}}`))}, nil
				}
				if req.Method != http.MethodPost || req.URL.Path != "/v1/products" {
					t.Fatal("unexpected Stripe request")
				}
				writes++
				if err := req.ParseForm(); err != nil {
					t.Fatal(err)
				}
				id := req.Form.Get("id")
				body, err := json.Marshal(map[string]any{
					"id": id, "object": "product", "name": req.Form.Get("name"), "active": true, "livemode": false,
					"metadata": map[string]string{"portal_sandbox_offer": req.Form.Get("metadata[portal_sandbox_offer]")},
				})
				if err != nil {
					t.Fatal(err)
				}
				products[id] = body
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body))}, nil
			})
			var output bytes.Buffer
			if err := run(t.Context(), tt.args, &output, transport); err != nil {
				t.Fatal(err)
			}
			if reads != 3+tt.wantPosts || writes != tt.wantPosts {
				t.Fatalf("got %d reads and %d writes, want %d reads and %d writes", reads, writes, 3+tt.wantPosts, tt.wantPosts)
			}
			var actions []map[string]string
			if err := json.Unmarshal(output.Bytes(), &actions); err != nil || len(actions) != 3 {
				t.Fatalf("expected three JSON actions, got %q", output.String())
			}
			for i, offer := range []string{"website", "app", "service"} {
				action := actions[i]
				if len(action) != 3 || action["offer"] != offer || action["id"] != "prod_devantler_test_"+offer || action["action"] != tt.wantAction {
					t.Fatalf("unexpected result for %s: %v", offer, action)
				}
			}
		})
	}
}

func TestStripeErrorDoesNotExposeRawDetails(t *testing.T) {
	keyFile := writeKey(t, testKey, 0o600)
	transport := transportFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New(testKey)
	})
	var output bytes.Buffer
	err := run(t.Context(), []string{"--test-key-file", keyFile}, &output, transport)
	if err == nil || !strings.Contains(err.Error(), "could not read the website test product") || strings.Contains(err.Error(), testKey) || output.Len() != 0 {
		t.Fatal("expected the failed step with no key material or JSON output")
	}
}

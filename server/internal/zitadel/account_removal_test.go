package zitadel

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
)

func TestAccountRemovalRequiresOriginalAccountAndSeparateAuthority(t *testing.T) {
	const userID = "fixture-original-user"
	const created = "2026-01-03T11:24:09.574219Z"
	const replacementCreated = "2026-02-01T11:00:00Z"
	createdAt, err := time.Parse(time.RFC3339Nano, created)
	if err != nil {
		t.Fatal(err)
	}
	target := customeridentity.DeletionTarget{UserID: userID, Organization: "customers", CreatedAt: createdAt}
	for _, test := range []struct {
		name                string
		authorizedCreatedAt string
		wantRemoval         bool
		wantSuccess         bool
	}{
		{name: "exact account", authorizedCreatedAt: created, wantRemoval: true, wantSuccess: true},
		{name: "already absent", wantSuccess: true},
		{name: "different creation date", authorizedCreatedAt: replacementCreated},
		{name: "unrelated organization"},
		{name: "unexpected account state"},
		{name: "inactive authorization"},
		{name: "administrator"},
		{name: "incomplete roles"},
		{name: "wrong callback"},
		{name: "unavailable account"},
		{name: "unrecognized absence"},
		{name: "operator revoked", authorizedCreatedAt: created},
		{name: "operator revoked before removal", authorizedCreatedAt: created},
		{name: "lost removal response", authorizedCreatedAt: created, wantRemoval: true},
		{name: "still present", authorizedCreatedAt: created, wantRemoval: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := "/v2/users/" + userID
			var removals atomic.Int32
			state := "exact"
			if test.name == "wrong callback" {
				state = "wrong endpoint"
			}
			serveRegistration := guardRegistrationFixture(t, state)
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				isRemoval := r.Method == http.MethodDelete
				wantToken := "Bearer reader-fixture"
				if isRemoval {
					wantToken = "Bearer remover-fixture"
				}
				if r.Header.Get("Authorization") != wantToken || r.Header.Get("x-zitadel-orgid") != target.Organization {
					t.Error("provider request used the wrong authority")
					w.WriteHeader(http.StatusForbidden)
					return
				}
				switch {
				case r.Method == http.MethodGet && r.URL.Path == path:
					if test.name == "unavailable account" {
						w.WriteHeader(http.StatusServiceUnavailable)
						return
					}
					if test.name == "unrecognized absence" {
						http.NotFound(w, r)
						return
					}
					if test.name == "already absent" || (removals.Load() > 0 && test.name != "still present") {
						w.WriteHeader(http.StatusNotFound)
						_, _ = fmt.Fprint(w, `{"code":5,"message":"user missing"}`)
						return
					}
					date, organization, accountState := created, target.Organization, "USER_STATE_ACTIVE"
					if test.name == "different creation date" {
						date = replacementCreated
					}
					if test.name == "unrelated organization" {
						organization = "unrelated"
					}
					if test.name == "unexpected account state" {
						accountState = "USER_STATE_UNSPECIFIED"
					}
					_, _ = fmt.Fprintf(w, `{"user":{"userId":%q,"state":%q,"details":{"resourceOwner":%q,"creationDate":%q},"human":{}}}`, userID, accountState, organization, date)
				case isRemoval && r.URL.Path == path:
					removals.Add(1)
					if test.name == "lost removal response" {
						w.WriteHeader(http.StatusBadGateway)
						return
					}
					_, _ = fmt.Fprint(w, `{"details":{"resourceOwner":"customers"}}`)
				case r.URL.Path == authorizationService+"ListAuthorizations":
					if test.name == "incomplete roles" {
						_, _ = fmt.Fprint(w, `{}`)
						return
					}
					total := "0"
					if test.name == "inactive authorization" {
						total = "1"
					}
					_, _ = fmt.Fprintf(w, `{"pagination":{"totalResult":%q}}`, total)
				case r.URL.Path == permissionService+"ListAdministrators":
					total := "0"
					if test.name == "administrator" {
						total = "1"
					}
					_, _ = fmt.Fprintf(w, `{"pagination":{"totalResult":%q}}`, total)
				default:
					serveRegistration(w, r)
				}
			}))
			t.Cleanup(server.Close)
			reader, err := New(server.URL, target.Organization, func() (string, error) { return "reader-fixture", nil }, server.Client())
			if err != nil {
				t.Fatal(err)
			}
			remover, err := New(server.URL, target.Organization, func() (string, error) { return "remover-fixture", nil }, server.Client())
			if err != nil {
				t.Fatal(err)
			}
			guard, err := NewGrantGuard(reader, "fixture-instance", guardFixtureKey)
			if err != nil {
				t.Fatal(err)
			}
			executor, err := NewAccountRemover(guard, remover, guardFixtureTarget, guardFixtureEndpoint)
			if err != nil {
				t.Fatal(err)
			}
			authorized, err := executor.AuthorizeDeletion(t.Context(), userID)
			if test.authorizedCreatedAt == "" {
				if !errors.Is(err, ErrUnavailable) || authorized != (customeridentity.DeletionTarget{}) {
					t.Fatalf("authorization yielded a target for an ineligible account: %v", err)
				}
			} else if err != nil || authorized.UserID != userID || authorized.Organization != target.Organization ||
				authorized.CreatedAt.Format(time.RFC3339Nano) != test.authorizedCreatedAt {
				t.Fatalf("authorization failed to bind the original identity: %+v, %v", authorized, err)
			}
			if removals.Load() != 0 {
				t.Fatal("reading the original identity performed a removal")
			}
			var authorityChecks atomic.Int32
			allowed := func() bool {
				check := authorityChecks.Add(1)
				return test.name != "operator revoked" && (test.name != "operator revoked before removal" || check == 1)
			}
			err = executor.DeleteCustomerAccount(t.Context(), target, allowed)
			if (removals.Load() == 1) != test.wantRemoval || (err == nil) != test.wantSuccess ||
				(err != nil && !errors.Is(err, ErrUnavailable)) {
				t.Fatalf("removals=%d, error=%v", removals.Load(), err)
			}
			if test.name == "lost removal response" {
				if err := executor.DeleteCustomerAccount(t.Context(), target, allowed); err != nil || removals.Load() != 1 {
					t.Fatalf("the retry repeated removal or could not verify absence: removals=%d, error=%v", removals.Load(), err)
				}
			}
		})
	}
}

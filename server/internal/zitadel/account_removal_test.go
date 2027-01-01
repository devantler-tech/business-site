package zitadel

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
)

func TestAccountRemovalRequiresOriginalAccountAndSeparateAuthority(t *testing.T) {
	const userID = "fixture-original-user"
	const controlID = "fixture-removal-service"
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
		warned              string
		wantRemoval         bool
		wantSuccess         bool
	}{
		{name: "exact account", authorizedCreatedAt: created, wantRemoval: true, wantSuccess: true},
		{name: "warned", authorizedCreatedAt: created, warned: "former@example.invalid", wantRemoval: true, wantSuccess: true},
		{name: "changed address", authorizedCreatedAt: created, warned: "previous@example.invalid"},
		{name: "unverified address", authorizedCreatedAt: created, warned: "former@example.invalid"},
		{name: "already absent", warned: "former@example.invalid", wantSuccess: true},
		{name: "different creation date", authorizedCreatedAt: replacementCreated},
		{name: "unrelated organization"},
		{name: "unexpected account state"},
		{name: "inactive authorization"},
		{name: "administrator"},
		{name: "incomplete roles"},
		{name: "wrong callback"},
		{name: "unavailable account"},
		{name: "unrecognized absence"},
		{name: "misreported absence before removal"},
		{name: "misreported absence after removal", authorizedCreatedAt: created, wantRemoval: true},
		{name: "absence search unavailable", authorizedCreatedAt: created, wantRemoval: true},
		{name: "absence search partial response", authorizedCreatedAt: created, wantRemoval: true},
		{name: "absence search missing control", authorizedCreatedAt: created, wantRemoval: true},
		{name: "absence search wrong control organization", authorizedCreatedAt: created, wantRemoval: true},
		{name: "absence search incomplete count", authorizedCreatedAt: created, wantRemoval: true},
		{name: "operator revoked", authorizedCreatedAt: created},
		{name: "operator revoked before removal", authorizedCreatedAt: created},
		{name: "lost removal response", authorizedCreatedAt: created, wantRemoval: true},
		{name: "still present", authorizedCreatedAt: created, wantRemoval: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := "/v2/users/" + userID
			var removals atomic.Int32
			var absenceSearches atomic.Int32
			checkRoleFilter := func(r *http.Request, filter string) {
				t.Helper()
				var request struct {
					Filters []map[string]struct {
						IDs []string `json:"ids"`
					} `json:"filters"`
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil || r.Method != http.MethodPost || len(request.Filters) != 1 ||
					len(request.Filters[0]) != 1 || !reflect.DeepEqual(request.Filters[0][filter].IDs, []string{userID}) {
					t.Errorf("role query did not select the original account with %s", filter)
				}
			}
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
					if test.name == "already absent" || test.name == "misreported absence before removal" ||
						(removals.Load() > 0 && test.name != "still present") {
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
					_, _ = fmt.Fprintf(w, `{"user":{"userId":%q,"state":%q,"details":{"resourceOwner":%q,"creationDate":%q},"human":{"email":{"email":"former@example.invalid","isVerified":%t}}}}`, userID, accountState, organization, date, test.name != "unverified address")
				case r.Method == http.MethodPost && r.URL.Path == "/v2/users":
					absenceSearches.Add(1)
					var request struct {
						Query struct {
							Limit uint64 `json:"limit,string"`
						} `json:"query"`
						Queries []struct {
							IDs struct {
								UserIDs []string `json:"userIds"`
							} `json:"inUserIdsQuery"`
						} `json:"queries"`
					}
					if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.Query.Limit != 2 || len(request.Queries) != 1 ||
						!reflect.DeepEqual(request.Queries[0].IDs.UserIDs, []string{userID, controlID}) {
						t.Error("absence query did not select the original and control accounts")
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					owner := target.Organization
					if test.name == "absence search wrong control organization" {
						owner = "unrelated"
					}
					control := fmt.Sprintf(`{"userId":%q,"state":"USER_STATE_ACTIVE","details":{"resourceOwner":%q},"machine":{}}`, controlID, owner)
					switch test.name {
					case "misreported absence before removal", "misreported absence after removal":
						_, _ = fmt.Fprintf(w, `{"details":{"totalResult":"2"},"result":[%s,{"userId":%q}]}`, control, userID)
					case "absence search unavailable":
						w.WriteHeader(http.StatusServiceUnavailable)
					case "absence search partial response":
						w.WriteHeader(http.StatusPartialContent)
						_, _ = fmt.Fprintf(w, `{"details":{"totalResult":"1"},"result":[%s]}`, control)
					case "absence search missing control":
						_, _ = fmt.Fprint(w, `{"details":{"totalResult":"0"},"result":[]}`)
					case "absence search incomplete count":
						_, _ = fmt.Fprintf(w, `{"details":{"totalResult":"2"},"result":[%s]}`, control)
					default:
						_, _ = fmt.Fprintf(w, `{"details":{"totalResult":"1"},"result":[%s]}`, control)
					}
				case isRemoval && r.URL.Path == path:
					removals.Add(1)
					if test.name == "lost removal response" {
						w.WriteHeader(http.StatusBadGateway)
						return
					}
					_, _ = fmt.Fprint(w, `{"details":{"resourceOwner":"customers"}}`)
				case r.URL.Path == authorizationService+"ListAuthorizations":
					checkRoleFilter(r, "inUserIds")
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
					checkRoleFilter(r, "inUserIdsFilter")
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
			executor, err := NewAccountRemover(guard, remover, guardFixtureTarget, guardFixtureEndpoint, controlID)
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
			err = executor.DeleteCustomerAccount(t.Context(), target, test.warned, allowed)
			if (removals.Load() == 1) != test.wantRemoval || (err == nil) != test.wantSuccess ||
				(err != nil && !errors.Is(err, ErrUnavailable)) {
				t.Fatalf("removals=%d, error=%v", removals.Load(), err)
			}
			if test.name == "lost removal response" {
				if err := executor.DeleteCustomerAccount(t.Context(), target, test.warned, allowed); err != nil || removals.Load() != 1 {
					t.Fatalf("the retry repeated removal or could not verify absence: removals=%d, error=%v", removals.Load(), err)
				}
			}
			switch test.name {
			case "misreported absence before removal", "misreported absence after removal", "exact account", "warned",
				"already absent", "lost removal response", "absence search unavailable", "absence search partial response", "absence search missing control",
				"absence search wrong control organization", "absence search incomplete count":
				if absenceSearches.Load() != 1 {
					t.Fatalf("want exactly one independent absence check, got %d", absenceSearches.Load())
				}
			default:
				if absenceSearches.Load() != 0 {
					t.Fatalf("unexpected absence query for an account whose absence the provider did not indicate")
				}
			}
		})
	}
}

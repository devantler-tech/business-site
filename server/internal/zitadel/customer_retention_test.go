package zitadel

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type retentionTransport func(*http.Request) (*http.Response, error)

func (f retentionTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestRetentionDirectoryEvidence(t *testing.T) {
	const machine = `{"userId":"control","state":"USER_STATE_ACTIVE","details":{"resourceOwner":"customers"},"machine":{}}`
	const human = `{"userId":"person","state":"USER_STATE_INACTIVE","details":{"creationDate":"2020-04-04T00:00:00Z","resourceOwner":"customers"},"human":{"profile":{"displayName":"private"},"email":{"email":"private@example.invalid"}}}`
	var reply string
	var adminReply string
	var query struct {
		Query struct {
			Offset string
			Limit  int
			Asc    bool
		}
		SortingColumn string
		Queries       []json.RawMessage
	}
	var paths []string
	client, err := New("https://example.invalid", "customers", func() (string, error) { return "synthetic", nil }, &http.Client{Transport: retentionTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method != "POST" || req.Header.Get("x-zitadel-orgid") != "customers" {
			t.Fatal("unscoped or unexpected operation")
		}
		paths = append(paths, req.URL.Path)
		data, err := io.ReadAll(req.Body)
		if err != nil {
			t.Fatal(err)
		}
		switch req.URL.Path {
		case "/v2/users":
			if strings.Contains(string(data), "inUserIdsQuery") {
				if !strings.Contains(string(data), `"userIds":["control"]`) {
					t.Fatal("wrong visibility control")
				}
			} else if json.Unmarshal(data, &query) != nil || query.SortingColumn != "USER_FIELD_NAME_CREATION_DATE" || query.Query.Offset != "24" || !query.Query.Asc || query.Query.Limit != 26 || len(query.Queries) != 3 ||
				!strings.Contains(string(data), `"organizationId":"customers"`) || !strings.Contains(string(data), "TYPE_HUMAN") || !strings.Contains(string(data), "USER_STATE_DELETED") {
				t.Fatal("wrong directory query")
			}
		case authorizationService + "ListAuthorizations", permissionService + "ListAdministrators":
			if !strings.Contains(string(data), `"ids":["person"]`) {
				t.Fatal("unscoped privilege query")
			}
		default:
			t.Fatal("unexpected service operation")
		}
		body := reply
		if adminReply != "" && req.URL.Path == permissionService+"ListAdministrators" {
			body = adminReply
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	response := func(n int, row string) string {
		return fmt.Sprintf(`{"details":{"totalResult":"%d"},"result":[%s]}`, n, row)
	}
	for _, reply = range []string{response(0, ""), response(1, human), response(1, strings.Replace(machine, "customers", "staff", 1)), response(1, strings.Replace(machine, "ACTIVE", "INACTIVE", 1))} {
		if client.CheckRetentionVisibility(ctx, "control") != ErrUnavailable {
			t.Fatal("unproved visibility")
		}
	}
	reply = response(1, machine)
	if client.CheckRetentionVisibility(ctx, "control") != nil {
		t.Fatal("control missing")
	}
	reply = response(25, human)
	page, total, err := client.RetentionPage(ctx, 24)
	if err != nil || total != 25 || len(page) != 1 || page[0].ID != "person" || page[0].Name != "" || page[0].Email != "" {
		t.Fatal("page not minimized")
	}
	for _, reply = range []string{`{}`, `{"result":[]}`, response(25, ""), response(26, human), response(24, human), response(26, human+","+human), response(25, machine),
		response(25, strings.Replace(human, "INACTIVE", "DELETED", 1)), response(25, strings.Replace(human, "customers", "staff", 1)), response(25, strings.Replace(human, "creationDate", "missing", 1))} {
		if got, _, err := client.RetentionPage(ctx, 24); err != ErrUnavailable || len(got) != 0 {
			t.Fatal("accepted uncertain directory")
		}
	}
	// ZITADEL leaves the total out of an empty list.
	for _, reply = range []string{`{"pagination":{"totalResult":"0"}}`, `{"pagination":{"appliedLimit":"2"}}`} {
		paths = nil
		if ok, err := client.NoProviderRoles(ctx, "person"); !ok || err != nil || len(paths) != 2 || paths[0] != authorizationService+"ListAuthorizations" || paths[1] != permissionService+"ListAdministrators" {
			t.Fatal("incomplete role checks")
		}
	}
	for _, reply = range []string{
		`{"pagination":{"totalResult":"1"}}`,
		`{"pagination":{"totalResult":"1"},"administrators":[{"user":{"id":"person"}}]}`,
		`{"pagination":{"totalResult":"2"},"authorizations":[{"user":{"id":"person"}}]}`,
		`{"pagination":{"totalResult":"1"},"authorizations":[{"user":{"id":"other"}}]}`,
	} {
		if ok, err := client.NoProviderRoles(ctx, "person"); ok || err != ErrUnavailable {
			t.Error("malformed evidence hid a due account")
		}
	}
	reply = `{"pagination":{"totalResult":"1"},"authorizations":[{"user":{"id":"person"}}]}`
	if ok, err := client.NoProviderRoles(ctx, "person"); ok || err != nil {
		t.Fatal("privileged account not protected")
	}
	reply = `{"pagination":{"totalResult":"0"}}`
	for _, adminReply = range []string{
		`{"pagination":{"totalResult":"1"}}`,
		`{"pagination":{"totalResult":"1"},"authorizations":[{"user":{"id":"person"}}]}`,
		`{"pagination":{"totalResult":"1"},"administrators":[{}]}`,
		`{"pagination":{"totalResult":"3"},"administrators":[{"user":{"id":"person"}}]}`,
		`{"pagination":{"totalResult":"2"},"administrators":[{"user":{"id":"person"}},{"user":{"id":"other"}}]}`,
	} {
		if ok, err := client.NoProviderRoles(ctx, "person"); ok || err != ErrUnavailable {
			t.Fatal("uncertain administrator accepted")
		}
	}
	adminReply = `{"pagination":{"totalResult":"3"},"administrators":[{"user":{"id":"person"}},{"user":{"id":"person"}}]}`
	if ok, err := client.NoProviderRoles(ctx, "person"); ok || err != nil {
		t.Fatal("complete administrator page refused")
	}
	adminReply = ""
	for _, reply = range []string{`{}`, `{"pagination":{}}`, `{"pagination":{"appliedLimit":"0"}}`,
		`{"pagination":{"appliedLimit":"2"},"authorizations":[{"user":{"id":"person"}}]}`,
		`{"pagination":{"appliedLimit":"2"},"administrators":[{"user":{"id":"person"}}]}`,
		`{"pagination":{"totalResult":"0"},"authorizations":[{}]}`, `{"private":`} {
		if ok, err := client.NoProviderRoles(ctx, "person"); ok || err != ErrUnavailable {
			t.Fatal("uncertain privilege read accepted")
		}
	}
}

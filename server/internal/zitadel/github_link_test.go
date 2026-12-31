package zitadel

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestGitHubAccountReadsTheOneLinkedNumber(t *testing.T) {
	const github = `{"idpId":"our-github","userId":"583231","userName":"made-up-name"}`
	const other = `{"idpId":"another-service","userId":"77","userName":"made-up-name"}`
	list := func(total string, links ...string) string {
		return fmt.Sprintf(`{"details":{"totalResult":%q},"result":[%s]}`, total, strings.Join(links, ","))
	}
	for name, test := range map[string]struct {
		status int
		answer string
		want   int64
		err    error
	}{
		"linked":                    {200, list("1", github), 583231, nil},
		"beside another service":    {200, list("2", other, github), 583231, nil},
		"nothing linked":            {200, `{"details":{"timestamp":"2026-12-31T00:00:00Z"}}`, 0, ErrNoGitHubAccount},
		"only another service":      {200, list("1", other), 0, ErrNoGitHubAccount},
		"two GitHub accounts":       {200, list("2", github, strings.Replace(github, "583231", "583232", 1)), 0, ErrUnavailable},
		"the same one twice":        {200, list("2", github, github), 0, ErrUnavailable},
		"no number":                 {200, list("1", strings.Replace(github, "583231", "made-up-name", 1)), 0, ErrUnavailable},
		"zero":                      {200, list("1", strings.Replace(github, "583231", "0", 1)), 0, ErrUnavailable},
		"a negative number":         {200, list("1", strings.Replace(github, "583231", "-5", 1)), 0, ErrUnavailable},
		"an incomplete list":        {200, list("2", other), 0, ErrUnavailable},
		"links without their total": {200, `{"result":[` + github + `]}`, 0, ErrUnavailable},
		"not allowed":               {403, `{"message":"made-up-name"}`, 0, ErrUnavailable},
		"not readable":              {200, `<html>`, 0, ErrUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			c := directoryFixture(t, func(w http.ResponseWriter, r *http.Request) {
				var sent any
				if r.Method != http.MethodPost || r.URL.Path != "/v2/users/user-one/links/_search" || json.NewDecoder(r.Body).Decode(&sent) != nil ||
					!reflect.DeepEqual(sent, map[string]any{"query": map[string]any{"limit": "100"}}) {
					t.Errorf("unexpected request: %s %s %v", r.Method, r.URL.Path, sent)
				}
				w.WriteHeader(test.status)
				_, _ = w.Write([]byte(test.answer))
			})
			got, err := c.GitHubAccount(t.Context(), "user-one", "our-github")
			if got != test.want || !errors.Is(err, test.err) {
				t.Fatalf("got %d, %v; want %d, %v", got, err, test.want, test.err)
			}
			if err != nil && (strings.Contains(err.Error(), "583231") || strings.Contains(err.Error(), "made-up-name")) {
				t.Error("the error holds the customer's account")
			}
		})
	}
}

func TestGitHubAccountAsksNothingWithoutBothIDs(t *testing.T) {
	c := directoryFixture(t, func(http.ResponseWriter, *http.Request) { t.Error("a request was sent") })
	for _, ids := range [][2]string{{"", "our-github"}, {"user-one", ""}, {"../user-two", "our-github"}, {"user-one", "a b"}} {
		if number, err := c.GitHubAccount(t.Context(), ids[0], ids[1]); number != 0 || !errors.Is(err, ErrUnavailable) {
			t.Errorf("%q gives %d, %v", ids, number, err)
		}
	}
}

package zitadel

// cspell:words loginname

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

const signedUpUser = `{"userId":"user-42","state":%q,"details":{"resourceOwner":"customers"},"human":{"email":{"email":"ada@example.test"}}}`

func TestSignUpUserCreatesOneConfirmedAccountWithoutAnEmail(t *testing.T) {
	creates := 0
	c := directoryFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/users":
			if creates == 0 {
				_, _ = fmt.Fprint(w, `{"result":[]}`)
			} else {
				_, _ = fmt.Fprintf(w, `{"result":[`+signedUpUser+`]}`, "USER_STATE_ACTIVE")
			}
		case "/v2/users/new":
			creates++
			var body struct {
				Organization string  `json:"organizationId"`
				ID           *string `json:"userId"`
				Username     string  `json:"username"`
				Human        struct {
					Profile  map[string]string `json:"profile"`
					Password any               `json:"password"`
					Email    struct {
						Email    string `json:"email"`
						Verified bool   `json:"isVerified"`
					} `json:"email"`
				} `json:"human"`
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil || body.Organization != "customers" || body.Username != "ada@example.test" ||
				body.Human.Email.Email != "ada@example.test" || body.Human.Profile["givenName"] != "Ada Maria" ||
				body.Human.Profile["familyName"] != "Example" || body.Human.Profile["preferredLanguage"] != "da" {
				t.Error("the account was made with the wrong details")
			}
			if !body.Human.Email.Verified {
				t.Error("ZITADEL would send its own email")
			}
			if body.ID != nil || body.Human.Password != nil {
				t.Error("the portal chose an ID or a password")
			}
			_, _ = fmt.Fprint(w, `{"id":"user-42","creationDate":"2026-12-27T12:00:00Z"}`)
		default:
			t.Error("unexpected provider route", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	for range 2 {
		id, open, err := c.SignUpUser(t.Context(), "Ada Maria", "Example", "ada@example.test", "da", allowDirectoryEffect)
		if err != nil || id != "user-42" || !open {
			t.Fatalf("sign up: id=%q open=%t err=%v", id, open, err)
		}
	}
	if creates != 1 {
		t.Fatalf("%d accounts were made", creates)
	}
}

func TestSignUpUserFindsTheAccountThatWasMadeAtTheSameTime(t *testing.T) {
	for state, want := range map[string]bool{"USER_STATE_ACTIVE": true, "USER_STATE_INITIAL": false, "USER_STATE_INACTIVE": false} {
		searches := 0
		c := directoryFixture(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v2/users/new" {
				w.WriteHeader(http.StatusConflict)
				return
			}
			if searches++; searches == 1 {
				_, _ = fmt.Fprint(w, `{"result":[]}`)
				return
			}
			_, _ = fmt.Fprintf(w, `{"result":[`+signedUpUser+`]}`, state)
		})
		id, open, err := c.SignUpUser(t.Context(), "Ada", "Example", "ada@example.test", "en", allowDirectoryEffect)
		if err != nil || id != "user-42" || open != want {
			t.Errorf("%s: id=%q open=%t err=%v", state, id, open, err)
		}
	}
}

func TestSignUpStopsWhenItIsSwitchedOff(t *testing.T) {
	c := directoryFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/users" {
			t.Error("ZITADEL was asked to change something")
		}
		_, _ = fmt.Fprint(w, `{"result":[]}`)
	})
	off := func() bool { return false }
	if _, _, err := c.SignUpUser(t.Context(), "Ada", "Example", "ada@example.test", "en", off); !errors.Is(err, ErrUnavailable) {
		t.Errorf("an account was made: %v", err)
	}
	if _, err := c.PasswordPage(t.Context(), "user-42", "ada@example.test", off); !errors.Is(err, ErrUnavailable) {
		t.Errorf("a password page was made: %v", err)
	}
}

func TestPasswordPageOpensTheSignInServiceWithItsCode(t *testing.T) {
	status, answer := http.StatusOK, `{"details":{},"inviteCode":"AB CD+1"}`
	c := directoryFixture(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]json.RawMessage
		if r.URL.Path != "/v2/users/user-42/invite_code" || json.NewDecoder(r.Body).Decode(&body) != nil || len(body) != 1 || string(body["returnCode"]) != "{}" {
			t.Error("ZITADEL was not asked to return the code")
		}
		w.WriteHeader(status)
		_, _ = fmt.Fprint(w, answer)
	})
	page, err := c.PasswordPage(t.Context(), "user-42", "ada+1@example.test", allowDirectoryEffect)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := url.Parse(page)
	if err != nil || !strings.HasPrefix(page, c.base+"/ui/login/user/invite?") {
		t.Fatalf("wrong page: %v", err)
	}
	for name, want := range map[string]string{"userID": "user-42", "loginname": "ada+1@example.test", "code": "AB CD+1", "orgID": "customers"} {
		if got := opened.Query().Get(name); got != want {
			t.Errorf("%s is %q", name, got)
		}
	}
	status = http.StatusBadRequest
	if page, err := c.PasswordPage(t.Context(), "user-42", "ada@example.test", allowDirectoryEffect); err != nil || page != "" {
		t.Errorf("an account with a password got a page: %v", err)
	}
	status = http.StatusServiceUnavailable
	if _, err := c.PasswordPage(t.Context(), "user-42", "ada@example.test", allowDirectoryEffect); !errors.Is(err, ErrUnavailable) {
		t.Errorf("a failure was hidden: %v", err)
	}
	status, answer = http.StatusOK, `{"details":{}}`
	if _, err := c.PasswordPage(t.Context(), "user-42", "ada@example.test", allowDirectoryEffect); !errors.Is(err, ErrUnavailable) {
		t.Errorf("a missing code was hidden: %v", err)
	}
}

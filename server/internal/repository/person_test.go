package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"testing"
)

const personToken = "ghu_made-up-token"

// visitor is the made-up GitHub as one signed-in person sees it.
type visitor struct {
	t                        *testing.T
	exchange, who            map[string]any
	installations, reposList []map[string]any
	totalMore                int
	statuses                 map[string]int
	endings                  []int
	exchanged, listed, ended int
	brokenOff                bool
	during                   map[string]func()
}

func newVisitor(t *testing.T) (*visitor, *App, SignIn) {
	t.Helper()
	v := &visitor{t: t, exchange: map[string]any{"access_token": personToken, "token_type": "bearer"}, who: map[string]any{"id": 5},
		installations: []map[string]any{installationAnswer(6, 41), installationAnswer(7, 42)},
		reposList:     []map[string]any{repositoryAnswer(99, "shop", true), repositoryAnswer(98, "notes", false)},
		statuses:      map[string]int{}, during: map[string]func(){}}
	origin, app := fakeApp(t, v)
	return v, app, SignIn{Origin: origin, Secret: "made-up-secret"}
}

func installationAnswer(id, owner int) map[string]any {
	return map[string]any{"id": id, "client_id": "Iv23fixture", "account": map[string]any{"id": owner}, "suspended_at": nil}
}

func repositoryAnswer(id int, name string, admin bool) map[string]any {
	return map[string]any{"id": id, "full_name": "made-up/" + name, "private": true, "owner": map[string]any{"id": 42},
		"permissions": map[string]bool{"admin": admin, "pull": true}}
}

func (v *visitor) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	call := r.Method + " " + r.URL.Path
	if then := v.during[call]; then != nil {
		then()
	}
	if call != "POST /login/oauth/access_token" && call != "DELETE /applications/Iv23fixture/token" && r.Header.Get("Authorization") != "Bearer "+personToken {
		v.t.Errorf("%s was called without the person's authorization", call)
	}
	if r.Method != http.MethodGet && r.Header.Get("Content-Type") != "application/json" {
		v.t.Errorf("%s doesn't say that it sends JSON", call)
	}
	var answer any
	switch call {
	case "POST /login/oauth/access_token":
		v.exchanged++
		var sent map[string]string
		if json.NewDecoder(r.Body).Decode(&sent) != nil || fmt.Sprint(sent) != "map[client_id:Iv23fixture client_secret:made-up-secret code:made-up-code]" {
			v.t.Errorf("sent %v", sent)
		}
		if v.brokenOff {
			w.Header().Set("Content-Length", "4096")
		}
		answer = v.exchange
	case "GET /user":
		answer = v.who
	case "GET /user/installations":
		answer = v.page(r, "installations", v.installations)
	case "GET /user/installations/7/repositories":
		v.listed++
		answer = v.page(r, "repositories", v.reposList)
	case "DELETE /applications/Iv23fixture/token":
		var sent map[string]string
		name, secret, _ := r.BasicAuth()
		if json.NewDecoder(r.Body).Decode(&sent) != nil || sent["access_token"] != personToken || name != "Iv23fixture" || secret != "made-up-secret" {
			v.t.Error("another authorization was ended")
		}
		status := http.StatusNoContent
		if v.ended < len(v.endings) {
			status = v.endings[v.ended]
		}
		v.ended++
		w.WriteHeader(status)
		return
	default:
		v.t.Errorf("unexpected call: %s", call)
	}
	if status := v.statuses[call]; status != 0 {
		w.WriteHeader(status)
	}
	_ = json.NewEncoder(w).Encode(answer)
}

func (v *visitor) page(r *http.Request, name string, all []map[string]any) map[string]any {
	size, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	number, _ := strconv.Atoi(r.URL.Query().Get("page"))
	from, to := min((number-1)*size, len(all)), min(number*size, len(all))
	return map[string]any{"total_count": len(all) + v.totalMore, name: all[from:to]}
}

func (v *visitor) refused(t *testing.T, app *App, signIn SignIn, want error, ended int) {
	t.Helper()
	choices, err := app.Choices(t.Context(), signIn, "made-up-code", 5, 7)
	if !errors.Is(err, want) || choices != nil || v.ended != ended {
		t.Fatalf("got %+v, %v, %d ended", choices, err, v.ended)
	}
}

func TestChoicesListsWhatThePersonAdministers(t *testing.T) {
	v, app, signIn := newVisitor(t)
	choices, err := app.Choices(t.Context(), signIn, "made-up-code", 5, 7)
	want := Choice{Connection: Connection{Installation: 7, Owner: 42, ID: 99}, FullName: "made-up/shop", Private: true}
	if err != nil || len(choices) != 1 || choices[0] != want || v.exchanged != 1 || v.ended != 1 {
		t.Fatalf("got %+v, %v, %d codes, %d ended", choices, err, v.exchanged, v.ended)
	}
	v.reposList = []map[string]any{repositoryAnswer(98, "notes", false)}
	if choices, err := app.Choices(t.Context(), signIn, "made-up-code", 5, 7); err != nil || choices == nil || len(choices) != 0 {
		t.Errorf("no repository to administer: got %+v, %v", choices, err)
	}
}

func TestChoicesRefusesSomebodyElse(t *testing.T) {
	for name, test := range map[string]struct {
		change func(*visitor)
		want   error
		ended  int
	}{
		"another person's code": {func(v *visitor) { v.who["id"] = 6 }, StepPerson, 1},
		"an unknown person":     {func(v *visitor) { v.statuses["GET /user"] = http.StatusUnauthorized }, StepPerson, 1},
		"a used code":           {func(v *visitor) { v.exchange = map[string]any{"error": "bad_verification_code"} }, StepPerson, 0},
		"another kind of token": {func(v *visitor) { v.exchange["token_type"] = "mac" }, StepPerson, 1},
		"a refused exchange":    {func(v *visitor) { v.statuses["POST /login/oauth/access_token"] = http.StatusBadGateway }, StepPerson, 0},
		"a forged number":       {func(v *visitor) { v.installations = v.installations[:1] }, StepInstallation, 1},
		"another App":           {func(v *visitor) { v.installations[1]["client_id"] = "Iv23other" }, StepInstallation, 1},
		"a paused installation": {func(v *visitor) { v.installations[1]["suspended_at"] = "2026-12-31T00:00:00Z" }, StepInstallation, 1},
		"no owner":              {func(v *visitor) { v.installations[1]["account"] = nil }, StepInstallation, 1},
		"an unreadable list":    {func(v *visitor) { v.statuses["GET /user/installations"] = http.StatusForbidden }, StepInstallation, 1},
	} {
		t.Run(name, func(t *testing.T) {
			v, app, signIn := newVisitor(t)
			test.change(v)
			v.refused(t, app, signIn, test.want, test.ended)
			if v.listed != 0 {
				t.Error("the repositories were read")
			}
		})
	}
}

func TestAllChoicesReadsOnlyOurUsableInstallations(t *testing.T) {
	v, app, signIn := newVisitor(t)
	want := Choice{Connection: Connection{Installation: 7, Owner: 42, ID: 99}, FullName: "made-up/shop", Private: true}
	other, paused := installationAnswer(8, 42), installationAnswer(9, 42)
	other["client_id"], paused["suspended_at"] = "Iv23other", "2026-12-31T00:00:00Z"
	v.installations = []map[string]any{other, installationAnswer(7, 42), paused}
	// Any other installation's repositories would fail the test, because nobody answers for them.
	choices, err := app.AllChoices(t.Context(), signIn, "made-up-code", 5)
	if err != nil || len(choices) != 1 || choices[0] != want || v.listed != 1 || v.ended != 1 {
		t.Fatalf("got %+v, %v, %d ended", choices, err, v.ended)
	}
	v.installations = []map[string]any{other, paused}
	if choices, err := app.AllChoices(t.Context(), signIn, "made-up-code", 5); !errors.Is(err, StepNotInstalled) || choices != nil || v.ended != 2 {
		t.Errorf("without our App: got %+v, %v, %d ended", choices, err, v.ended)
	}
	// One list that can't be read refuses all of it, so that nobody takes a part for the whole.
	const list = "GET /user/installations/7/repositories"
	v.installations = []map[string]any{installationAnswer(7, 42), installationAnswer(7, 42)}
	v.during[list] = func() {
		if v.listed == 2 {
			v.statuses[list] = http.StatusBadGateway
		}
	}
	if choices, err := app.AllChoices(t.Context(), signIn, "made-up-code", 5); !errors.Is(err, StepRepositories) || choices != nil || v.ended != 3 {
		t.Errorf("a part of the lists: got %+v, %v, %d ended", choices, err, v.ended)
	}
	v.who["id"] = 6
	if choices, err := app.AllChoices(t.Context(), signIn, "made-up-code", 5); !errors.Is(err, StepPerson) || choices != nil {
		t.Errorf("another person: got %+v, %v", choices, err)
	}
}

func TestChoicesRefusesUnusableInput(t *testing.T) {
	v, app, signIn := newVisitor(t)
	for name, test := range map[string]struct {
		signIn               SignIn
		code                 string
		person, installation int64
		want                 error
	}{
		"no code":         {signIn, "", 5, 7, StepPerson},
		"a strange code":  {signIn, "a&b=c", 5, 7, StepPerson},
		"no person":       {signIn, "made-up-code", 0, 7, StepPerson},
		"no installation": {signIn, "made-up-code", 5, 0, StepInstallation},
		"no secret":       {SignIn{Origin: signIn.Origin}, "made-up-code", 5, 7, StepSetup},
		"not encrypted":   {SignIn{Origin: "http://github.com", Secret: "made-up-secret"}, "made-up-code", 5, 7, StepSetup},
	} {
		if choices, err := app.Choices(t.Context(), test.signIn, test.code, test.person, test.installation); !errors.Is(err, test.want) || choices != nil || v.exchanged != 0 {
			t.Errorf("%s: got %+v, %v, %d codes", name, choices, err, v.exchanged)
		}
	}
}

func TestChoicesReadsEveryPageOrNone(t *testing.T) {
	v, app, signIn := newVisitor(t)
	v.installations, v.reposList = nil, nil
	for id := 1; id <= 2*pageSize; id++ {
		v.installations = append(v.installations, installationAnswer(1000+id, 41))
		v.reposList = append(v.reposList, repositoryAnswer(id, "r"+strconv.Itoa(id), true))
	}
	v.installations = append(v.installations, installationAnswer(7, 42))
	v.reposList = append(v.reposList, repositoryAnswer(999, "last", true))
	choices, err := app.Choices(t.Context(), signIn, "made-up-code", 5, 7)
	if err != nil || len(choices) != 2*pageSize+1 || choices[2*pageSize].ID != 999 {
		t.Fatalf("got %d repositories, %v", len(choices), err)
	}
	for name, change := range map[string]func(*visitor){
		"cut off":       func(v *visitor) { v.totalMore = 1 },
		"another owner": func(v *visitor) { v.reposList[1]["owner"] = map[string]any{"id": 43} },
		"a bad name":    func(v *visitor) { v.reposList[1]["full_name"] = "made-up/../other" },
		"unreadable":    func(v *visitor) { v.statuses["GET /user/installations/7/repositories"] = http.StatusForbidden },
		"endless": func(v *visitor) {
			for id := range maxPages*pageSize + 1 {
				v.reposList = append(v.reposList, repositoryAnswer(100+id, "r"+strconv.Itoa(id), true))
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			v, app, signIn := newVisitor(t)
			v.installations = v.installations[1:]
			if name == "cut off" {
				v.installations = append(v.installations, installationAnswer(6, 41))
				v.during["GET /user/installations/7/repositories"] = func() { v.totalMore = 1 }
			} else {
				change(v)
			}
			v.refused(t, app, signIn, StepRepositories, 1)
		})
	}
}

func TestChoicesEndsTheAuthorization(t *testing.T) {
	for _, at := range []string{"POST /login/oauth/access_token", "GET /user", "GET /user/installations/7/repositories"} {
		t.Run("given up during "+at, func(t *testing.T) {
			v, app, signIn := newVisitor(t)
			ctx, stop := context.WithCancel(t.Context())
			defer stop()
			v.during[at] = stop
			if choices, err := app.Choices(ctx, signIn, "made-up-code", 5, 7); err == nil || choices != nil || v.ended != 1 {
				t.Fatalf("got %+v, %v, %d ended", choices, err, v.ended)
			}
		})
	}
	t.Run("given up while ending the authorization", func(t *testing.T) {
		v, app, signIn := newVisitor(t)
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		v.during["DELETE /applications/Iv23fixture/token"] = stop
		if choices, err := app.Choices(ctx, signIn, "made-up-code", 5, 7); !errors.Is(err, context.Canceled) || choices != nil || v.ended != 1 {
			t.Fatalf("got %+v, %v, %d ended", choices, err, v.ended)
		}
	})
	v, app, signIn := newVisitor(t)
	v.brokenOff = true
	v.refused(t, app, signIn, StepPerson, 1)
	for _, refusal := range []int{http.StatusBadGateway, http.StatusUnprocessableEntity} {
		v, app, signIn = newVisitor(t)
		v.endings = []int{refusal, refusal}
		v.refused(t, app, signIn, StepRevoke, 2)
	}
}

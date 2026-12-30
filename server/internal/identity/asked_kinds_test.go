package identity

// cspell:words bygger computeren Maja mobilapp talt webshop

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
)

const (
	askedKindInbox   = "/portal/operator/requests"
	askedKindRequest = askedKindInbox + "/"
)

// askedKindFixture has one request from a customer, and a signed-in operator.
func askedKindFixture(t *testing.T) (b *browserFixture, request string, customer *http.Client) {
	t.Helper()
	b = newBrowserFixture(t)
	triageFlags(t, b, true, true, true)
	customer = triageSignIn(t, b, "kind-customer", "kind-client", "client")
	status, _, headers := b.request(http.MethodPost, "/portal/requests", requestForm(t, b), b.site.URL)
	location, _, _ := strings.Cut(headers.Get("Location"), "?")
	request = strings.TrimPrefix(location, "/portal/requests/")
	if status != http.StatusSeeOther || !opaqueRequestID.MatchString(request) {
		t.Fatalf("the request returned %d to %q", status, location)
	}
	triageSignIn(t, b, "kind-operator", "operator-workspace", "operator")
	return b, request, customer
}

func askedKindRows(t *testing.T, b *browserFixture) []string {
	t.Helper()
	var rows []string
	if err := b.pool.QueryRow(t.Context(), `SELECT coalesce(array_agg(coalesce(client_id,'question')||' '||kind),'{}')
 FROM portal_asked_kinds`).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	slices.Sort(rows)
	return rows
}

func sendAskedKind(t *testing.T, b *browserFixture, path string, form url.Values, want int, target string) {
	t.Helper()
	status, headers := managementNativeRequest(b, path, form)
	if status != want || headers.Get("Location") != target {
		t.Fatalf("%s returned %d to %q, want %d to %q", path, status, headers.Get("Location"), want, target)
	}
}

func TestTheOperatorMarksWhatARequestAsksFor(t *testing.T) {
	b, request, customer := askedKindFixture(t)
	page := askedKindRequest + request
	for _, step := range []struct {
		kind string
		rows []string
	}{{"phone-app", []string{"kind-client phone-app"}}, {"shop", []string{"kind-client shop"}}, {"none", []string{}}, {"desktop", []string{"kind-client desktop"}}} {
		form := workNativeForm(t, mustPage(t, b, page+"?lang=en"), "asked-kind")
		form.Set("kind", step.kind)
		for range 2 {
			sendAskedKind(t, b, page+"/asked-kind", form, http.StatusSeeOther, page+"?lang=en#asked-kind")
		}
		if rows := askedKindRows(t, b); !slices.Equal(rows, step.rows) {
			t.Fatalf("after %s the marks are %q, want %q", step.kind, rows, step.rows)
		}
		if shown := workNativeForm(t, mustPage(t, b, page+"?lang=en"), "asked-kind").Get("kind"); shown != step.kind {
			t.Fatalf("the request shows %q, want %q", shown, step.kind)
		}
		if marked := strings.Contains(operatorInbox(t, b, "en"), "<span>Not built yet: "); marked != (step.kind != "none") {
			t.Fatalf("after %s the list shows a mark: %t", step.kind, marked)
		}
	}
	expectText(t, operatorInbox(t, b, "en"), "<span>Not built yet: Desktop program</span>")
	expectText(t, operatorInbox(t, b, "da"), "<span>Bygger vi ikke endnu: Program til computeren</span>")
	expectText(t, mustPage(t, b, "/portal/operator/audit?lang=en"), "Mark the kind a request asks for", "Fictional booking website")

	b.client = customer
	for _, path := range []string{"/portal/", "/portal/requests", "/portal/requests/" + request, "/portal/requests/new"} {
		text := strings.ToLower(mustPage(t, b, path+"?lang=en") + mustPage(t, b, path+"?lang=da"))
		for _, word := range []string{"asked-kind", "desktop program", "program til computeren", "not built yet", "bygger vi ikke"} {
			if strings.Contains(text, word) {
				t.Errorf("the customer sees %q on %s", word, path)
			}
		}
	}
}

func TestTheOperatorCountsAQuestionWithoutSavingWhoAsked(t *testing.T) {
	b, _, _ := askedKindFixture(t)
	for _, lang := range []string{"en", "da"} {
		_, after, found := strings.Cut(operatorInbox(t, b, lang), `<details id="asked-kinds"><summary>`)
		inside, outside, closed := strings.Cut(after, "</details>")
		if !found || !closed || !strings.Contains(inside, countAskedKindPath) || strings.Contains(outside, countAskedKindPath) {
			t.Error("the question form must stay folded until the operator opens it")
		}
	}
	// A question from an earlier month is not in this month's number.
	fixtureExec(t, migrationDB(t), `INSERT INTO portal_asked_kinds(id,kind,counted_at) VALUES($1,'shop',now()-interval '32 days')`, secret())
	expectText(t, operatorInbox(t, b, "en"), "Counted this month: Phone app 0, Desktop program 0, Online shop 0, Something else 0<")
	for range 2 {
		form := workNativeForm(t, operatorInbox(t, b, "en"), "asked-kinds")
		form.Set("kind", "phone-app")
		for range 2 { // The same form again counts nothing.
			sendAskedKind(t, b, countAskedKindPath, form, http.StatusSeeOther, askedKindInbox+"?lang=en#asked-kinds")
		}
	}
	if rows := askedKindRows(t, b); !slices.Equal(rows, []string{"question phone-app", "question phone-app", "question shop"}) {
		t.Fatalf("the questions are %q", rows)
	}
	expectText(t, operatorInbox(t, b, "en"), "Counted this month: Phone app 2, Desktop program 0, Online shop 0, Something else 0<")
	expectText(t, operatorInbox(t, b, "da"), "Talt i denne måned: Mobilapp 2, Program til computeren 0, Webshop 0, Noget andet 0<")
	expectText(t, mustPage(t, b, "/portal/operator/audit?lang=en"), "Count a question about something we don’t build")

	for _, filter := range []string{"q=Fictional", "offer=needs-offer"} {
		if strings.Contains(mustPage(t, b, askedKindInbox+"?lang=en&"+filter), "Counted this month") {
			t.Errorf("the form is among the results of %s", filter)
		}
	}

	// There is no place for a text, a name or an address.
	var columns string
	if err := b.pool.QueryRow(t.Context(), `SELECT string_agg(attname,' ' ORDER BY attnum) FROM pg_attribute
 WHERE attrelid='portal_asked_kinds'::regclass AND attnum>0`).Scan(&columns); err != nil || columns != "id client_id kind counted_at" {
		t.Fatalf("the table holds %q: %v", columns, err)
	}
}

func TestAnAskedKindIsRefused(t *testing.T) {
	b, request, customer := askedKindFixture(t)
	mark, unknown := askedKindRequest+request+"/asked-kind", askedKindRequest+strings.Repeat("B", 26)+"/asked-kind"
	token := b.csrf(askedKindInbox)
	for _, refused := range []struct {
		path string
		form url.Values
		want int
	}{
		{mark, url.Values{"kind": {"game"}}, http.StatusBadRequest},
		{mark, url.Values{"kind": {"shop"}, "note": {"Maja Eksempel"}}, http.StatusBadRequest},
		{unknown, url.Values{"kind": {"shop"}}, http.StatusBadRequest},
		{countAskedKindPath, url.Values{"kind": {"none"}, "key": {secret()}}, http.StatusBadRequest},
		{countAskedKindPath, url.Values{"kind": {"shop"}, "key": {"maja@example.com"}}, http.StatusBadRequest},
		{countAskedKindPath, url.Values{"kind": {"shop"}}, http.StatusBadRequest},
		{countAskedKindPath, url.Values{"kind": {"shop"}, "key": {secret()}, "csrf_token": {"wrong"}}, http.StatusForbidden},
	} {
		if !refused.form.Has("csrf_token") {
			refused.form.Set("csrf_token", token)
		}
		sendAskedKind(t, b, refused.path, refused.form, refused.want, "")
	}
	b.client = customer
	token = b.csrf("/portal/")
	sendAskedKind(t, b, mark, url.Values{"kind": {"shop"}, "csrf_token": {token}}, http.StatusForbidden, "")
	sendAskedKind(t, b, countAskedKindPath, url.Values{"kind": {"shop"}, "key": {secret()}, "csrf_token": {token}}, http.StatusForbidden, "")
	if rows := askedKindRows(t, b); len(rows) != 0 {
		t.Fatalf("a refused form was saved: %q", rows)
	}
}

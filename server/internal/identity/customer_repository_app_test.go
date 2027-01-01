package identity

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/customerapp"
	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/devantler-tech/business-site/server/internal/zitadel"
)

// madeUpServices are GitHub and the directory of customers' sign-ins, as our own code sees them.
type madeUpServices struct {
	t       *testing.T
	links   string
	tokens  int // authorizations and tokens that nobody has ended
	answers map[string]string
}

func (s *madeUpServices) directory(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/v2/users/ada/links/_search" || r.Header.Get("Authorization") != "Bearer fixture-token" {
		s.t.Errorf("the directory was asked for %s", r.URL.Path)
	}
	_, _ = w.Write([]byte(s.links))
}

func (s *madeUpServices) gitHub(w http.ResponseWriter, r *http.Request) {
	call := r.Method + " " + r.URL.Path
	switch call {
	case "POST /login/oauth/access_token":
		var sent map[string]string
		if json.NewDecoder(r.Body).Decode(&sent) != nil || sent["client_secret"] != "made-up-client-secret" || sent["code"] != "one-time-code" {
			s.t.Error("the code was exchanged without the App's own secret")
		}
		s.tokens++
	case "POST /app/installations/17/access_tokens":
		w.WriteHeader(http.StatusCreated)
		s.tokens++
	case "DELETE /applications/Iv23fixture/token", "DELETE /installation/token":
		s.tokens--
		w.WriteHeader(http.StatusNoContent)
		return
	}
	answer, known := s.answers[call]
	if !known {
		s.t.Errorf("GitHub was asked for %s", call)
	}
	_, _ = w.Write([]byte(answer))
}

func madeUpApp(t *testing.T) (*madeUpServices, *customerapp.App) {
	t.Helper()
	const shop = `{"id":31,"full_name":"ada/shop","private":true,"owner":{"id":42},"permissions":{"admin":true}}`
	s := &madeUpServices{t: t, links: `{"details":{"totalResult":"1"},"result":[{"idpId":"our-github","userId":"812"}]}`, answers: map[string]string{
		"POST /login/oauth/access_token":           `{"access_token":"ghu_made-up-token","token_type":"bearer"}`,
		"GET /user":                                `{"id":812}`,
		"GET /user/installations":                  `{"total_count":1,"installations":[{"id":17,"client_id":"Iv23fixture","account":{"id":42},"suspended_at":null}]}`,
		"GET /user/installations/17/repositories":  `{"total_count":1,"repositories":[` + shop + `]}`,
		"POST /app/installations/17/access_tokens": `{"token":"ghs_made-up-token","repository_selection":"selected","permissions":{"metadata":"read"},"repositories":[` + shop + `]}`,
	}}
	directory, gitHub := httptest.NewTLSServer(http.HandlerFunc(s.directory)), httptest.NewServer(http.HandlerFunc(s.gitHub))
	t.Cleanup(directory.Close)
	t.Cleanup(gitHub.Close)
	client, err := zitadel.New(directory.URL, "customers", func() (string, error) { return "fixture-token", nil }, directory.Client())
	if err != nil {
		t.Fatal(err)
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	app, err := customerapp.New(customerapp.Settings{
		AppID: 5, ClientID: "Iv23fixture", Slug: "made-up-app", ClientSecret: "made-up-client-secret",
		PrivateKey:    string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})),
		WebhookSecret: madeUpWebhookSecret, SignInProvider: "our-github",
	}, gitHub.URL, gitHub.URL, client)
	if err != nil {
		t.Fatal(err)
	}
	return s, app
}

// From the button to a connected repository, and until GitHub says that the App was removed.
func TestACustomerConnectsThroughTheRealApp(t *testing.T) {
	b := newBrowserFixture(t)
	fixtureExec(t, migrationDB(t), `DELETE FROM portal_repository_messages`) // no fixture empties it
	services, app := madeUpApp(t)
	if err := b.svc.LinkCustomerRepositories(app); err != nil {
		t.Fatal(err)
	}
	setFixturePortalFlags(t, b, repositoryFlags, []any{true, true})
	b.subject = customeridentity.DexSubject("ada", customeridentity.ZitadelConnectorID)
	b.finish(b.startInvited(b.subject, "client-ada", "client"))

	status, body, _ := b.postRepositories(repositoriesPath+"/connect", url.Values{})
	address, err := url.Parse(brokerHandoffAddress(t, body))
	if status != http.StatusOK || err != nil || address.Path != "/login/oauth/authorize" || address.Query().Get("client_id") != "Iv23fixture" {
		t.Fatalf("the button answered %d and leads to %v: %v", status, address, err)
	}
	status, _, headers := comeBack(b, url.Values{"state": {address.Query().Get("state")}, "code": {"one-time-code"}})
	if status != http.StatusSeeOther || !strings.Contains(mustPage(t, b, headers.Get("Location")), "ada/shop") {
		t.Fatalf("coming back answered %d", status)
	}
	if status, _, _ := b.postRepositories(repositoriesPath, url.Values{"repository": {"31"}}); status != http.StatusSeeOther {
		t.Fatalf("the pick answered %d", status)
	}
	if !strings.Contains(mustPage(t, b, repositoriesPath+"?lang=en"), "ada/shop") {
		t.Fatal("the page doesn't show the connected repository")
	}

	for range 2 { // the second one is a repetition
		if got := gitHubSends(t, b, http.MethodPost, firstMessage, installationEnded, madeUpWebhookSecret); got != http.StatusNoContent {
			t.Errorf("the message was answered with %d", got)
		}
	}
	if fixtureCount(t, "portal_repository_connections") != 0 || fixtureCount(t, "portal_repository_messages") != 1 {
		t.Error("the connection stayed, or a repetition was stored")
	}
	if services.tokens != 0 {
		t.Errorf("%d authorizations were not ended", services.tokens)
	}

	// Without the App, GitHub's answer leads on to its install page.
	services.answers["GET /user/installations"] = `{"total_count":0,"installations":[]}`
	_, body, _ = b.postRepositories(repositoriesPath+"/connect", url.Values{})
	if address, err = url.Parse(brokerHandoffAddress(t, body)); err != nil {
		t.Fatal(err)
	}
	status, body, _ = comeBack(b, url.Values{"state": {address.Query().Get("state")}, "code": {"one-time-code"}})
	if address, err = url.Parse(brokerHandoffAddress(t, body)); status != http.StatusOK || err != nil || address.Path != "/apps/made-up-app/installations/new" || services.tokens != 0 {
		t.Errorf("without the App: answered %d and leads to %v, %v", status, address, err)
	}

	services.links = `{"details":{}}`
	if status, body, _ := b.postRepositories(repositoriesPath+"/connect", url.Values{}); status != http.StatusConflict || !strings.Contains(body, "First link GitHub") {
		t.Errorf("without a linked account the button answered %d", status)
	}
}

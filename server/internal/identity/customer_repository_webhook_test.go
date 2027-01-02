package identity

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const madeUpWebhookSecret = "made-up-secret-for-messages-from-GitHub"

// gitHubSends delivers one message the way GitHub does: without a session, an Origin or a form token.
func gitHubSends(t *testing.T, b *browserFixture, method, delivery, body, secret string) int {
	t.Helper()
	request := httptest.NewRequest(method, b.site.URL+repositoryWebhookPath, strings.NewReader(body))
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-GitHub-Event", "installation")
	request.Header.Set("X-GitHub-Delivery", delivery)
	request.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	answer := httptest.NewRecorder()
	b.handler.ServeHTTP(answer, request)
	if answer.Header().Get("Set-Cookie") != "" {
		t.Error("a message started a session")
	}
	return answer.Code
}

const installationEnded = `{"action":"deleted","installation":{"id":17}}`

func TestGitHubEndsAConnection(t *testing.T) {
	b, ada, _ := repositoryMembers(t)
	if err := b.svc.LinkCustomerRepositories(&fakeRepositories{}); err != nil {
		t.Fatal(err)
	}
	// Taking access away works also while the page is off.
	setFixturePortalFlags(t, b, repositoryFlags, []any{true, false})
	if err := b.svc.connectRepository(t.Context(), ada, "client-ada", exampleRepository); err != nil {
		t.Fatal(err)
	}

	for name, refused := range map[string]struct {
		method, delivery, body, secret string
		want                           int
	}{
		"wrong secret":    {http.MethodPost, firstMessage, installationEnded, "another-secret-for-messages-from-GitHub", http.StatusBadRequest},
		"no number":       {http.MethodPost, "made-up", installationEnded, madeUpWebhookSecret, http.StatusBadRequest},
		"not readable":    {http.MethodPost, firstMessage, `{"action":"deleted"`, madeUpWebhookSecret, http.StatusBadRequest},
		"too large":       {http.MethodPost, firstMessage, installationEnded + strings.Repeat(" ", repositoryWebhookLimit), madeUpWebhookSecret, http.StatusBadRequest},
		"opened in a tab": {http.MethodGet, firstMessage, installationEnded, madeUpWebhookSecret, http.StatusNotFound},
	} {
		if got := gitHubSends(t, b, refused.method, refused.delivery, refused.body, refused.secret); got != refused.want {
			t.Errorf("%s: answered %d", name, got)
		}
	}
	connected(t, b, ada, "client-ada", exampleRepository)

	if got := gitHubSends(t, b, http.MethodPost, firstMessage, installationEnded, madeUpWebhookSecret); got != http.StatusNoContent {
		t.Errorf("the message was answered with %d", got)
	}
	connected(t, b, ada, "client-ada")
}

func TestAMessageThatIsNotStoredIsSentAgain(t *testing.T) {
	b, ada, _ := repositoryMembers(t)
	if err := b.svc.LinkCustomerRepositories(&fakeRepositories{}); err != nil {
		t.Fatal(err)
	}
	if err := b.svc.connectRepository(t.Context(), ada, "client-ada", exampleRepository); err != nil {
		t.Fatal(err)
	}
	fixtureExec(t, migrationDB(t), `ALTER TABLE portal_repository_messages RENAME TO portal_repository_messages_away`)
	got := gitHubSends(t, b, http.MethodPost, firstMessage, installationEnded, madeUpWebhookSecret)
	fixtureExec(t, migrationDB(t), `ALTER TABLE portal_repository_messages_away RENAME TO portal_repository_messages`)
	if got != http.StatusInternalServerError {
		t.Errorf("the message was answered with %d", got)
	}
	connected(t, b, ada, "client-ada", exampleRepository)
}

func TestNobodySendsMessagesWithoutTheApp(t *testing.T) {
	b, _, _ := repositoryMembers(t)
	if got := gitHubSends(t, b, http.MethodPost, firstMessage, installationEnded, madeUpWebhookSecret); got != http.StatusNotFound {
		t.Errorf("answered %d without the App", got)
	}
}

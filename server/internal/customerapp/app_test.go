package customerapp

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/devantler-tech/business-site/server/internal/zitadel"
)

// The page's own tests go through the whole App. These are the answers that they don't meet.
func TestAccountTellsNoneFromUnknown(t *testing.T) {
	directory := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("not readable"))
	}))
	defer directory.Close()
	client, err := zitadel.New(directory.URL, "customers", func() (string, error) { return "fixture-token", nil }, directory.Client())
	if err != nil {
		t.Fatal(err)
	}
	app := &App{settings: Settings{SignInProvider: "our-github"}, directory: client}
	if account, err := app.Account(t.Context(), customeridentity.DexSubject("ada", customeridentity.ZitadelConnectorID)); account != 0 || err == nil {
		t.Errorf("an unreadable answer counted as no linked account: %d, %v", account, err)
	}
	if account, err := app.Account(t.Context(), customeridentity.DexSubject("ada", customeridentity.PlatformConnectorID)); account != 0 || err != nil {
		t.Errorf("a sign-in outside the directory: %d, %v", account, err)
	}
}

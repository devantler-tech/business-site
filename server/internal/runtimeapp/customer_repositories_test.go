package runtimeapp

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/customerapp"
	"github.com/devantler-tech/business-site/server/internal/identity"
)

func customerAppFixture(t *testing.T) customerapp.Settings {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return customerapp.Settings{
		AppID: 5, ClientID: "Iv23fixture", Slug: "made-up-app", ClientSecret: "made-up-client-secret",
		PrivateKey:    string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})),
		WebhookSecret: strings.Repeat("made-up-", 5), SignInProvider: "our-github",
	}
}

func TestTheCustomerAppNeedsProductionAndTheDirectory(t *testing.T) {
	const key = "PORTAL_GITHUB_APP_PROJECTION_FILE"
	settings := withPortal(map[string]string{
		"PORTAL_IDENTITY_PROFILE": "production", key: "/private/customer-app",
		"PORTAL_ZITADEL_URL": "https://accounts.example.invalid", "PORTAL_ZITADEL_ORG_ID": "customers",
		"PORTAL_ZITADEL_TOKEN_PROJECTION_FILE": "/private/directory-token",
	})
	c, err := ReadConfig(settingsEnv(settings))
	if err != nil {
		t.Fatal("complete settings were refused")
	}
	if c.customerApp != settings[key] {
		t.Fatal("the App's file was accepted but not kept, so the portal would start without the App")
	}
	for name, change := range map[string]map[string]string{
		"a relative file": {key: "customer-app"},
		"no production":   {"PORTAL_IDENTITY_PROFILE": ""},
		"no directory":    {"PORTAL_ZITADEL_URL": "", "PORTAL_ZITADEL_ORG_ID": "", "PORTAL_ZITADEL_TOKEN_PROJECTION_FILE": ""},
	} {
		changed := withPortal(settings)
		for setting, value := range change {
			changed[setting] = value
		}
		if _, err := ReadConfig(settingsEnv(changed)); !errors.Is(err, ErrConfig) {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := ReadConfig(settingsEnv(map[string]string{key: "/private/customer-app"})); !errors.Is(err, ErrConfig) {
		t.Error("the App was accepted without a portal")
	}
	requireProjected(t, key)
}

func TestAnIncompleteCustomerAppStopsTheStart(t *testing.T) {
	directory := customerDirectoryConfig{url: "https://accounts.example.invalid", org: "customers", tokenFile: "/private/directory-token"}
	link := func(content []byte) error {
		return linkCustomerRepositories(identity.New(nil, nil, nil), directory, projectedIdentityFixture(t, content, 0400))
	}
	complete := customerAppFixture(t)
	content := func(app customerapp.Settings) []byte {
		raw, err := json.Marshal(app)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	if err := link(content(complete)); err != nil {
		t.Fatal("a complete App was refused")
	}
	for name, change := range map[string]func(*customerapp.Settings){
		"number":         func(a *customerapp.Settings) { a.AppID = 0 },
		"client":         func(a *customerapp.Settings) { a.ClientID = "" },
		"address":        func(a *customerapp.Settings) { a.Slug = "made-up/../app" },
		"key":            func(a *customerapp.Settings) { a.PrivateKey = "made-up-private-key" },
		"client secret":  func(a *customerapp.Settings) { a.ClientSecret = "" },
		"message secret": func(a *customerapp.Settings) { a.WebhookSecret = "short-made-up-secret" },
		"sign-in":        func(a *customerapp.Settings) { a.SignInProvider = "" },
	} {
		broken := complete
		change(&broken)
		if err := link(content(broken)); !errors.Is(err, ErrConfig) || strings.Contains(err.Error(), "made-up") {
			t.Errorf("an App without a usable %s gave %v", name, err)
		}
	}
	for name, raw := range map[string]string{"empty": "", "not an object": "[]", "unknown field": `{"appID2":5}`} {
		if err := link([]byte(raw)); !errors.Is(err, ErrConfig) {
			t.Errorf("a file that is %s gave %v", name, err)
		}
	}
}

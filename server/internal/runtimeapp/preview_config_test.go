package runtimeapp

import (
	"errors"
	"os"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
)

func retiredPreviewSettings() map[string]string {
	return map[string]string{
		"PORTAL_IDENTITY_PROFILE":              "preview",
		"PORTAL_DATABASE_URL":                  "postgres://portal_preview_web@preview-fixture.business-site-dev.svc.cluster.local:5432/portal_preview?sslmode=verify-full",
		"PORTAL_OIDC_ISSUER":                   "https://login.devantler.tech",
		"PORTAL_OIDC_CLIENT_ID":                "business-site-preview",
		"PORTAL_CALLBACK_URL":                  "https://dev.devantler.tech/callback",
		"PORTAL_CLIENT_SECRET_PROJECTION_FILE": "/run/webapp-inputs/preview-oidc-client-secret",
		"PORTAL_OPERATOR_SUBJECTS":             customeridentity.DexSubject("10001234567890", customeridentity.ZitadelConnectorID),
	}
}

func TestRetiredStandalonePreviewProfileCannotStart(t *testing.T) {
	settings := retiredPreviewSettings()
	cfg, err := ReadConfig(func(key string) string { return settings[key] })
	if !errors.Is(err, ErrConfig) || cfg != (Config{}) {
		t.Fatal("startup accepted the retired standalone preview settings")
	}
	current, err := ReadConfig(settingsEnv(withPortal(nil)))
	if err != nil {
		t.Fatal("could not load regular portal dependencies")
	}
	t.Setenv("PORTAL_IDENTITY_PROFILE", "preview")
	if _, err := IdentityProvider(t.Context(), current); err == nil {
		t.Fatal("the retired profile initialized an identity provider")
	}
}

func TestRetiredPortalSettingsAreIgnored(t *testing.T) {
	unsetPortalEnvironment(t)
	portal := withPortal(map[string]string{"PORTAL_IDENTITY_PROFILE": "production"})
	want, err := ReadConfig(settingsEnv(portal))
	if err != nil || want == (Config{}) {
		t.Fatal("ordinary configuration without retired settings failed")
	}
	input := settingsText(portal)
	for _, key := range []string{"PORTAL_CLIENT_PREVIEW_DATABASE_URL", "PORTAL_CLIENT_PREVIEW_DATABASE_CA", "PORTAL_SUPPORT_FLAG"} {
		t.Setenv(key, "old")
		input += key + "=ignored\n"
		portal[key] = "old"
		if got, err := ReadConfig(settingsEnv(portal)); err != nil || got != want {
			t.Fatal("a retired setting changed ordinary configuration")
		}
	}
	if err := ApplyPortalSettingsProjection(projectedIdentityFixture(t, []byte(input), 0440)); err != nil {
		t.Fatal("old projected settings blocked startup")
	}
	for key, value := range portal {
		if os.Getenv(key) != value {
			t.Fatal("the projection changed an ignored setting or lost a current one")
		}
	}
	if got, err := ReadConfig(os.Getenv); err != nil || got != want {
		t.Fatal("old projected settings changed ordinary configuration")
	}
}

func TestPrimaryDatabaseRejectsRetiredPracticeStorage(t *testing.T) {
	for _, dsn := range []string{
		retiredPreviewSettings()["PORTAL_DATABASE_URL"],
		"postgres://portal_web@db.example.invalid/portal_preview?sslmode=verify-full",
		"postgres://portal_preview_web@db.example.invalid/portal?sslmode=verify-full",
		"postgres://portal_web@db.business-site-dev.svc.cluster.local/portal?sslmode=verify-full",
	} {
		settings := withPortal(map[string]string{"PORTAL_DATABASE_URL": dsn})
		if cfg, err := ReadConfig(settingsEnv(settings)); !errors.Is(err, ErrConfig) || cfg != (Config{}) {
			t.Fatal("retired practice storage was accepted as the primary store")
		}
	}
}

func TestRetiredPreviewHostCannotServe(t *testing.T) {
	settings := withPortal(map[string]string{
		"PORTAL_IDENTITY_PROFILE": "production",
		"PORTAL_CALLBACK_URL":     "https://portal.devantler.tech/callback",
	})
	read := func(key string) string { return settings[key] }
	current, err := ReadConfig(read)
	if err != nil || !current.FitsPortalHost("portal.devantler.tech") {
		t.Fatal("the regular portal rejected its configured host")
	}
	for _, host := range []string{"dev.devantler.tech", "DEV.devantler.tech", "dev.devantler.tech."} {
		t.Run(host, func(t *testing.T) {
			settings["PORTAL_CALLBACK_URL"] = "https://" + host + "/callback"
			if dedicated, err := ReadConfig(read); err == nil && dedicated.FitsPortalHost(host) {
				t.Fatal("the retired preview host admitted a dedicated portal")
			}
			settings["PORTAL_CALLBACK_URL"] = "https://" + host + "/portal/callback"
			if shared, err := ReadConfig(read); err == nil && shared.FitsPortalHost("") {
				t.Fatal("the retired preview host admitted a shared portal")
			}
		})
	}
}

package runtimeapp

import (
	"errors"
	"maps"
	"testing"
)

func TestCompanyStripeConfigurationUsesSeparateProductionSettings(t *testing.T) {
	valid := fictionalDependencies()
	valid["PORTAL_IDENTITY_PROFILE"] = "production"
	valid["PORTAL_COMPANY_STRIPE_KEY_FILE"] = "/projected/company/key"
	valid["PORTAL_COMPANY_STRIPE_WEBHOOK_SECRET_FILE"] = "/projected/company/webhook"
	valid["PORTAL_COMPANY_STRIPE_TAX_RATE"] = "txr_fixture"
	// Having a sandbox does not require provisioning the ordinary card path.
	read := func(values map[string]string) (Config, error) {
		return ReadConfig(func(name string) string { return values[name] })
	}
	if cfg, err := read(valid); err != nil || !cfg.companyStripeRequired || cfg.companyStripe.keyFile != valid["PORTAL_COMPANY_STRIPE_KEY_FILE"] {
		t.Fatal("the complete sandbox was not admitted independently")
	}
	for name, extra := range map[string]map[string]string{
		"missing key":              {"PORTAL_COMPANY_STRIPE_KEY_FILE": ""},
		"relative endpoint secret": {"PORTAL_COMPANY_STRIPE_WEBHOOK_SECRET_FILE": "relative"},
		"missing tax rate":         {"PORTAL_COMPANY_STRIPE_TAX_RATE": ""},
		"malformed tax rate":       {"PORTAL_COMPANY_STRIPE_TAX_RATE": "automatic"},
		"shared file":              {"PORTAL_COMPANY_STRIPE_WEBHOOK_SECRET_FILE": "/projected/company/key"},
		"shared customer secret file": {
			"PORTAL_STRIPE_KEY_FILE": "/projected/customer/key", "PORTAL_STRIPE_WEBHOOK_SECRET_FILE": "/projected/company/webhook",
			"PORTAL_STRIPE_TAX_RATE": "txr_customer",
		},
	} {
		t.Run(name, func(t *testing.T) {
			values := maps.Clone(valid)
			maps.Copy(values, extra)
			cfg, err := read(values)
			if err != nil || cfg.database != valid["PORTAL_DATABASE_URL"] || !cfg.companyStripeRequired ||
				cfg.companyStripe != (companyStripeConfig{}) {
				t.Fatal("invalid sandbox settings must pause checkout and keep the production portal configured")
			}
			if cfg.cards.keyFile != values["PORTAL_STRIPE_KEY_FILE"] {
				t.Fatal("sandbox misconfiguration changed the customer card setup")
			}
		})
	}
	for _, profile := range []string{"preview", "staging", ""} {
		values := maps.Clone(valid)
		values["PORTAL_IDENTITY_PROFILE"] = profile
		if _, err := read(values); !errors.Is(err, ErrConfig) {
			t.Errorf("sandbox inputs were accepted for profile %q", profile)
		}
	}
}

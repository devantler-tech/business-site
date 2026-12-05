package runtimeapp

import "testing"

func TestCompanyStripeConfigurationUsesSeparateProductionSettings(t *testing.T) {
	valid := fictionalDependencies()
	valid["PORTAL_IDENTITY_PROFILE"] = "production"
	valid["PORTAL_COMPANY_STRIPE_KEY_FILE"] = "/projected/company/key"
	valid["PORTAL_COMPANY_STRIPE_WEBHOOK_SECRET_FILE"] = "/projected/company/webhook"
	valid["PORTAL_COMPANY_STRIPE_TAX_RATE"] = "txr_fixture"
	// Having a sandbox does not require provisioning the ordinary card path.
	read := func(values map[string]string) (Config, error) {
		t.Helper()
		return ReadConfig(func(name string) string { return values[name] })
	}
	if cfg, err := read(valid); err != nil || cfg.companyStripe.keyFile != valid["PORTAL_COMPANY_STRIPE_KEY_FILE"] {
		t.Fatal("the complete sandbox was not admitted independently")
	}
	for name, extra := range map[string]map[string]string{
		"missing key":              {"PORTAL_COMPANY_STRIPE_KEY_FILE": ""},
		"relative endpoint secret": {"PORTAL_COMPANY_STRIPE_WEBHOOK_SECRET_FILE": "relative"},
		"missing tax rate":         {"PORTAL_COMPANY_STRIPE_TAX_RATE": ""},
		"preview":                  {"PORTAL_IDENTITY_PROFILE": "preview"},
		"shared file":              {"PORTAL_COMPANY_STRIPE_WEBHOOK_SECRET_FILE": "/projected/company/key"},
		"shared customer secret file": {
			"PORTAL_STRIPE_KEY_FILE": "/projected/customer/key", "PORTAL_STRIPE_WEBHOOK_SECRET_FILE": "/projected/company/webhook",
			"PORTAL_STRIPE_TAX_RATE": "txr_customer",
		},
	} {
		t.Run(name, func(t *testing.T) {
			values := make(map[string]string, len(valid)+len(extra))
			for key, value := range valid {
				values[key] = value
			}
			for key, value := range extra {
				values[key] = value
			}
			if _, err := read(values); err == nil {
				t.Fatal("unsafe or incomplete sandbox was admitted")
			}
		})
	}
}

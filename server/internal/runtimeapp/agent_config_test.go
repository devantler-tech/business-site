package runtimeapp

import (
	"errors"
	"fmt"
	"testing"
)

// Machine access is optional, paired, scoped to this issuer, and never accepts
// a browser audience, unknown grants, or money/deletion powers at startup.
func TestAgentConfigurationRefusesUnsafeAuthority(t *testing.T) {
	const subject = "ChVidXNpbmVzcy1wb3J0YWwtYWdlbnQ"
	policy := func(issuer, grants string) string {
		return fmt.Sprintf(`[{"issuer":%q,"subject":%q,"grants":%s}]`, issuer, subject, grants)
	}
	for name, extra := range map[string]map[string]string{
		"audience only":    {"PORTAL_AGENT_AUDIENCE": "business-portal-agent"},
		"subjects only":    {"PORTAL_AGENT_SUBJECTS": policy("https://login.example.invalid", `[]`)},
		"browser audience": {"PORTAL_AGENT_AUDIENCE": "business-portal", "PORTAL_AGENT_SUBJECTS": policy("https://login.example.invalid", `[]`)},
		"other issuer":     {"PORTAL_AGENT_AUDIENCE": "business-portal-agent", "PORTAL_AGENT_SUBJECTS": policy("https://other.example.invalid", `[]`)},
		"unknown grant":    {"PORTAL_AGENT_AUDIENCE": "business-portal-agent", "PORTAL_AGENT_SUBJECTS": policy("https://login.example.invalid", `["anything.write"]`)},
		"money grant":      {"PORTAL_AGENT_AUDIENCE": "business-portal-agent", "PORTAL_AGENT_SUBJECTS": policy("https://login.example.invalid", `["payments.refund"]`)},
		"deletion grant":   {"PORTAL_AGENT_AUDIENCE": "business-portal-agent", "PORTAL_AGENT_SUBJECTS": policy("https://login.example.invalid", `["customers.delete"]`)},
		"empty list":       {"PORTAL_AGENT_AUDIENCE": "business-portal-agent", "PORTAL_AGENT_SUBJECTS": `[]`},
		"extra property":   {"PORTAL_AGENT_AUDIENCE": "business-portal-agent", "PORTAL_AGENT_SUBJECTS": `[{"issuer":"https://login.example.invalid","subject":"ChVidXNpbmVzcy1wb3J0YWwtYWdlbnQ","operator":true}]`},
		"duplicate grant":  {"PORTAL_AGENT_AUDIENCE": "business-portal-agent", "PORTAL_AGENT_SUBJECTS": policy("https://login.example.invalid", `["invitations.create","invitations.create"]`)},
		"duplicate field":  {"PORTAL_AGENT_AUDIENCE": "business-portal-agent", "PORTAL_AGENT_SUBJECTS": `[{"issuer":"https://login.example.invalid","subject":"ChVidXNpbmVzcy1wb3J0YWwtYWdlbnQ","grants":["invitations.create"],"grants":[]}]`},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ReadConfig(settingsEnv(withPortal(extra))); !errors.Is(err, ErrConfig) {
				t.Fatal("unsafe machine configuration was accepted or disclosed details")
			}
		})
	}
	if _, err := ReadConfig(settingsEnv(map[string]string{"PORTAL_AGENT_AUDIENCE": "business-portal-agent", "PORTAL_AGENT_SUBJECTS": policy("https://broker.example.invalid", `[]`)})); !errors.Is(err, ErrConfig) {
		t.Fatal("machine access without a portal was accepted")
	}
	for _, grants := range []string{`[]`, `["invitations.create"]`, `["members.deactivate","members.reactivate"]`} {
		if _, err := ReadConfig(settingsEnv(withPortal(map[string]string{"PORTAL_AGENT_AUDIENCE": "business-portal-agent", "PORTAL_AGENT_SUBJECTS": policy("https://login.example.invalid", grants)}))); err != nil {
			t.Fatal("valid bounded machine configuration was refused")
		}
	}
	for _, trial := range []struct {
		name, audience string
		valid          bool
	}{
		{"separate viewer audience", `"business-portal-viewer"`, true},
		{"browser audience override", `"business-portal"`, false},
		{"empty audience override", `""`, false},
		{"null audience override", `null`, false},
		{"list audience override", `["business-portal-viewer"]`, false},
	} {
		t.Run(trial.name, func(t *testing.T) {
			raw := fmt.Sprintf(`[{"issuer":"https://login.example.invalid","subject":%q,"audience":%s,"grants":["portal.view"]}]`, subject, trial.audience)
			_, err := ReadConfig(settingsEnv(withPortal(map[string]string{
				"PORTAL_AGENT_AUDIENCE": "business-portal-agent", "PORTAL_AGENT_SUBJECTS": raw,
			})))
			if (trial.valid && err != nil) || (!trial.valid && !errors.Is(err, ErrConfig)) {
				t.Fatal("unexpected admission for the machine subject's audience")
			}
		})
	}
	requireProjected(t, "PORTAL_AGENT_AUDIENCE", "PORTAL_AGENT_SUBJECTS")
}

func TestWorkerConfigurationRequiresPortalAndClosedPolicy(t *testing.T) {
	for _, raw := range []string{`null`, `[{"subject":"worker","grants":["invitations.create"]}]`} {
		if _, err := ReadConfig(settingsEnv(withPortal(map[string]string{"PORTAL_WORKER_SUBJECTS": raw}))); !errors.Is(err, ErrConfig) {
			t.Fatal("invalid worker policy was accepted")
		}
	}
	if _, err := ReadConfig(settingsEnv(map[string]string{"PORTAL_WORKER_SUBJECTS": "[]"})); !errors.Is(err, ErrConfig) {
		t.Fatal("worker policy without a portal was accepted")
	}
	if _, err := ReadConfig(settingsEnv(withPortal(map[string]string{"PORTAL_WORKER_SUBJECTS": "[]"}))); err != nil {
		t.Fatal("explicitly empty worker policy was refused")
	}
	requireProjected(t, "PORTAL_WORKER_SUBJECTS")
}

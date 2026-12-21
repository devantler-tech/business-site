package runtimeapp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/identity"
)

func TestCustomerAccountRemovalConfigurationRequiresCompleteProductionInputs(t *testing.T) {
	keys := []string{
		"PORTAL_ACCOUNT_REMOVAL_GUARD_PROJECTION_FILE",
		"PORTAL_ACCOUNT_REMOVAL_WRITER_PROJECTION_FILE",
		"PORTAL_ACCOUNT_REMOVAL_JOURNAL_PROJECTION_FILE",
	}
	settings := withPortal(map[string]string{
		"PORTAL_IDENTITY_PROFILE":              "production",
		"PORTAL_ZITADEL_URL":                   "https://accounts.example.invalid",
		"PORTAL_ZITADEL_ORG_ID":                "customers",
		"PORTAL_ZITADEL_TOKEN_PROJECTION_FILE": "/private/directory-token",
		keys[0]:                                "/private/removal-guard",
		keys[1]:                                "/private/removal-writer",
		keys[2]:                                "/private/removal-journal",
	})
	if _, err := ReadConfig(settingsEnv(settings)); err != nil {
		t.Fatal("complete removal inputs were refused")
	}
	tests := map[string]struct{ key, value string }{
		"missing guard":         {keys[0], ""},
		"missing writer":        {keys[1], ""},
		"missing journal":       {keys[2], ""},
		"relative projection":   {keys[0], "relative"},
		"reused projection":     {keys[1], settings[keys[0]]},
		"directory token reuse": {keys[1], settings["PORTAL_ZITADEL_TOKEN_PROJECTION_FILE"]},
		"missing profile":       {"PORTAL_IDENTITY_PROFILE", ""},
		"standalone preview":    {"PORTAL_IDENTITY_PROFILE", "preview"},
	}
	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			env := withPortal(settings)
			env[change.key] = change.value
			if _, err := ReadConfig(settingsEnv(env)); !errors.Is(err, ErrConfig) {
				t.Fatal("unsafe removal configuration was accepted")
			}
		})
	}
	requireProjected(t, keys...)
}

func TestCustomerAccountRemovalDoesNotLinkWithForeignGuardOrInvalidJournal(t *testing.T) {
	const guard = `{
		"issuer":"https://accounts.example.invalid","customerOrganization":"customers",
		"instance":"fixture","signingKey":"fixture-signing-value","readerToken":"fixture-reader",
		"registration":{"targetId":"grant-guard","endpoint":"https://guard.example.invalid/check"}
	}`
	const writer = `{"controlId":"removal-service","token":"fixture-writer"}`
	const journal = `{
		"account":"0123456789abcdef0123456789abcdef","bucket":"journal-fixture","namespace":"fixture",
		"accessKeyId":"fixture-access","secretAccessKey":"fixture-secret",
		"indexKey":"0101010101010101010101010101010101010101010101010101010101010101",
		"envelopeKey":"0202020202020202020202020202020202020202020202020202020202020202"
	}`
	directory := customerDirectoryConfig{
		url:       "https://accounts.example.invalid",
		org:       "customers",
		tokenFile: projectedIdentityFixture(t, []byte("fixture-directory"), 0400),
	}
	for _, trial := range []struct {
		name, guard, writer, journal string
		valid                        bool
	}{
		{"configured", guard, writer, journal, true},
		{"foreign organization", strings.Replace(guard, `"customers"`, `"other"`, 1), writer, journal, false},
		{"foreign identity provider", strings.Replace(guard, "accounts.example.invalid", "foreign.example.invalid", 1), writer, journal, false},
		{"missing control identity", guard, `{"token":"fixture-writer"}`, journal, false},
		{"unsafe writer token", guard, `{"controlId":"removal-service","token":"with space"}`, journal, false},
		{"missing journal credentials", guard, writer, strings.Replace(journal, "fixture-secret", "", 1), false},
		{"invalid journal key", guard, writer, strings.Replace(journal, strings.Repeat("02", 32), "short", 1), false},
		{"reused journal key", guard, writer, strings.Replace(journal, strings.Repeat("02", 32), strings.Repeat("01", 32), 1), false},
		{"journal trailing object", guard, writer, journal + `{}`, false},
		{"journal unknown field", guard, writer, strings.Replace(journal, `"bucket":`, `"endpoint":"/","bucket":`, 1), false},
		{"restore field in live journal", guard, writer, strings.Replace(journal, `"bucket":`, `"sessionToken":null,"bucket":`, 1), false},
	} {
		t.Run(trial.name, func(t *testing.T) {
			config := customerRemovalConfig{
				guard:   projectedIdentityFixture(t, []byte(trial.guard), 0400),
				writer:  projectedIdentityFixture(t, []byte(trial.writer), 0400),
				journal: projectedIdentityFixture(t, []byte(trial.journal), 0400),
			}
			foundation := identity.New(nil, nil, nil)
			if err := linkCustomerDirectory(foundation, directory); err != nil {
				t.Fatal("fictional customer directory was refused")
			}
			if err := linkCustomerRemoval(foundation, directory, config); (err == nil) != trial.valid {
				t.Fatalf("unexpected removal setup result: %v", err)
			}
		})
	}
	t.Run("protected restore binds the journal scope", func(t *testing.T) {
		scope := sha256.Sum256([]byte("0123456789abcdef0123456789abcdef/journal-fixture/fixture"))
		digest := hex.EncodeToString(scope[:])
		file := projectedIdentityFixture(t, []byte(journal), 0400)
		if _, err := readCustomerRemovalJournal(file, digest, ""); err != nil {
			t.Fatal("journal was refused for the independently supplied scope")
		}
		foreign := strings.Replace(journal, `"namespace":"fixture"`, `"namespace":"foreign"`, 1)
		file = projectedIdentityFixture(t, []byte(foreign), 0400)
		if _, err := readCustomerRemovalJournal(file, digest, ""); !errors.Is(err, ErrConfig) {
			t.Fatal("journal was accepted for a different scope")
		}
	})
}

func TestCustomerRemovalTemporaryJournalIsBoundToTheRestore(t *testing.T) {
	const namespace = "portal-recovery-7633"
	now := time.Now().UTC()
	input := restoredRemovalJournalProjection{
		customerRemovalJournalProjection: customerRemovalJournalProjection{
			Account: "0123456789abcdef0123456789abcdef", Bucket: "journal-fixture", Namespace: namespace,
			Access: "fixture-access", Secret: "fixture-secret",
			IndexKey: strings.Repeat("01", 32), EnvelopeKey: strings.Repeat("02", 32),
		},
		SessionToken: "fixture-session", ExpiresAt: now.Add(20 * time.Minute),
	}
	auth, err := input.credentials(namespace, now)
	if err != nil || auth.AccessKeyID != input.Access || auth.SecretAccessKey != input.Secret ||
		auth.SessionToken != input.SessionToken || !auth.CanExpire || !auth.Expires.Equal(input.ExpiresAt) {
		t.Fatal("the restore did not receive its expiring storage credential")
	}
	for _, trial := range []struct {
		name, restoreNamespace, scope string
		change                        func(*restoredRemovalJournalProjection)
		want                          bool
	}{
		{name: "matching restore", restoreNamespace: namespace, scope: input.scope(), want: true},
		{name: "web or registration", scope: input.scope()},
		{name: "foreign restore", restoreNamespace: "portal-recovery-7634", scope: input.scope()},
		{name: "unapproved scope", restoreNamespace: namespace, scope: strings.Repeat("a", 64)},
		{name: "missing scope", restoreNamespace: namespace},
		{name: "missing token", restoreNamespace: namespace, scope: input.scope(), change: func(p *restoredRemovalJournalProjection) {
			p.SessionToken = ""
		}},
		{name: "missing expiration", restoreNamespace: namespace, scope: input.scope(), change: func(p *restoredRemovalJournalProjection) {
			p.ExpiresAt = time.Time{}
		}},
		{name: "expired", restoreNamespace: namespace, scope: input.scope(), change: func(p *restoredRemovalJournalProjection) {
			p.ExpiresAt = now.Add(-time.Minute)
		}},
	} {
		t.Run(trial.name, func(t *testing.T) {
			projection := input
			if trial.change != nil {
				trial.change(&projection)
			}
			data, err := json.Marshal(projection)
			if err != nil {
				t.Fatal(err)
			}
			file := projectedIdentityFixture(t, data, 0400)
			if _, err := readCustomerRemovalJournal(file, trial.scope, trial.restoreNamespace); (err == nil) != trial.want {
				t.Fatal("temporary journal admission did not match the held restore")
			}
		})
	}
}

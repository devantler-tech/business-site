package runtimeapp

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/identity"
)

func TestMailConfigIsOptionalAndStrict(t *testing.T) {
	env := func(values map[string]string) func(string) string {
		return func(name string) string { return values[name] }
	}
	if c, err := readMailConfig(env(nil)); err != nil || c != (mailConfig{}) {
		t.Fatal("absent mail configuration was not empty", err)
	}
	files := map[string]string{"PORTAL_SMTP_USERNAME_FILE": "/run/webapp-inputs/smtp-username", "PORTAL_SMTP_PASSWORD_FILE": "/run/webapp-inputs/smtp-password"}
	c, err := readMailConfig(env(files))
	if err != nil || c.addr != "email-smtp.eu-central-1.amazonaws.com:587" || c.from != "no-reply@devantler.tech" {
		t.Fatalf("defaults differ: %+v %v", c, err)
	}
	const reviewFile = "/run/webapp-inputs/trustpilot-afs-address"
	with := func(k, v string) map[string]string {
		m := map[string]string{}
		for key, value := range files {
			m[key] = value
		}
		m[k] = v
		return m
	}
	if c, err := readMailConfig(env(with("PORTAL_TRUSTPILOT_AFS_ADDRESS_FILE", reviewFile))); err != nil || c.reviewAddressFile != reviewFile {
		t.Fatal("the projected review address was not configured", err)
	}
	if c, err := readMailConfig(env(with("PORTAL_OPERATOR_MAIL", "operator@example.invalid"))); err != nil || c.operator != "operator@example.invalid" {
		t.Fatal("the operator's address was not configured", err)
	}
	for name, values := range map[string]map[string]string{
		"named operator":            with("PORTAL_OPERATOR_MAIL", "Operator <operator@example.invalid>"),
		"operator without a sender": {"PORTAL_OPERATOR_MAIL": "operator@example.invalid"},
		"username without password": {"PORTAL_SMTP_USERNAME_FILE": "/u"},
		"password without username": {"PORTAL_SMTP_PASSWORD_FILE": "/p"},
		"relative files":            {"PORTAL_SMTP_USERNAME_FILE": "u", "PORTAL_SMTP_PASSWORD_FILE": "p"},
		"server without files":      {"PORTAL_SMTP_ADDR": "email-smtp.eu-central-1.amazonaws.com:587"},
		"implicit TLS port":         with("PORTAL_SMTP_ADDR", "email-smtp.eu-central-1.amazonaws.com:465"),
		"server without port":       with("PORTAL_SMTP_ADDR", "email-smtp.eu-central-1.amazonaws.com"),
		"named sender":              with("PORTAL_MAIL_FROM", "Devantler <no-reply@devantler.tech>"),
		"not an address":            with("PORTAL_MAIL_FROM", "no-reply"),
		"review address alone":      {"PORTAL_TRUSTPILOT_AFS_ADDRESS_FILE": reviewFile},
		"relative review file":      with("PORTAL_TRUSTPILOT_AFS_ADDRESS_FILE", "trustpilot-afs-address"),
	} {
		if _, err := readMailConfig(env(values)); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if _, err := ReadConfig(env(files)); err == nil {
		t.Fatal("mail configured without a portal")
	}
	if stop, err := startMail(nil, mailConfig{}); err != nil || stop == nil {
		t.Fatal(err)
	}
	if _, err := startMail(nil, mailConfig{usernameFile: filepath.Join(t.TempDir(), "absent"), passwordFile: "/absent", addr: "email-smtp.eu-central-1.amazonaws.com:587", from: "no-reply@devantler.tech"}); err == nil {
		t.Fatal("a missing credential file started mail")
	}
}

func TestUnavailableReviewAddressKeepsTransactionalMail(t *testing.T) {
	dir := t.TempDir()
	cfg := mailConfig{
		usernameFile: filepath.Join(dir, "sender"),
		passwordFile: filepath.Join(dir, "password"),
		addr:         "127.0.0.1:587",
		from:         "sender@example.invalid",
	}
	for _, file := range []string{cfg.usernameFile, cfg.passwordFile} {
		if err := os.WriteFile(file, []byte("fixture-mail-credential"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	var events bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&events, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	const invalidAddress = "fixture-review@example.invalid"
	for _, name := range []string{"missing", "malformed"} {
		t.Run(name, func(t *testing.T) {
			events.Reset()
			cfg.reviewAddressFile = filepath.Join(dir, name)
			if name == "malformed" {
				if err := os.WriteFile(cfg.reviewAddressFile, []byte(invalidAddress), 0600); err != nil {
					t.Fatal(err)
				}
			}
			// A closed foundation registers the sender without contacting SMTP.
			foundation := &identity.Foundation{}
			stop, err := startMail(foundation, cfg)
			if err != nil || stop == nil {
				t.Fatal("the unavailable review address stopped transactional mail", err)
			}
			stop()
			if err := foundation.SendQueuedMail(t.Context()); err != nil {
				t.Fatal("transactional sender was not registered", err)
			}
			if lines := events.String(); !strings.Contains(lines, "review invitation delivery is unavailable") ||
				strings.Contains(lines, invalidAddress) || strings.Contains(lines, cfg.reviewAddressFile) {
				t.Fatal("expected a warning without private destination details")
			}
		})
	}
}

func TestMailConfigSelectsCompleteSESWorkloadIdentity(t *testing.T) {
	values := map[string]string{
		"PORTAL_SES_REGION":                  "eu-central-1",
		"PORTAL_SES_ROLE_ARN":                "arn:aws:iam::123456789012:role/test-sender",
		"PORTAL_SES_TOKEN_FILE":              filepath.Join(t.TempDir(), "projected-token"),
		"PORTAL_TRUSTPILOT_AFS_ADDRESS_FILE": "/projected-review",
	}
	getenv := func(name string) string { return values[name] }
	c, err := readMailConfig(getenv)
	if err != nil || c.sesRegion != values["PORTAL_SES_REGION"] || c.sesRoleARN != values["PORTAL_SES_ROLE_ARN"] ||
		c.sesTokenFile != values["PORTAL_SES_TOKEN_FILE"] || c.from != "no-reply@devantler.tech" || c.addr != "" ||
		c.reviewAddressFile != "/projected-review" {
		t.Fatalf("SES configuration differs: %+v %v", c, err)
	}
	if _, err := c.newSender(); err == nil {
		t.Fatal("SES started without its projected token")
	}
	if err := os.WriteFile(c.sesTokenFile, []byte("fixture-token"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.newSender(); err != nil {
		t.Fatalf("SES did not start with the confined token projection: %v", err)
	}
	for key, badValue := range map[string]string{
		"PORTAL_SES_REGION":         "https://example.invalid",
		"PORTAL_SES_ROLE_ARN":       "arn:aws:iam::123456789012:user/test-sender",
		"PORTAL_SES_TOKEN_FILE":     "relative-token",
		"PORTAL_SMTP_USERNAME_FILE": "/smtp-username",
		"PORTAL_SMTP_PASSWORD_FILE": "/smtp-password",
		"PORTAL_SMTP_ADDR":          "example.invalid:587",
	} {
		old := values[key]
		values[key] = badValue
		if _, err := readMailConfig(getenv); err == nil {
			t.Errorf("invalid or mixed setting %s was accepted", key)
		}
		values[key] = old
	}
	for _, key := range []string{"PORTAL_SES_REGION", "PORTAL_SES_ROLE_ARN", "PORTAL_SES_TOKEN_FILE"} {
		old := values[key]
		delete(values, key)
		if _, err := readMailConfig(getenv); err == nil {
			t.Errorf("SES accepted configuration missing %s", key)
		}
		values[key] = old
	}
}

package identity

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/devantler-tech/business-site/server/internal/mail/fixture"
)

// TestEveryPortalMailIsDesignedInItsLanguage sends the portal's own templates
// through the real sender. Set PORTAL_MAIL_PREVIEW_DIR to keep the designed
// views as HTML files for a visual check; the data is fictional.
func TestEveryPortalMailIsDesignedInItsLanguage(t *testing.T) {
	receiver := fixture.Start(t, true, "250 queued")
	sender, err := mail.New(receiver.Addr, fixture.Username, fixture.Password, mail.DefaultFrom, receiver.Roots)
	if err != nil {
		t.Fatal(err)
	}
	const reference = "7f3a9c0e5d1b4826"
	previews := os.Getenv("PORTAL_MAIL_PREVIEW_DIR")
	logo, err := os.ReadFile("../mail/logo.png")
	if err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{"da", "en"} {
		portal := "https://portal.devantler.tech/sign-in?lang=" + lang
		order := orderMail{
			OrderID: reference, Placed: "2026-12-22 12:00", Collection: "card", CardPaymentMethods: "Visa/Mastercard, MobilePay",
			BaseOneTimeDKK: 6000, OneTimeDKK: 6000, BaseMonthlyDKK: 300, MonthlyDKK: 300, MonthlyStart: "2027-01-01",
			Scope: "Fictional website with <b>five</b> pages.\nContact form.", Deliverables: "Website\nHosting",
			WorkStartsFrom: "2027-01-06", WithdrawUntil: "2027-01-05", Portal: portal, Terms: "https://devantler.tech/terms/",
			Acceptance: reference, ProposalVersion: 1, ProposalHash: strings.Repeat("a1", 32), TermsHash: strings.Repeat("b2", 32),
			TermsText: strings.Repeat("Fictional terms paragraph for the preview only.\n\n", 120), ProducerFormat: 1, Withdrawn: "2026-12-23 09:00", WithdrawalName: "Fictional Client",
		}
		messages := map[string]mail.Message{
			"workspace-invitation": workspaceInvitationNotice{recipient: "x@example.invalid", lang: lang, signIn: "https://portal.devantler.tech/sign-in"}.message([]byte("x"), "Fictional Workspace"),
			"hosting-receipt":      hostingNoticeReceipt{reportID: reference, locale: lang, recipient: "x@example.invalid"}.message(),
			"hosting-outcome":      hostingNoticeOutcome{reportID: reference, locale: lang, recipient: "x@example.invalid", outcome: "restriction", redress: "Reply to this decision.", revision: 1}.message(),
			"hosting-statement": hostingNoticeRecipient{Workspace: "Fictional Workspace", Email: "x@example.invalid"}.statement(reference, lang,
				hostingNoticeDecision{Revision: 1, Measure: "Page removed.", Facts: "Fictional facts.", Basis: "Fictional term.", Redress: "Reply to this decision."}),
		}
		for _, kind := range []string{"order-confirmation", "withdrawal-receipt"} {
			var body strings.Builder
			if err := mailTemplates.ExecuteTemplate(&body, kind+"-"+lang, order); err != nil {
				t.Fatal(err)
			}
			messages[kind] = mail.Message{ID: kind, To: "x@example.invalid", Subject: mailSubjects[kind+"-"+lang], Body: body.String()}
		}
		for name, message := range messages {
			if err := sender.Send(t.Context(), message); err != nil {
				t.Fatal(name, err)
			}
			received := receiver.Messages()
			text, designed, _, err := received[len(received)-1].Bodies()
			if err != nil || text != message.Body {
				t.Errorf("%s-%s: the plain text changed: %v", name, lang, err)
			}
			if !strings.Contains(designed, `<html lang="`+lang+`">`) || strings.Contains(designed, "<b>five") {
				t.Errorf("%s-%s: wrong language or unescaped text", name, lang)
			}
			hasButton := strings.Contains(designed, `class="button"`)
			if wants := name == "order-confirmation" || name == "workspace-invitation"; hasButton != wants {
				t.Errorf("%s-%s: button shown is %t, want %t", name, lang, hasButton, wants)
			}
			if previews != "" {
				page := strings.ReplaceAll(designed, "cid:logo@devantler.tech", "data:image/png;base64,"+base64.StdEncoding.EncodeToString(logo))
				if err := os.WriteFile(filepath.Join(previews, name+"-"+lang+".html"), []byte(page), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

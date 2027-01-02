package identity

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/devantler-tech/business-site/server/internal/mail/fixture"
)

// designedMail returns a function that sends a message through the real sender and
// returns the received plain text and designed view.
func designedMail(t *testing.T) func(mail.Message) (text, designed string) {
	t.Helper()
	receiver := fixture.Start(t, true, "250 queued")
	sender, err := mail.New(receiver.Addr, fixture.Username, fixture.Password, mail.DefaultFrom, receiver.Roots)
	if err != nil {
		t.Fatal(err)
	}
	return func(message mail.Message) (string, string) {
		t.Helper()
		if err := sender.Send(t.Context(), message); err != nil {
			t.Fatal(message.ID, err)
		}
		received := receiver.Messages()
		text, designed, _, err := received[len(received)-1].Bodies()
		if err != nil {
			t.Fatal(message.ID, err)
		}
		return text, designed
	}
}

// TestEveryPortalMailIsDesignedInItsLanguage sends the portal's own templates
// through the real sender. Set PORTAL_MAIL_PREVIEW_DIR to keep the designed
// views as HTML files for a visual check; the data is fictional.
func TestEveryPortalMailIsDesignedInItsLanguage(t *testing.T) {
	send := designedMail(t)
	const reference = "7f3a9c0e5d1b4826"
	previews := os.Getenv("PORTAL_MAIL_PREVIEW_DIR")
	logo, err := os.ReadFile("../mail/logo.png")
	if err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{"da", "en"} {
		portal := "https://portal.devantler.tech/sign-in?lang=" + lang + "&request=" + proposalRequestID
		order := orderMail{
			OrderID: reference, Placed: danishTime(time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC), lang), Collection: "card", CardPaymentMethods: "Visa/Mastercard, MobilePay",
			BaseOneTimeDKK: 6000, OneTimeDKK: 6000, BaseMonthlyDKK: 300, MonthlyDKK: 300, MonthlyStart: "2027-01-01", VATSuffix: saleVAT{Treatment: vatDanish}.mailSuffix(lang, false),
			Scope: "Fictional website with <b>five</b> pages.\nContact form.", Deliverables: "Website\nHosting",
			WorkStartsFrom: "2027-01-06", WithdrawUntil: "2027-01-05", Portal: portal, Terms: "https://devantler.tech/terms/",
			Acceptance: reference, ProposalVersion: 1, ProposalHash: strings.Repeat("a1", 32), TermsHash: strings.Repeat("b2", 32),
			TermsText: strings.Repeat("Fictional terms paragraph for the preview only.\n\n", 120), ProducerFormat: 1, Withdrawn: danishTime(time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC), lang), WithdrawalName: "Fictional Client",
		}
		messages := map[string]mail.Message{
			"workspace-invitation": workspaceInvitationNotice{recipient: "x@example.invalid", lang: lang, signIn: "https://portal.devantler.tech/sign-in"}.message([]byte("x"), "Fictional Workspace"),
			"hosting-receipt":      hostingNoticeReceipt{reportID: reference, locale: lang, recipient: "x@example.invalid"}.message(),
			"hosting-outcome":      hostingNoticeOutcome{reportID: reference, locale: lang, recipient: "x@example.invalid", outcome: "restriction", redress: "Reply to this decision.", revision: 1}.message(),
			"hosting-statement": hostingNoticeRecipient{Workspace: "Fictional Workspace", Email: "x@example.invalid"}.statement(reference, lang,
				hostingNoticeDecision{Revision: 1, Measure: "Page removed.", Facts: "Fictional facts.", Basis: "Fictional term.", Redress: "Reply to this decision."}),
		}
		offer := offerMail{Request: reference, Lang: lang, Event: 1}
		messages["offer"] = offer.message("https://portal.devantler.tech", "x@example.invalid")
		offer.Updated = true
		messages["offer-update"] = offer.message("https://portal.devantler.tech", "x@example.invalid")
		for kind := range progressMailTexts {
			messages["progress-"+kind] = progressMail{Request: reference, Lang: lang, Kind: kind}.message("https://portal.devantler.tech", "x@example.invalid")
		}
		messages["code"] = codeMail{Request: reference, Lang: lang, Event: 1, Until: time.Date(2027, 1, 29, 12, 0, 0, 0, time.UTC)}.message("https://portal.devantler.tech", "x@example.invalid")
		if lang == "da" { // The operator's emails are only in Danish.
			for kind := range operatorMailTexts {
				messages["operator-"+kind] = operatorMail{Kind: kind, Request: reference}.message("https://portal.devantler.tech", "x@example.invalid")
			}
			for _, reports := range [][]string{{reference}, {reference, reference}} {
				for _, kind := range []reportKind{problemReport, hostingReport} {
					messages["operator-"+string(kind)+"-"+strconv.Itoa(len(reports))] = reportMail{Kind: kind, Reports: reports}.message("https://portal.devantler.tech", "x@example.invalid")
				}
			}
		}
		messages["sign-up"] = signUpMail{ID: reference, Lang: lang, Email: "x@example.invalid", Code: proposalRequestID}.message("https://portal.devantler.tech")
		messages["sign-up-known"] = signUpMail{ID: reference, Lang: lang, Email: "x@example.invalid"}.message("https://portal.devantler.tech")
		invoice := invoiceMail{Order: reference, Period: "2027-02", Request: reference, GrossMinor: 30000, Danish: lang == "da", Treatment: vatDanish}
		messages["invoice"] = invoiceMessage(invoice, "DT-0001", "x@example.invalid", "https://portal.devantler.tech", []byte("%PDF-1.4"))
		messages["invoice-without-file"] = invoiceMessage(invoice, "DT-0001", "x@example.invalid", "https://portal.devantler.tech", nil)
		slow, _ := findAddon("pace-slow")
		pace := paceChangeReview{Selected: &addonChoice{addonOffer: slow, Selected: true, Quantity: 1}, EffectiveMonth: time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC), NewMinor: 80000, Terms: &orderTermsCopy{Primary: "Fictional terms."}}
		ending := pace
		ending.Selected = &addonChoice{addonOffer: addonOffer{ID: endPaceID}}
		december := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		statistics := orderAddon{ID: "statistics", Kind: "monthly", Quantity: 1, UnitMinor: 7500}
		ended := endingMail{last: december, byClient: true, order: projectOrder{ID: reference, Collection: "invoice", MonthlyMinor: 37500,
			MonthlyFrom: december.AddDate(0, -2, 0), Addons: []orderAddon{statistics}, VAT: saleVAT{Treatment: vatDanish}}}
		endedAddon := ended
		endedAddon.addon = &statistics
		for kind, compose := range map[string]func() (string, string){
			"ending-services": func() (string, string) { return ended.text(lang, december) },
			"ending-addon":    func() (string, string) { return endedAddon.text(lang, december) },
			"ending-card":     func() (string, string) { return stripeEndText(reference, lang) },
			"pace-change": func() (string, string) {
				return paceConfirmationMail(pace, saleVAT{Treatment: vatDanish}, lang, "https://portal.devantler.tech", reference)
			},
			"pace-end": func() (string, string) {
				return paceConfirmationMail(ending, saleVAT{Treatment: vatDanish}, lang, "https://portal.devantler.tech", reference)
			},
			"pace-withdrawal": func() (string, string) {
				return paceWithdrawalMail("Slow Pace", reference, "Fictional Client", time.Date(2027, 1, 5, 23, 30, 0, 0, time.UTC), true, "Note.", lang)
			},
			"pace-start": func() (string, string) { return paceStartMail(pace, lang, "https://portal.devantler.tech", reference) },
		} {
			subject, body := compose()
			if strings.HasPrefix(kind, "ending-") {
				body = signedEndingMail(lang, body)
			}
			messages[kind] = mail.Message{ID: kind, To: "x@example.invalid", Subject: subject, Body: body}
		}
		for _, kind := range []string{"order-confirmation", "withdrawal-receipt"} {
			var body strings.Builder
			if err := mailTemplates.ExecuteTemplate(&body, kind+"-"+lang, order); err != nil {
				t.Fatal(err)
			}
			messages[kind] = mail.Message{ID: kind, To: "x@example.invalid", Subject: mailSubjects[kind+"-"+lang], Body: body.String()}
		}
		for name, message := range messages {
			text, designed := send(message)
			if text != message.Body {
				t.Errorf("%s-%s: the plain text changed", name, lang)
			}
			if !strings.Contains(designed, `<html lang="`+lang+`">`) || strings.Contains(designed, "<b>five") {
				t.Errorf("%s-%s: wrong language or unescaped text", name, lang)
			}
			hasButton := strings.Contains(designed, `class="button"`)
			toOperator := strings.HasPrefix(name, "operator-")
			if wants := toOperator || !strings.Contains(name, "withdrawal") && !strings.HasPrefix(name, "hosting-") && !strings.HasPrefix(name, "ending-"); hasButton != wants {
				t.Errorf("%s-%s: button shown is %t, want %t", name, lang, hasButton, wants)
			}
			if label := map[string]string{"da": "Open the portal", "en": "Åbn portalen"}[lang]; strings.Contains(designed, label) {
				t.Errorf("%s-%s: the button is in the other language", name, lang)
			}
			if !toOperator && !strings.Contains(text, "ned@devantler.tech") {
				t.Errorf("%s-%s: does not say where to write", name, lang)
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

// TestDesignedOrderConfirmationShowsTheAgreedDiscount checks the price rows of
// the designed view, also when the discount brings the one-time price to zero.
func TestDesignedOrderConfirmationShowsTheAgreedDiscount(t *testing.T) {
	send := designedMail(t)
	for lang, rows := range map[string][]string{
		"da": {"Engangspris:|%s inkl. moms (normalpris 6.000 DKK, rabat −%s)", "Månedspris:|200 DKK inkl. moms (normalpris 300 DKK, rabat −100 DKK) forud den 1. i hver måned, tidligst fra 2027-01-01"},
		"en": {"One-time price:|%s including VAT (list price 6,000 DKK, discount −%s)", "Monthly price:|200 DKK including VAT (list price 300 DKK, discount −100 DKK) in advance on the 1st of each month, starting no earlier than 2027-01-01"},
	} {
		for _, oneTime := range []int64{0, 4500} {
			var body strings.Builder
			if err := mailTemplates.ExecuteTemplate(&body, "order-confirmation-"+lang, orderMail{
				OrderID: "7f3a9c0e5d1b4826", Placed: "2026-12-22 12:00", Collection: "card", CardPaymentMethods: "Visa/Mastercard, MobilePay",
				BaseOneTimeDKK: oneTime, OneTimeDKK: oneTime, BaseMonthlyDKK: 200, MonthlyDKK: 200, MonthlyStart: "2027-01-01", VATSuffix: saleVAT{Treatment: vatDanish}.mailSuffix(lang, false),
				OneTimeDiscount: agreedDiscount(600000, oneTime*100), MonthlyDiscount: agreedDiscount(30000, 20000),
				Scope: "Fictional website.", Deliverables: "Website", Portal: "https://portal.devantler.tech/sign-in?lang=" + lang, Terms: "https://devantler.tech/terms/",
			}); err != nil {
				t.Fatal(err)
			}
			_, designed := send(mail.Message{ID: "discount", To: "x@example.invalid", Subject: mailSubjects["order-confirmation-"+lang], Body: body.String()})
			for _, want := range []string{fmt.Sprintf(rows[0], dkk(lang, oneTime), dkk(lang, 6000-oneTime)), rows[1]} {
				label, value, _ := strings.Cut(want, "|")
				if _, row, found := strings.Cut(designed, ">"+label+"</td>"); !found || !strings.Contains(strings.SplitN(row, "</tr>", 2)[0], ">"+value) {
					t.Errorf("%s: the designed view lacks the row %s %s", lang, label, value)
				}
			}
			if previews := os.Getenv("PORTAL_MAIL_PREVIEW_DIR"); previews != "" {
				if err := os.WriteFile(filepath.Join(previews, fmt.Sprintf("order-discount-%d-%s.html", oneTime, lang)), []byte(designed), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

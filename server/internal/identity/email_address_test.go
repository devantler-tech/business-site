package identity

// cspell:words adresse blåbærgård frem blbrgrd fxadh bogstaver brug eksempel faktura gemt gyldig kontakt søren

import (
	"errors"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/devantler-tech/business-site/server/internal/numina"
)

const (
	danishDomain      = "kontakt@blåbærgård.example"
	danishDomainASCII = "kontakt@xn--blbrgrd-fxadh.example"
	danishName        = "søren@example.com"
	letterErrorEN     = "We can’t send email to an address with letters such as æ, ø or å before the @."
	letterErrorDA     = "Vi kan ikke sende til en adresse med bogstaver som æ, ø eller å før @."
)

func TestEmailCorrectionSaysWhatToDo(t *testing.T) {
	for _, email := range []string{"ned@example.com", danishDomain, danishDomainASCII} {
		if correction, wrong := emailCorrection("x", email); wrong {
			t.Errorf("%q is refused: %s", email, correction.EN)
		}
	}
	for email, want := range map[string][2]string{
		danishName:              {letterErrorEN, letterErrorDA},
		"visitor@":              {"Enter a valid email address, for example", "Skriv en gyldig e-mailadresse, for eksempel"},
		"":                      {"Enter a valid email address, for example", "Skriv en gyldig e-mailadresse, for eksempel"},
		"Ned <ned@example.com>": {"Enter a valid email address, for example", "Skriv en gyldig e-mailadresse, for eksempel"},
	} {
		correction, wrong := emailCorrection("x", email)
		if !wrong || !strings.HasPrefix(correction.EN, want[0]) || !strings.HasPrefix(correction.DA, want[1]) {
			t.Errorf("%q: %+v", email, correction)
		}
	}
	if found := optionalEmailErrors("x", ""); found != nil {
		t.Errorf("an empty optional field is refused: %+v", found)
	}
}

// TestOtherServicesGetTheDeliveryAddress: Numina sends invoices itself, and a contact it
// already has is found however the domain is written there.
func TestOtherServicesGetTheDeliveryAddress(t *testing.T) {
	if got := deliveryEmail(danishDomain); got != danishDomainASCII {
		t.Errorf("got %q", got)
	}
	if got := deliveryEmail(danishName); got != danishName {
		t.Errorf("an address without a delivery form changed to %q", got)
	}
	for _, known := range []string{danishDomain, danishDomainASCII} {
		if id, err := uniqueBillingContactID([]numina.Contact{{ID: "7", Email: known}}, danishDomainASCII); err != nil || id != "7" {
			t.Errorf("%q is not found: %q %v", known, id, err)
		}
	}
	for recipients, want := range map[string]string{
		danishDomainASCII:                            "", // Nothing to change.
		danishDomain:                                 "bogholder@example.com," + danishDomainASCII,
		danishDomain + ", " + danishDomainASCII:      "bogholder@example.com," + danishDomainASCII,
		danishDomainASCII + "," + danishDomain:       "bogholder@example.com," + danishDomainASCII,
		danishDomainASCII + ", " + danishDomainASCII: "", // Not ours to tidy.
	} {
		if change := (billingDetails{}).numinaChange(numina.Contact{Email: "bogholder@example.com, " + recipients}, "Ned", danishDomainASCII); change.Email != want {
			t.Errorf("the recipients with %q change to %q, want %q", recipients, change.Email, want)
		}
	}
}

// mustRefuseLetters requires the message in both languages at the marked field, with the
// typed address kept.
func mustRefuseLetters(t *testing.T, page, lang, input string) {
	t.Helper()
	page = html.UnescapeString(page)
	want := map[string]string{"en": letterErrorEN, "da": letterErrorDA}[lang]
	_, field, _ := strings.Cut(page, ` id="`+input+`"`)
	field, _, _ = strings.Cut(field, ">")
	if !strings.Contains(page, want) || !strings.Contains(page, `href="#`+input+`"`) || !strings.Contains(field, `aria-invalid="true"`) || !strings.Contains(field, `value="`+danishName+`"`) {
		t.Errorf("%s: %s is not explained: %s", lang, input, field)
	}
}

func TestContactRefusesLettersBeforeTheAt(t *testing.T) {
	b := newBrowserFixture(t)
	b.finish(b.startInvited("client-a", "client-a", "client"))
	form := func(lang, revision, email, invoice string) url.Values {
		f := contactForm(b.csrf("/portal/contact"), revision, "Fictional Client", email, "")
		f.Set("lang", lang)
		f.Set("invoice_emails", "yes")
		f.Set("invoice_email", invoice)
		return f
	}
	for _, lang := range []string{"en", "da"} {
		for input, f := range map[string]url.Values{
			"contact-email":         form(lang, "0", danishName, ""),
			"contact-invoice-email": form(lang, "0", "client@example.invalid", danishName),
		} {
			status, body, _ := b.request(http.MethodPost, "/portal/contact", f, b.site.URL)
			if status != http.StatusBadRequest {
				t.Fatalf("%s %s: status %d", lang, input, status)
			}
			mustRefuseLetters(t, body, lang, input)
		}
	}
	if status, _, _ := b.request(http.MethodPost, "/portal/contact", form("da", "0", danishDomain, danishDomainASCII), b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("a Danish domain is refused: %d", status)
	}
	_, body, _ := b.request(http.MethodGet, "/portal/contact?lang=da", nil, "")
	if strings.Count(html.UnescapeString(body), `value="`+danishDomain+`"`) != 2 || strings.Contains(body, "form-error") {
		t.Error("the customer does not see the addresses as they wrote them")
	}
	// Addresses from before the check are explained as soon as the page opens.
	fixtureExec(t, b.pool, `UPDATE portal_contacts SET email=$1,invoice_email=$1`, danishName)
	for _, lang := range []string{"en", "da"} {
		_, body, _ := b.request(http.MethodGet, "/portal/contact?lang="+lang, nil, "")
		mustRefuseLetters(t, body, lang, "contact-email")
		mustRefuseLetters(t, body, lang, "contact-invoice-email")
	}
}

// TestOrderWaitsForAnAddressThatGetsEmail: a customer whose saved address cannot get the
// confirmation corrects it before ordering, on the page and when the form is sent anyway.
func TestOrderWaitsForAnAddressThatGetsEmail(t *testing.T) {
	b := billingFixture(t)
	form := orderForm(t, b, "en")
	fixtureExec(t, b.pool, `UPDATE portal_contacts SET email=$1`, danishName)
	if status, _, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/orders", form, b.site.URL); status == http.StatusOK {
		t.Errorf("the order got status %d", status)
	}
	var orders int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_orders`).Scan(&orders); err != nil || orders != 0 {
		t.Fatalf("%d orders were placed: %v", orders, err)
	}
	for lang, want := range map[string]string{"en": "Email from us can’t reach the address you saved.", "da": "Vores e-mails kan ikke nå den adresse, du har gemt."} {
		if page := html.UnescapeString(receipt(t, b, lang)); !strings.Contains(page, want) || strings.Contains(page, `name="acceptance"`) {
			t.Errorf("%s: the order page does not ask for another address", lang)
		}
	}
	fixtureExec(t, b.pool, `UPDATE portal_contacts SET email=$1`, danishDomain)
	if status, _, _ := b.request(http.MethodPost, "/portal/requests/"+proposalRequestID+"/orders", orderForm(t, b, "en"), b.site.URL); status != http.StatusSeeOther {
		t.Errorf("a Danish domain cannot order: %d", status)
	}
}

// TestOperatorSeesEmailThatDoesNotArrive: an order from before the check has an address
// that never works. The request list says so after the third attempt, until it is sent.
func TestOperatorSeesEmailThatDoesNotArrive(t *testing.T) {
	b := openOrderMailFixture(t)
	sender := &refusingOrderMailer{refuse: func(mail.Message) bool { return true }}
	if err := b.svc.EnableMail(sender); err != nil {
		t.Fatal(err)
	}
	triageSignIn(t, b, "mail-operator", "operator-workspace", "operator")
	for attempt := 1; attempt <= 3; attempt++ {
		if attempt > 1 {
			makeOrderConfirmationRetryDue(t)
		}
		if strings.Contains(operatorInbox(t, b, "en"), "mail-attention") {
			t.Fatalf("the operator is told before attempt %d", attempt)
		}
		if err := b.svc.SendQueuedMail(t.Context()); !errors.Is(err, errOrderMailRetry) {
			t.Fatal(err)
		}
	}
	mustTellOperator(t, b, map[string]string{"en": "</a>: order confirmation</li>", "da": "</a>: ordrebekræftelse</li>"})
	mustTellOperator(t, b, map[string]string{"en": "Email that does not arrive", "da": "E-mails, der ikke når frem"})
	billingFlags(t, b, false)
	if !strings.Contains(operatorInbox(t, b, "en"), "mail-attention") {
		t.Error("the line is hidden while ordering is off, although the email is still retried")
	}
	billingFlags(t, b, true)
	makeOrderConfirmationRetryDue(t)
	deliverFixtureMail(t, b, &fakeMailer{})
	if strings.Contains(operatorInbox(t, b, "en"), "mail-attention") {
		t.Error("the line stays after the email was sent")
	}
}

func TestReportsRefuseLettersBeforeTheAt(t *testing.T) {
	b := newBrowserFixture(t)
	setFixturePortalFlags(t, b, []string{"portal-identity", "portal-issue-reports", "portal-hosting-notices"}, []any{true, true, true})
	for _, lang := range []string{"en", "da"} {
		for _, form := range []struct{ path, input, category, location string }{
			{issueReportPath, "issue-report-email", "display", "Menu"},
			{hostingNoticePath, "hosting-notice-email", "other", "https://hosted.example.invalid/page"},
		} {
			f := url.Values{"csrf_token": {b.csrf(form.path + "?lang=" + lang)}, "submission_key": {secret()}, "lang": {lang}, "category": {form.category},
				"location": {form.location}, "reason": {"A fictional description."}, "reporter_email": {danishName}}
			if form.path == hostingNoticePath {
				f.Set("reporter_name", "Fictional Reporter")
				f.Set("confirmed", "yes")
			}
			status, body, _ := b.request(http.MethodPost, form.path, f, b.site.URL)
			if status != http.StatusBadRequest {
				t.Fatalf("%s %s: status %d", lang, form.path, status)
			}
			mustRefuseLetters(t, body, lang, form.input)
			if empty := map[string]string{"en": "leave the field empty", "da": "lade feltet stå tomt"}[lang]; strings.Contains(body, empty) != (form.path == issueReportPath) {
				t.Errorf("%s %s: wrong advice about an empty field", lang, form.path)
			}
		}
	}
}

func TestInvitationRefusesLettersBeforeTheAt(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	creates := inviteDirectory(t, b, false, false, nil)
	for lang, want := range map[string]string{"en": letterErrorEN, "da": letterErrorDA} {
		form := invitationForm(b)
		form.Set("email", danishName)
		status, page, _ := managementNativeResponse(b, operatorAPIRoot+"/invitations?lang="+lang, form)
		if status != http.StatusBadRequest || !strings.Contains(html.UnescapeString(page), want) {
			t.Errorf("%s: the operator is not told what is wrong", lang)
		}
	}
	if creates.Load() != 0 || b.invitationCount() != 0 {
		t.Error("a refused address created an account or an invitation")
	}
}

// TestHostingNoticeNeedsAnAddressUnlessItReportsChildAbuse: the advice to leave the field
// empty is given only where that is accepted.
func TestHostingNoticeNeedsAnAddressUnlessItReportsChildAbuse(t *testing.T) {
	for category, optional := range map[string]bool{"other": false, "child-safety": true} {
		for _, email := range []string{danishName, "ned@"} {
			page := issueReportPage{Form: issueReportForm{Category: category, Email: email}}
			correction := page.EmailErrors()
			if len(correction) != 1 || strings.Contains(correction[0].EN, "empty") != optional || strings.Contains(correction[0].DA, "tomt") != optional {
				t.Errorf("%s, %q: %+v", category, email, correction)
			}
		}
	}
}

// TestPaceWaitsForAnAddressThatGetsEmail: buying Pace needs an address that can get the
// confirmation, and sends the customer to the page that explains it.
func TestPaceWaitsForAnAddressThatGetsEmail(t *testing.T) {
	b, _ := invoicePaceFixture(t)
	form := paceInvoiceForm(t, b, "pace-medium")
	fixtureExec(t, b.pool, `UPDATE portal_contacts SET email=$1`, danishName)
	status, _, headers := b.request(http.MethodPost, invoicePacePath+"/pace-change", form, b.site.URL)
	if status != http.StatusSeeOther || !strings.Contains(headers.Get("Location"), "/portal/contact?") {
		t.Errorf("status %d, sent to %q", status, headers.Get("Location"))
	}
	var agreements int
	if err := b.pool.QueryRow(t.Context(), `SELECT count(*) FROM portal_pace_agreements`).Scan(&agreements); err != nil || agreements != 0 {
		t.Errorf("%d agreements without a confirmation: %v", agreements, err)
	}
}

func TestRejectedContactFormKeepsTheDomainAsWritten(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/portal/contact", nil)
	r.PostForm = url.Values{"revision": {"1"}, "email": {danishDomainASCII}, "invoice_email": {danishDomainASCII}}
	got, _ := recoverContact(r, contactData{Email: danishDomain, EmailVerified: true, InvoiceEmail: danishDomain, Revision: 1})
	if got.Email != danishDomain || got.InvoiceEmail != danishDomain || !got.EmailVerified {
		t.Errorf("got %+v", got)
	}
}

func TestVerifiedAddressConfirmsOnlyTheSavedOne(t *testing.T) {
	for _, saved := range []string{danishDomain, "kontakt@Blåbærgård.example", danishDomainASCII} {
		if !confirmsEmail(danishDomainASCII, saved) {
			t.Errorf("%q is not confirmed", saved)
		}
	}
	for _, saved := range []string{"kontakt@blabaergard.example", "Kontakt@blåbærgård.example", "ned@blåbærgård.example", ""} {
		if confirmsEmail(danishDomainASCII, saved) {
			t.Errorf("%q is confirmed", saved)
		}
	}
}

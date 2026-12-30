package identity

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5"
	"github.com/justinas/nosurf"
)

var errContactConflict = errors.New("contact changed")

// contactData is private display data, never identity or execution authority.
type contactData struct {
	Name, Email, Company string
	Revision             int64
	EmailVerified        bool
	Billing              billingDetails
	BillingGiven         bool   // the submitted form had the billing fields
	InvoiceMailOff       bool   // do not email card invoices
	InvoiceEmail         string // instead of Email, when set
	InvoiceGiven         bool   // the submitted form had the invoice fields
}

// contactText bounds UTF-8 display fields and excludes control characters
// before either persistence or reflection into a recovery form.
func contactText(s string, limit int, required bool) bool {
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > limit || (required && strings.TrimSpace(s) == "") {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// parseContact accepts only bounded, single-value contact fields and a valid
// expected revision. Submitted record IDs and verification claims are rejected.
func parseContact(r *http.Request) (contactData, error) {
	if r.ParseForm() != nil {
		return contactData{}, ErrDenied
	}
	allowed := map[string]bool{"name": true, "email": true, "company": true, "revision": true, "csrf_token": true, "lang": true,
		"country": true, "cvr": true, "vat_number": true, "street": true, "zip": true, "city": true, "invoice_emails": true, "invoice_email": true}
	for key, values := range r.PostForm {
		if !allowed[key] || len(values) != 1 {
			return contactData{}, ErrDenied
		}
	}
	for _, key := range []string{"name", "email", "company", "revision"} {
		if len(r.PostForm[key]) != 1 {
			return contactData{}, ErrDenied
		}
	}
	d := contactData{Name: r.PostForm.Get("name"), Email: submittedEmail(r.PostForm), Company: r.PostForm.Get("company")}
	if !contactText(d.Name, 120, true) || !contactText(d.Company, 160, false) || !contactEmail(d.Email) {
		return contactData{}, ErrDenied
	}
	d.Name = strings.TrimSpace(d.Name)
	d.Company = strings.TrimSpace(d.Company)
	billing, given, err := parseBilling(r.PostForm, d.Company)
	if err != nil {
		return contactData{}, err
	}
	d.Billing, d.BillingGiven = billing, given
	if d.InvoiceMailOff, d.InvoiceEmail, d.InvoiceGiven, err = parseInvoiceDelivery(r.PostForm); err != nil {
		return contactData{}, err
	}
	revision, err := strconv.ParseInt(r.PostForm.Get("revision"), 10, 64)
	if err != nil || revision < 0 || revision == int64(^uint64(0)>>1) {
		return contactData{}, ErrDenied
	}
	d.Revision = revision
	return d, nil
}

// readContactScoped reads contact details using current server-owned membership.
// It returns the client used for that query so the caller can recheck it after a wait.
func (s *Foundation) readContactScoped(ctx context.Context, p Principal) (contactData, string, error) {
	client, role, err := s.membership(ctx, p)
	if err != nil || role != "client" {
		return contactData{}, "", ErrDenied
	}
	var d contactData
	err = s.pool.QueryRow(ctx, `SELECT coalesce(c.name,''),coalesce(c.email,''),coalesce(c.company,''),coalesce(c.revision,0),coalesce(c.email_verified,false),
 coalesce(c.billing_country,''),coalesce(c.cvr,''),coalesce(c.vat_number,''),coalesce(c.street,''),coalesce(c.zip,''),coalesce(c.city,''),
 NOT coalesce(c.invoice_emails,true),coalesce(c.invoice_email,'')
 FROM portal_memberships m LEFT JOIN portal_contacts c ON c.client_id=m.client_id
 WHERE m.issuer=$1 AND m.subject=$2 AND m.client_id=$3 AND m.role='client' AND NOT m.revoked AND ($4='' OR m.incarnation::text=$4)`, p.issuer, p.subject, client, p.membershipIncarnation).Scan(&d.Name, &d.Email, &d.Company, &d.Revision, &d.EmailVerified,
		&d.Billing.Country, &d.Billing.CVR, &d.Billing.VATNumber, &d.Billing.Street, &d.Billing.Zip, &d.Billing.City, &d.InvoiceMailOff, &d.InvoiceEmail)
	if err != nil {
		return contactData{}, "", ErrDenied
	}
	current, currentRole, check := s.membership(ctx, p)
	if check != nil || currentRole != "client" || current != client {
		return contactData{}, "", ErrDenied
	}
	return d, client, nil
}

// saveContact locks current membership against concurrent revocation and uses
// the browser's revision only as a compare-and-set, never as record identity.
func (s *Foundation) saveContact(ctx context.Context, p Principal, d contactData) error {
	if _, role, err := s.membership(ctx, p); err != nil || role != "client" {
		return ErrDenied
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ErrDenied
	}
	defer func() {
		// Commit decides success. A committed transaction is already closed;
		// pgx discards a failed rollback's connection and returns it to the pool.
		_ = tx.Rollback(ctx)
	}()
	var client string
	if err = tx.QueryRow(ctx, `SELECT client_id FROM portal_memberships WHERE issuer=$1 AND subject=$2 AND role='client' AND NOT revoked AND ($3='' OR incarnation::text=$3) FOR SHARE`, p.issuer, p.subject, p.membershipIncarnation).Scan(&client); err != nil {
		return ErrDenied
	}
	if err = s.checkPreviewWrite(ctx, tx, p, client); err != nil {
		return err
	}
	var revision int64
	if d.Revision == 0 {
		err = tx.QueryRow(ctx, `INSERT INTO portal_contacts(client_id,name,email,company,billing_country,cvr,street,zip,city,invoice_emails,invoice_email,vat_number,revision) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,1) ON CONFLICT(client_id) DO NOTHING RETURNING revision`, client, d.Name, d.Email, d.Company,
			d.Billing.Country, d.Billing.CVR, d.Billing.Street, d.Billing.Zip, d.Billing.City, !d.InvoiceMailOff, d.InvoiceEmail, d.Billing.VATNumber).Scan(&revision)
	} else {
		if err = settleReturnedEmails(ctx, tx, client, d); err != nil {
			return ErrDenied
		}
		err = tx.QueryRow(ctx, `UPDATE portal_contacts SET name=$2,email=$3,company=$4,email_verified=false,email_verified_at=NULL,revision=revision+1,updated_at=now(),
 billing_country=CASE WHEN $6 THEN $7 ELSE billing_country END,cvr=CASE WHEN $6 THEN $8 ELSE cvr END,vat_number=CASE WHEN $6 THEN $15 ELSE vat_number END,street=CASE WHEN $6 THEN $9 ELSE street END,
 zip=CASE WHEN $6 THEN $10 ELSE zip END,city=CASE WHEN $6 THEN $11 ELSE city END,
 invoice_emails=CASE WHEN $12 THEN $13 ELSE invoice_emails END,invoice_email=CASE WHEN $12 THEN $14 ELSE invoice_email END WHERE client_id=$1 AND revision=$5 RETURNING revision`, client, d.Name, d.Email, d.Company, d.Revision,
			d.BillingGiven, d.Billing.Country, d.Billing.CVR, d.Billing.Street, d.Billing.Zip, d.Billing.City,
			d.InvoiceGiven, !d.InvoiceMailOff, d.InvoiceEmail, d.Billing.VATNumber).Scan(&revision)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return errContactConflict
	}
	if err != nil {
		return ErrDenied
	}
	if p.isClientPreview() && (!s.ready(ctx) || ctx.Err() != nil || !time.Now().Before(p.expires)) {
		return ErrDenied
	}
	if err = tx.Commit(ctx); err != nil {
		return ErrDenied
	}
	return nil
}

// contact renders the current client's profile and suggests a verified account
// address on the first visit. Rendering never changes the saved contact.
func (b *browser) contact(w http.ResponseWriter, r *http.Request) {
	client, allowed := b.contactClient(w, r)
	if !allowed {
		return
	}
	authority := b.contactAuthority(r.Context(), client)
	// Optional display evaluation precedes the read; the final response also
	// rechecks original durable authority after any SDK wait.
	verification := !inCompanyWorkspace(r.Context()) && b.foundation.contactVerificationReady(r.Context())
	d, scopedClient, err := b.foundation.readContactScoped(r.Context(), authority.principal)
	if err == nil && scopedClient == client && d.Revision == 0 {
		if suggested := b.foundation.suggestedContactEmail(r.Context(), authority.principal); suggested != "" {
			// Another member may have saved a workspace contact during lookup.
			d, scopedClient, err = b.foundation.readContactScoped(r.Context(), authority.principal)
			if err == nil && scopedClient == client && d.Revision == 0 {
				d.Email = suggested
			}
		}
	}
	if err != nil || scopedClient != client {
		b.render(w, r, 503, "unavailable", "", "")
		return
	}
	b.renderContact(w, r, 200, d, "", verification, authority)
}

func (s *Foundation) suggestedContactEmail(ctx context.Context, p Principal) string {
	id := customeridentity.DexUser(p.subject, customeridentity.ZitadelConnectorID)
	if p.isClientPreview() {
		return s.previewContactEmail()
	}
	if s.customers == nil || id == "" {
		return ""
	}
	lookup, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	profiles, err := s.customers.Profiles(lookup, []string{id})
	profile := profiles[id]
	if err != nil || lookup.Err() != nil || !profile.EmailVerified || !contactEmail(profile.Email) {
		return ""
	}
	return profile.Email
}

// requireContactClient preserves the authentication and role-denial responses.
func (b *browser) requireContactClient(w http.ResponseWriter, r *http.Request) bool {
	_, allowed := b.contactClient(w, r)
	return allowed
}

func (b *browser) contactClient(w http.ResponseWriter, r *http.Request) (string, bool) {
	client, role, allowed := b.browserMember(w, r)
	if !allowed {
		return "", false
	}
	if role != "client" {
		b.render(w, r, 403, "error", "", "")
		return "", false
	}
	return client, true
}

// recoverContact retains safe draft text only when its expected revision still
// matches the store. Invalid revisions reload stored values; stale drafts are
// never silently rebased onto a newer revision.
func recoverContact(r *http.Request, current contactData) (contactData, bool) {
	revision, err := strconv.ParseInt(r.PostForm.Get("revision"), 10, 64)
	if len(r.PostForm["revision"]) != 1 || err != nil || revision < 0 || revision == int64(^uint64(0)>>1) {
		return current, false
	}
	if revision != current.Revision {
		return current, true
	}
	for _, field := range []struct {
		key string
		max int
		to  *string
	}{{"name", 120, &current.Name}, {"email", 254, &current.Email}, {"company", 160, &current.Company},
		{"country", 5, &current.Billing.Country}, {"cvr", 16, &current.Billing.CVR}, {"vat_number", 20, &current.Billing.VATNumber}, {"street", 160, &current.Billing.Street},
		{"zip", 16, &current.Billing.Zip}, {"city", 80, &current.Billing.City}, {"invoice_email", 254, &current.InvoiceEmail}} {
		if values := r.PostForm[field.key]; len(values) == 1 && contactText(values[0], field.max, false) {
			value := values[0]
			if strings.HasSuffix(field.key, "email") {
				// Chrome sends the ASCII name of a domain; show it as the customer wrote it.
				value = mail.ReadableAddress(value)
			}
			if *field.to != value {
				current.EmailVerified = false
			}
			*field.to = value
		}
	}
	if choice := r.PostForm["invoice_emails"]; len(choice) == 1 && (choice[0] == "yes" || choice[0] == "no") {
		current.InvoiceMailOff = choice[0] == "no"
	}
	return current, false
}

// updateContact validates client-only form writes and renders a recoverable
// rejected edit without resetting its revision or exposing unsafe submitted text.
func (b *browser) updateContact(w http.ResponseWriter, r *http.Request) {
	client, allowed := b.contactClient(w, r)
	if !allowed {
		return
	}
	authority := b.contactAuthority(r.Context(), client)
	ctx := r.Context()
	if authority.principal.isClientPreview() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, authority.deadline)
		defer cancel()
	}
	// The checkout a form names decides which workspace issued it. A form this
	// workspace cannot read is refused before any submitted field is used, so
	// neither a save nor the recovery of an invalid draft carries another
	// workspace's details here.
	if b.checkoutContactForeign(r.WithContext(ctx), authority.principal) {
		current, scopedClient, readErr := b.foundation.readContactScoped(ctx, authority.principal)
		if readErr != nil || scopedClient != client {
			b.render(w, r, 503, "unavailable", "", "")
			return
		}
		b.renderContact(w, r, 409, current, "conflict", false, authority)
		return
	}
	d, err := parseContact(r)
	if err == nil && euCountry(d.Billing.Country) && !b.foundation.euSalesReady(ctx) {
		// The form offers another EU country only while EU sales are on or it is saved.
		if saved, readErr := billingCountry(ctx, b.foundation.pool, client); readErr != nil || saved != d.Billing.Country {
			err = errBillingDetails
		}
	}
	if err != nil {
		current, scopedClient, readErr := b.foundation.readContactScoped(r.Context(), authority.principal)
		if readErr != nil || scopedClient != client {
			b.render(w, r, 503, "unavailable", "", "")
			return
		}
		recovered, conflict := recoverContact(r, current)
		switch {
		case conflict:
			b.renderContact(w, r, 409, recovered, "conflict", false, authority)
		case errors.Is(err, errBillingDetails) || !contactEmail(submittedEmail(r.PostForm)):
			b.renderContact(w, r, 400, recovered, "billing", false, authority)
		default:
			b.renderContact(w, r, 400, recovered, "invalid", false, authority)
		}
		return
	}
	err = b.foundation.saveContact(ctx, authority.principal, d)
	if errors.Is(err, errContactConflict) {
		b.renderContact(w, r, 409, d, "conflict", false, authority)
		return
	}
	if err != nil {
		b.render(w, r, 503, "unavailable", "", "")
		return
	}
	if checkout, ok := b.resolveCheckoutContact(r.WithContext(ctx), authority.principal); ok &&
		b.contactResponseAllowed(ctx, authority, false) {
		http.Redirect(w, r, checkout.orderURL(language(r)), http.StatusSeeOther)
		return
	}
	next := "/portal/contact?lang=" + language(r) + "&saved=1"
	if r.URL.Query().Get("draft") == "1" && b.foundation.workPauseReady(ctx) && b.foundation.requestsReady(ctx) {
		next += "&draft=1"
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

type contactPageData struct {
	pageData
	Contact                                                                  contactData
	NameLabel, EmailLabel, CompanyLabel, Save, Pending, FormError, Workspace string
	FieldErrors                                                              []contactFieldError
	VerificationEnabled                                                      bool
	Verify, VerificationHelp                                                 string
	CheckoutContactURL, CheckoutReturnURL                                    string
	EUSales                                                                  bool // customers in other EU countries can order
	EUCountries                                                              []euCountryName
	StartRequest, DraftOpen                                                  bool
	Saved                                                                    bool // the customer has just saved this form
}

// contactPage constructs localized display data without introducing a wait.
func (b *browser) contactPage(r *http.Request, d contactData, problem string, verification bool) contactPageData {
	page := contactPageData{pageData: b.data(r, "contact", "", nosurf.Token(r)), Contact: d, NameLabel: "Your name", EmailLabel: "Contact email", CompanyLabel: "Company (optional)", Save: "Save contact details", Pending: "This contact email is not verified. Saving it does not change your sign-in or authorize an order.", Workspace: "Back to your workspace"}
	page.Title = "Your contact details"
	page.Intro = "Keep your details together in your private client profile."
	page.Saved = problem == "" && d.Revision > 0 && r.URL.Query().Get("saved") == "1"
	draft := r.URL.Query().Get("draft") == "1"
	if (page.Saved || draft) && b.foundation.workPauseReady(r.Context()) && b.foundation.requestsReady(r.Context()) {
		page.StartRequest, page.DraftOpen = page.Saved, draft
	}
	page.VerificationEnabled = problem == "" && d.Revision > 0 && !d.EmailVerified && verification
	page.Verify = "Confirm with your sign-in provider"
	page.VerificationHelp = "Confirm your saved address if your sign-in provider has verified the same email. A different address stays unverified. This does not authorize an order."
	if d.EmailVerified {
		page.Pending = "Confirmed by your sign-in provider. Editing these details clears the confirmation. This does not change your identity or authorize an order."
	}
	if problem == "invalid" {
		page.FormError = "Check your name, contact email and optional company. Use a valid email address and keep each field within its displayed limit."
	}
	if problem == "billing" {
		page.FormError = "Your contact details were not saved. Correct this and save again:"
		page.FieldErrors = contactFieldErrors(r.PostForm)
	}
	if problem == "" && d.Revision > 0 {
		// The address was saved before the form refused it.
		page.FieldErrors = savedEmailErrors(d)
		if len(page.FieldErrors) > 0 {
			page.FormError = "Email from us can’t reach you. Correct this and save:"
		}
	}
	if problem == "conflict" {
		page.FormError = "Your profile has changed since this form was opened. Reload your contact details before saving again."
	}
	if problem == "verification" {
		page.FormError = "Your saved address could not be confirmed. Reload your contact details and use the same sign-in account with a verified email. No contact confirmation was added."
	}
	if page.Lang == "da" {
		page.Title = "Dine kontaktoplysninger"
		page.Intro = "Saml dine oplysninger i din private kundeprofil."
		page.NameLabel = "Dit navn"
		page.EmailLabel = "Kontakt-e-mail"
		page.CompanyLabel = "Virksomhed (valgfrit)"
		page.Save = "Gem kontaktoplysninger"
		page.Workspace = "Tilbage til dit arbejdsområde"
		page.Pending = "Denne kontakt-e-mail er ikke bekræftet. Når du gemmer den, ændrer det ikke dit login og godkender ikke en bestilling."
		page.Verify = "Bekræft med din loginudbyder"
		page.VerificationHelp = "Bekræft din gemte adresse, hvis din loginudbyder har bekræftet den samme e-mail. En anden adresse forbliver ubekræftet. Dette godkender ikke en bestilling."
		if d.EmailVerified {
			page.Pending = "Bekræftet af din loginudbyder. Når du ændrer oplysningerne, fjernes bekræftelsen. Dette ændrer ikke din identitet og godkender ikke en bestilling."
		}
		if problem == "invalid" {
			page.FormError = "Kontrollér dit navn, din kontakt-e-mail og eventuelle virksomhed. Brug en gyldig e-mailadresse, og overhold felternes viste grænser."
		}
		if problem == "billing" {
			page.FormError = "Dine kontaktoplysninger blev ikke gemt. Ret dette, og gem igen:"
		}
		if problem == "" && len(page.FieldErrors) > 0 {
			page.FormError = "Vores e-mails kan ikke nå dig. Ret dette, og gem:"
		}
		if problem == "conflict" {
			page.FormError = "Din profil er ændret, siden formularen blev åbnet. Genindlæs dine kontaktoplysninger, før du gemmer igen."
		}
		if problem == "verification" {
			page.FormError = "Din gemte adresse kunne ikke bekræftes. Genindlæs dine kontaktoplysninger, og brug den samme loginkonto med en bekræftet e-mail. Der blev ikke tilføjet en bekræftelse."
		}
	}
	return page
}

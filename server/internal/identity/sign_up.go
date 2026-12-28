package identity

// cspell:words bekræftes konto kundeportal bekræft timer linket vælg adgangskode allerede

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5"
	"github.com/justinas/nosurf"
	"github.com/open-feature/go-sdk/openfeature"
)

const (
	signUpPath        = "/portal/sign-up"
	signUpConfirmPath = "/portal/sign-up/confirm"
	// The portal doesn't know a visitor's network address, so the total for everybody
	// is what stops a flood (ADR 0033).
	signUpsPerAddress = 3
	signUpsInAll      = 50
	signUpMailBatch   = 20
	// signUpOpened names when this browser opened the form, kept in its session.
	signUpOpened = "sign_up_opened"
)

// signUpMinimumTime is less than anybody needs to fill in the form.
var signUpMinimumTime = 3 * time.Second

// signUpCurrent is the time a request counts, can be confirmed and is kept.
const signUpCurrent = `asked_at>clock_timestamp()-interval '24 hours'`

// deleteOldSignUps ends every request after a day, confirmed or not.
const deleteOldSignUps = `DELETE FROM portal_sign_up_requests WHERE NOT ` + signUpCurrent

var errSignUpLimit = errors.New("the limit of account requests is reached")

type signUpForm struct {
	FirstName, LastName, Email, Lang string
	Errors                           []contactFieldError
}

// Wrong reports whether the field with this ID has to be corrected.
func (f signUpForm) Wrong(input string) bool {
	for _, e := range f.Errors {
		if e.Input == input {
			return true
		}
	}
	return false
}

// signUpPage is the form, or what happened to it. State is "" for the form, "asked",
// "confirm", "ready", "known" or "expired". Problem is "limit", "early" or "unavailable".
// Password is the page of the sign-in service where a new customer chooses a password.
type signUpPage struct {
	pageData
	Form                 signUpForm
	State, Problem, Code string
	Password             string
}

// signUpReady needs the customer directory, because someone who already has an account
// gets another email, and a sender for both.
func (s *Foundation) signUpReady(ctx context.Context) bool {
	if !s.ready(ctx) || s.customers == nil || s.sender() == nil {
		return false
	}
	enabled, err := s.flags.BooleanValue(ctx, "portal-sign-up", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && enabled && s.flags.State() == openfeature.ReadyState
}

func (b *browser) signUp(w http.ResponseWriter, r *http.Request) {
	b.signUpEarly(r.Context())
	b.renderSignUp(w, r, http.StatusOK, signUpPage{})
}

// signUpEarly reports whether this browser opened the form too recently to have filled
// it in. The session holds the time, so a program can't make one up.
func (b *browser) signUpEarly(ctx context.Context) bool {
	if !b.sessions.Exists(ctx, signUpOpened) {
		b.sessions.Put(ctx, signUpOpened, time.Now().UnixMilli())
	}
	return time.Since(time.UnixMilli(b.sessions.GetInt64(ctx, signUpOpened))) < signUpMinimumTime
}

func (b *browser) submitSignUp(w http.ResponseWriter, r *http.Request) {
	early := b.signUpEarly(r.Context())
	form, trapped, ok := readSignUpForm(r)
	if !ok {
		b.renderSignUp(w, r, http.StatusBadRequest, signUpPage{Form: form})
		return
	}
	if early || trapped {
		// Autofill can do this to a person too, so the page says what to do.
		b.renderSignUp(w, r, http.StatusBadRequest, signUpPage{Form: form, Problem: "early"})
		return
	}
	switch err := b.foundation.storeSignUp(r.Context(), form); {
	case err == nil:
		b.sessions.Remove(r.Context(), signUpOpened) // The next request takes its own time.
		// The same page for every address: the email tells its owner the rest.
		b.renderSignUp(w, r, http.StatusOK, signUpPage{State: "asked"})
	case errors.Is(err, ErrDenied):
		http.NotFound(w, r)
	case errors.Is(err, errSignUpLimit):
		b.renderSignUp(w, r, http.StatusTooManyRequests, signUpPage{Form: form, Problem: "limit"})
	default:
		b.renderSignUp(w, r, http.StatusServiceUnavailable, signUpPage{Form: form, Problem: "unavailable"})
	}
}

// readSignUpForm returns what was typed, whether the field that nobody sees was filled
// in, and whether the fields can be used.
func readSignUpForm(r *http.Request) (form signUpForm, trapped, ok bool) {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") || r.ParseForm() != nil {
		return form, false, false
	}
	for name, values := range r.PostForm {
		switch name {
		case "csrf_token", "lang", "first_name", "last_name", "email", "website":
		default:
			return form, false, false
		}
		if len(values) != 1 {
			return form, false, false
		}
	}
	data := r.PostForm
	form.Lang = language(r)
	for _, field := range []struct {
		input, value string
		target       *string
		en, da       string
	}{
		{"sign-up-first-name", data.Get("first_name"), &form.FirstName, "Enter your first name, in up to 100 characters.", "Skriv dit fornavn med højst 100 tegn."},
		{"sign-up-last-name", data.Get("last_name"), &form.LastName, "Enter your last name, in up to 100 characters.", "Skriv dit efternavn med højst 100 tegn."},
	} {
		value := strings.TrimSpace(field.value)
		if !contactText(value, 100, true) {
			form.Errors = append(form.Errors, contactFieldError{field.input, field.en, field.da})
			if !contactText(value, 100, false) {
				continue // It can't be shown again.
			}
		}
		*field.target = value
	}
	email := mail.ReadableAddress(strings.TrimSpace(data.Get("email")))
	if contactText(email, 254, true) {
		form.Email = email
	}
	if correction, wrong := emailCorrection("sign-up-email", email); wrong {
		form.Errors = append(form.Errors, correction)
	}
	if len(form.Errors) > 0 {
		return form, false, false
	}
	return form, data.Get("website") != "", true
}

// storeSignUp keeps the request for the mail worker. It never looks the address up, so
// neither the answer nor its time tells whether somebody has an account.
func (s *Foundation) storeSignUp(ctx context.Context, form signUpForm) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// One at a time, so two requests can't both take the last place.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(1869820534,3)`); err != nil {
		return err
	}
	var address, all int
	if err = tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE lower(email)=lower($1)),count(*)
 FROM portal_sign_up_requests WHERE `+signUpCurrent, form.Email).Scan(&address, &all); err != nil {
		return err
	}
	if address >= signUpsPerAddress || all >= signUpsInAll {
		return errSignUpLimit
	}
	if _, err = tx.Exec(ctx, `INSERT INTO portal_sign_up_requests(id,language,first_name,last_name,email) VALUES($1,$2,$3,$4,$5)`,
		secret(), form.Lang, form.FirstName, form.LastName, form.Email); err != nil {
		return err
	}
	if !s.signUpReady(ctx) {
		return ErrDenied
	}
	return tx.Commit(ctx)
}

// signUpConfirmation shows a button. Mail scanners open links by themselves, so opening
// this page changes nothing.
func (b *browser) signUpConfirmation(w http.ResponseWriter, r *http.Request) {
	code := r.URL.Query().Get("code")
	valid, err := b.foundation.signUpCodeValid(r.Context(), code)
	switch {
	case err != nil:
		b.renderSignUp(w, r, http.StatusServiceUnavailable, signUpPage{State: "confirm", Problem: "unavailable", Code: signUpCode(code)})
	case !valid:
		b.renderSignUp(w, r, http.StatusGone, signUpPage{State: "expired"})
	default:
		b.renderSignUp(w, r, http.StatusOK, signUpPage{State: "confirm", Code: code})
	}
}

// signUpCode returns a code that is safe to put in a form again, or nothing.
func signUpCode(code string) string {
	if opaqueRequestID.MatchString(code) {
		return code
	}
	return ""
}

func (s *Foundation) signUpCodeValid(ctx context.Context, code string) (valid bool, err error) {
	if signUpCode(code) == "" {
		return false, nil
	}
	err = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM portal_sign_up_requests WHERE code_digest=$1 AND `+signUpCurrent+`)`, digest(code)).Scan(&valid)
	return valid, err
}

func (b *browser) confirmSignUp(w http.ResponseWriter, r *http.Request) {
	parsed := r.ParseForm()
	codes := r.PostForm["code"]
	if parsed != nil || len(codes) != 1 || signUpCode(codes[0]) == "" {
		b.renderSignUp(w, r, http.StatusGone, signUpPage{State: "expired"})
		return
	}
	// A second click finds the same request, and then the same account and workspace.
	form := signUpForm{Lang: language(r)}
	err := b.foundation.pool.QueryRow(r.Context(), `UPDATE portal_sign_up_requests SET confirmed_at=coalesce(confirmed_at,clock_timestamp())
 WHERE code_digest=$1 AND `+signUpCurrent+` RETURNING first_name,last_name,email`, digest(codes[0])).Scan(&form.FirstName, &form.LastName, &form.Email)
	if errors.Is(err, pgx.ErrNoRows) {
		b.renderSignUp(w, r, http.StatusGone, signUpPage{State: "expired"})
		return
	}
	var password string
	if err == nil {
		password, err = b.foundation.openSignUp(r.Context(), form)
	}
	switch {
	case err != nil:
		b.renderSignUp(w, r, http.StatusServiceUnavailable, signUpPage{State: "confirm", Problem: "unavailable", Code: codes[0]})
	case password == "":
		b.renderSignUp(w, r, http.StatusOK, signUpPage{State: "known"})
	default:
		b.renderSignUp(w, r, http.StatusOK, signUpPage{State: "ready", Password: password})
	}
}

var signUpTitles = map[string][2]string{
	"":        {"Ask for an account", "Få en konto"},
	"asked":   {"Check your email", "Se din e-mail"},
	"confirm": {"Confirm your email address", "Bekræft din e-mailadresse"},
	"ready":   {"Choose a password", "Vælg en adgangskode"},
	"known":   {"You already have an account", "Du har allerede en konto"},
	"expired": {"This link no longer works", "Linket virker ikke længere"},
}

func (b *browser) renderSignUp(w http.ResponseWriter, r *http.Request, status int, page signUpPage) {
	page.pageData = b.data(r, "sign-up", "", nosurf.Token(r))
	page.Title = signUpTitles[page.State][0]
	other := "da"
	if page.Lang == "da" {
		page.Title, other = signUpTitles[page.State][1], "en"
	}
	page.LanguageURL = b.visible(signUpPath) + "?lang=" + other
	if page.Code != "" {
		page.LanguageURL = b.visible(signUpConfirmPath) + "?lang=" + other + "&code=" + page.Code
	}
	b.writePage(w, status, "sign-up.html", page)
}

// signUpMail is one email to the address in a request. Code is empty for someone who
// already has an account. The email never holds the name: anybody can type one.
type signUpMail struct {
	ID, Lang, Email string
	Code            string `db:"-"`
}

// sendSignUpMail deletes old requests, and emails the new ones while sign-up is on.
func (s *Foundation) sendSignUpMail(ctx context.Context, conn *pgx.Conn, m Mailer) error {
	if _, err := conn.Exec(ctx, deleteOldSignUps); err != nil {
		return errTriageStorage
	}
	portal := s.portal.Load()
	if portal == nil || !s.signUpReady(ctx) {
		return nil
	}
	rows, err := conn.Query(ctx, `SELECT id,language AS lang,email FROM portal_sign_up_requests
 WHERE state='queued' AND retry_at<=statement_timestamp() ORDER BY retry_at,id LIMIT $1`, signUpMailBatch)
	if err != nil {
		return errTriageStorage
	}
	queued, err := pgx.CollectRows(rows, pgx.RowToStructByName[signUpMail])
	if err != nil {
		return errTriageStorage
	}
	return sendEachMail(ctx, queued, s.signUpReady, func(item signUpMail) error {
		update := func(set string) error {
			return recordMailOutcome(ctx, conn, `UPDATE portal_sign_up_requests SET `+set+` WHERE id=$1`, item.ID)
		}
		known, err := s.hasAccount(ctx, item.Email)
		if err != nil {
			return errors.Join(err, update(`failed_attempts=least(failed_attempts+1,4),retry_at=clock_timestamp()+`+mailRetryDelay))
		}
		if !known {
			// A new code for each attempt: the one before it was never delivered.
			item.Code = secret()
			if err := recordMailOutcome(ctx, conn, `UPDATE portal_sign_up_requests SET code_digest=$2 WHERE id=$1`, item.ID, digest(item.Code)); err != nil {
				return err
			}
		}
		if !s.signUpReady(ctx) {
			return nil // It was switched off during the lookup.
		}
		if err = sendOperatorMessage(ctx, m, item.message(*portal), update); errors.Is(err, errOperatorMailRetry) {
			return errSignUpMailRetry
		}
		return err
	})
}

var (
	errAccountLookup   = errors.New("mail: the account of a sign-up could not be looked up and will be retried")
	errSignUpMailRetry = errors.New("mail: a sign-up email will be retried")
)

// hasAccount reports whether the customer directory has this address, also when the
// account is closed. It searches for the address as people write it and as it is sent.
func (s *Foundation) hasAccount(ctx context.Context, email string) (bool, error) {
	terms := []string{email}
	if delivery := deliveryEmail(email); delivery != email {
		terms = append(terms, delivery)
	}
	for _, term := range terms {
		accounts, more, err := s.customers.SearchAccounts(ctx, term, 0)
		if err != nil {
			return false, errAccountLookup
		}
		for _, account := range accounts {
			if strings.EqualFold(deliveryEmail(account.Email), deliveryEmail(email)) {
				return true, nil
			}
		}
		if more {
			return false, errAccountLookup // Never guess from half an answer.
		}
	}
	return false, nil
}

func (item signUpMail) message(portal string) mail.Message {
	link := portal + strings.TrimPrefix(signUpConfirmPath, internalRoot) + "?lang=" + item.Lang + "&code=" + item.Code
	subject := "Confirm your email address"
	body := "You asked for an account in the Devantler Tech client portal. Open the page below and choose Confirm.\n\n" + link +
		"\n\nThe link works for 24 hours. If you didn’t ask for an account, you can ignore this email."
	if item.Lang == "da" {
		subject = "Din e-mailadresse skal bekræftes"
		body = "Du har bedt om en konto i Devantler Techs kundeportal. Åbn siden nedenfor, og vælg Bekræft.\n\n" + link +
			"\n\nLinket virker i 24 timer. Har du ikke bedt om en konto, kan du se bort fra denne e-mail."
	}
	if item.Code == "" {
		link = portal + "/sign-in?lang=" + item.Lang
		subject = "Your account at Devantler Tech"
		body = "You asked for an account in the Devantler Tech client portal, but there is already one with this email address. Sign in here:\n\n" + link +
			"\n\nIf you can’t sign in, write to us. If you didn’t ask for an account, you can ignore this email."
		if item.Lang == "da" {
			subject = "Din konto hos Devantler Tech"
			body = "Du har bedt om en konto i Devantler Techs kundeportal, men der er allerede en med denne e-mailadresse. Log ind her:\n\n" + link +
				"\n\nKan du ikke logge ind, så skriv til os. Har du ikke bedt om en konto, kan du se bort fra denne e-mail."
		}
	}
	return mail.Message{ID: "sign-up-" + item.ID, To: item.Email, Subject: subject, Body: body + "\n\n" + mailContact(item.Lang) + "\n"}
}

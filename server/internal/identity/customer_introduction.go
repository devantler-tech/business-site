package identity

// cspell:words almindelig cifre erhverv feltets grænse kunde laver navn otte privat sætning virksomhed virksomheden virksomhedens

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

// errIntroductionMissing asks a new customer who they are before a first request is saved.
var errIntroductionMissing = errors.New("a new customer has not said who they are")

const (
	customerPrivate = "private"
	customerCompany = "company"
)

// customerIntroduction is a new customer's answer to "Who are you?".
type customerIntroduction struct {
	Kind, Name, Company, CVR, Website, About string
	Checked                                  bool // the customer sent it, so the page says what is missing
}

var introductionFields = []string{"introduction_kind", "introduction_name", "introduction_company", "introduction_cvr", "introduction_website", "introduction_about"}

// parseIntroduction tidies the answers without judging them.
func parseIntroduction(form url.Values) customerIntroduction {
	field := func(name string) string { return strings.TrimSpace(form.Get("introduction_" + name)) }
	i := customerIntroduction{
		Kind: field("kind"), Name: field("name"), Company: field("company"),
		CVR: strings.ReplaceAll(field("cvr"), " ", ""), Website: field("website"), About: field("about"), Checked: true,
	}
	if i.Kind == customerPrivate {
		// The form hides these two for a private person.
		i.Company, i.CVR = "", ""
	}
	return i
}

// Errors lists what to correct, in the order of the fields. The same rules decide what is saved.
func (i customerIntroduction) Errors() []contactFieldError {
	if !i.Checked {
		return nil
	}
	var found []contactFieldError
	add := func(input, en, da string) {
		found = append(found, contactFieldError{"introduction-" + input, en, da})
	}
	text := func(input, value string, limit int, required bool, en, da string) {
		switch {
		case contactText(value, limit, required):
		case value == "":
			add(input, en, da)
		default:
			add(input, "Use plain text within the field's limit.", "Brug almindelig tekst inden for feltets grænse.")
		}
	}
	if i.Kind != customerPrivate && i.Kind != customerCompany {
		add("kind", "Choose private or company.", "Vælg privat eller virksomhed.")
	}
	text("name", i.Name, 120, true, "Enter your name.", "Skriv dit navn.")
	if i.Kind == customerCompany {
		text("company", i.Company, 160, true, "Enter the company's name.", "Skriv virksomhedens navn.")
		if i.CVR != "" && !danishCVR.MatchString(i.CVR) {
			add("cvr", "Enter the CVR number with eight digits.", "Skriv CVR-nummeret med otte cifre.")
		}
	}
	text("website", i.Website, 200, false, "", "")
	text("about", i.About, 300, true, "Write one sentence about what you do.", "Skriv en sætning om, hvad du laver.")
	return found
}

// Correction is what to correct in one field, by its element ID.
func (i customerIntroduction) Correction(input, lang string) string {
	for _, issue := range i.Errors() {
		if issue.Input == input {
			return issue.Text(lang)
		}
	}
	return ""
}

// readIntroduction returns nil for a customer who has not answered.
func readIntroduction(ctx context.Context, db queryRower, client string) (*customerIntroduction, error) {
	var i customerIntroduction
	err := db.QueryRow(ctx, `SELECT kind,name,company,cvr,website,about FROM portal_customer_introductions WHERE client_id=$1`, client).
		Scan(&i.Kind, &i.Name, &i.Company, &i.CVR, &i.Website, &i.About)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, errTriageStorage
	}
	return &i, nil
}

// customerIntroductionSetting also returns a failed evaluation, so a first request can stop
// instead of being saved without the answers.
func (s *Foundation) customerIntroductionSetting(ctx context.Context) (bool, error) {
	result, err := s.flags.BooleanValueDetails(ctx, "portal-customer-introduction", false, openfeature.NewEvaluationContext("", nil))
	if result.ErrorCode == openfeature.FlagNotFoundCode {
		return false, nil
	}
	return result.Value, err
}

func (s *Foundation) customerIntroductionReady(ctx context.Context) bool {
	enabled, err := s.customerIntroductionSetting(ctx)
	return err == nil && enabled
}

// customerUnknown finds a workspace that has not answered. A customer who ever ordered has
// given their contact details, and our own workspace and the preview are not customers.
const customerUnknown = `SELECT $1<>$2
 AND NOT EXISTS (SELECT 1 FROM portal_customer_introductions n WHERE n.client_id=$1)
 AND NOT EXISTS (SELECT 1 FROM portal_orders o WHERE o.client_id=$1)
 AND NOT EXISTS (SELECT 1 FROM portal_internal_funding_workspaces i WHERE i.workspace_id=$1)`

// introductionMonths is how long the answers of somebody who never ordered stay after their
// latest request. An email that led to no agreement is kept as long.
const introductionMonths = 6

const deleteOldIntroductions = `DELETE FROM portal_customer_introductions n WHERE n.answered_at<=$1
 AND NOT EXISTS (SELECT 1 FROM portal_requests q WHERE q.client_id=n.client_id AND q.submitted_at>$1)
 AND NOT EXISTS (SELECT 1 FROM portal_orders o WHERE o.client_id=n.client_id)`

// introductionNeeded reports whether a request from this client waits for the answers. It asks
// the store nothing while the setting is off. A setting that can't be read stops only the
// customers who have not answered.
func (s *Foundation) introductionNeeded(ctx context.Context, db queryRower, client string) (bool, error) {
	enabled, settingErr := s.customerIntroductionSetting(ctx)
	if settingErr == nil && !enabled {
		return false, nil
	}
	var needed bool
	if err := db.QueryRow(ctx, customerUnknown, client, previewWorkspace).Scan(&needed); err != nil || (needed && settingErr != nil) {
		return false, errTriageStorage
	}
	return needed, nil
}

// saveIntroduction keeps the answers with the first request that needs them, in its transaction.
func (s *Foundation) saveIntroduction(ctx context.Context, tx pgx.Tx, client string, given *customerIntroduction) error {
	needed, err := s.introductionNeeded(ctx, tx, client)
	if err != nil || !needed {
		return err
	}
	if given == nil || !given.Checked || len(given.Errors()) > 0 {
		return errIntroductionMissing
	}
	// An invitation from the command line makes a membership, but no workspace row.
	if _, err := tx.Exec(ctx, `INSERT INTO portal_workspaces(id) VALUES($1) ON CONFLICT DO NOTHING`, client); err != nil {
		return errTriageStorage
	}
	// A member of the same workspace may have answered at the same time. The first answer stays.
	if _, err := tx.Exec(ctx, `INSERT INTO portal_customer_introductions(client_id,kind,name,company,cvr,website,about)
 VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT (client_id) DO NOTHING`,
		client, given.Kind, given.Name, given.Company, given.CVR, given.Website, given.About); err != nil {
		return errTriageStorage
	}
	return nil
}

// draftIntroduction is what the new request page shows: the answers just sent, or what the
// contact details already say. It is nil when the customer is not asked.
func (s *Foundation) draftIntroduction(ctx context.Context, p Principal, client string, sent *customerIntroduction) (*customerIntroduction, error) {
	needed, err := s.introductionNeeded(ctx, s.pool, client)
	if err != nil || !needed {
		return nil, err
	}
	if sent != nil {
		return sent, nil
	}
	contact, owner, err := s.readContactScoped(ctx, p)
	if err != nil || owner != client {
		return nil, ErrDenied
	}
	draft := customerIntroduction{Name: contact.Name, Company: contact.Company, CVR: contact.Billing.CVR}
	if draft.Company != "" {
		draft.Kind = customerCompany
	}
	return &draft, nil
}

// suggestContact fills in contact details that were never saved with the customer's own
// answers, so nothing is typed twice when ordering.
func (i customerIntroduction) suggestContact(d *contactData) {
	d.Name, d.Company = i.Name, i.Company
	if i.CVR != "" {
		d.Billing.Country, d.Billing.CVR = countryDenmark, i.CVR
	}
}

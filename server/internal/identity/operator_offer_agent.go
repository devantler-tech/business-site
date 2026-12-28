package identity

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
)

const (
	agentOfferDraftRead = "offers.draft.read"
	agentOfferDraftSave = "offers.draft.save"
	agentOfferDraftPath = "/offer-drafts/{id}"
	agentOfferFeedback  = "offers.draft.feedback"
)

type offerDraftBrief struct {
	RequestID string              `json:"requestId"`
	Revision  int                 `json:"revision"`
	Language  string              `json:"language"` // the customer's, empty when unknown
	Product   string              `json:"product"`
	Title     string              `json:"title"`
	Brief     string              `json:"brief"`
	Hosting   string              `json:"hosting"`
	Pace      string              `json:"pace"`
	Addons    []string            `json:"addons"`
	Starting  *offerDraftStarting `json:"startingOffer"`
}

type offerDraftStarting struct {
	Scope        string                 `json:"scope"`
	Deliverables string                 `json:"deliverables"`
	Currency     string                 `json:"currency"`
	OneTimeMinor int64                  `json:"oneTimeMinor"`
	MonthlyMinor int64                  `json:"monthlyMinor"`
	OneTimeTerms string                 `json:"oneTimeTerms"`
	MonthlyTerms string                 `json:"monthlyTerms"`
	Options      []catalogueOptionPrice `json:"catalogueOptions,omitempty"`
}

// The dispatcher checks the machine's exact request grant before querying.
// Contacts, account identifiers, saved drafts and payment details stay private.
func (b *browser) offerDraftBrief(ctx context.Context, r *http.Request) (any, error) {
	id := r.PathValue("id")
	if !opaqueRequestID.MatchString(id) {
		return nil, errOperatorInput
	}
	draft, _, err := loadOfferDraftBrief(ctx, b.foundation.pool, id)
	if err != nil {
		return nil, err
	}
	request := projectRequest{ID: id, lang: draft.Language, Revision: draft.Revision, Product: draft.Product, Title: draft.Title,
		Preferences: requestPreferences{Hosting: draft.Hosting, Pace: draft.Pace, Addons: draft.Addons}}
	lang := request.offerLanguage(language(r))
	if suggestion, ok := catalogueProposal(request, lang, b.foundation.usesPaceOffer()); ok {
		draft.Starting = &offerDraftStarting{
			Scope: suggestion.Scope, Deliverables: suggestion.Deliverables, Currency: suggestion.Currency,
			OneTimeMinor: suggestion.OneTimeMinor, MonthlyMinor: suggestion.MonthlyMinor,
			OneTimeTerms: suggestion.OneTimeTerms, MonthlyTerms: suggestion.MonthlyTerms,
			Options: requestedCatalogueOptions(request, lang),
		}
	}
	setOperatorTarget(ctx, id)
	return draft, nil
}

func loadOfferDraftBrief(ctx context.Context, query privateResponseQuery, id string) (offerDraftBrief, string, error) {
	draft := offerDraftBrief{RequestID: id}
	var client string
	err := query.QueryRow(ctx, `SELECT q.client_id,`+requestCurrentHeading+`,`+requestCurrentBrief+`,COALESCE(r.revision,0),
 COALESCE(r.request_hosting,q.request_hosting),COALESCE(r.request_pace,q.request_pace),COALESCE(r.request_addons,q.request_addons),COALESCE(q.language,'')
 FROM portal_requests q `+requestLatestRevision+` WHERE q.id=$1 AND q.project_order_id IS NULL
	 AND NOT EXISTS (SELECT 1 FROM portal_request_closures a WHERE (a.request_id,a.client_id)=(q.id,q.client_id))
 AND NOT EXISTS (SELECT 1 FROM portal_proposal_acceptances a WHERE (a.request_id,a.client_id)=(q.id,q.client_id))`, id).
		Scan(&client, &draft.Product, &draft.Title, &draft.Brief, &draft.Revision, &draft.Hosting, &draft.Pace, &draft.Addons, &draft.Language)
	if errors.Is(err, pgx.ErrNoRows) {
		return offerDraftBrief{}, "", errOperatorInput
	}
	if err != nil {
		return offerDraftBrief{}, "", errTriageStorage
	}
	return draft, client, nil
}

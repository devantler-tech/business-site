package identity

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
)

// cspell:words vedligeholder applikationen applikation overtager kører engangspris bygget særskilt fejlrettelser sikkerhedsopdateringer

// AlreadyRuns reports an offer to host an application that already runs. Nothing is
// built, so it has no price for work and promises no delivery. The signed content says
// all of it, and new work at no charge still has its delivery time.
func (d projectProposal) AlreadyRuns() bool {
	return d.Service.Kind == proposalServiceSoftware && d.OneTimeMinor == 0 && d.MonthlyMinor > 0 && d.Service.DeliveryDays == 0
}

// allowsAddon keeps work with a one-time price out of an offer to host an application
// that already runs. That offer has no delivery time, so new work needs its own offer.
func (d projectProposal) allowsAddon(kind string) bool { return kind == "monthly" || !d.AlreadyRuns() }

// alreadyRunsOffer is AlreadyRuns for the row p of portal_proposals.
const alreadyRunsOffer = `coalesce(p.service_kind='software' AND p.one_time_minor=0 AND p.monthly_minor>0 AND p.delivery_days IS NULL,false)`

// takenOverOrder reports that the order o only takes over an application. An order with
// a one-time price is work that we deliver, so it is never one.
const takenOverOrder = `(o.one_time_minor=0 AND EXISTS (SELECT 1 FROM portal_proposal_acceptances a
  JOIN portal_proposals p ON (p.request_id,p.client_id,p.version)=(a.request_id,a.client_id,a.proposal_version)
  WHERE a.id=o.acceptance_id AND ` + alreadyRunsOffer + `))`

func projectTakenOver(ctx context.Context, tx pgx.Tx, id, client string) (bool, error) {
	var takenOver bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM portal_orders o WHERE (o.request_id,o.client_id)=($1,$2) AND `+takenOverOrder+`)`, id, client).Scan(&takenOver); err != nil {
		return false, errTriageStorage
	}
	return takenOver, nil
}

type runningApplicationText struct {
	scope, takeover, oneTime string
	deliverables             []string
}

var runningApplicationTexts = map[string]runningApplicationText{
	"en": {
		scope:        "Hosting and maintenance",
		takeover:     "Your application already runs. I take it over as it is, and run and maintain it from now on.",
		oneTime:      "There is no one-time price, because the application is already built. New features are agreed separately.",
		deliverables: []string{"Your application as it runs today", "Hosting, monitoring and backups", "Bug fixes and security updates"},
	},
	"da": {
		scope:        "Hosting og vedligeholdelse",
		takeover:     "Din applikation kører allerede. Jeg overtager den, som den er, og driver og vedligeholder den fra nu af.",
		oneTime:      "Der er ingen engangspris, for applikationen er allerede bygget. Nye funktioner aftales særskilt.",
		deliverables: []string{"Din applikation, som den kører i dag", "Hosting, overvågning og backup", "Fejlrettelser og sikkerhedsopdateringer"},
	},
}

// runningApplicationProposal drafts the offer for an application that already runs. The
// hosting terms and the monthly price are the published ones for the kind of
// application. The price for building it is never compared with.
func runningApplicationProposal(request projectRequest, lang string, paceOffer bool) (projectProposal, bool) {
	if lang != "da" {
		lang = "en"
	}
	draft, ok := generatedProposal(request.Product, request.Title, lang, paceOffer)
	if !ok {
		return projectProposal{}, false
	}
	text := runningApplicationTexts[lang]
	draft.ContentFormat = 2
	draft.Service = proposalServiceTerms{Kind: proposalServiceSoftware}
	draft.Scope = text.scope + ": " + strings.TrimSpace(request.Title) + "\n\n" + text.takeover
	draft.Deliverables = "- " + strings.Join(append(text.deliverables, offerings.HostingEnd[lang]), "\n- ")
	draft.OneTimeMinor, draft.OneTimeTerms = 0, text.oneTime
	return draft, true
}

package identity

import (
	"fmt"
	"time"
)

type offerFollowUp struct {
	Label string
	Since time.Time
}

func (p triagePageData) OfferFollowUp() *offerFollowUp {
	if !p.SharingEnabled || len(p.Requests) != 1 || p.Requests[0].Closed != nil || p.Order != nil ||
		len(p.Acceptances) != 0 || p.Visibility.Active > p.ExpectedVersion {
		return nil
	}
	if p.Visibility.Active == 0 || p.Visibility.Active < p.ExpectedVersion {
		if p.Visibility.Event >= 100 {
			return nil
		}
		since := p.Visibility.Changed
		if since.IsZero() {
			since = p.Requests[0].Submitted
		}
		if len(p.Proposals) > 0 {
			latest := p.Proposals[0]
			if latest.RequestRevision == p.Requests[0].Revision && !p.Visibility.Shared[latest.Version] {
				if latest.Prepared.After(since) {
					since = latest.Prepared
				}
				return &offerFollowUp{Label: p.offerFollowUpLabel("Share the current draft", "Del det aktuelle udkast"), Since: since}
			}
		}
		if !p.CanEditOffer() {
			return nil
		}
		return &offerFollowUp{Label: p.offerFollowUpLabel("Prepare and share an offer", "Forbered og del et tilbud"), Since: since}
	}
	if !p.AcceptanceEnabled {
		return nil
	}
	for _, declined := range p.Requests[0].DeclinedVersions {
		if int(declined) == p.Visibility.Active {
			return &offerFollowUp{Label: p.offerFollowUpLabel("Review the declined offer", "Gennemgå tilbuddet igen")}
		}
	}
	if len(p.Proposals) == 0 {
		return nil
	}
	offer := p.Proposals[0]
	updateTermsConfigured := !offer.MissingUpdateTerms()
	if offer.RequestRevision != p.Requests[0].Revision || (p.DeliveryRequired && offer.MissingDeliveryWindow()) ||
		(offer.StandaloneSoftware() && p.UpdateTermsEnabled != updateTermsConfigured) {
		return &offerFollowUp{Label: p.offerFollowUpLabel("Update the offer", "Opdater tilbuddet")}
	}
	return &offerFollowUp{Label: p.offerFollowUpLabel("Waiting for customer decision", "Afventer kundens svar"), Since: p.Visibility.Changed}
}

func (p triagePageData) FirstOfferTurnaround() string {
	if !p.SharingEnabled || len(p.Requests) != 1 || p.Visibility.FirstShared.IsZero() || p.Requests[0].Submitted.IsZero() {
		return ""
	}
	elapsed := p.Visibility.FirstShared.Sub(p.Requests[0].Submitted)
	if elapsed < 0 {
		return ""
	}
	if elapsed < time.Minute {
		return "Under 1 min"
	}
	minutes := elapsed / time.Minute
	if minutes < 60 {
		return fmt.Sprintf("%d min", minutes)
	}
	hours := minutes / 60
	hourLabel := p.offerFollowUpLabel("h", "t")
	if hours >= 24 {
		return fmt.Sprintf("%d d %d %s", hours/24, hours%24, hourLabel)
	}
	return fmt.Sprintf("%d %s %02d min", hours, hourLabel, minutes%60)
}

func (p triagePageData) offerFollowUpLabel(en, da string) string {
	if p.Lang == "da" {
		return da
	}
	return en
}

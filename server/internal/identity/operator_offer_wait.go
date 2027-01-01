package identity

import (
	"fmt"
	"slices"
	"time"
)

type offerFollowUp struct {
	Label string
	Since time.Time
}

func (p triagePageData) OfferFollowUp() *offerFollowUp {
	if !p.SharingEnabled || len(p.Requests) != 1 || p.Requests[0].Closed != nil || p.Requests[0].Ordered ||
		p.Visibility.Active > p.ExpectedVersion {
		return nil
	}
	// An accepted offer waits for the order, unless the customer cannot place it.
	accepted := slices.IndexFunc(p.Acceptances, func(a proposalAcceptance) bool { return a.Current })
	if accepted >= 0 && !p.NeedsSchedule(p.Acceptances[accepted].Proposal) {
		return nil
	}
	if p.Visibility.Active == 0 {
		return p.draftFollowUp()
	}
	newerDraft := p.Visibility.Active < p.ExpectedVersion
	if !p.AcceptanceEnabled {
		if newerDraft {
			return p.draftFollowUp()
		}
		return nil
	}
	if slices.Contains(p.Requests[0].DeclinedVersions, int32(p.Visibility.Active)) {
		if newerDraft {
			return p.draftFollowUp()
		}
		return &offerFollowUp{Label: p.Words("Review the declined offer", "Gennemgå tilbuddet igen")}
	}
	active := slices.IndexFunc(p.Proposals, func(d projectProposal) bool { return d.Version == p.Visibility.Active })
	if active < 0 {
		return nil
	}
	offer := p.Proposals[active]
	if offer.RequestRevision != p.Requests[0].Revision || p.offerTermsNeedUpdate(offer) {
		return &offerFollowUp{Label: p.Words("Update the offer", "Opdater tilbuddet")}
	}
	return &offerFollowUp{Label: p.Words("Waiting for customer decision", "Afventer kundens svar"), Since: p.Visibility.Changed}
}

func (p triagePageData) draftFollowUp() *offerFollowUp {
	if p.Visibility.Event >= 100 {
		return nil
	}
	since := p.Visibility.Changed
	if since.IsZero() {
		since = p.Requests[0].Submitted
	}
	if len(p.Proposals) > 0 {
		latest := p.Proposals[0]
		if latest.RequestRevision == p.Requests[0].Revision && p.Visibility.Shared[latest.Version] == nil {
			if latest.Service.DeliveryDays > 0 && !p.DeliveryShareReady {
				return &offerFollowUp{Label: p.Words("Sharing paused", "Deling sat på pause")}
			}
			if p.offerTermsNeedUpdate(latest) {
				return &offerFollowUp{Label: p.Words("Update the offer", "Opdater tilbuddet")}
			}
			if latest.Prepared.After(since) {
				since = latest.Prepared
			}
			return &offerFollowUp{Label: p.Words("Share the current draft", "Del det aktuelle udkast"), Since: since}
		}
	}
	if !p.CanEditOffer() {
		return nil
	}
	return &offerFollowUp{Label: p.Words("Prepare and share an offer", "Forbered og del et tilbud"), Since: since}
}

func (p triagePageData) offerTermsNeedUpdate(offer projectProposal) bool {
	updateTermsConfigured := !offer.MissingUpdateTerms()
	return offer.InvalidAppointmentPrice() || p.NeedsSchedule(offer) ||
		(p.DeliveryRequired && offer.MissingDeliveryWindow()) ||
		(!p.DeliveryShareReady && offer.Service.DeliveryDays > 0) ||
		(offer.StandaloneSoftware() && p.UpdateTermsEnabled != updateTermsConfigured)
}

func (p triagePageData) FirstOfferTurnaround() string {
	if !p.SharingEnabled || len(p.Requests) != 1 {
		return ""
	}
	return p.elapsedBetween(p.Requests[0].Submitted, p.Visibility.FirstShared)
}

func (p triagePageData) OfferToOrderTurnaround() string {
	order := p.Order
	if !p.SharingEnabled || !p.BillingEnabled || order == nil || order.Acceptance == "" {
		return ""
	}
	for _, acceptance := range p.Acceptances {
		if acceptance.ID != order.Acceptance || acceptance.Proposal.Version != order.Version {
			continue
		}
		share := p.Visibility.Shared[order.Version]
		if share != nil && share.Event == acceptance.Event && !acceptance.Recorded.IsZero() &&
			!acceptance.Recorded.Before(share.Recorded) && !order.Placed.Before(acceptance.Recorded) {
			return p.elapsedBetween(share.Recorded, order.Placed)
		}
	}
	return ""
}

func (p triagePageData) OrderToWorkStartTurnaround() string {
	if p.Order == nil || p.Progress.FirstWorkAt == nil {
		return ""
	}
	return p.elapsedBetween(p.Order.Placed, *p.Progress.FirstWorkAt)
}

func (p triagePageData) WorkStartToHandoffTurnaround() string {
	if p.Order == nil || p.Progress.FirstWorkAt == nil || p.Progress.Handoff == nil {
		return ""
	}
	return p.elapsedBetween(*p.Progress.FirstWorkAt, p.Progress.Handoff.At)
}

func (p triagePageData) WorkStartToReviewTurnaround() string {
	if p.Progress.FirstWorkAt == nil || p.Progress.HandoffReadyAt == nil {
		return ""
	}
	return p.elapsedBetween(*p.Progress.FirstWorkAt, *p.Progress.HandoffReadyAt)
}

func (p triagePageData) ReviewToHandoffTurnaround() string {
	if p.Progress.HandoffReadyAt == nil || p.Progress.Handoff == nil {
		return ""
	}
	return p.elapsedBetween(*p.Progress.HandoffReadyAt, p.Progress.Handoff.At)
}

func (p triagePageData) CustomerInputWait() string {
	if p.Progress.customerWaitMinutes == nil {
		return ""
	}
	return formatTurnaroundMinutes(*p.Progress.customerWaitMinutes, p.Lang)
}

func (p triagePageData) OperatorActionWait() string {
	if p.Progress.operatorWaitMinutes == nil {
		return ""
	}
	return formatTurnaroundMinutes(*p.Progress.operatorWaitMinutes, p.Lang)
}

func (p triagePageData) TechnicalHoldWait() string {
	if p.Progress.techHoldMinutes == nil {
		return ""
	}
	return formatTurnaroundMinutes(*p.Progress.techHoldMinutes, p.Lang)
}

func (p triagePageData) elapsedBetween(start, end time.Time) string {
	if start.IsZero() || end.IsZero() || end.Before(start) {
		return ""
	}
	return formatTurnaroundMinutes(int64(end.Sub(start)/time.Minute), p.Lang)
}

func formatTurnaroundMinutes(minutes int64, lang string) string {
	if minutes == 0 {
		return "Under 1 min"
	}
	if minutes < 60 {
		return fmt.Sprintf("%d min", minutes)
	}
	hours := minutes / 60
	hourLabel := "h"
	if lang == "da" {
		hourLabel = "t"
	}
	if hours >= 24 {
		return fmt.Sprintf("%d d %d %s", hours/24, hours%24, hourLabel)
	}
	return fmt.Sprintf("%d %s %02d min", hours, hourLabel, minutes%60)
}

func (d pageData) Words(en, da string) string {
	if d.Lang == "da" {
		return da
	}
	return en
}

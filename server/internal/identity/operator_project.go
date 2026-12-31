package identity

// cspell:words spørgsmålet

import "strconv"

// These are local destinations in the already authorized document. A fragment
// changes neither the records the server reads nor the right to post a form.
type projectStep struct {
	State, Target, Action string
}

func (p triagePageData) ProjectStep() projectStep {
	label := p.Words
	step := func(state, target, en, da string) projectStep { return projectStep{state, target, label(en, da)} }
	row := p.Requests[0]
	work := p.Progress
	stage := p.Order.DeliveryStage(work)
	state := stage.Label(p.Lang)
	if stage == "" {
		state = row.Inbox.Label(p.Lang)
		switch {
		case p.Order != nil && p.Order.Withdrawn != nil:
			state = requestStage("order-withdrawn").Label(p.Lang)
		case work.Handoff != nil:
			state = work.Handoff.Label(p.Lang)
		case work.Status == "awaiting-input" && !work.Answered():
			state = label("Waiting for the customer’s reply", "Afventer kundens svar")
		case work.Status != "":
			state = work.Status.Label(p.Lang)
		case row.Ordered:
			state = requestStage("order-recorded").Label(p.Lang)
		case row.ProjectOrder != "":
			state = requestStage("feature-received").Label(p.Lang)
		}
	}
	switch {
	case row.InboxClosed() && !row.ByCustomer && row.ProjectOrder == "":
		return step(label("Project closed", "Projektet er lukket"), "project", "View project", "Se projekt")
	case p.CurrentQuestion() != nil:
		if stage == "" {
			state = label("Work is waiting for you", "Arbejdet venter på dig")
		}
		return step(state, "work-answer", "Answer question", "Svar på spørgsmål")
	case p.WorkPaused():
		return step(label("Work is on hold", "Arbejdet er sat på pause"), "work-pause", "Review pauses", "Se pauser")
	case len(p.WorkStops) > 0:
		return step(state, "project", "Read request", "Læs forespørgsel")
	case len(p.Questions.Open()) > 0:
		return step(state, "work-questions", "Review question", "Se spørgsmålet")
	case p.hasOpenDelivery():
		return step(state, "work-delivery", "Check delivery", "Tjek levering")
	case work.Feedback != nil && work.Feedback.Open():
		return step(state, "customer-feedback", "Read feedback", "Læs feedback")
	case len(p.Payments) > 0 && p.BillingEnabled && p.Order != nil:
		return step(state, "order-heading", "Check payments", "Tjek betalinger")
	case p.CanDeliver() && work.Confirmable != nil && !work.Confirmable.Closeout:
		return step(state, "review-delivery", "Review delivery", "Gennemgå leveringen")
	case work.Handoff == nil && row.Closed == nil && work.Key != "":
		if work.TakenOver && p.CanDeliver() && work.Confirmable != nil {
			return step(state, "review-delivery", "Review takeover", "Gennemgå overtagelsen")
		}
		if work.Answered() {
			return step(state, "project-progress", "Read the reply", "Læs svaret")
		}
		return step(state, "update-status", "Update status", "Opdater status")
	case work.Website != nil && work.Website.Address != "":
		return step(state, "hosted-website", "Check website", "Tjek hjemmeside")
	case p.Order != nil:
		return step(state, "order-heading", "See payments", "Se betalinger")
	case row.Closed != nil:
		status := requestStage("request-closed")
		if row.ByCustomer {
			status = "request-cancelled"
		}
		return step(status.Label(p.Lang), "project", "Read request", "Læs forespørgsel")
	case p.PaceReview != nil && (p.PaceReview.CanPause() || p.PaceReview.Kind == "held"):
		return step(state, "pace-review-title", "Review request", "Gennemgå forespørgsel")
	case p.LatestOfferDraftForReview() != 0:
		return step(label("Draft offer", "Udkast til tilbud"), "latest-private-offer", "Review saved draft", "Gennemgå gemt udkast")
	case p.Visibility.Active != 0 && p.OfferCorrection == nil:
		if follow := p.OfferFollowUp(); follow != nil {
			state = follow.Label
		} else {
			state = label("Offer shared", "Tilbud sendt")
		}
		for _, a := range p.Acceptances {
			if a.Current {
				state = label("Offer accepted", "Tilbud accepteret")
			}
		}
		return step(state, "offer", "See offer", "Se tilbud")
	case p.CanEditOffer():
		if p.ExpectedVersion > 0 {
			return step(label("Draft offer", "Udkast til tilbud"), "offer-editor-title", "Edit offer", "Rediger tilbud")
		}
		return step(label("Waiting for an offer", "Venter på tilbud"), "offer-editor-title", "Prepare offer", "Forbered tilbud")
	case len(p.Proposals) > 0:
		return step(state, "offer", "See offer", "Se tilbud")
	default:
		return step(state, "project", "Read request", "Læs forespørgsel")
	}
}

func (p triagePageData) hasOpenDelivery() bool {
	for _, delivery := range p.Deliveries {
		if delivery.State == "stopped" || delivery.State == "waiting" || delivery.CanFinish() {
			return true
		}
	}
	return false
}

func (p triagePageData) HasProjectWork() bool {
	w := p.Progress
	return p.Suggestions.Visible() || len(p.Questions.Rows) > 0 || len(p.Deliveries) > 0 || p.CanDeliver() || p.WorkReviewEnabled || p.IncludedTasksEnabled || w.Key != "" || w.HasActivity() || w.Confirmable != nil || w.RepositoryEditable || w.CodeHandoff != nil || w.ContentStatus != "" || w.Website != nil || w.Feedback != nil
}

// Only select from the stops the maintainer may still answer. An old link
// must never present the form for a different question.
func (p triagePageData) CurrentQuestion() *workStop {
	for i := range p.WorkStops {
		if p.Question == 0 || p.WorkStops[i].Sequence == p.Question {
			return &p.WorkStops[i]
		}
	}
	return nil
}
func (p *triagePageData) selectQuestion(id string) {
	if seq, err := strconv.ParseInt(id, 10, 64); err == nil && seq > 0 {
		p.Question = seq
		p.LanguageURL += "&question=" + strconv.FormatInt(seq, 10)
	}
}

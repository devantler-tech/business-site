package identity

import (
	"errors"
	"net/http"
)

var errProcessingScheduleRequired = errors.New("a project processing schedule is required")

// MissingProcessingSchedule applies to a hosted software offer. Without the
// schedule there is no data processing agreement, so it could never be ordered.
func (d projectProposal) MissingProcessingSchedule() bool {
	return d.MonthlyMinor > 0 && d.Service.Kind != proposalServiceAppointment && !d.Processing.complete()
}

// proposalScheduleGate refuses to share or accept such an offer. The company's
// own workspace orders without a customer data processing agreement.
func proposalScheduleGate(client string, quote projectProposal) error {
	if client != operatorWorkspace && quote.MissingProcessingSchedule() {
		return errProcessingScheduleRequired
	}
	return nil
}

// NeedsSchedule reports whether an offer on the operator's page still lacks its schedule.
func (p triagePageData) NeedsSchedule(offer projectProposal) bool {
	return len(p.Requests) == 1 && !p.Requests[0].Inbox.Internal && offer.MissingProcessingSchedule()
}

func (b *browser) renderProcessingScheduleError(w http.ResponseWriter, r *http.Request) {
	b.renderRequests(w, r, http.StatusConflict, "processing-schedule-missing", projectRequest{ID: r.PathValue("id")}, nil, "")
}

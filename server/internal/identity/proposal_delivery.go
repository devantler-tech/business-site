package identity

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/open-feature/go-sdk/openfeature"
)

var errDeliveryWindowRequired = errors.New("a delivery window is required")
var errDeliverySharingUnavailable = fmt.Errorf("%w: delivery sharing unavailable", ErrDenied)

// MissingDeliveryWindow applies to paid software, including older unclassified
// quotes. A paid appointment has its own date and duration, and an application that
// already runs is not delivered.
func (d projectProposal) MissingDeliveryWindow() bool {
	return (d.OneTimeMinor > 0 || d.MonthlyMinor > 0) && d.Service.Kind != proposalServiceAppointment && d.Service.DeliveryDays == 0 && !d.AlreadyRuns()
}

func (s *Foundation) deliveryWindowSetting(ctx context.Context) (bool, error) {
	result, err := s.flags.BooleanValueDetails(ctx, "portal-delivery-window", false, openfeature.NewEvaluationContext("", nil))
	if result.ErrorCode == openfeature.FlagNotFoundCode {
		return false, nil
	}
	return result.Value, err
}

func (s *Foundation) deliveryWindowRequired(ctx context.Context) bool {
	enabled, err := s.deliveryWindowSetting(ctx)
	return enabled || err != nil
}

// A new agreement can only use an incomplete legacy quote while the requirement
// is off. Reevaluate that decision at the existing final transaction gate.
func (s *Foundation) proposalDeliveryGate(ctx context.Context, quote projectProposal, ready func(context.Context) bool) (func(context.Context) bool, error) {
	if !quote.MissingDeliveryWindow() {
		return ready, nil
	}
	if s.deliveryWindowRequired(ctx) {
		return nil, errDeliveryWindowRequired
	}
	return func(ctx context.Context) bool {
		return ready(ctx) && !s.deliveryWindowRequired(ctx)
	}, nil
}

func (b *browser) renderDeliveryDraftError(w http.ResponseWriter, r *http.Request, status int, kind string) {
	page := b.data(r, kind, "", "")
	page.RequestID = r.PathValue("id")
	if kind == "delivery-window-unavailable" {
		page.Intro = ""
		page.Title = "Offer sharing unavailable"
		if page.Lang == "da" {
			page.Title = "Tilbuddet kan ikke deles"
		}
	}
	b.renderPortalPage(w, status, page)
}

func (b *browser) renderDeliveryOrderError(w http.ResponseWriter, r *http.Request) {
	b.renderRequests(w, r, http.StatusConflict, "delivery-window-missing", projectRequest{ID: r.PathValue("id")}, nil, "")
}

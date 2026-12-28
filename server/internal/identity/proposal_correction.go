package identity

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

type offerCorrection struct {
	Field   string
	form    url.Values
	draft   projectProposal
	filters triageListQuery
}

func (c offerCorrection) MissingMonthlyTerms() bool {
	return c.Field == "monthly-terms" && c.draft.MonthlyMinor > 0 && strings.TrimSpace(c.form.Get("monthly_terms")) == ""
}

func (p triagePageData) responseStatus() int {
	if p.OfferCorrection != nil {
		return http.StatusBadRequest
	}
	return http.StatusOK
}

func (p triagePageData) InvalidOfferInput() string {
	c := p.OfferCorrection
	if c == nil {
		return ""
	}
	if c.Field == "proposal-update-kind" && (!p.UpdateTermsEnabled || !c.draft.StandaloneSoftware() || c.draft.Service.Kind != proposalServiceSoftware) {
		return "proposal-service-kind"
	}
	return c.Field
}

func (p triagePageData) InvalidOfferFields() map[string]bool {
	field := p.InvalidOfferInput()
	if field == "" {
		return nil
	}
	return map[string]bool{strings.ReplaceAll(field, "-", "_"): true}
}

func (p triagePageData) OfferInputs() map[string]string {
	if p.OfferCorrection != nil {
		form := p.OfferCorrection.form
		values := make(map[string]string, len(form))
		for name := range form {
			values[name] = form.Get(name)
		}
		return values
	}
	draft := p.DraftProposal()
	if draft == nil {
		return map[string]string{"monthly_dkk": "0"}
	}
	values := map[string]string{
		"scope": draft.Scope, "deliverables": draft.Deliverables,
		"one_time_dkk": strconv.FormatInt(draft.OneTimeDKK(), 10), "monthly_dkk": strconv.FormatInt(draft.MonthlyDKK(), 10),
		"one_time_terms": draft.OneTimeTerms, "monthly_terms": draft.MonthlyTerms,
		"processing_schedule_en": draft.Processing.English, "processing_schedule_da": draft.Processing.Danish,
		"update_kind": draft.Updates.Kind, "update_scope": draft.Updates.Scope,
		"catalogue_price_key": draft.CataloguePriceKey, "agent_draft_id": draft.AgentDraftID,
	}
	if draft.AlreadyRuns() {
		values["already_runs"] = "yes"
	}
	if draft.ContentFormat == 2 {
		values["service_kind"] = string(draft.Service.Kind)
		if draft.Service.Kind == proposalServiceAppointment {
			values["appointment_minutes"] = strconv.Itoa(draft.Service.DurationMinutes)
			values["appointment_terms_en"] = draft.Service.AppointmentTermsEN
			values["appointment_terms_da"] = draft.Service.AppointmentTermsDA
		}
	}
	for name, number := range map[string]int{
		"delivery_days": draft.Service.DeliveryDays, "update_days": draft.Updates.Days,
	} {
		if number > 0 {
			values[name] = strconv.Itoa(number)
		}
	}
	return values
}

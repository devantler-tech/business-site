package identity

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
)

type proposalServiceKind string

const (
	proposalServiceSoftware    proposalServiceKind = "software"
	proposalServiceAppointment proposalServiceKind = "appointment"
	maxProposalDeliveryDays                        = 32767
)

// proposalServiceTerms is immutable accepted quote content. Neither these terms
// nor their digest is an execution or reservation grant.
type proposalServiceTerms struct {
	Kind                   proposalServiceKind
	DurationMinutes        int
	AppointmentTermsEN     string
	AppointmentTermsDA     string
	AppointmentTermsSHA256 string
	DeliveryDays           int `json:",omitempty"`
}

func appointmentTermsHash(english, danish string) (string, error) {
	data, err := json.Marshal(struct{ English, Danish string }{english, danish})
	if err != nil {
		return "", errTriageStorage
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func (s proposalServiceTerms) valid() bool {
	switch s.Kind {
	case proposalServiceSoftware:
		return s.DurationMinutes == 0 && s.AppointmentTermsEN == "" && s.AppointmentTermsDA == "" && s.AppointmentTermsSHA256 == "" &&
			s.DeliveryDays >= 0 && s.DeliveryDays <= maxProposalDeliveryDays
	case proposalServiceAppointment:
		// Bound before any future conversion to time.Duration. This is the
		// booking engine's representation ceiling, not availability or a sale.
		if s.DeliveryDays != 0 || s.DurationMinutes <= 0 || s.DurationMinutes > 1440 || !validRequestText(s.AppointmentTermsEN, 2000, true) || !validRequestText(s.AppointmentTermsDA, 2000, true) {
			return false
		}
		hash, err := appointmentTermsHash(s.AppointmentTermsEN, s.AppointmentTermsDA)
		return err == nil && hash == s.AppointmentTermsSHA256
	default:
		return false
	}
}

func parseProposalService(form url.Values) (int, proposalServiceTerms, bool) {
	if !form.Has("service_kind") {
		for _, name := range []string{"appointment_minutes", "appointment_terms_en", "appointment_terms_da", "delivery_days"} {
			if form.Has(name) {
				return 0, proposalServiceTerms{}, false
			}
		}
		return 1, proposalServiceTerms{}, true
	}
	s := proposalServiceTerms{Kind: proposalServiceKind(form.Get("service_kind"))}
	delivery := form.Get("delivery_days")
	if s.Kind == proposalServiceSoftware {
		if delivery != "" {
			days, valid := proposalNumber(delivery, maxProposalDeliveryDays)
			if !valid || days == 0 {
				return 0, proposalServiceTerms{}, false
			}
			s.DeliveryDays = days
		}
		return 2, s, form.Get("appointment_minutes") == "" && form.Get("appointment_terms_en") == "" && form.Get("appointment_terms_da") == ""
	}
	if s.Kind != proposalServiceAppointment || delivery != "" {
		return 0, proposalServiceTerms{}, false
	}
	minutes, ok := proposalNumber(form.Get("appointment_minutes"), 1440)
	if !ok || minutes == 0 {
		return 0, proposalServiceTerms{}, false
	}
	s.DurationMinutes = minutes
	for _, field := range []struct {
		name   string
		target *string
	}{{"appointment_terms_en", &s.AppointmentTermsEN}, {"appointment_terms_da", &s.AppointmentTermsDA}} {
		text := strings.ReplaceAll(strings.ReplaceAll(form.Get(field.name), "\r\n", "\n"), "\r", "\n")
		if !validRequestText(text, 2000, true) {
			return 0, proposalServiceTerms{}, false
		}
		*field.target = strings.TrimSpace(text)
	}
	hash, err := appointmentTermsHash(s.AppointmentTermsEN, s.AppointmentTermsDA)
	if err != nil {
		return 0, proposalServiceTerms{}, false
	}
	s.AppointmentTermsSHA256 = hash
	return 2, s, s.valid()
}

func serviceProposalContentHash(d projectProposal) (string, error) {
	if d.ContentFormat != 2 || !d.Service.valid() || !d.Updates.valid() ||
		(d.Updates.Kind != "" && (d.Service.Kind != proposalServiceSoftware || !d.StandaloneSoftware())) {
		return "", errProposalConflict
	}
	// Draft metadata and recorded provenance are bound separately from these
	// explicitly versioned commercial fields.
	// Keep the historical service proof byte-for-byte, then bind an explicit
	// window to that digest using the same tagged encoding as the database.
	service := d.Service
	service.DeliveryDays = 0
	content := struct {
		ContentFormat                                             int
		Scope, Deliverables, Currency, OneTimeTerms, MonthlyTerms string
		OneTimeMinor, MonthlyMinor                                int64
		Service                                                   proposalServiceTerms
	}{2, d.Scope, d.Deliverables, d.Currency, d.OneTimeTerms, d.MonthlyTerms, d.OneTimeMinor, d.MonthlyMinor, service}
	data, err := json.Marshal(content)
	if err != nil {
		return "", errTriageStorage
	}
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	if d.Updates.Kind != "" {
		return d.Updates.bind(digest, d.Service.DeliveryDays), nil
	}
	if d.Service.DeliveryDays != 0 {
		bound := sha256.Sum256([]byte("portal-delivery-days:" + strconv.Itoa(d.Service.DeliveryDays) + ":" + digest))
		digest = hex.EncodeToString(bound[:])
	}
	return digest, nil
}

func (d projectProposal) InvalidAppointmentPrice() bool {
	return d.Service.Kind == proposalServiceAppointment && (d.OneTimeMinor <= 0 || d.MonthlyMinor != 0)
}

// prepareProposalContract computes the immutable parent binding from the actual
// normalized content. A submitted digest is never accepted as that binding.
func prepareProposalContract(d projectProposal) (projectProposal, error) {
	if d.ContentFormat == 0 {
		d.ContentFormat = 1
	}
	if d.ContentFormat != 2 && d.Updates != (proposalUpdateTerms{}) {
		return projectProposal{}, errProposalConflict
	}
	hash, err := proposalContentHash(d)
	if err != nil {
		return projectProposal{}, err
	}
	d.ContentSHA256 = ""
	if d.ContentFormat == 2 {
		d.ContentSHA256 = hash
	}
	return d, nil
}

func proposalServiceValues(d projectProposal) []any {
	if d.ContentFormat == 1 {
		return []any{1, nil, nil, nil, nil, nil, nil, 0}
	}
	values := []any{2, string(d.Service.Kind), d.Service.DurationMinutes, nil, nil, nil, d.ContentSHA256, d.Service.DeliveryDays}
	if d.Service.Kind == proposalServiceAppointment {
		values[3], values[4], values[5] = d.Service.AppointmentTermsEN, d.Service.AppointmentTermsDA, d.Service.AppointmentTermsSHA256
	}
	return values
}

// deliveryWindow describes the agreed count from the start chosen at checkout.
func deliveryWindow(lang string, days int, early bool) string {
	if days == 0 {
		return ""
	}
	unit, start := "calendar days", "after the withdrawal period ends"
	if early {
		start = "after the order is placed"
	}
	if lang == "da" {
		unit, start = "kalenderdage", "efter fortrydelsesfristens udløb"
		if early {
			start = "efter ordren er afgivet"
		}
	}
	if days == 1 {
		unit = "calendar day"
		if lang == "da" {
			unit = "kalenderdag"
		}
	}
	return strconv.Itoa(days) + " " + unit + " " + start
}

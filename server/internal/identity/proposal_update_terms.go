package identity

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/open-feature/go-sdk/openfeature"
)

const (
	updateTermsIncluded  = "included"
	updateTermsStatutory = "statutory"
	maxUpdateDays        = 32767
)

var (
	errUpdateTermsRequired = errors.New("software update terms are required")
	errUpdateTermsAck      = errors.New("software update terms must be acknowledged")
	errUnexpectedUpdateAck = errors.New("the offer does not require an update acknowledgement")
)

// proposalUpdateTerms records the update coverage promised beyond statutory rights.
type proposalUpdateTerms struct {
	Kind  string
	Scope string
	Days  int
}

// StandaloneSoftware also recognizes older paid quotes from before service kinds.
func (d projectProposal) StandaloneSoftware() bool {
	return d.OneTimeMinor > 0 && d.MonthlyMinor == 0 && d.Service.Kind != proposalServiceAppointment
}

func (d projectProposal) MissingUpdateTerms() bool {
	return d.StandaloneSoftware() && d.Updates.Kind == ""
}

func (t proposalUpdateTerms) StatutoryOnly() bool {
	return t.Kind == updateTermsStatutory
}

// Description gives the quote and the retained confirmation the same coverage.
func (t proposalUpdateTerms) Description(lang string) string {
	switch t.Kind {
	case updateTermsStatutory:
		if lang == "da" {
			return "Lovpligtige opdateringer er dækket. Tilbuddet omfatter ingen yderligere opdateringer."
		}
		return "Statutory updates are covered. This quote includes no additional updates."
	case updateTermsIncluded:
		days := strconv.Itoa(t.Days)
		if lang == "da" {
			unit := " kalenderdage"
			if t.Days == 1 {
				unit = " kalenderdag"
			}
			return "Yderligere opdateringer i " + days + unit + " efter levering: " + t.Scope + "\nLovpligtige opdateringer er dækket."
		}
		unit := " calendar days"
		if t.Days == 1 {
			unit = " calendar day"
		}
		return "Additional updates for " + days + unit + " after delivery: " + t.Scope + "\nStatutory updates are covered."
	}
	return ""
}

func parseProposalUpdateTerms(form url.Values) (proposalUpdateTerms, bool) {
	terms := proposalUpdateTerms{
		Kind:  form.Get("update_kind"),
		Scope: strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(form.Get("update_scope"), "\r\n", "\n"), "\r", "\n")),
	}
	rawDays := form.Get("update_days")
	if rawDays != "" {
		days, valid := proposalNumber(rawDays, maxUpdateDays)
		if !valid || days == 0 {
			return proposalUpdateTerms{}, false
		}
		terms.Days = days
	}
	return terms, terms.valid()
}

func (t proposalUpdateTerms) valid() bool {
	switch t.Kind {
	case "", updateTermsStatutory:
		return t.Scope == "" && t.Days == 0
	case updateTermsIncluded:
		return validRequestText(t.Scope, 600, true) && t.Days > 0 && t.Days <= maxUpdateDays
	default:
		return false
	}
}

func (t proposalUpdateTerms) bind(hash string, deliveryDays int) string {
	sum := sha256.Sum256([]byte("portal-update-terms:" + t.Kind + ":" + strconv.Itoa(t.Days) + ":" +
		strconv.Itoa(deliveryDays) + ":" + t.Scope + ":" + hash))
	return hex.EncodeToString(sum[:])
}

func (t proposalUpdateTerms) values() []any {
	if t.Kind == "" {
		return []any{nil, nil, nil}
	}
	if t.StatutoryOnly() {
		return []any{t.Kind, nil, nil}
	}
	return []any{t.Kind, t.Scope, t.Days}
}

func (s *Foundation) updateTermsSetting(ctx context.Context) (bool, error) {
	result, err := s.flags.BooleanValueDetails(ctx, "portal-update-terms", false, openfeature.NewEvaluationContext("", nil))
	if result.ErrorCode == openfeature.FlagNotFoundCode {
		return false, nil
	}
	return result.Value, err
}

func (s *Foundation) proposalUpdateTermsGate(ctx context.Context, quote projectProposal, ready func(context.Context) bool) (func(context.Context) bool, error) {
	if !quote.StandaloneSoftware() {
		return ready, nil
	}
	enabled, err := s.updateTermsSetting(ctx)
	if err != nil {
		return nil, ErrDenied
	}
	if quote.MissingUpdateTerms() && enabled {
		return nil, errUpdateTermsRequired
	}
	if !quote.MissingUpdateTerms() && !enabled {
		return nil, ErrDenied
	}
	return func(ctx context.Context) bool {
		current, err := s.updateTermsSetting(ctx)
		return err == nil && current == enabled && ready(ctx)
	}, nil
}

func (b *browser) renderUpdateTermsError(w http.ResponseWriter, r *http.Request, view string) {
	b.renderRequests(w, r, http.StatusConflict, view, projectRequest{ID: r.PathValue("id")}, nil, "")
}

package identity

import (
	"net/url"
	"slices"
	"strings"
)

// These are preferences for an offer. They do not select order items or prices.
type requestPreferences struct {
	Hosting, Pace string
	Addons        []string
}

func parseRequestPreferences(form url.Values, product, project string) (requestPreferences, bool) {
	p := requestPreferences{Hosting: form.Get("request_hosting"), Pace: form.Get("request_pace")}
	values := form["request_addon"]
	if project != "" || product == "other" {
		return requestPreferences{}, p.Hosting == "" && p.Pace == "" && len(values) == 0
	}
	validHosting := p.Hosting == "" || p.Hosting == "include" || p.Hosting == "standalone"
	validPace := p.Pace == "" || (p.Hosting == "include" && isRequestPace(p.Pace))
	if !validHosting {
		p.Hosting = ""
	}
	if !validPace {
		p.Pace = ""
	}
	for _, offer := range availableAddons(product, false) {
		if slices.Contains(values, offer.ID) {
			p.Addons = append(p.Addons, offer.ID)
		}
	}
	return p, validHosting && validPace && len(p.Addons) == len(values)
}

func isRequestPace(id string) bool {
	switch id {
	case "pace-slow", "pace-medium", "pace-fast":
		return true
	default:
		return false
	}
}

func (p requestPreferences) Equal(other requestPreferences) bool {
	return p.Hosting == other.Hosting && p.Pace == other.Pace && slices.Equal(p.Addons, other.Addons)
}

func (p requestPreferences) Labels(lang string) []string {
	var labels []string
	if p.Hosting == "include" {
		if lang == "da" {
			labels = append(labels, "Administreret hosting")
		} else {
			labels = append(labels, "Managed hosting")
		}
	}
	if p.Hosting == "standalone" {
		if lang == "da" {
			labels = append(labels, "Uden hosting")
		} else {
			labels = append(labels, "No hosting")
		}
	}
	if pace, ok := findAddon(p.Pace); ok {
		labels = append(labels, pace.text(lang).Title)
	}
	for _, id := range p.Addons {
		if offer, ok := findAddon(id); ok {
			labels = append(labels, offer.text(lang).Title)
		} else {
			labels = append(labels, id)
		}
	}
	return labels
}

type requestOption struct {
	ID, Title, Products string
	Price               int64
	Selected            bool
}

func (p requestPageData) RequestOptions() []requestOption {
	var choices []requestOption
	for _, offer := range offerings.Addons {
		if offer.Kind == "one-time" {
			choices = append(choices, requestOption{
				ID:       offer.ID,
				Title:    offer.text(p.Lang).Title,
				Products: strings.Join(offer.Offerings, " "),
				Price:    offer.Price,
				Selected: slices.Contains(p.Request.Preferences.Addons, offer.ID),
			})
		}
	}
	return choices
}

func (p requestPageData) RequestPaceOptions() []requestOption {
	var choices []requestOption
	for _, offer := range offerings.Addons {
		if isRequestPace(offer.ID) {
			choices = append(choices, requestOption{ID: offer.ID, Title: offer.text(p.Lang).Title, Selected: p.Request.Preferences.Pace == offer.ID})
		}
	}
	return choices
}

package identity

import (
	"strings"
	"testing"
)

// cspell:words beregning mindst måneders skriftligt udgangen varsel

// TestGeneratedOfferStatesHowHostingEnds: the terms and the home page say that the offer
// states the notice we give when we end hosting, and what the customer then receives.
func TestGeneratedOfferStatesHowHostingEnds(t *testing.T) {
	want := map[string]string{
		"en": "\n- If hosting ends: your content and code as a zip file, at no cost. If I end it, you get at least three months’ written notice, to the end of a month.",
		"da": "\n- Hvis hostingen ophører: dit indhold og din kode som en zip-fil uden beregning. Opsiger jeg den, får du mindst tre måneders skriftligt varsel til udgangen af en måned.",
	}
	for _, product := range []string{"website", "app", "service"} {
		for lang, text := range want {
			for _, pace := range []bool{false, true} {
				request := projectRequest{ID: "fictional", Product: product, Title: "Fictional bakery"}
				hosted, ok := catalogueProposal(request, lang, pace)
				if !ok || !strings.HasSuffix(hosted.Deliverables, text) || !validRequestText(hosted.Deliverables, 1200, true) {
					t.Errorf("%s %s pace=%t: the offer does not say how hosting ends: %q", product, lang, pace, hosted.Deliverables)
				}
				request.Preferences.Hosting = "standalone"
				if alone, _ := catalogueProposal(request, lang, pace); strings.Contains(alone.Deliverables, "zip") || alone.Deliverables == "" {
					t.Errorf("%s %s pace=%t: an offer without hosting describes its end", product, lang, pace)
				}
			}
		}
	}
}

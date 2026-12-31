package identity

import (
	"strings"
	"testing"
)

// cspell:words aftalen beregning bryder dages forpligtelse groft koden kortere loven mindst måneds siger skriftligt stoppe udgangen varsel varslet

// TestGeneratedOfferStatesHowHostingEnds: the terms and the home page say that the offer
// states the notice we give when we end hosting, and what the customer then receives.
// Every generated offer also says what happens if we have to stop a project early.
func TestGeneratedOfferStatesHowHostingEnds(t *testing.T) {
	want := map[string]string{
		"en": "\n- If hosting ends: your content and code as a zip file, at no cost. If I end it, you get at least one month’s written notice, to the end of a month. The notice can be shorter if the law or another obligation of mine requires it, or if you seriously breach the agreement. I then give at least seven days’ notice whenever I can. If you misuse the hosting, “What hosting may not be used for” in the terms applies instead.",
		"da": "\n- Hvis hostingen ophører: dit indhold og din kode som en zip-fil uden beregning. Opsiger jeg den, får du mindst én måneds skriftligt varsel til udgangen af en måned. Varslet kan være kortere, hvis loven eller en anden forpligtelse, jeg har, kræver det, eller hvis du groft bryder aftalen. Så giver jeg mindst syv dages varsel, når jeg kan. Misbruger du hostingen, gælder »Det må hostingen ikke bruges til« i vilkårene i stedet.",
	}
	stop := map[string]string{
		"en": "\n- If I have to stop before the project is finished, because the law or another obligation of mine requires it: I tell you at once, and you get what has been made, including the code. You pay only for the part you can use, and I refund the rest.",
		"da": "\n- Hvis jeg må stoppe, før projektet er færdigt, fordi loven eller en anden forpligtelse, jeg har, kræver det: Jeg siger til med det samme, og du får det, der er lavet, også koden. Du betaler kun for den del, du kan bruge, og får resten tilbage.",
	}
	for _, product := range []string{"website", "app", "service"} {
		for lang, text := range want {
			for _, pace := range []bool{false, true} {
				request := projectRequest{ID: "fictional", Product: product, Title: "Fictional bakery"}
				hosted, ok := catalogueProposal(request, lang, pace)
				if !ok || !strings.HasSuffix(hosted.Deliverables, stop[lang]+text) || !validRequestText(hosted.Deliverables, 1200, true) {
					t.Errorf("%s %s pace=%t: the offer does not say how hosting ends: %q", product, lang, pace, hosted.Deliverables)
				}
				request.Preferences.Hosting = "standalone"
				if alone, _ := catalogueProposal(request, lang, pace); strings.Contains(alone.Deliverables, "zip") || !strings.HasSuffix(alone.Deliverables, stop[lang]) {
					t.Errorf("%s %s pace=%t: an offer without hosting describes its end, or not what happens if we have to stop: %q", product, lang, pace, alone.Deliverables)
				}
			}
		}
	}
}

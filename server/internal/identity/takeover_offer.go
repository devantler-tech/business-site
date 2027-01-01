package identity

import (
	"slices"
	"strings"
)

// cspell:words overtag overtagelse kører flytter ændrer accepterer testadresse godkender domænet flyttes bygges startes overvåges
// cspell:words lukkes sikkerhedshuller afprøves sikkerhedskopieres laves

// takeoverSize is one of the three fixed one-time prices for bringing a project that the
// customer already has to our standards (#2240). The maintainer approved them on
// 31 December 2026. A larger or unclear project has no size: the maintainer decides.
type takeoverSize struct {
	ID       string
	SetupDKK int64
	text     map[string]takeoverText
}

type takeoverText struct{ name, fits, work string }

// takeoverChoice is a size as the operator reads it. Fits says which projects have that
// size; the customer never sees it.
type takeoverChoice struct {
	ID, Name, Fits string
	SetupDKK       int64
}

func takeoverChoices(lang string) (choices []takeoverChoice) {
	for _, size := range takeoverSizes {
		choices = append(choices, takeoverChoice{size.ID, size.text[lang].name, size.text[lang].fits, size.SetupDKK})
	}
	return choices
}

var takeoverSizes = []takeoverSize{
	{"small", 1500, map[string]takeoverText{
		"en": {"Small", "It builds and starts at once. It stores nothing, or only files.", "Your project set up to be built, started and monitored my way"},
		"da": {"Lille", "Det kan bygges og startes med det samme. Det gemmer intet eller kun filer.", "Dit projekt gjort klar til at blive bygget, startet og overvåget på min måde"},
	}},
	{"medium", 4000, map[string]takeoverText{
		"en": {"Medium", "It has a database, a sign-in or a form, or it is built on old parts.", "Your data moved, and known security faults in the parts it is built on closed"},
		"da": {"Mellem", "Det har en database, et login eller en formular, eller det bygger på gamle dele.", "Dine data flyttet, og kendte sikkerhedshuller i de dele, det bygger på, lukket"},
	}},
	{"large", 9000, map[string]takeoverText{
		"en": {"Large", "It has several parts, no tests, or data stored in a way we can’t back up.", "Your data moved, and the parts that can’t be tested or backed up today rebuilt first"},
		"da": {"Stor", "Det har flere dele, ingen tests eller data, vi ikke kan tage backup af.", "Dine data flyttet, og de dele, der ikke kan testes eller tages backup af i dag, bygget om først"},
	}},
}

type takeoverOffer struct {
	scope, promise, oneTime string
	deliverables            []string // after the work that belongs to the size
}

var takeoverOffers = map[string]takeoverOffer{
	"en": {
		scope:   "Takeover and hosting",
		promise: "Your project runs somewhere else today. I change its code to my standards, move it to my hosting, and then run and maintain it. My agreement terms say what hosting may not be used for.",
		oneTime: "The one-time price is fixed for the takeover described here. When you accept, you agree that I change the project’s code to my standards before it goes live. New features are agreed separately.",
		deliverables: []string{
			"A test address, where you approve the result before your domain is moved",
			"Hosting, monitoring, backups, bug fixes and security updates",
		},
	},
	"da": {
		scope:   "Overtagelse og hosting",
		promise: "Dit projekt kører et andet sted i dag. Jeg ændrer koden, så den følger mine standarder, flytter projektet til min hosting og driver og vedligeholder det derefter. Mine aftalebetingelser siger, hvad hostingen ikke må bruges til.",
		oneTime: "Engangsprisen er fast for den overtagelse, der er beskrevet her. Når du accepterer, siger du ja til, at jeg ændrer projektets kode, så den følger mine standarder, før det går i luften. Nye funktioner aftales særskilt.",
		deliverables: []string{
			"En testadresse, hvor du godkender resultatet, før dit domæne flyttes",
			"Hosting, overvågning, backup, fejlrettelser og sikkerhedsopdateringer",
		},
	},
}

// takeoverProposal drafts the offer for a project the customer already has. The monthly
// price and terms are the published ones for its kind. The price of building a new
// project doesn't apply, so nothing is compared with it.
func takeoverProposal(request projectRequest, id, lang string, paceOffer bool) (projectProposal, bool) {
	i := slices.IndexFunc(takeoverSizes, func(size takeoverSize) bool { return size.ID == id })
	if lang != "da" {
		lang = "en"
	}
	draft, ok := generatedProposal(request.Product, request.Title, lang, paceOffer)
	if i < 0 || !ok {
		return projectProposal{}, false
	}
	size, offer := takeoverSizes[i], takeoverOffers[lang]
	draft.ContentFormat = 2
	draft.Service = proposalServiceTerms{Kind: proposalServiceSoftware}
	draft.Scope = offer.scope + ": " + strings.TrimSpace(request.Title) + "\n\n" + offer.promise
	work := append([]string{size.text[lang].work}, offer.deliverables...)
	draft.Deliverables = "- " + strings.Join(append(work, offerings.ProjectStop[lang], offerings.HostingEnd[lang]), "\n- ")
	draft.OneTimeMinor = size.SetupDKK * 100
	draft.OneTimeTerms = offer.oneTime + " " + offerings.VAT[lang]
	return draft, true
}

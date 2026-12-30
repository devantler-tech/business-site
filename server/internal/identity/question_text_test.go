package identity

// cspell:words jeres åbningstider billede forsiden hvilken beskrive menuen billedet overskriften
// cspell:words caféens skilt blågrønt gult teksten åbent korrekt mandagen lukker fredagen står
// cspell:words billetten arrangementet prislisten rigtige foretrækker grøn telefon trykker
// cspell:words trin kategorier ordrenummer prikken logoet

import (
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/workerapi"
)

func TestWorkQuestionFreeText(t *testing.T) {
	// Each row exercises an ordinary question in both customer languages.
	questions := [][2]string{
		{"What are your opening hours?", "Hvad er jeres åbningstider?"},
		{"May we use this photo?", "Må vi bruge dette billede?"},
		{"Which 3 pictures should be on the front page?", "Hvilke 3 billeder skal være på forsiden?"},
		{"Which page is missing?", "Hvilken side mangler?"},
		{"Could you describe the menu?", "Kan du beskrive menuen?"},
		{"Where should the photo go?", "Hvor skal billedet være?"},
		{"What did you expect to see?", "Hvad forventede du at se?"},
		{"What should the heading say?", "Hvad skal der stå i overskriften?"},
		{"Is the café’s sign blue-green or yellow?", "Er caféens skilt blågrønt eller gult?"},
		{"Is the text “Open” correct?", "Er teksten “Åbent” korrekt?"},
		{"Are you open on Monday?", "Har I åbent om mandagen?"},
		{"Do you close at 17:30 on Fridays?", "Lukker I kl. 17.30 om fredagen?"},
		{"Which date is shown on the ticket?", "Hvilken dato står der på billetten?"},
		{"Is the event on 2 May?", "Er arrangementet den 2. maj?"},
		{"Where should the price list go?", "Hvor skal prislisten være?"},
		{"Which currency do you show, DKK or EUR?", "Hvilken valuta viser I, DKK eller EUR?"},
		{"Should the search show all 3 results?", "Skal søgningen vise alle 3 resultater?"},
		{"Is one picture enough?", "Er 1 billede nok?"},
		{"The page has two buttons. Which one is broken?", "Siden har to knapper. Hvilken virker ikke?"},
		{"Is this the right page? What is missing?", "Er det den rigtige side? Hvad mangler?"},
		{"Which 2 PDF files are missing?", "Hvilke 2 PDF-filer mangler?"},
		{"Is 80% the right size?", "Er 80 % den rigtige størrelse?"},
		{"Is this a 1920 × 1080 photo?", "Er billedet på 1920 × 1080?"},
		{"Do you prefer blue, green or red?", "Foretrækker du blå, grøn eller rød?"},
		{"Does this happen on a phone?", "Sker det på en telefon?"},
		{"What happens after you press Save?", "Hvad sker der, når du trykker på Gem?"},
		{"Which browser do you use?", "Hvilken browser bruger du?"},
		{"Do you mean step 1, 2 or 3?", "Mener du trin 1, 2 eller 3?"},
		{"Which of the ten categories should be first?", "Hvilken af de ti kategorier skal stå først?"},
		{"Is order number 123456 visible?", "Kan du se ordrenummer 123456?"},
		{"Is it on page 12, 14, 16 or 18?", "Er det på side 12, 14, 16 eller 18?"},
		{"Do you mean the dot above the logo?", "Mener du prikken over logoet?"},
	}
	for _, pair := range questions {
		for _, text := range pair {
			if got := questionRefusal(text); got != "" {
				t.Errorf("%q refused as %s", text, got)
			}
		}
	}
}

func TestWorkQuestionTextLength(t *testing.T) {
	maximum := "Er " + strings.Repeat("ø", 496) + "?"
	if got := questionRefusal(maximum); got != "" {
		t.Fatal("500 characters refused", got)
	}
	for _, text := range []string{"", " ", "Æ" + maximum} {
		if got := questionRefusal(text); got != "length" {
			t.Errorf("length refusal was %q", got)
		}
	}
}

func TestWorkQuestionRefusesUnsafeText(t *testing.T) {
	for _, tc := range []struct {
		reason string
		texts  []string
	}{
		{"plain-text", []string{
			"Is it <b>blue</b>?", "Is it **blue**?", "Is it _blue_?", "Is it &lt;blue&gt;?",
			"Is it [blue](menu)?", "# Heading", "Is it\nblue?", "Is it\tblue?", "Is it\x00blue?",
			"Is it \u200b blue?", "Is it \u202e blue?", "Is it \xff blue?",
		}},
		{"amount", []string{
			"Is it $5?", "Is it 5 €?", "Is that DKK 35?", "Is it 20dkk?", "Is it usd12?",
			"Er det 35,50 kr.?", "Er det kr. 35?", "Er det ５０\u00a0EUR?", "Is it ¥١٢?",
		}},
		{"email", []string{
			"Is it hello@example.invalid?", "Is it hello＠example.invalid?", "Is it hello @ example.invalid?",
		}},
		{"link", []string{
			"Can you visit https://example.invalid?", "Is it bakery.invalid?", "Is it bakery。invalid?",
			"Is it www.example.invalid?", "What about https://localhost/menu?",
		}},
		{"phone", []string{
			"Can we call +1 (202) 555-0134?", "Is it 5550134?", "Is it 555.0134?",
			"Can we call １２ ３４ ５６ ７８?", "Er det 00 00 00 00?",
		}},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			for _, text := range tc.texts {
				if got := questionRefusal(text); got != tc.reason || !(workerapi.QuestionResult{Status: got}).Valid() {
					t.Errorf("%q returned %q, want %q", text, got, tc.reason)
				}
			}
		})
	}
}

package mail

import (
	"html"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/mail/fixture"
)

var (
	outsideContent = regexp.MustCompile(`(?s)^.*?</h1>|<tr><td class="pad muted" align="center".*$`)
	buttonLabel    = regexp.MustCompile(`(<a href="[^"]*" style="display:inline-block[^>]*>)[^<]*`)
	tag            = regexp.MustCompile(`<[^>]*>`)
	remoteLoad     = regexp.MustCompile(`(?i)src="(?:https?:)?//|url\(|<link|<script|<iframe|<form`)
	underlines     = regexp.MustCompile(`(?m)^-{3,}$`)
)

// words reduces the designed view to the message's own words, in order.
func words(designed string) []string {
	designed = outsideContent.ReplaceAllString(designed, "")
	designed = buttonLabel.ReplaceAllString(designed, "$1")
	return strings.Fields(html.UnescapeString(tag.ReplaceAllString(designed, " ")))
}

const designedBody = `Din ordre er bekræftet

Ordre: 7f3a
Afgivet: 22. december 2026 kl. 12.00 (UTC)

Betaling og næste trin
----------------------
Se ordren under "Dine projektforespørgsler":
https://portal.devantler.tech/sign-in?lang=da

Priser
------
Månedspris: 300 DKK forud den 1. i hver måned
  Slutter, når du opsiger den.

Omfang:
<script>alert("x")</script> & <img src=https://example.invalid/p.png>
https://example.invalid/not-ours
https://portal.devantler.tech/second-link
Note: it's {{.Secret}} "quoted"
`

func TestDesignedViewHasTheSameWordsAndEscapesCustomerText(t *testing.T) {
	long := designedBody + "\nBetingelser\n-----------\n" + strings.Repeat("Et afsnit: med vilkår og en pris på 300 DKK.\n\n", 150)
	for name, body := range map[string]string{"short": designedBody, "long terms": long, "one line": "Pace ophører.", "only dashes": "---\n---\nx"} {
		designed := brandedHTML("Ordrebekræftelse fra Devantler Tech", body)
		want := strings.Fields(body)
		if name != "only dashes" {
			want = strings.Fields(underlines.ReplaceAllString(body, ""))
		}
		got := words(designed)
		if name == "only dashes" {
			got, want = got[len(got)-1:], want[len(want)-1:]
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: the designed view differs from the text:\n got %q\nwant %q", name, got, want)
		}
		if remoteLoad.MatchString(designed) {
			t.Errorf("%s: the designed view loads or runs something", name)
		}
	}
	designed := brandedHTML("Ordrebekræftelse fra Devantler Tech", designedBody)
	for _, want := range []string{
		`<html lang="da">`, `>Åbn portalen</a>`, `href="https://portal.devantler.tech/sign-in?lang=da"`,
		`&lt;script&gt;`, `<strong>Omfang:</strong>`, `@media(prefers-color-scheme:dark)`,
	} {
		if !strings.Contains(designed, want) {
			t.Errorf("the designed view lacks %q", want)
		}
	}
	if strings.Count(designed, `class="button"`) != 1 || strings.Contains(designed, `href="https://example.invalid`) {
		t.Error("only the portal's first link may become a button")
	}
	if english := brandedHTML("Order confirmation from Devantler Tech", "x\n\nhttps://portal.devantler.tech/"); !strings.Contains(english, `<html lang="en">`) || !strings.Contains(english, ">Open the portal</a>") {
		t.Error("an English message is not presented in English")
	}
}

func TestOnlyExactOwnHostsAreLinked(t *testing.T) {
	for _, link := range []string{
		"http://portal.devantler.tech/", "https://portal.devantler.tech.example.invalid/", "https://portal.devantler.tech@example.invalid/",
		"https://portal.devantler.tech:8443/", "javascript:alert(1)", "https://portal.devantler.tech/ and more", "//portal.devantler.tech/",
	} {
		if designed := brandedHTML("Subject", "Text\n\n"+link); strings.Contains(designed, `class="button"`) {
			t.Errorf("%q became a button", link)
		}
	}
}

// Gmail cuts off a message after 102 KB of HTML. Complete terms with a
// processing agreement must stay well under that.
func TestLongTermsStayBelowTheClippingLimit(t *testing.T) {
	paragraph := strings.Repeat("Vilkår for levering, betaling og fortrydelse gælder for aftalen. ", 4) + "\n\n"
	body := designedBody + "\nBetingelser\n-----------\n" + strings.Repeat(paragraph, 250)
	if size := len(brandedHTML("Ordrebekræftelse fra Devantler Tech", body)); size > 100_000 || len(body) < 60_000 {
		t.Fatalf("%d bytes of text became %d bytes of HTML", len(body), size)
	}
}

func TestSendCarriesTextDesignAndLogoTogether(t *testing.T) {
	receiver := fixture.Start(t, true, "250 queued")
	sender, err := New(receiver.Addr, fixture.Username, fixture.Password, DefaultFrom, receiver.Roots)
	if err != nil {
		t.Fatal(err)
	}
	if err = sender.Send(t.Context(), Message{ID: "x", To: "client@example.invalid", Subject: "Kvittering for din fortrydelse", Body: designedBody + ".\n"}); err != nil {
		t.Fatal(err)
	}
	message := receiver.Messages()[0]
	text, designed, types, err := message.Bodies()
	if err != nil {
		t.Fatal(err)
	}
	// Clients show the last alternative they support, so the design comes last.
	if want := []string{"multipart/alternative", "text/plain", "multipart/related", "text/html", "image/png"}; !slices.Equal(types, want) {
		t.Errorf("parts are %q, want %q", types, want)
	}
	if text != designedBody+".\n" {
		t.Errorf("the plain text changed: %q", text)
	}
	if !strings.Contains(designed, `src="cid:logo@devantler.tech"`) || !strings.Contains(message.Data, "Content-Id: <logo@devantler.tech>") {
		t.Error("the logo is not carried inside the message")
	}
	for line := range strings.SplitSeq(message.Data, "\r\n") {
		if len(line) > 998 {
			t.Fatal("a line exceeds the SMTP limit")
		}
	}
}

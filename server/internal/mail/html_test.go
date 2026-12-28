package mail

// cspell:words stoppet færdigt ændring begrænsning

import (
	"bytes"
	"encoding/base64"
	"html"
	"io"
	"mime"
	"mime/multipart"
	letter "net/mail"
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
Se ordren her:
https://portal.devantler.tech/sign-in?lang=da&request=ABCDEFGHIJKLMNOPQRSTUVWXYZ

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
		`<html lang="da">`, `>Åbn portalen</a>`, `href="https://portal.devantler.tech/sign-in?lang=da&amp;request=ABCDEFGHIJKLMNOPQRSTUVWXYZ"`,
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

func receiverAndSender(t *testing.T) (*fixture.Server, *Sender) {
	t.Helper()
	receiver := fixture.Start(t, true, "250 queued")
	sender, err := New(receiver.Addr, fixture.Username, fixture.Password, DefaultFrom, receiver.Roots)
	if err != nil {
		t.Fatal(err)
	}
	return receiver, sender
}

func TestSendCarriesTextDesignAndLogoTogether(t *testing.T) {
	receiver, sender := receiverAndSender(t)
	if err := sender.Send(t.Context(), Message{ID: "x", To: "client@example.invalid", Subject: "Kvittering for din fortrydelse", Body: designedBody + ".\n"}); err != nil {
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

func TestSendAttachesAFileAfterTheDesignedMessage(t *testing.T) {
	receiver, sender := receiverAndSender(t)
	file := []byte("%PDF-1.4 " + strings.Repeat("fictional ", 40))
	if err := sender.Send(t.Context(), Message{ID: "x", To: "client@example.invalid", Subject: "Din faktura fra Devantler Tech", Body: designedBody,
		Attachment: &Attachment{Name: "faktura.pdf", ContentType: "application/pdf", Data: file}}); err != nil {
		t.Fatal(err)
	}
	message, err := letter.ReadMessage(strings.NewReader(receiver.Messages()[0].Data))
	if err != nil {
		t.Fatal(err)
	}
	kind, params, err := mime.ParseMediaType(message.Header.Get("Content-Type"))
	if err != nil || kind != "multipart/mixed" {
		t.Fatalf("the message is %q: %v", kind, err)
	}
	parts := multipart.NewReader(message.Body, params["boundary"])
	first, err := parts.NextPart()
	if err != nil || !strings.HasPrefix(first.Header.Get("Content-Type"), "multipart/alternative; boundary=") {
		t.Fatalf("the designed message does not come first: %v", err)
	}
	second, err := parts.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(base64.NewDecoder(base64.StdEncoding, second))
	if err != nil || !bytes.Equal(data, file) || second.FileName() != "faktura.pdf" || second.Header.Get("Content-Type") != "application/pdf" {
		t.Fatalf("the attachment is %q with %d bytes: %v", second.FileName(), len(data), err)
	}
}

// TestDanishSubjectsMarkTheEmailAsDanish: a screen reader picks its voice from the
// document's language. Add every new Danish subject here.
func TestDanishSubjectsMarkTheEmailAsDanish(t *testing.T) {
	for _, subject := range []string{
		"Ordrebekræftelse fra Devantler Tech", "Kvittering for din fortrydelse",
		"Dine månedlige ydelser stopper", "Dit månedlige tilvalg stopper", "Din månedlige kortbetaling er stoppet",
		"Din faktura fra Devantler Tech", "Dit projekt er færdigt, og Pace begynder",
		"Bekræftelse af ændring af Pace", "Bekræftelse af opsigelse af Pace", "Kvittering for fortrydelse af Pace",
		"Vi har modtaget din indberetning", "Beslutning om din indberetning", "Begrundelse for en begrænsning af hosting",
	} {
		if !strings.Contains(brandedHTML(subject, "Fixture"), `<html lang="da">`) {
			t.Errorf("%q is not marked as Danish", subject)
		}
	}
}

package enquiries

// cspell:words Projektforespørgsel systemintegration Vaner Integrationsprojekt donotreply

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mail"
)

// keptMonths is how long an enquiry without an agreement is kept after the last contact, as the
// privacy notice says.
const keptMonths = 6

// shownDates keeps the report inside the 4096 bytes of a finished job's status.
const shownDates = 100

// subjects are the ones the website puts in its email drafts. A test compares them with the website.
var subjects = []string{
	"Project inquiry – Devantler Tech", "Projektforespørgsel – Devantler Tech",
	"Systems integration enquiry", "Forespørgsel om systemintegration",
	"Fixed-price web app enquiry", "Forespørgsel om webapp til fast pris",
	"Free website check", "Gratis gennemgang af hjemmeside",
	"Website for a coach or therapist", "Hjemmeside til coach eller terapeut",
	"Fixed-price website enquiry", "Forespørgsel om hjemmeside til fast pris",
	"Website enquiry (AS - Coaching, vaner og ro)", "Hjemmeside på Fyn", "Hjemmeside (AS - Coaching, vaner og ro)",
	// Drafts before 30 December 2026 used these two.
	"Website enquiry from the AS Coaching case study", "Hjemmeside – AS Coaching og Vaner",
	"Integration enquiry from Bookkeeper", "Integrationsprojekt via Bookkeeper",
	"Web app project – event app", "Webapp – arrangement",
	"Move to your hosting", "Flytning til din hosting",
}

// Known says who the portal knows by address: true for a customer with an
// agreement, false for someone who has signed in but agreed on nothing.
type Known map[string]bool

// Report holds the last contact of each conversation and nothing else, so nothing a person
// wrote can reach whoever reads it.
type Report struct {
	checked time.Time
	// Old conversations are enquiries with no contact for six months.
	Old []time.Time
	// Unsure ones are just as old, but may be something else. A person has to look.
	Unsure []time.Time
}

// Count reads the mailbox once and changes nothing in it.
func Count(ctx context.Context, client *http.Client, mailbox Mailbox, known Known, now time.Time) (Report, error) {
	messages, folders, err := mailbox.read(ctx, client)
	if err != nil {
		return Report{}, err
	}
	people := Known{}
	for address, agreed := range known {
		key := mail.MailboxKey(address)
		people[key] = people[key] || agreed
	}
	return classify(messages, folders, people, mailbox.ownDomain(), now), nil
}

type verdict int

const (
	leave verdict = iota // not an enquiry
	old
	unsure
)

type conversation struct {
	first      message
	people     map[string]bool // everyone outside our own domain
	last       time.Time
	answered   bool // we wrote in it
	automated  bool // every message from outside was sent by a machine
	filed      bool // someone moved a message to a folder of their own
	recognized bool // it began with one of the website's email drafts
}

func classify(messages []message, folders map[string]string, known Known, own string, now time.Time) Report {
	conversations, lastContact := map[string]*conversation{}, map[string]time.Time{}
	slices.SortStableFunc(messages, func(a, b message) int { return a.Received.Compare(b.Received) })
	for _, received := range messages {
		filed, counts := placed(received, folders)
		if !counts {
			continue
		}
		talk := conversations[received.Thread]
		if talk == nil {
			talk = &conversation{first: received, people: map[string]bool{}, automated: true, recognized: recognized(received, own)}
			conversations[received.Thread] = talk
		}
		talk.last, talk.filed = received.Received, talk.filed || filed
		ours, machine := isOurs(received, own), automatic(received, own)
		talk.answered = talk.answered || ours
		talk.automated = talk.automated && (ours || machine)
		for _, person := range outsiders(received, own) {
			talk.people[person] = true
			if !machine {
				lastContact[person] = received.Received
			}
		}
	}
	report := Report{checked: now}
	for _, talk := range conversations {
		last := talk.last
		// Contact with the same person in another conversation counts too.
		for person := range talk.people {
			if lastContact[person].After(last) {
				last = lastContact[person]
			}
		}
		if last.AddDate(0, keptMonths, 0).After(now) {
			continue
		}
		switch talk.verdict(known) {
		case old:
			report.Old = append(report.Old, last)
		case unsure:
			report.Unsure = append(report.Unsure, last)
		case leave:
		}
	}
	slices.SortFunc(report.Old, time.Time.Compare)
	slices.SortFunc(report.Unsure, time.Time.Compare)
	return report
}

// verdict calls a conversation an enquiry only when the website started it. Everything that
// could be one, but could also be a customer, a supplier or a dispute, is unsure.
func (c *conversation) verdict(known Known) verdict {
	if len(c.people) == 0 {
		return leave
	}
	visitor := false
	for person := range c.people {
		customer, found := known[person]
		if customer {
			return leave
		}
		visitor = visitor || found
	}
	switch {
	case c.recognized && !visitor && !c.filed:
		return old
	case !c.recognized && c.automated && !c.answered:
		return leave
	default:
		return unsure
	}
}

// placed says whether a message counts at all, and whether someone filed it in a folder of
// their own. A message in the bin, among the spam or not sent yet is no contact.
func placed(received message, folders map[string]string) (filed, counts bool) {
	for folder := range received.Folders {
		switch role, found := folders[folder]; {
		case role == "trash" || role == "junk" || role == "drafts":
			return false, false
		case !found || role == "":
			filed = true
		}
	}
	return filed, true
}

func recognized(received message, own string) bool {
	subject := strings.TrimSpace(received.Subject)
	return !isOurs(received, own) && slices.ContainsFunc(subjects, func(known string) bool { return strings.EqualFold(subject, known) })
}

// isOurs says whether we wrote the message. The website's contact form writes from our own
// address too, but asks for the answer to go to the visitor.
func isOurs(received message, own string) bool {
	return !slices.ContainsFunc(slices.Concat(received.From, received.ReplyTo), func(from address) bool { return outside(from, own) })
}

func automatic(received message, own string) bool {
	if received.List != nil || received.Unsubscribe != nil {
		return true
	}
	if received.Automatic != nil && !strings.EqualFold(strings.TrimSpace(*received.Automatic), "no") {
		return true
	}
	return slices.ContainsFunc(received.From, func(from address) bool {
		if !outside(from, own) {
			return false // the contact form
		}
		name, _, _ := strings.Cut(strings.ToLower(from.Email), "@")
		name = strings.NewReplacer("-", "", "_", "", ".", "").Replace(name)
		return strings.HasPrefix(name, "noreply") || strings.HasPrefix(name, "donotreply")
	})
}

func outside(person address, own string) bool {
	return person.Email != "" && !strings.HasSuffix(mail.MailboxKey(person.Email), own)
}

func outsiders(received message, own string) []string {
	var people []string
	for _, person := range slices.Concat(received.From, received.ReplyTo, received.To, received.Cc, received.Bcc) {
		if outside(person, own) {
			people = append(people, mail.MailboxKey(person.Email))
		}
	}
	return people
}

// String shows the two numbers and the dates of the last contact, oldest first.
func (r Report) String() string {
	var text strings.Builder
	_, _ = fmt.Fprintf(&text, "old-enquiries/v1 checked=%s\nold %d\nunsure %d\n", r.checked.Format(time.DateOnly), len(r.Old), len(r.Unsure))
	writeDates(&text, "old", r.Old)
	writeDates(&text, "unsure", r.Unsure)
	return text.String()
}

func writeDates(text *strings.Builder, name string, dates []time.Time) {
	if len(dates) == 0 {
		return
	}
	_, _ = text.WriteString(name + "-last-contact")
	for _, date := range dates[:min(len(dates), shownDates)] {
		_, _ = text.WriteString(" " + date.Format(time.DateOnly))
	}
	if len(dates) > shownDates {
		_, _ = text.WriteString(" and later")
	}
	_, _ = text.WriteString("\n")
}

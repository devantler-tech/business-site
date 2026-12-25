package identity

import (
	"strings"
	"time"
)

// EarliestNoticeEnd is the earliest last month for hosting we end ourselves with
// notice sent today: at least one month, to the end of a month (hostingEnd in
// offerings.json). Notice given in January, on any day, ends at the end of February.
func (o projectOrder) EarliestNoticeEnd(lang string) string {
	return noticeEndLabel(time.Now(), lang)
}

func noticeEndLabel(sent time.Time, lang string) string {
	return paceMonthLabel(firstOfNextMonth(sent), lang)
}

// MissingHostingEnd reports whether an offer with hosting lacks the standard text
// on how hosting ends. The published terms say that the offer states our notice.
func (d projectProposal) MissingHostingEnd() bool {
	if d.MonthlyMinor == 0 || d.Service.Kind == proposalServiceAppointment {
		return false
	}
	offer := oneSpaced(d.Scope + "\n" + d.Deliverables + "\n" + d.OneTimeTerms + "\n" + d.MonthlyTerms)
	for _, text := range offerings.HostingEnd {
		if strings.Contains(offer, oneSpaced(text)) {
			return false
		}
	}
	return true
}

func oneSpaced(text string) string { return strings.Join(strings.Fields(text), " ") }

// offersWithoutHostingEnd lists the versions the operator should add that text to
// before sharing. It is a reminder only. Our own workspace needs no notice from us,
// and a revised request needs a new version anyway.
func (p triagePageData) offersWithoutHostingEnd() map[int]bool {
	missing := map[int]bool{}
	if len(p.Requests) != 1 || p.Requests[0].Inbox.Internal {
		return missing
	}
	for _, offer := range p.Proposals {
		if offer.RequestRevision == p.Requests[0].Revision && offer.MissingHostingEnd() {
			missing[offer.Version] = true
		}
	}
	return missing
}

// HostingEndText is the standard text, for the operator to copy into the offer.
func (p triagePageData) HostingEndText() string {
	if p.Lang == "da" {
		return offerings.HostingEnd["da"]
	}
	return offerings.HostingEnd["en"]
}

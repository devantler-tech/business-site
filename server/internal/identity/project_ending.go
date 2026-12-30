package identity

import (
	"net/url"
	"slices"
	"time"
)

// Default to the written notice period. A customer's own cancellation
// can still use the current month.
func (o projectOrder) NoticeMonth() string {
	if o.Collection == "internal" {
		return o.EndFrom()
	}
	return monthPeriod(firstOfNextMonth(time.Now()))
}

type operatorEnding struct {
	Request, Hosting bool
	Last             time.Time
}

func (e operatorEnding) From(lang string) string {
	return renewalLabel(e.Last.AddDate(0, 1, 0), lang)
}

func (e operatorEnding) Action(lang string) string {
	return endHostingLabel(e.Last, lang)
}

func endHostingLabel(last time.Time, lang string) string {
	day := time.Date(last.Year(), last.Month()+1, 0, 0, 0, 0, 0, time.UTC)
	if lang == "da" {
		return "Stop hosting den " + day.Format("2. ") + paceMonthLabel(day, lang)
	}
	return "End hosting on " + day.Format("2 January 2006")
}

func (p triagePageData) CanCloseRequest() bool {
	return p.CanFinishFeature || p.Feature != nil && p.Feature.Hosting && p.Feature.Closed == nil
}

func (p triagePageData) CanEndHosting() bool {
	return p.Order != nil && p.Order.MonthlyMinor > 0 && p.Order.Withdrawn == nil && p.Order.End == nil
}

func (p triagePageData) CanEnd() bool {
	return p.Detail && !p.PracticeRequests && (p.CanCloseRequest() || p.CanEndHosting())
}

func (p *triagePageData) selectEnding(q url.Values) {
	end := q.Get("end")
	var e operatorEnding
	switch {
	case end == "request" && p.CanCloseRequest():
		e.Request = true
	case end == "hosting" && p.CanEndHosting():
		e.Hosting = true
		if last, err := time.Parse("2006-01", q.Get("last_month")); err == nil && len(q["last_month"]) == 1 {
			now := time.Now()
			if !last.Before(p.Order.renewalMonth(now)) && !last.After(currentMonth(now).AddDate(10, 0, 0)) {
				e.Last = last
			}
		}
	case end != "choose":
		return
	}
	p.Ending = &e
	p.LanguageURL += "&end=" + end
	if !e.Last.IsZero() {
		p.LanguageURL += "&last_month=" + monthPeriod(e.Last)
	}
}

func (r billingEndReview) Target() string {
	if r.AddonID == "" {
		return "hosting"
	}
	return r.AddonID
}

func (p *requestPageData) selectBillingEnd(target string) {
	for i := range p.BillingEndReviews {
		if p.BillingEndReviews[i].Target() == target {
			p.EndReview = &p.BillingEndReviews[i]
			p.LanguageURL += "&end=" + url.QueryEscape(target)
			return
		}
	}
}

func (p requestPageData) CanEndPace() bool {
	return p.PaceChange != nil && slices.ContainsFunc(p.PaceChange.Options, func(choice addonChoice) bool { return choice.ID == endPaceID })
}

// The operator's notice uses the original order language. The customer uses
// the language of the review. Neither path requires an address to end service.
func (o projectOrder) EndingEmail(lang string, addon bool) string {
	if !o.hasEndingAddress {
		return ""
	}
	if lang == "" {
		lang = "en"
		if o.orderedInDanish {
			lang = "da"
		}
	}
	return endingSubject(lang, addon)
}

func (o projectOrder) FeatureEndNotice(lang string) string { return featureEndNotice(lang) }

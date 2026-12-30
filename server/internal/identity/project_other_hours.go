package identity

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/jackc/pgx/v5"
)

const (
	maxOtherDays     = 40
	otherReasonLimit = 60 // the website shows no longer reason
)

// otherDayProblem is why a day with other hours was not saved. The page has words for each one.
type otherDayProblem string

func (p otherDayProblem) Error() string { return "the day with other hours: " + string(p) }

// otherDay is a day with other hours than usual, or closed when it has no periods.
type otherDay struct {
	// ID tells this entry from a later one on the same date. The website never sees it.
	ID      string            `json:"id,omitempty"`
	Date    string            `json:"date"`
	Periods []openingPeriod   `json:"periods"`
	Texts   map[string]string `json:"texts"`
}

// Reason is why the day differs, in this language when the customer wrote it there.
func (d otherDay) Reason(language string) string {
	for _, code := range []string{language, "da", "en"} {
		if text := d.Texts[code]; text != "" {
			return text
		}
	}
	return ""
}

// readOtherDays gives the days a customer saved.
func readOtherDays(ctx context.Context, db newsQuery, id, client string) ([]otherDay, error) {
	var days []otherDay
	var stored []byte
	err := db.QueryRow(ctx, `SELECT other_days FROM portal_news_sites WHERE (request_id,client_id)=($1,$2)`, id, client).Scan(&stored)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	if err != nil || stored != nil && json.Unmarshal(stored, &days) != nil {
		return nil, errTriageStorage
	}
	return days, nil
}

// changeOtherDays runs one change while the project is locked, for a member of its workspace.
// It drops the days that have passed.
func (s *Foundation) changeOtherDays(ctx context.Context, p Principal, id, languages string, check workResponseCheck, change func([]otherDay) ([]otherDay, error)) error {
	tx, client, viewer, err := s.beginClientServiceRequest(ctx, p, id, s.hoursReady)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	if err := requireWorkViewer(ctx, tx, viewer); err != nil {
		return err
	}
	// The week comes first, because the website can't show other days without the usual ones.
	_, week, err := readOpeningHours(ctx, tx, id, client)
	if err != nil {
		return err
	}
	now, err := readNewsLanguages(ctx, tx, id, client)
	if err != nil {
		return err
	}
	if week == "" || now != languages {
		return errOpeningHoursChanged
	}
	days, err := readOtherDays(ctx, tx, id, client)
	if err != nil {
		return err
	}
	if days, err = change(days); err != nil {
		return err
	}
	stored, err := json.Marshal(comingOtherDays(days))
	if err != nil {
		return errTriageStorage
	}
	tag, err := tx.Exec(ctx, `UPDATE portal_news_sites SET other_days=$3::jsonb WHERE (request_id,client_id)=($1,$2)`, id, client, string(stored))
	if err != nil || tag.RowsAffected() != 1 {
		return errTriageStorage
	}
	return s.finishWorkResponse(ctx, p, tx, s.hoursReady, time.Time{}, client, check)
}

// comingOtherDays gives the days that have not passed, with the next one first.
func comingOtherDays(days []otherDay) []otherDay {
	today, coming := newsToday().Format(time.DateOnly), []otherDay{}
	for _, day := range days {
		if day.Date >= today {
			coming = append(coming, day)
		}
	}
	slices.SortFunc(coming, func(one, other otherDay) int { return strings.Compare(one.Date, other.Date) })
	return coming
}

func (s *Foundation) addOtherDay(ctx context.Context, p Principal, id, languages string, day otherDay, check workResponseCheck) error {
	return s.changeOtherDays(ctx, p, id, languages, check, func(days []otherDay) ([]otherDay, error) {
		for _, saved := range days {
			if saved.Date != day.Date {
				continue
			}
			// The same form sent twice changes nothing.
			saved.ID = ""
			if reflect.DeepEqual(saved, day) {
				return days, nil
			}
			return nil, otherDayProblem("taken")
		}
		if len(comingOtherDays(days)) >= maxOtherDays {
			return nil, otherDayProblem("full")
		}
		day.ID = secret()
		return append(days, day), nil
	})
}

// removeOtherDay removes the entry that the form showed. One that is gone already needs nothing,
// and another one on the same date stays.
func (s *Foundation) removeOtherDay(ctx context.Context, p Principal, id, languages, date, entry string, check workResponseCheck) error {
	return s.changeOtherDays(ctx, p, id, languages, check, func(days []otherDay) ([]otherDay, error) {
		kept := slices.DeleteFunc(days, func(day otherDay) bool { return day.ID == entry })
		if slices.ContainsFunc(kept, func(day otherDay) bool { return day.Date == date }) {
			return nil, errOpeningHoursChanged
		}
		return kept, nil
	})
}

// otherDayForm is what a customer wrote, so that a refused form keeps it.
type otherDayForm struct {
	Date    string
	Periods [2]openingPeriod
	Reasons []newsText
}

func newOtherDayForm(languages string) otherDayForm {
	var form otherDayForm
	for _, code := range strings.Split(languages, ",") {
		form.Reasons = append(form.Reasons, newsText{Language: code})
	}
	return form
}

// parseOtherDay reads the form for a website in these languages.
func parseOtherDay(r *http.Request, languages string, today time.Time) (otherDayForm, otherDay, error) {
	form := newOtherDayForm(languages)
	fields := []string{"csrf_token", "lang", "date", "start-0", "end-0", "start-1", "end-1"}
	for _, reason := range form.Reasons {
		fields = append(fields, "reason-"+reason.Language)
	}
	if !singleFormFields(r, fields...) || len(r.PostForm) != len(fields) {
		return form, otherDay{}, errOpeningHoursChanged
	}
	form.Date = r.PostForm.Get("date")
	form.Periods = [2]openingPeriod{{Start: r.PostForm.Get("start-0"), End: r.PostForm.Get("end-0")}, {Start: r.PostForm.Get("start-1"), End: r.PostForm.Get("end-1")}}
	day := otherDay{Date: form.Date, Periods: []openingPeriod{}, Texts: map[string]string{}}
	badReason := false
	for i := range form.Reasons {
		reason := &form.Reasons[i]
		reason.Text = strings.TrimSpace(r.PostForm.Get("reason-" + reason.Language))
		// The website counts an emoji as two characters, as a browser does.
		reason.BadText = !validRequestText(reason.Text, otherReasonLimit, false) || len(utf16.Encode([]rune(reason.Text))) > otherReasonLimit
		badReason = badReason || reason.BadText
		day.Texts[reason.Language] = reason.Text
	}
	date, err := time.Parse(time.DateOnly, form.Date)
	if err != nil || date.Before(today) || date.After(today.AddDate(2, 0, 0)) {
		return form, day, otherDayProblem("date")
	}
	periods, problem := orderedPeriods(form.Periods)
	if problem != "" {
		return form, day, otherDayProblem(problem)
	}
	if badReason {
		return form, day, otherDayProblem("reason")
	}
	day.Periods = openPeriods(periods)
	return form, day, nil
}

func (b *browser) submitOtherDay(w http.ResponseWriter, r *http.Request) {
	var form otherDayForm
	b.changeOtherDayForm(w, r, &form, func(ctx context.Context, p Principal, id, languages string, check workResponseCheck) (err error) {
		var day otherDay
		if form, day, err = parseOtherDay(r, languages, newsToday()); err != nil {
			return err
		}
		return b.foundation.addOtherDay(ctx, p, id, languages, day, check)
	})
}

func (b *browser) submitOtherDayRemoval(w http.ResponseWriter, r *http.Request) {
	b.changeOtherDayForm(w, r, nil, func(ctx context.Context, p Principal, id, languages string, check workResponseCheck) error {
		if !singleFormFields(r, "csrf_token", "lang", "date", "entry") || !opaqueRequestID.MatchString(r.PostForm.Get("entry")) {
			return ErrDenied
		}
		return b.foundation.removeOtherDay(ctx, p, id, languages, r.PostForm.Get("date"), r.PostForm.Get("entry"), check)
	})
}

// changeOtherDayForm runs one change and shows the page again.
func (b *browser) changeOtherDayForm(w http.ResponseWriter, r *http.Request, written *otherDayForm, change func(context.Context, Principal, string, string, workResponseCheck) error) {
	id := r.PathValue("id")
	if !opaqueRequestID.MatchString(id) || !b.foundation.hoursReady(r.Context()) {
		http.NotFound(w, r)
		return
	}
	ctx, cancel, p, check, ok := b.beginDecision(w, r, b.foundation.hoursReady)
	defer cancel()
	if !ok {
		return
	}
	languages, err := b.newsLanguagesFor(ctx, p, id)
	if err == nil {
		err = change(ctx, p, id, languages, check)
	}
	var problem otherDayProblem
	switch {
	case err == nil:
		http.Redirect(w, r, b.visible("/portal/requests/"+id+"/hours")+"?lang="+language(r)+"#other-days", http.StatusSeeOther)
	case errors.Is(err, pgx.ErrNoRows):
		http.NotFound(w, r)
	case errors.Is(err, errOpeningHoursChanged):
		b.writeOpeningHours(w, r, http.StatusConflict, func(page *openingHoursPage) { page.OtherProblem = "changed" })
	case errors.As(err, &problem):
		b.writeOpeningHours(w, r, http.StatusBadRequest, func(page *openingHoursPage) {
			page.OtherProblem = string(problem)
			if written != nil {
				page.OtherForm = *written
			}
		})
	default:
		b.triageError(w, r, err)
	}
}

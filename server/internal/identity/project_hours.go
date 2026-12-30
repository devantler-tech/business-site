package identity

// cspell:words åbningstider normale hjemmesiden Mandag Tirsdag Onsdag Torsdag Fredag Lørdag Søndag

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/justinas/nosurf"
	"github.com/open-feature/go-sdk/openfeature"
)

var errOpeningHoursChanged = errors.New("opening hours changed")

type openingPeriod struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

type openingWeek [7][2]openingPeriod

func (s *Foundation) hoursReady(ctx context.Context) bool {
	if !s.newsReady(ctx) {
		return false
	}
	on, err := s.flags.BooleanValue(ctx, "portal-opening-hours", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && on && ctx.Err() == nil
}

func readOpeningHours(ctx context.Context, db newsQuery, id, client string) (openingWeek, string, error) {
	var hours openingWeek
	var stored []byte
	var revision string
	err := db.QueryRow(ctx, newsProject+`SELECT coalesce(weekly_hours,'null'::jsonb),coalesce(hours_revision,'')
 FROM news_project JOIN portal_news_sites USING (request_id,client_id)
 WHERE NOT EXISTS(SELECT 1 FROM portal_request_closures WHERE (request_id,client_id)=($1,$2))`, id, client).Scan(&stored, &revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return hours, "", err
	}
	if err != nil || json.Unmarshal(stored, &hours) != nil {
		return hours, "", errTriageStorage
	}
	return hours, revision, nil
}

func (s *Foundation) beginOpeningHoursWrite(ctx context.Context, p Principal, id string) (pgx.Tx, string, error) {
	tx, client, viewer, err := s.beginClientServiceRequest(ctx, p, id, s.hoursReady)
	if err != nil {
		return nil, "", err
	}
	if err := requireWorkViewer(ctx, tx, viewer); err != nil {
		rollbackProposalWrite(ctx, tx)
		return nil, "", err
	}
	return tx, client, nil
}

func (s *Foundation) saveOpeningHours(ctx context.Context, p Principal, id, revision string, hours openingWeek, check workResponseCheck) error {
	tx, client, err := s.beginOpeningHoursWrite(ctx, p, id)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	current, currentRevision, err := readOpeningHours(ctx, tx, id, client)
	if err != nil {
		return err
	}
	// An identical retry is a no-op, even when the previous response was lost. A first save
	// counts even when every day is closed.
	if current != hours || currentRevision == "" {
		if currentRevision != revision {
			return errOpeningHoursChanged
		}
		stored, err := json.Marshal(hours)
		if err != nil {
			return errTriageStorage
		}
		tag, err := tx.Exec(ctx, `UPDATE portal_news_sites SET weekly_hours=$3::jsonb,hours_revision=$4
 WHERE (request_id,client_id)=($1,$2) AND coalesce(hours_revision,'')=$5`, id, client, string(stored), secret(), revision)
		if err != nil {
			return errTriageStorage
		}
		if tag.RowsAffected() != 1 {
			return errOpeningHoursChanged
		}
	}
	return s.finishWorkResponse(ctx, p, tx, s.hoursReady, time.Time{}, client, check)
}

func parseOpeningHours(r *http.Request) (openingWeek, string, string) {
	var hours openingWeek
	fields := []string{"csrf_token", "lang", "revision"}
	for day := range hours {
		for period := range hours[day] {
			fields = append(fields, fmt.Sprintf("start-%d-%d", day, period), fmt.Sprintf("end-%d-%d", day, period))
		}
	}
	if !singleFormFields(r, fields...) || len(r.PostForm) != len(fields) {
		return hours, "", "time"
	}
	revision := r.PostForm.Get("revision")
	if revision != "" && !opaqueRequestID.MatchString(revision) {
		return hours, "", "time"
	}
	for day := range hours {
		for period := range hours[day] {
			hours[day][period] = openingPeriod{
				Start: r.PostForm.Get(fmt.Sprintf("start-%d-%d", day, period)),
				End:   r.PostForm.Get(fmt.Sprintf("end-%d-%d", day, period)),
			}
		}
	}
	for day, periods := range hours {
		ordered, problem := orderedPeriods(periods)
		if problem != "" {
			return hours, revision, problem
		}
		hours[day] = ordered
	}
	return hours, revision, ""
}

// orderedPeriods puts the earlier of a day's two periods first, or says what is wrong with them.
func orderedPeriods(periods [2]openingPeriod) ([2]openingPeriod, string) {
	for _, period := range periods {
		if period == (openingPeriod{}) {
			continue
		}
		if !openingClock(period.Start) || (!openingClock(period.End) && period.End != "24:00") {
			return periods, "time"
		}
		if period.Start >= period.End {
			return periods, "order"
		}
	}
	first, second := periods[0], periods[1]
	if second.Start != "" && (first.Start == "" || second.Start < first.Start) {
		first, second = second, first
	}
	if second.Start != "" && first.End > second.Start {
		return periods, "overlap"
	}
	return [2]openingPeriod{first, second}, ""
}

// openPeriods leaves out the empty ones. A closed day has none.
func openPeriods(periods [2]openingPeriod) []openingPeriod {
	open := []openingPeriod{}
	for _, period := range periods {
		if period != (openingPeriod{}) {
			open = append(open, period)
		}
	}
	return open
}

func openingClock(value string) bool {
	const layout = "15:04"
	parsed, err := time.Parse(layout, value)
	return err == nil && parsed.Format(layout) == value
}

type openingHoursPage struct {
	pageData
	Path, Back, Revision, Problem string
	Days                          [7]string
	Hours                         openingWeek
	// Days with other hours than usual, and the form for the next one.
	Other               []otherDay
	OtherForm           otherDayForm
	OtherProblem        string
	Saved               bool // the usual week, which the other days need
	Today, LastOtherDay string
}

// hoursProblem is a mistake in the times, in the reader's language.
type hoursProblem struct{ Problem, Lang string }

func (p openingHoursPage) Wrong(problem string) hoursProblem { return hoursProblem{problem, p.Lang} }

func (b *browser) hoursFrame(r *http.Request, id string) openingHoursPage {
	page := openingHoursPage{pageData: b.data(r, "project-opening-hours", "", nosurf.Token(r)), Back: b.visible("/portal/requests/" + id)}
	page.Path = page.Back + "/hours"
	page.Title, page.Intro = "Opening hours", "Save the usual weekly hours for this website."
	page.Days = [7]string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}
	other := "da"
	if page.Lang == "da" {
		page.Title, page.Intro = "Åbningstider", "Gem de normale åbningstider for hjemmesiden."
		page.Days = [7]string{"Mandag", "Tirsdag", "Onsdag", "Torsdag", "Fredag", "Lørdag", "Søndag"}
		other = "en"
	}
	page.LanguageURL = page.Path + "?lang=" + other
	return page
}

func (b *browser) showOpeningHours(w http.ResponseWriter, r *http.Request) {
	b.writeOpeningHours(w, r, http.StatusOK, func(*openingHoursPage) {})
}

func (b *browser) writeOpeningHours(w http.ResponseWriter, r *http.Request, status int, fill func(*openingHoursPage)) {
	id := r.PathValue("id")
	ctx, cancel, snapshot, client, ok := b.beginWebsiteEditor(w, r, id, b.foundation.hoursReady)
	defer cancel()
	if !ok {
		return
	}
	hours, currentRevision, err := readOpeningHours(ctx, b.foundation.pool, id, client)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		b.triageError(w, r, err)
		return
	}
	languages, err := readNewsLanguages(ctx, b.foundation.pool, id, client)
	if err != nil {
		b.triageError(w, r, err)
		return
	}
	days, err := readOtherDays(ctx, b.foundation.pool, id, client)
	if err != nil {
		b.triageError(w, r, err)
		return
	}
	page := b.hoursFrame(r, id)
	page.Hours, page.Revision, page.Saved = hours, currentRevision, currentRevision != ""
	page.Other, page.OtherForm = comingOtherDays(days), newOtherDayForm(languages)
	page.Today, page.LastOtherDay = newsToday().Format(time.DateOnly), newsToday().AddDate(2, 0, 0).Format(time.DateOnly)
	fill(&page)
	var document bytes.Buffer
	if b.templates().ExecuteTemplate(&document, "project-hours.html", page) != nil || !b.foundation.hoursReady(ctx) {
		b.triageError(w, r, ErrDenied)
		return
	}
	b.writeRequestDocument(w, r.WithContext(ctx), status, &document, snapshot, client)
}

func (b *browser) submitOpeningHours(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !opaqueRequestID.MatchString(id) || !b.foundation.hoursReady(r.Context()) {
		http.NotFound(w, r)
		return
	}
	ctx, cancel, principal, check, ok := b.beginDecision(w, r, b.foundation.hoursReady)
	defer cancel()
	if !ok {
		return
	}
	hours, revision, problem := parseOpeningHours(r)
	if problem != "" {
		b.writeOpeningHours(w, r, http.StatusBadRequest, func(page *openingHoursPage) {
			page.Hours, page.Revision, page.Problem = hours, revision, problem
		})
		return
	}
	switch err := b.foundation.saveOpeningHours(ctx, principal, id, revision, hours, check); {
	case err == nil:
		http.Redirect(w, r, b.visible("/portal/requests/"+id+"/hours")+"?lang="+language(r), http.StatusSeeOther)
	case errors.Is(err, pgx.ErrNoRows):
		http.NotFound(w, r)
	case errors.Is(err, errOpeningHoursChanged):
		b.writeOpeningHours(w, r, http.StatusConflict, func(page *openingHoursPage) { page.Problem = "changed" })
	default:
		b.triageError(w, r, err)
	}
}

// publicOpeningHours is what a website fetches. A closed day has no periods, and the week is
// empty until the customer saves one. The days are left out until the first one is saved, so a
// website keeps its own until then.
type publicOpeningHours struct {
	Week [][]openingPeriod `json:"week"`
	Days *[]otherDay       `json:"days,omitempty"`
}

func (s *Foundation) publicOpeningHours(ctx context.Context, address string) (publicOpeningHours, error) {
	public := publicOpeningHours{Week: [][]openingPeriod{}}
	id, client, languages, err := newsSiteAt(ctx, s.pool, address)
	if err != nil {
		return public, err
	}
	var stored, other []byte
	if err := s.pool.QueryRow(ctx, `SELECT weekly_hours,other_days FROM portal_news_sites WHERE (request_id,client_id)=($1,$2)`, id, client).Scan(&stored, &other); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return public, err
		}
		return public, errTriageStorage
	}
	if stored == nil {
		return public, nil
	}
	var hours openingWeek
	if json.Unmarshal(stored, &hours) != nil {
		return public, errTriageStorage
	}
	for _, periods := range hours {
		public.Week = append(public.Week, openPeriods(periods))
	}
	if other == nil {
		return public, nil
	}
	days := []otherDay{}
	if json.Unmarshal(other, &days) != nil {
		return public, errTriageStorage
	}
	// The website needs a reason in each of its languages, also in one it got after the day was saved.
	for i := range days {
		texts := map[string]string{}
		for _, code := range strings.Split(languages, ",") {
			texts[code] = days[i].Reason(code)
		}
		days[i].Texts, days[i].ID = texts, ""
	}
	public.Days = &days
	return public, nil
}

// publicOpeningHours answers a website that fetches its opening hours, at its news address.
func (b *browser) publicOpeningHours(w http.ResponseWriter, r *http.Request) {
	address := r.PathValue("address")
	if !b.foundation.hoursReady(r.Context()) || !opaqueRequestID.MatchString(address) {
		http.NotFound(w, r)
		return
	}
	hours, err := b.foundation.publicOpeningHours(r.Context(), address)
	writePublicJSON(w, r, hours, err)
}

package identity

// cspell:words nyhederne nyhed nyheder nyheden hjemmeside blev ikke gemt fjernet

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/justinas/nosurf"
	"github.com/open-feature/go-sdk/openfeature"
)

const (
	// newsTitleLimit is the website starter's own limit for a title.
	newsTitleLimit = 60
	newsTextLimit  = 10000
	newsPostLimit  = 200
	// newsNameLimit leaves room for a number when two posts have the same title.
	newsNameLimit = 60
)

var (
	errNewsInvalid = errors.New("the post is not complete")
	errNewsChanged = errors.New("the post was changed meanwhile")
	errNewsFull    = errors.New("the website has the most posts it can have")
)

// newsLanguages are the choices for the languages of a website, in the order a form shows them.
var newsLanguages = []string{"da", "en", "da,en"}

// newsText is a post in one language.
type newsText struct {
	Language, Title, Text string
	BadTitle, BadText     bool
}

// newsPost is a post as the customer sees it. Its ID is the last part of its address.
type newsPost struct {
	ID, Day, Version string
	Texts            []newsText
	Complete         bool // it has a text in every language of the website, so the website shows it
}

// Title is the title in the reader's language, or in the first one the post has.
func (p newsPost) Title(lang string) string {
	for _, text := range p.Texts {
		if text.Language == lang && text.Title != "" {
			return text.Title
		}
	}
	for _, text := range p.Texts {
		if text.Title != "" {
			return text.Title
		}
	}
	return p.ID
}

// storedNewsText is a post in one language, as the website's own list of posts names it.
type storedNewsText struct {
	Title string `json:"title"`
	Text  string `json:"text"`
}

// publicNewsPost is one entry of the list that a website fetches.
type publicNewsPost struct {
	ID    string                    `json:"id"`
	Date  string                    `json:"date"`
	Texts map[string]storedNewsText `json:"texts"`
}

func (s *Foundation) newsReady(ctx context.Context) bool {
	if !s.projectProgressReady(ctx) {
		return false
	}
	on, err := s.flags.BooleanValue(ctx, "portal-news", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && on && ctx.Err() == nil
}

// newsQuery reads from the pool or inside a transaction.
type newsQuery interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// readNewsLanguages gives the languages of the project's website, or none when the
// operator hasn't opened its news or the workspace is closed.
func readNewsLanguages(ctx context.Context, db newsQuery, id, client string) (string, error) {
	var languages string
	if err := db.QueryRow(ctx, `SELECT coalesce((SELECT languages FROM portal_news_sites WHERE (request_id,client_id)=($1,$2)
  AND NOT EXISTS(SELECT 1 FROM portal_workspace_settings WHERE workspace_id=$2 AND closed_at IS NOT NULL)),'')`, id, client).Scan(&languages); err != nil {
		return "", errTriageStorage
	}
	return languages, nil
}

// readNewsPosts gives the posts with the newest day first.
func readNewsPosts(ctx context.Context, db newsQuery, id, client, languages string) ([]newsPost, error) {
	rows, err := db.Query(ctx, `SELECT post,to_char(day,'YYYY-MM-DD'),version,texts FROM portal_news_posts
 WHERE (request_id,client_id)=($1,$2) ORDER BY day DESC,saved_at DESC,post`, id, client)
	if err != nil {
		return nil, errTriageStorage
	}
	posts, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (newsPost, error) {
		var post newsPost
		var stored map[string]storedNewsText
		if err := row.Scan(&post.ID, &post.Day, &post.Version, &stored); err != nil {
			return newsPost{}, err
		}
		post.Complete = true
		for _, language := range strings.Split(languages, ",") {
			text, written := stored[language]
			post.Complete = post.Complete && written
			post.Texts = append(post.Texts, newsText{Language: language, Title: text.Title, Text: text.Text})
		}
		return post, nil
	})
	if err != nil {
		return nil, errTriageStorage
	}
	return posts, nil
}

// newsName makes the last part of a post's address from its title. A Danish letter
// becomes the two letters it is usually written with.
func newsName(title string) string {
	title = strings.NewReplacer("æ", "ae", "ø", "oe", "å", "aa", "é", "e", "ü", "u", "ö", "o", "ä", "a").Replace(strings.ToLower(title))
	words := strings.FieldsFunc(title, func(r rune) bool { return (r < 'a' || r > 'z') && (r < '0' || r > '9') })
	name := strings.Join(words, "-")
	if len(name) > newsNameLimit {
		name = strings.TrimRight(name[:newsNameLimit], "-")
	}
	if name == "" {
		return "nyhed"
	}
	return name
}

// freeNewsName adds a number when the website already has a post with that name.
func freeNewsName(title string, taken []string) string {
	name := newsName(title)
	free := name
	for number := 2; slices.Contains(taken, free); number++ {
		free = name + "-" + strconv.Itoa(number)
	}
	return free
}

// newsInput is a post from the form. A new post has no Post and no Version.
type newsInput struct {
	Key, Post, Version, Day string
	BadDay                  bool
	Texts                   []newsText
}

// parseNews reads the form for a website in these languages. It returns what was
// written also when something is wrong with it, so that nobody has to write it again.
func parseNews(r *http.Request, languages string, today time.Time) (newsInput, error) {
	fields := []string{"csrf_token", "lang", "submission_key", "post", "version", "day"}
	codes := strings.Split(languages, ",")
	for _, code := range codes {
		fields = append(fields, "title-"+code, "text-"+code)
	}
	if !singleFormFields(r, fields...) {
		return newsInput{}, ErrDenied
	}
	input := newsInput{Key: r.PostForm.Get("submission_key"), Post: r.PostForm.Get("post"), Version: r.PostForm.Get("version"), Day: r.PostForm.Get("day")}
	if !opaqueRequestID.MatchString(input.Key) || (input.Post == "") != (input.Version == "") {
		return newsInput{}, ErrDenied
	}
	// A post is on the website as soon as the website fetches it, so it can't be from tomorrow.
	day, err := time.Parse(time.DateOnly, input.Day)
	input.BadDay = err != nil || day.Year() < 2000 || day.After(today)
	invalid := input.BadDay
	for _, code := range codes {
		text := newsText{Language: code, Title: strings.TrimSpace(r.PostForm.Get("title-" + code)),
			Text: strings.TrimSpace(strings.ReplaceAll(r.PostForm.Get("text-"+code), "\r\n", "\n"))}
		// The website counts an emoji in a title as two characters, as a browser does.
		text.BadTitle = !validRequestText(text.Title, newsTitleLimit, false) || len(utf16.Encode([]rune(text.Title))) > newsTitleLimit
		text.BadText = !validRequestText(text.Text, newsTextLimit, true)
		invalid = invalid || text.BadTitle || text.BadText
		input.Texts = append(input.Texts, text)
	}
	if invalid {
		return input, errNewsInvalid
	}
	return input, nil
}

func (input newsInput) stored() (string, error) {
	texts := map[string]storedNewsText{}
	for _, text := range input.Texts {
		if !utf8.ValidString(text.Title + text.Text) {
			return "", errNewsInvalid
		}
		texts[text.Language] = storedNewsText{Title: text.Title, Text: text.Text}
	}
	data, err := json.Marshal(texts)
	return string(data), err
}

// changeNews runs one change while the project is locked, for a member of its workspace.
func (s *Foundation) changeNews(ctx context.Context, p Principal, id, languages string, check workResponseCheck, change func(pgx.Tx, string) error) error {
	tx, client, viewer, err := s.beginClientServiceRequest(ctx, p, id, s.newsReady)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	if err := requireWorkViewer(ctx, tx, viewer); err != nil {
		return err
	}
	now, err := readNewsLanguages(ctx, tx, id, client)
	if err != nil {
		return err
	}
	if now == "" {
		return pgx.ErrNoRows
	}
	if now != languages {
		return errNewsChanged
	}
	if err := change(tx, client); err != nil {
		return err
	}
	return s.finishWorkResponse(ctx, p, tx, s.newsReady, time.Time{}, client, check)
}

// saveNews adds a post or replaces the version the customer had in front of them. The
// same new form sent twice adds one post. A text in a language that the website no longer
// has stays, because the form can't show it.
func (s *Foundation) saveNews(ctx context.Context, p Principal, id, languages string, input newsInput, check workResponseCheck) error {
	texts, err := input.stored()
	if err != nil {
		return errNewsInvalid
	}
	return s.changeNews(ctx, p, id, languages, check, func(tx pgx.Tx, client string) error {
		if input.Post != "" {
			tag, err := tx.Exec(ctx, `UPDATE portal_news_posts SET day=$5::text::date,texts=texts||$6::text::jsonb,version=$7,saved_at=clock_timestamp()
 WHERE (request_id,client_id,post)=($1,$2,$3) AND version=$4`, id, client, input.Post, input.Version, input.Day, texts, secret())
			return newsChange(tag.RowsAffected(), err)
		}
		var taken []string
		var again, same bool
		if err := tx.QueryRow(ctx, `SELECT coalesce(array_agg(post),'{}'),coalesce(bool_or(submission_key=$3),false),
  coalesce(bool_or(submission_key=$3 AND day=$4::text::date AND texts=$5::text::jsonb),false) FROM portal_news_posts
 WHERE (request_id,client_id)=($1,$2)`, id, client, input.Key, input.Day, texts).Scan(&taken, &again, &same); err != nil {
			return errTriageStorage
		}
		if same {
			return nil
		}
		if again {
			return errNewsChanged
		}
		if len(taken) >= newsPostLimit {
			return errNewsFull
		}
		tag, err := tx.Exec(ctx, `INSERT INTO portal_news_posts(request_id,client_id,post,submission_key,day,texts,version) VALUES($1,$2,$3,$4,$5::text::date,$6::text::jsonb,$7)`,
			id, client, freeNewsName(input.Texts[0].Title, taken), input.Key, input.Day, texts, secret())
		return newsChange(tag.RowsAffected(), err)
	})
}

func (s *Foundation) removeNews(ctx context.Context, p Principal, id, languages, post, version string, check workResponseCheck) error {
	return s.changeNews(ctx, p, id, languages, check, func(tx pgx.Tx, client string) error {
		tag, err := tx.Exec(ctx, `DELETE FROM portal_news_posts WHERE (request_id,client_id,post)=($1,$2,$3) AND version=$4`, id, client, post, version)
		return newsChange(tag.RowsAffected(), err)
	})
}

func newsChange(rows int64, err error) error {
	if err != nil {
		return errTriageStorage
	}
	if rows != 1 {
		return errNewsChanged
	}
	return nil
}

// newsPageData is the customer's page with the posts and one form.
type newsPageData struct {
	pageData
	Path, Back, Today string
	Problem           string // why the form was not saved
	Posts             []newsPost
	Form              newsInput
}

func newsToday() time.Time {
	now := time.Now().In(copenhagen)
	return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
}

func (b *browser) newsFrame(r *http.Request, id string) newsPageData {
	page := newsPageData{pageData: b.data(r, "project-news", "", nosurf.Token(r)), Back: b.visible("/portal/requests/" + id), Today: newsToday().Format(time.DateOnly)}
	page.Path = page.Back + "/news"
	page.Title, page.Intro = "News on your website", "Write, correct and remove the posts in the news section of your website."
	other := "da"
	if page.Lang == "da" {
		page.Title, page.Intro, other = "Nyheder på din hjemmeside", "Skriv, ret og fjern nyhederne på din hjemmeside.", "en"
	}
	page.LanguageURL = page.Path + "?lang=" + other
	return page
}

// showNews lists the posts beside an empty form, or a form with the post to correct.
func (b *browser) showNews(w http.ResponseWriter, r *http.Request) {
	b.writeNews(w, r, http.StatusOK, func(page *newsPageData) bool {
		chosen := r.URL.Query().Get("post")
		if chosen == "" {
			return true
		}
		for _, post := range page.Posts {
			if post.ID == chosen {
				page.Form.Post, page.Form.Version, page.Form.Day, page.Form.Texts = post.ID, post.Version, post.Day, post.Texts
				page.LanguageURL += "&post=" + post.ID
				return true
			}
		}
		return false
	})
}

// writeNews reads the page for a member of the project's workspace. Nothing is sent when
// the session or the access ended meanwhile.
func (b *browser) writeNews(w http.ResponseWriter, r *http.Request, status int, fill func(*newsPageData) bool) {
	id := r.PathValue("id")
	if !b.foundation.newsReady(r.Context()) || !opaqueRequestID.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	ctx, cancel, snapshot, ok := b.captureWorkResponse(r)
	defer cancel()
	if !ok {
		b.triageError(w, r, ErrDenied)
		return
	}
	client, err := b.foundation.requestClient(ctx, snapshot.original.principal)
	if err != nil {
		b.triageError(w, r, err)
		return
	}
	languages, err := readNewsLanguages(ctx, b.foundation.pool, id, client)
	if err != nil {
		b.triageError(w, r, err)
		return
	}
	if languages == "" {
		http.NotFound(w, r)
		return
	}
	page := b.newsFrame(r, id)
	if page.Posts, err = readNewsPosts(ctx, b.foundation.pool, id, client, languages); err != nil {
		b.triageError(w, r, err)
		return
	}
	page.Form = newsInput{Key: secret(), Day: page.Today}
	for _, code := range strings.Split(languages, ",") {
		page.Form.Texts = append(page.Form.Texts, newsText{Language: code})
	}
	if !fill(&page) {
		http.NotFound(w, r)
		return
	}
	var html bytes.Buffer
	if b.templates().ExecuteTemplate(&html, "project-news.html", page) != nil || !b.foundation.newsReady(ctx) {
		b.triageError(w, r, ErrDenied)
		return
	}
	b.writeRequestDocument(w, r.WithContext(ctx), status, &html, snapshot, client)
}

// newsLanguagesFor names the languages of the project's website for the caller's own workspace.
func (b *browser) newsLanguagesFor(ctx context.Context, p Principal, id string) (string, error) {
	if !b.foundation.newsReady(ctx) || !opaqueRequestID.MatchString(id) {
		return "", pgx.ErrNoRows
	}
	client, err := b.foundation.requestClient(ctx, p)
	if err != nil {
		return "", err
	}
	languages, err := readNewsLanguages(ctx, b.foundation.pool, id, client)
	if err == nil && languages == "" {
		err = pgx.ErrNoRows
	}
	return languages, err
}

func (b *browser) submitNews(w http.ResponseWriter, r *http.Request) {
	var input newsInput
	b.changeNewsForm(w, r, &input, func(ctx context.Context, p Principal, id, languages string, check workResponseCheck) (err error) {
		if input, err = parseNews(r, languages, newsToday()); err != nil {
			return err
		}
		return b.foundation.saveNews(ctx, p, id, languages, input, check)
	})
}

func (b *browser) submitNewsRemoval(w http.ResponseWriter, r *http.Request) {
	b.changeNewsForm(w, r, nil, func(ctx context.Context, p Principal, id, languages string, check workResponseCheck) error {
		if !singleFormFields(r, "csrf_token", "lang", "post", "version") {
			return ErrDenied
		}
		return b.foundation.removeNews(ctx, p, id, languages, r.PostForm.Get("post"), r.PostForm.Get("version"), check)
	})
}

// changeNewsForm runs one change and shows the page again. A refused form keeps what the
// customer wrote.
func (b *browser) changeNewsForm(w http.ResponseWriter, r *http.Request, written *newsInput, change func(context.Context, Principal, string, string, workResponseCheck) error) {
	ctx, cancel, p, check, ok := b.beginDecision(w, r, b.foundation.newsReady)
	defer cancel()
	if !ok {
		return
	}
	id := r.PathValue("id")
	languages, err := b.newsLanguagesFor(ctx, p, id)
	if err == nil {
		err = change(ctx, p, id, languages, check)
	}
	refuse := func(status int, problem string) {
		b.writeNews(w, r, status, func(page *newsPageData) bool {
			page.Problem = problem
			if written != nil && len(written.Texts) == len(page.Form.Texts) {
				page.Form = *written
			}
			return true
		})
	}
	switch {
	case err == nil:
		http.Redirect(w, r, b.visible("/portal/requests/"+id+"/news")+"?lang="+language(r)+"#posts", http.StatusSeeOther)
	case errors.Is(err, pgx.ErrNoRows):
		http.NotFound(w, r)
	case errors.Is(err, errNewsInvalid):
		refuse(http.StatusBadRequest, "invalid")
	case errors.Is(err, errNewsChanged):
		refuse(http.StatusConflict, "changed")
	case errors.Is(err, errNewsFull):
		refuse(http.StatusConflict, "full")
	default:
		b.triageError(w, r, err)
	}
}

// publicNews answers a website that fetches its posts. The posts are meant for everyone, so
// the address needs no sign-in. A post without a text in every language is left out,
// because the website has no page for it.
func (b *browser) publicNews(w http.ResponseWriter, r *http.Request) {
	address := r.PathValue("address")
	if !b.foundation.newsReady(r.Context()) || !opaqueRequestID.MatchString(address) {
		http.NotFound(w, r)
		return
	}
	posts, err := b.foundation.publicNews(r.Context(), address)
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	data, encodeErr := json.Marshal(posts)
	if err != nil || encodeErr != nil {
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(data)
}

func (s *Foundation) publicNews(ctx context.Context, address string) ([]publicNewsPost, error) {
	var id, client string
	if err := s.pool.QueryRow(ctx, `SELECT request_id,client_id FROM portal_news_sites WHERE address=$1`, address).Scan(&id, &client); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		return nil, errTriageStorage
	}
	languages, err := readNewsLanguages(ctx, s.pool, id, client)
	if err != nil {
		return nil, err
	}
	if languages == "" {
		return nil, pgx.ErrNoRows
	}
	posts, err := readNewsPosts(ctx, s.pool, id, client, languages)
	if err != nil {
		return nil, err
	}
	list := []publicNewsPost{}
	for _, post := range posts {
		if !post.Complete {
			continue
		}
		entry := publicNewsPost{ID: post.ID, Date: post.Day, Texts: map[string]storedNewsText{}}
		for _, text := range post.Texts {
			entry.Texts[text.Language] = storedNewsText{Title: text.Title, Text: text.Text}
		}
		list = append(list, entry)
	}
	return list, nil
}

// newsSite is what the operator sees about the news of a project.
type newsSite struct{ Languages, Address string }

func readNewsSite(ctx context.Context, tx pgx.Tx, id, client string) (newsSite, error) {
	var site newsSite
	err := tx.QueryRow(ctx, `SELECT languages,address FROM portal_news_sites WHERE (request_id,client_id)=($1,$2)`, id, client).Scan(&site.Languages, &site.Address)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return newsSite{}, errTriageStorage
	}
	return site, nil
}

func parseNewsLanguages(r *http.Request) (string, bool) {
	languages := ""
	if singleFormFields(r, "csrf_token", "lang", "languages") {
		languages = r.PostForm.Get("languages")
	}
	return languages, slices.Contains(newsLanguages, languages)
}

// openNews lets the customer write news for an ordered project. Another choice of languages
// keeps the address and the posts.
func (s *Foundation) openNews(ctx context.Context, p Principal, id, languages string, check workResponseCheck) error {
	if !s.newsReady(ctx) {
		return ErrDenied
	}
	review, err := s.beginProjectProgress(ctx, p, id)
	if err != nil {
		return err
	}
	defer review.close()
	tag, err := review.tx.Exec(review.ctx, `INSERT INTO portal_news_sites(request_id,client_id,address,languages)
 SELECT $1,$2,$3,$4 WHERE EXISTS(SELECT 1 FROM portal_orders WHERE (request_id,client_id)=($1,$2))
  AND NOT EXISTS(SELECT 1 FROM portal_request_closures WHERE (request_id,client_id)=($1,$2))
  AND NOT EXISTS(SELECT 1 FROM portal_workspace_settings WHERE workspace_id=$2 AND closed_at IS NOT NULL)
 ON CONFLICT (request_id) DO UPDATE SET languages=excluded.languages`, id, review.client, secret(), languages)
	if err != nil {
		return errTriageStorage
	}
	if tag.RowsAffected() != 1 {
		return errProposalConflict
	}
	return s.finishWorkResponse(review.ctx, p, review.tx, s.newsReady, time.Time{}, review.viewer.Client, check)
}

func (b *browser) submitNewsLanguages(w http.ResponseWriter, r *http.Request) {
	if !b.foundation.newsReady(r.Context()) {
		http.NotFound(w, r)
		return
	}
	runProjectProgressAction(b, w, r, parseNewsLanguages, b.foundation.openNews)
}

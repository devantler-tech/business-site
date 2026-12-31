package identity

// cspell:words nyhederne nyhed nyheder nyheden hjemmeside blev ikke gemt fjernet

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/devantler-tech/business-site/server/internal/picture"
	"github.com/jackc/pgx/v5"
	"github.com/justinas/nosurf"
	"github.com/open-feature/go-sdk/openfeature"
)

const (
	// newsTitleLimit is the website starter's own limit for a title.
	newsTitleLimit = 60
	newsTextLimit  = 10000
	newsPostLimit  = 200
	newsWordsLimit = 150
	// newsNameLimit leaves room for a number when two posts have the same title.
	newsNameLimit = 60
	// newsSavedLayout is how a post says when it was saved.
	newsSavedLayout = "2006-01-02T15:04:05.000000Z"
)

var (
	errNewsInvalid = errors.New("the post is not complete")
	errNewsChanged = errors.New("the post was changed meanwhile")
	errNewsFull    = errors.New("the website has the most posts it can have")
)

// newsLanguages are the choices for the languages of a website, in the order a form shows them.
var newsLanguages = []string{"da", "en", "da,en"}

// newsPicture is the address of a picture: its post, and a name that changes with the picture.
var newsPicture = regexp.MustCompile(`^([a-z0-9-]{1,70})-([0-9a-f]{12})\.jpg$`)

var newsWebsite = regexp.MustCompile(`^https://[a-z0-9-]+(\.[a-z0-9-]+)+$`)

// lateNewsPost is the one rule for a post p that takes too long to reach its website s: six
// hours after it was saved, the website still doesn't have it. A website fetches every hour.
const lateNewsPost = `(s.website IS NOT NULL AND p.saved_at>coalesce(s.shown_at,'-infinity') AND p.saved_at<=clock_timestamp()-interval '6 hours')`

// lateNews finds the websites with a late post. The version is the second the oldest one was saved in, so the next post
// to wait that long is announced again. It counts from 2026 to fit in the column. When hosting
// ends, the website can't fetch any more, so nothing is late.
const lateNews = `WITH ` + projectHosting + ` SELECT 'news-late',request_id,extract(epoch FROM min(p.saved_at)-'2026-01-01 00:00Z'::timestamptz)::integer
 FROM portal_news_posts p JOIN portal_news_sites s USING (request_id,client_id) JOIN hosting h USING (request_id,client_id)
 WHERE ` + lateNewsPost + ` AND (h.ends_at IS NULL OR h.ends_at>statement_timestamp()) AND p.texts ?& string_to_array(s.languages,',')
  AND NOT EXISTS (SELECT 1 FROM public.portal_project_archives a WHERE a.request_id=s.request_id)
  AND NOT EXISTS (SELECT 1 FROM portal_workspace_settings x WHERE x.workspace_id=s.client_id AND x.closed_at IS NOT NULL)
 GROUP BY request_id`

// queueLateNewsMail queues one email for each of them.
const queueLateNewsMail = `INSERT INTO portal_operator_mails(kind,request_id,version)
 ` + lateNews + `
 ON CONFLICT DO NOTHING`

// newsText is a post in one language. Words say what its picture shows.
type newsText struct {
	Language, Title, Text, Words string
	BadTitle, BadText, BadWords  bool
}

// newsPost is a post as the customer sees it. Its ID is the last part of its address.
type newsPost struct {
	ID, Day, Version string
	Picture          string // the last part of its address, when the post has one
	Texts            []newsText
	Saved            string // when it was last changed, as the website sends it back
	Complete         bool   // it has a text in every language of the website, so the website shows it
	Shown            bool   // the website has said that it has this version
	Told             bool   // it is late, and the operator has got an email since then
	Website          string // the website's own address, when the portal follows it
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

// Words says what the picture shows, in the reader's language or the first one of the website.
func (p newsPost) Words(lang string) string {
	for _, text := range p.Texts {
		if text.Language == lang {
			return text.Words
		}
	}
	return p.Texts[0].Words
}

// Link is the post on the website, in the reader's language or the first one of the website.
func (p newsPost) Link(lang string) string {
	if !slices.ContainsFunc(p.Texts, func(text newsText) bool { return text.Language == lang }) {
		lang = p.Texts[0].Language
	}
	if lang == "da" {
		return p.Website + "/nyheder/" + p.ID + "/"
	}
	return p.Website + "/en/news/" + p.ID + "/"
}

// storedNewsText is a post in one language, as the website's own list of posts names it.
type storedNewsText struct {
	Title   string `json:"title"`
	Text    string `json:"text"`
	Picture string `json:"picture,omitempty"`
}

// publicNewsPost is one entry of the list that a website fetches.
type publicNewsPost struct {
	ID      string                    `json:"id"`
	Date    string                    `json:"date"`
	Saved   string                    `json:"saved"`
	Picture string                    `json:"picture,omitempty"`
	Texts   map[string]storedNewsText `json:"texts"`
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

// The website, the editor and the operator's form all stop at the same time.
// During notice the customer can still publish, even in the last billed month.
const newsProject = `WITH ` + projectHosting + `, news_project AS (
 SELECT request_id,client_id FROM hosting WHERE (request_id,client_id)=($1,$2)
 AND (ends_at IS NULL OR ends_at>statement_timestamp())
 AND NOT EXISTS(SELECT 1 FROM portal_workspace_settings WHERE workspace_id=$2 AND closed_at IS NOT NULL)) `

// Keep the posts and their pictures for handover for 30 days after hosting ends.
// The nightly job runs as the migration role. Only it can remove the feed address.
func purgeExpiredNews(ctx context.Context, tx pgx.Tx, now time.Time) error {
	_, err := tx.Exec(ctx, `WITH `+projectHosting+`, expired AS (
 DELETE FROM portal_news_sites s USING hosting h
 WHERE (s.request_id,s.client_id)=(h.request_id,h.client_id) AND h.ends_at<=$1
 RETURNING s.request_id,s.client_id)
 DELETE FROM portal_news_posts p USING expired e WHERE (p.request_id,p.client_id)=(e.request_id,e.client_id)`,
		now.UTC().AddDate(0, 0, -30))
	if err != nil {
		return errTriageStorage
	}
	return nil
}

// readNewsLanguages gives the languages of the project's website while its news is open.
func readNewsLanguages(ctx context.Context, db newsQuery, id, client string) (string, error) {
	site, err := readNewsSite(ctx, db, id, client)
	return site.Languages, err
}

// readNewsPosts gives the posts with the newest day first.
func readNewsPosts(ctx context.Context, db newsQuery, id, client, languages string) ([]newsPost, error) {
	rows, err := db.Query(ctx, `SELECT post,to_char(day,'YYYY-MM-DD'),version,coalesce(post||'-'||picture_name||'.jpg',''),texts,
  to_char(saved_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),coalesce(website,''),coalesce(saved_at<=shown_at,false),
  `+lateNewsPost+` AND EXISTS(SELECT 1 FROM portal_operator_mails m WHERE m.kind='news-late' AND m.request_id=p.request_id AND m.state='sent' AND m.retry_at>p.saved_at+interval '6 hours')
 FROM portal_news_posts p JOIN portal_news_sites s USING (request_id,client_id)
 WHERE (request_id,client_id)=($1,$2) ORDER BY day DESC,saved_at DESC,post`, id, client)
	if err != nil {
		return nil, errTriageStorage
	}
	posts, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (newsPost, error) {
		var post newsPost
		var stored map[string]storedNewsText
		if err := row.Scan(&post.ID, &post.Day, &post.Version, &post.Picture, &stored, &post.Saved, &post.Website, &post.Shown, &post.Told); err != nil {
			return newsPost{}, err
		}
		post.Complete = true
		for _, language := range strings.Split(languages, ",") {
			text, written := stored[language]
			post.Complete = post.Complete && written
			post.Texts = append(post.Texts, newsText{Language: language, Title: text.Title, Text: text.Text, Words: text.Picture})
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
	Picture                 []byte // the new picture, ready for the website
	PictureSent             bool   // the browser has to be given the picture again
	RemovePicture           bool
	PictureProblem          string
	Texts                   []newsText
}

// parseNews reads the form for a website in these languages. It returns what was
// written also when something is wrong with it, so that nobody has to write it again.
func parseNews(r *http.Request, languages string, today time.Time) (newsInput, error) {
	fields := []string{"csrf_token", "lang", "submission_key", "post", "version", "day", "picture", "remove-picture"}
	codes := strings.Split(languages, ",")
	for _, code := range codes {
		fields = append(fields, "title-"+code, "text-"+code, "words-"+code)
	}
	if !singleFormFields(r, fields...) {
		return newsInput{}, ErrDenied
	}
	input := newsInput{Key: r.PostForm.Get("submission_key"), Post: r.PostForm.Get("post"), Version: r.PostForm.Get("version"), Day: r.PostForm.Get("day"),
		RemovePicture: r.PostForm.Get("remove-picture") == "yes"}
	if !opaqueRequestID.MatchString(input.Key) || (input.Post == "") != (input.Version == "") {
		return newsInput{}, ErrDenied
	}
	// A post is on the website as soon as the website fetches it, so it can't be from tomorrow.
	day, err := time.Parse(time.DateOnly, input.Day)
	input.BadDay = err != nil || day.Year() < 2000 || day.After(today)
	if input.Picture, input.PictureSent, err = readNewsPicture(r); err != nil {
		input.PictureProblem = "unknown"
		if errors.Is(err, picture.ErrLarge) {
			input.PictureProblem = "large"
		}
	}
	invalid := input.BadDay || input.PictureProblem != ""
	for _, code := range codes {
		text := newsText{Language: code, Title: strings.TrimSpace(r.PostForm.Get("title-" + code)),
			Text:  strings.TrimSpace(strings.ReplaceAll(r.PostForm.Get("text-"+code), "\r\n", "\n")),
			Words: strings.TrimSpace(r.PostForm.Get("words-" + code))}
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

// readNewsPicture makes the chosen file ready for the website. A form without a file sends an
// empty one, or none at all.
func readNewsPicture(r *http.Request) (published []byte, sent bool, err error) {
	if r.MultipartForm == nil || len(r.MultipartForm.File["picture"]) == 0 {
		return nil, false, nil
	}
	file, err := r.MultipartForm.File["picture"][0].Open()
	if err != nil {
		return nil, true, err
	}
	defer func() { _ = file.Close() }()
	raw, err := io.ReadAll(file)
	if err != nil {
		return nil, true, err
	}
	published, err = picture.Publish(raw)
	return published, true, err
}

// describePicture checks the words for a picture. A post without one has no words either.
func (input *newsInput) describePicture(shown bool) error {
	var err error
	for i := range input.Texts {
		text := &input.Texts[i]
		if !shown {
			text.Words = ""
		} else if !validRequestText(text.Words, newsWordsLimit, false) {
			text.BadWords, err = true, errNewsInvalid
		}
	}
	return err
}

func (input newsInput) stored() (string, error) {
	texts := map[string]storedNewsText{}
	for _, text := range input.Texts {
		if !utf8.ValidString(text.Title + text.Text + text.Words) {
			return "", errNewsInvalid
		}
		texts[text.Language] = storedNewsText{Title: text.Title, Text: text.Text, Picture: text.Words}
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
// has stays, because the form can't show it. A post keeps its picture until the form has
// another one or removes it.
func (s *Foundation) saveNews(ctx context.Context, p Principal, id, languages string, input *newsInput, check workResponseCheck) error {
	return s.changeNews(ctx, p, id, languages, check, func(tx pgx.Tx, client string) error {
		name := ""
		if len(input.Picture) != 0 {
			sum := sha256.Sum256(input.Picture)
			name = hex.EncodeToString(sum[:6])
		}
		if input.Post != "" {
			return replaceNews(ctx, tx, id, client, name, input)
		}
		return addNews(ctx, tx, id, client, name, input)
	})
}

func addNews(ctx context.Context, tx pgx.Tx, id, client, name string, input *newsInput) error {
	if err := input.describePicture(name != ""); err != nil {
		return err
	}
	texts, err := input.stored()
	if err != nil {
		return errNewsInvalid
	}
	var taken []string
	var again, same bool
	if err := tx.QueryRow(ctx, `SELECT coalesce(array_agg(post),'{}'),coalesce(bool_or(submission_key=$3),false),
  coalesce(bool_or(submission_key=$3 AND day=$4::text::date AND texts=$5::text::jsonb AND coalesce(picture_name,'')=$6),false) FROM portal_news_posts
 WHERE (request_id,client_id)=($1,$2)`, id, client, input.Key, input.Day, texts, name).Scan(&taken, &again, &same); err != nil {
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
	tag, err := tx.Exec(ctx, `INSERT INTO portal_news_posts(request_id,client_id,post,submission_key,day,texts,version,picture,picture_name)
 VALUES($1,$2,$3,$4,$5::text::date,$6::text::jsonb,$7,$8,nullif($9,''))`,
		id, client, freeNewsName(input.Texts[0].Title, taken), input.Key, input.Day, texts, secret(), input.Picture, name)
	return newsChange(tag.RowsAffected(), err)
}

func replaceNews(ctx context.Context, tx pgx.Tx, id, client, name string, input *newsInput) error {
	var kept bool
	err := tx.QueryRow(ctx, `SELECT picture_name IS NOT NULL FROM portal_news_posts WHERE (request_id,client_id,post)=($1,$2,$3)`, id, client, input.Post).Scan(&kept)
	if errors.Is(err, pgx.ErrNoRows) {
		return errNewsChanged
	}
	if err != nil {
		return errTriageStorage
	}
	replaced := name != "" || input.RemovePicture
	if err := input.describePicture(name != "" || kept && !replaced); err != nil {
		return err
	}
	texts, err := input.stored()
	if err != nil {
		return errNewsInvalid
	}
	tag, err := tx.Exec(ctx, `UPDATE portal_news_posts SET day=$5::text::date,texts=texts||$6::text::jsonb,version=$7,saved_at=clock_timestamp(),
  picture=CASE WHEN $8 THEN $9 ELSE picture END,picture_name=CASE WHEN $8 THEN nullif($10,'') ELSE picture_name END
 WHERE (request_id,client_id,post)=($1,$2,$3) AND version=$4`, id, client, input.Post, input.Version, input.Day, texts, secret(), replaced, input.Picture, name)
	return newsChange(tag.RowsAffected(), err)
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
	Pictures          string // where the website fetches the pictures
	Problem           string // why the form was not saved
	Posts             []newsPost
	Form              newsInput
	Shown             newsPost // the post that the form corrects
}

// PictureSide is the most pixels a picture may have across and down.
func (newsPageData) PictureSide() int { return picture.Side }

// PictureLost tells a customer whose form was refused that the browser forgot the file.
func (p newsPageData) PictureLost() bool {
	return p.Problem != "" && p.Form.PictureSent && p.Form.PictureProblem == ""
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

// beginWebsiteEditor checks that the editor is available and captures the session
// and workspace used to authorize its response.
func (b *browser) beginWebsiteEditor(w http.ResponseWriter, r *http.Request, id string, ready func(context.Context) bool) (context.Context, context.CancelFunc, durableResponseSnapshot, string, bool) {
	if !opaqueRequestID.MatchString(id) || !ready(r.Context()) {
		http.NotFound(w, r)
		return r.Context(), func() {}, durableResponseSnapshot{}, "", false
	}
	ctx, cancel, snapshot, ok := b.captureWorkResponse(r)
	if !ok {
		b.triageError(w, r, ErrDenied)
		return ctx, cancel, snapshot, "", false
	}
	client, err := b.foundation.requestClient(ctx, snapshot.original.principal)
	if err != nil {
		b.triageError(w, r, err)
	}
	return ctx, cancel, snapshot, client, err == nil
}

// websiteEditorReadFailed gives an absent or inaccessible editor the same response.
func (b *browser) websiteEditorReadFailed(w http.ResponseWriter, r *http.Request, err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
	} else {
		b.triageError(w, r, err)
	}
	return true
}

// writeNews reads the page for a member of the project's workspace. Nothing is sent when
// the session or the access ended meanwhile.
func (b *browser) writeNews(w http.ResponseWriter, r *http.Request, status int, fill func(*newsPageData) bool) {
	id := r.PathValue("id")
	ctx, cancel, snapshot, client, ok := b.beginWebsiteEditor(w, r, id, b.foundation.newsReady)
	defer cancel()
	if !ok {
		return
	}
	site, err := readNewsSite(ctx, b.foundation.pool, id, client)
	if err != nil {
		b.triageError(w, r, err)
		return
	}
	if site.Languages == "" {
		http.NotFound(w, r)
		return
	}
	page := b.newsFrame(r, id)
	page.ClientTasks = b.clientTasks(ctx, "requests")
	page.ClientTasks.Current = "location"
	page.Pictures = b.visible("/portal/news/" + site.Address + "/")
	if page.Posts, err = readNewsPosts(ctx, b.foundation.pool, id, client, site.Languages); err != nil {
		b.triageError(w, r, err)
		return
	}
	page.Form = newsInput{Key: secret(), Day: page.Today}
	for _, code := range strings.Split(site.Languages, ",") {
		page.Form.Texts = append(page.Form.Texts, newsText{Language: code})
	}
	if !fill(&page) {
		http.NotFound(w, r)
		return
	}
	if at := slices.IndexFunc(page.Posts, func(post newsPost) bool { return post.ID == page.Form.Post }); at >= 0 {
		page.Shown = page.Posts[at]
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
		return b.foundation.saveNews(ctx, p, id, languages, &input, check)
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
	posts, err := b.foundation.publicNews(r.Context(), address, r.URL.Query().Get("shown"))
	writePublicJSON(w, r, posts, err)
}

// writePublicJSON answers a website with a value, or with the reason that there is none.
func writePublicJSON(w http.ResponseWriter, r *http.Request, value any, err error) {
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	data, encodeErr := json.Marshal(value)
	if err != nil || encodeErr != nil {
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(data)
}

// publicNewsPicture sends the picture of a post, at an address that the list of posts gives.
func (b *browser) publicNewsPicture(w http.ResponseWriter, r *http.Request) {
	name := newsPicture.FindStringSubmatch(r.PathValue("picture"))
	if !b.foundation.newsReady(r.Context()) || !opaqueRequestID.MatchString(r.PathValue("address")) || name == nil {
		http.NotFound(w, r)
		return
	}
	id, client, _, err := newsSiteAt(r.Context(), b.foundation.pool, r.PathValue("address"))
	var file []byte
	if err == nil {
		err = b.foundation.pool.QueryRow(r.Context(), `SELECT picture FROM portal_news_posts WHERE (request_id,client_id,post,picture_name)=($1,$2,$3,$4)`, id, client, name[1], name[2]).Scan(&file)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	_, _ = w.Write(file)
}

// newsSiteAt finds the website that fetches its news from an address, unless it is closed.
func newsSiteAt(ctx context.Context, db newsQuery, address string) (id, client, languages string, err error) {
	if err := db.QueryRow(ctx, `SELECT request_id,client_id FROM portal_news_sites WHERE address=$1`, address).Scan(&id, &client); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", "", "", err
		}
		return "", "", "", errTriageStorage
	}
	languages, err = readNewsLanguages(ctx, db, id, client)
	if err == nil && languages == "" {
		err = pgx.ErrNoRows
	}
	return id, client, languages, err
}

// publicNews gives the posts. shown is the newest "saved" among the posts that the website
// has already. A post that changed after it isn't on the website yet. Every list has all the
// posts of its time, and changes to a project's posts wait for each other, so one time is enough.
func (s *Foundation) publicNews(ctx context.Context, address, shown string) ([]publicNewsPost, error) {
	// One picture of the database, so a list never leaves out a post that its newest time covers.
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, errTriageStorage
	}
	defer rollbackProposalWrite(ctx, tx)
	id, client, languages, err := newsSiteAt(ctx, tx, address)
	if err != nil {
		return nil, err
	}
	posts, err := readNewsPosts(ctx, tx, id, client, languages)
	if err != nil {
		return nil, err
	}
	if tx.Commit(ctx) != nil {
		return nil, errTriageStorage
	}
	if at, err := time.Parse(newsSavedLayout, shown); err == nil {
		if _, err := s.pool.Exec(ctx, `UPDATE portal_news_sites SET shown_at=$3
 WHERE (request_id,client_id)=($1,$2) AND $3<=clock_timestamp() AND (shown_at IS NULL OR shown_at<$3)`, id, client, at); err != nil {
			return nil, errTriageStorage
		}
	}
	list := []publicNewsPost{}
	for _, post := range posts {
		if !post.Complete {
			continue
		}
		entry := publicNewsPost{ID: post.ID, Date: post.Day, Saved: post.Saved, Picture: post.Picture, Texts: map[string]storedNewsText{}}
		for _, text := range post.Texts {
			entry.Texts[text.Language] = storedNewsText{Title: text.Title, Text: text.Text, Picture: text.Words}
		}
		list = append(list, entry)
	}
	return list, nil
}

// newsSite is what the operator sees about the news of a project.
type newsSite struct {
	Languages, Address, Website string
	available                   bool // the operator may open the news even before it has an address
}

func readNewsSite(ctx context.Context, db newsQuery, id, client string) (newsSite, error) {
	var site newsSite
	err := db.QueryRow(ctx, newsProject+`SELECT coalesce(languages,''),coalesce(address,''),coalesce(website,'')
 FROM news_project LEFT JOIN portal_news_sites USING (request_id,client_id)`, id, client).Scan(&site.Languages, &site.Address, &site.Website)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return newsSite{}, errTriageStorage
	}
	site.available = err == nil
	return site, nil
}

func parseNewsSite(r *http.Request) (newsSite, bool) {
	if !singleFormFields(r, "csrf_token", "lang", "languages", "website") {
		return newsSite{}, false
	}
	site := newsSite{Languages: r.PostForm.Get("languages"), Website: strings.TrimSuffix(strings.ToLower(strings.TrimSpace(r.PostForm.Get("website"))), "/")}
	return site, slices.Contains(newsLanguages, site.Languages) && (site.Website == "" || newsWebsite.MatchString(site.Website))
}

// openNews lets the customer write news for an ordered project. Another choice of languages
// or another website keeps the address and the posts.
func (s *Foundation) openNews(ctx context.Context, p Principal, id string, site newsSite, check workResponseCheck) error {
	if !s.newsReady(ctx) {
		return ErrDenied
	}
	review, err := s.beginProjectProgress(ctx, p, id)
	if err != nil {
		return err
	}
	defer review.close()
	last, err := readNewsSite(review.ctx, review.tx, id, review.client)
	if err != nil {
		return err
	}
	tag, err := review.tx.Exec(review.ctx, newsProject+`INSERT INTO portal_news_sites(request_id,client_id,address,languages,website)
 SELECT request_id,client_id,$3,$4,nullif($5,'') FROM news_project
 WHERE NOT EXISTS(SELECT 1 FROM portal_request_closures WHERE (request_id,client_id)=($1,$2))
 ON CONFLICT (request_id) DO UPDATE SET languages=excluded.languages,website=excluded.website`, id, review.client, secret(), site.Languages, site.Website)
	if err != nil {
		return errTriageStorage
	}
	if tag.RowsAffected() != 1 {
		return errProposalConflict
	}
	if last.Languages != "" && (last.Languages != site.Languages || last.Website != site.Website) {
		// Another website, or one that gets other posts or texts now, has none of them yet.
		if _, err := review.tx.Exec(review.ctx, `UPDATE portal_news_posts p SET saved_at=statement_timestamp()+n.place*interval '1 microsecond'
 FROM (SELECT post,row_number() OVER (ORDER BY saved_at) AS place FROM portal_news_posts WHERE (request_id,client_id)=($1,$2)) n
 WHERE (p.request_id,p.client_id,p.post)=($1,$2,n.post)`, id, review.client); err != nil {
			return errTriageStorage
		}
	}
	return s.finishWorkResponse(review.ctx, p, review.tx, s.newsReady, time.Time{}, review.viewer.Client, check)
}

func (b *browser) submitNewsLanguages(w http.ResponseWriter, r *http.Request) {
	if !b.foundation.newsReady(r.Context()) {
		http.NotFound(w, r)
		return
	}
	runProjectProgressAction(b, w, r, parseNewsSite, b.foundation.openNews)
}

package identity

// cspell:words bruge hjemmesiden tekster

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/justinas/nosurf"
	"github.com/open-feature/go-sdk/openfeature"
)

const websiteMaterialsLimit = 1000

var errWebsiteMaterialsChanged = errors.New("website materials changed")

// The English checklist's visibleFrom also schedules its Danish translation.
var websiteMaterialsGuidePublished = time.Date(2027, time.January, 19, 7, 0, 0, 0, copenhagen)

type websiteMaterials struct {
	Business, Services, Contact, Other string
}

type storedWebsiteMaterials struct {
	websiteMaterials
	order, revision    string
	completed, hasLogo bool
}

func (s *Foundation) websiteMaterialsReady(ctx context.Context) bool {
	if !s.requestsReady(ctx) {
		return false
	}
	on, err := s.flags.BooleanValue(ctx, "portal-website-materials", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && on && ctx.Err() == nil
}

// The same completion evidence sets the read deadline and the purge cutoff.
// PostgreSQL's least ignores a missing completion or handoff.
const websiteMaterialsDelivery = `
 LEFT JOIN portal_order_completions c ON c.order_id=o.id
 LEFT JOIN portal_project_handoffs h ON (h.request_id,h.client_id)=(o.request_id,o.client_id) AND h.outcome='complete'`

const websiteMaterialsOrder = `WITH materials_order AS (
 SELECT o.id FROM portal_orders o JOIN portal_requests q ON (q.id,q.client_id)=(o.request_id,o.client_id)` + requestLatestRevision + websiteMaterialsDelivery + `
 WHERE (q.id,q.client_id)=($1,$2) AND ` + requestCurrentProduct + `='website' AND q.project_order_id IS NULL
   AND NOT EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=o.id)
   AND NOT EXISTS (SELECT 1 FROM portal_request_closures x WHERE x.request_id=q.id AND x.client_issuer IS NOT NULL)
   AND coalesce(least(c.completed_at,h.verified_at) + interval '30 days' > clock_timestamp(),true)) `

func websiteMaterialsOffered(ctx context.Context, db queryRower, id, client string) (bool, error) {
	var offered bool
	if err := db.QueryRow(ctx, websiteMaterialsOrder+`SELECT EXISTS (SELECT 1 FROM materials_order)`, id, client).Scan(&offered); err != nil {
		return false, errTriageStorage
	}
	return offered, nil
}

func requireWebsiteMaterials(ctx context.Context, db queryRower, id, client string) error {
	offered, err := websiteMaterialsOffered(ctx, db, id, client)
	if err == nil && !offered {
		return pgx.ErrNoRows
	}
	return err
}

func readWebsiteMaterials(ctx context.Context, db queryRower, id, client string) (storedWebsiteMaterials, error) {
	var stored storedWebsiteMaterials
	err := db.QueryRow(ctx, websiteMaterialsOrder+`SELECT o.id,coalesce(m.revision,''),
 coalesce(m.business,''),coalesce(m.services,''),coalesce(m.contact,''),coalesce(m.other,''),
 EXISTS (SELECT 1 FROM portal_website_materials_completions c WHERE c.order_id=o.id),m.logo IS NOT NULL
 FROM materials_order o LEFT JOIN portal_website_materials m ON m.order_id=o.id`, id, client).
		Scan(&stored.order, &stored.revision, &stored.Business, &stored.Services, &stored.Contact, &stored.Other, &stored.completed, &stored.hasLogo)
	if errors.Is(err, pgx.ErrNoRows) {
		return stored, err
	}
	if err != nil {
		return storedWebsiteMaterials{}, errTriageStorage
	}
	return stored, nil
}

func parseWebsiteMaterials(r *http.Request) (websiteMaterials, string, bool) {
	const fields = 7
	if !singleFormFields(r, "csrf_token", "lang", "revision", "business", "services", "contact", "other") || len(r.PostForm) != fields {
		return websiteMaterials{}, "", false
	}
	submitted := websiteMaterials{
		Business: r.PostForm.Get("business"),
		Services: r.PostForm.Get("services"),
		Contact:  r.PostForm.Get("contact"),
		Other:    r.PostForm.Get("other"),
	}
	revision := r.PostForm.Get("revision")
	if revision != "" && !opaqueRequestID.MatchString(revision) {
		return submitted, revision, false
	}
	materials := submitted
	for _, field := range []*string{&materials.Business, &materials.Services, &materials.Contact, &materials.Other} {
		text := strings.ReplaceAll(strings.ReplaceAll(*field, "\r\n", "\n"), "\r", "\n")
		*field = strings.TrimSpace(text)
		if *field != "" && !validRequestText(text, websiteMaterialsLimit, true) {
			return submitted, revision, false
		}
	}
	return materials, revision, true
}

func (s *Foundation) saveWebsiteMaterials(ctx context.Context, p Principal, id, revision string, materials websiteMaterials, check workResponseCheck) error {
	tx, client, err := s.beginServiceRequestAsViewer(ctx, p, id, s.websiteMaterialsReady)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	current, err := readWebsiteMaterials(ctx, tx, id, client)
	if err != nil {
		return err
	}
	// A repeated delivery of the same form succeeds without writing again.
	if current.websiteMaterials != materials || current.revision == "" {
		if current.revision != revision {
			return errWebsiteMaterialsChanged
		}
		tag, err := tx.Exec(ctx, `INSERT INTO portal_website_materials(order_id,revision,business,services,contact,other)
 VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(order_id) DO UPDATE
 SET revision=excluded.revision,business=excluded.business,services=excluded.services,contact=excluded.contact,other=excluded.other
 WHERE portal_website_materials.revision=$7`, current.order, secret(), materials.Business, materials.Services, materials.Contact, materials.Other, revision)
		if err != nil {
			return errTriageStorage
		}
		if tag.RowsAffected() != 1 {
			return errWebsiteMaterialsChanged
		}
	}
	return s.finishWebsiteMaterials(ctx, p, tx, id, client, check)
}

func (s *Foundation) finishWebsiteMaterials(ctx context.Context, p Principal, tx pgx.Tx, id, client string, check workResponseCheck) error {
	return s.finishWorkResponse(ctx, p, tx, s.websiteMaterialsReady, time.Time{}, client, func(ctx context.Context, tx pgx.Tx, client string) error {
		if check != nil {
			if err := check(ctx, tx, client); err != nil {
				return err
			}
		}
		return requireWebsiteMaterials(ctx, tx, id, client)
	})
}

type websiteMaterialsPage struct {
	pageData
	websiteMaterials
	Path, Back, Revision, Problem, CompletionProblem, LogoProblem string
	Saved, GuidePublished, Completed, HasLogo, LogoSaved          bool
	Photos                                                        websitePhotosSection
}

func (b *browser) websiteMaterialsFrame(r *http.Request, id string) websiteMaterialsPage {
	page := websiteMaterialsPage{
		pageData:       b.data(r, "website-materials", "", nosurf.Token(r)),
		Back:           b.visible("/portal/requests/" + id),
		GuidePublished: !time.Now().Before(websiteMaterialsGuidePublished),
	}
	page.Path = page.Back + "/materials"
	page.Title, page.Intro = "What we need from you", "Save the text you want us to use on your website."
	other := "da"
	if page.Lang == "da" {
		page.Title, page.Intro = "Det skal vi bruge fra dig", "Gem de tekster, du vil have på hjemmesiden."
		other = "en"
	}
	page.LanguageURL = page.Path + "?lang=" + other
	return page
}

func (b *browser) showWebsiteMaterials(w http.ResponseWriter, r *http.Request) {
	b.writeWebsiteMaterials(w, r, http.StatusOK, "", nil, "")
}

func (b *browser) writeWebsiteMaterials(w http.ResponseWriter, r *http.Request, status int, problem string, submitted *websiteMaterials, revision string) {
	id := r.PathValue("id")
	ctx, cancel, snapshot, client, ok := b.beginWebsiteEditor(w, r, id, b.foundation.websiteMaterialsReady)
	defer cancel()
	if !ok {
		return
	}
	materials, err := readWebsiteMaterials(ctx, b.foundation.pool, id, client)
	if b.websiteEditorReadFailed(w, r, err) {
		return
	}
	photos, err := readWebsitePhotos(ctx, b.foundation.pool, materials.order)
	if b.websiteEditorReadFailed(w, r, err) {
		return
	}
	page := b.websiteMaterialsFrame(r, id)
	page.ClientTasks = b.clientTasks(ctx, "requests")
	page.ClientTasks.Current = "location"
	page.Photos = websitePhotosForPage(r, page.Path, problem, photos)
	page.websiteMaterials, page.Revision, page.Completed = materials.websiteMaterials, materials.revision, materials.completed
	page.HasLogo = materials.hasLogo
	if page.Photos.Problem != "" {
		problem = ""
	}
	if problem == "completion" {
		page.CompletionProblem = problem
	} else if logoProblem, isLogoError := strings.CutPrefix(problem, "logo-"); isLogoError {
		page.LogoProblem = logoProblem
	} else {
		page.Problem = problem
	}
	page.LogoSaved = page.HasLogo && page.LogoProblem == "" && r.URL.Query().Get("logo") == "saved"
	if submitted != nil {
		page.websiteMaterials, page.Revision = *submitted, revision
	}
	if problem == "changed" {
		page.UnsentTexts = b.unsentTexts(r)
	}
	page.Saved = status == http.StatusOK && r.URL.Query().Get("saved") == "1" && page.Revision != ""
	var document bytes.Buffer
	if b.templates().ExecuteTemplate(&document, "website-materials.html", page) != nil || !b.foundation.websiteMaterialsReady(ctx) {
		b.triageError(w, r, ErrDenied)
		return
	}
	if b.websiteEditorReadFailed(w, r, requireWebsiteMaterials(ctx, b.foundation.pool, id, client)) {
		return
	}
	b.writeRequestDocument(w, r.WithContext(ctx), status, &document, snapshot, client)
}

func (b *browser) submitWebsiteMaterials(w http.ResponseWriter, r *http.Request) {
	b.websiteMaterialsDecision(w, r, b.saveWebsiteMaterialsForm)
}

func (b *browser) completeWebsiteMaterials(w http.ResponseWriter, r *http.Request) {
	b.websiteMaterialsDecision(w, r, b.confirmWebsiteMaterials)
}

func (b *browser) websiteMaterialsDecision(w http.ResponseWriter, r *http.Request, apply func(context.Context, http.ResponseWriter, *http.Request, string, Principal, workResponseCheck)) {
	id := r.PathValue("id")
	if !opaqueRequestID.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	ctx, cancel, principal, check, ok := b.beginDecision(w, r, b.foundation.websiteMaterialsReady)
	defer cancel()
	if !ok {
		return
	}
	apply(ctx, w, r, id, principal, check)
}

func (b *browser) saveWebsiteMaterialsForm(ctx context.Context, w http.ResponseWriter, r *http.Request, id string, principal Principal, check workResponseCheck) {
	materials, revision, valid := parseWebsiteMaterials(r)
	if !valid {
		b.writeWebsiteMaterials(w, r, http.StatusBadRequest, "invalid", &materials, revision)
		return
	}
	switch err := b.foundation.saveWebsiteMaterials(ctx, principal, id, revision, materials, check); {
	case err == nil:
		http.Redirect(w, r, b.visible("/portal/requests/"+id+"/materials")+"?lang="+language(r)+"&saved=1", http.StatusSeeOther)
	case errors.Is(err, pgx.ErrNoRows):
		http.NotFound(w, r)
	case errors.Is(err, errWebsiteMaterialsChanged):
		b.writeWebsiteMaterials(w, r, http.StatusConflict, "changed", nil, "")
	default:
		b.triageError(w, r, err)
	}
}

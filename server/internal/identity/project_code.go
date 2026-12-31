package identity

// cspell:words koden kunne ikke hentes

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

// codeDownloadLimit is how often a project's code can be downloaded in 24 hours.
const codeDownloadLimit = 10

// codeDownloadTime bounds one download, which takes longer than an ordinary page.
const codeDownloadTime = 2 * time.Minute

var errCodeDownloadLimit = errors.New("the project's code was downloaded too often")

var errWorkspaceOwesCode = errors.New("a customer can still collect a project's code")

// ProjectCode packs the finished code of a repository as a zip and names its revision.
type ProjectCode interface {
	Export(ctx context.Context, repository string) (archive []byte, revision string, err error)
}

// LinkProjectCode supplies the optional export. It grants no caller authority.
func (s *Foundation) LinkProjectCode(code ProjectCode) error {
	if s == nil || code == nil {
		return ErrDenied
	}
	s.code = code
	return nil
}

func (s *Foundation) projectCodeReady(ctx context.Context) bool {
	if s.code == nil || !s.projectProgressReady(ctx) {
		return false
	}
	on, err := s.flags.BooleanValue(ctx, "portal-project-code", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && on && ctx.Err() == nil
}

const projectCodeRepository = `coalesce(public.portal_project_code($1,$2,$3,$4,$5::uuid),'')`

// projectCodeOffered says whether the customer can download the project's code.
func (s *Foundation) projectCodeOffered(ctx context.Context, p Principal, client, id string) (bool, error) {
	if !s.projectCodeReady(ctx) {
		return false, nil
	}
	var offered bool
	if err := s.pool.QueryRow(ctx, `SELECT `+projectCodeRepository+`<>''`,
		id, client, p.issuer, p.subject, p.membershipIncarnation).Scan(&offered); err != nil {
		return false, errTriageStorage
	}
	return offered, nil
}

// codeStillOwed reports that closing the workspace would take away code that one of its
// members can collect and nobody has. The terms give at least 30 days for that: from the
// delivery, or from the end of the hosting when that is later. Hosting that moved to a
// new order for the same project ends with that order.
func (s *Foundation) codeStillOwed(ctx context.Context, db queryRower, workspace string) (bool, error) {
	downloads := s.projectCodeReady(ctx)
	extended := downloads && s.collectionEnabled(ctx)
	owed, err := collectionOwed(ctx, db, workspace, extended)
	if err != nil || owed || !downloads || extended {
		return owed, err
	}
	err = db.QueryRow(ctx, `WITH `+projectHosting+` SELECT EXISTS (SELECT 1 FROM portal_project_handoffs h
 CROSS JOIN LATERAL (SELECT greatest(h.verified_at,(SELECT max(o.ends_at) FROM hosting o
   WHERE (o.request_id,o.client_id)=(h.request_id,h.client_id))) AS at) since
 JOIN portal_memberships m ON m.client_id=h.client_id AND m.role='client' AND NOT m.revoked
 WHERE h.client_id=$1 AND since.at>now()-interval '30 days'
 AND public.portal_project_code(h.request_id,h.client_id,m.issuer,m.subject,m.incarnation) IS NOT NULL
 AND NOT EXISTS (SELECT 1 FROM portal_code_downloads d WHERE (d.request_id,d.client_id)=(h.request_id,h.client_id) AND d.downloaded_at>=since.at))`, workspace).Scan(&owed)
	return owed, err
}

// downloadProjectCode sends the zip as the answer to the customer's own form, so there is
// no link that can be copied or forwarded.
func (b *browser) downloadProjectCode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !b.foundation.projectCodeReady(r.Context()) || !opaqueRequestID.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	if r.ParseForm() != nil || !singleFormFields(r, "csrf_token", "lang") {
		b.render(w, r, http.StatusBadRequest, "error", "", "")
		return
	}
	// The ordinary limits are shorter than an export. The read limit counts too: when it
	// passes, the server ends the request. A server without these controls keeps its limits.
	limit, control := time.Now().Add(codeDownloadTime), http.NewResponseController(w)
	_, _ = control.SetReadDeadline(limit), control.SetWriteDeadline(limit)

	// Both access checks bind the session as it was before the export.
	_, cancel, session, ok := b.captureWorkResponse(r)
	cancel()
	if !ok {
		b.projectCodeError(w, r, id, ErrDenied)
		return
	}

	var selection codeSelection
	if err := b.projectCodeAccess(r, session, func(ctx context.Context, p Principal, check workResponseCheck) (err error) {
		selection, err = b.foundation.projectCodeStep(ctx, p, id, nil, check)
		return err
	}); err != nil {
		b.projectCodeError(w, r, id, err)
		return
	}
	archive, receipt, err := selection.pack(r.Context(), b.foundation.code)
	if err != nil {
		b.projectCodeProblem(w, r, id, http.StatusServiceUnavailable, "project-code-unavailable")
		return
	}
	if err := b.projectCodeAccess(r, session, func(ctx context.Context, p Principal, check workResponseCheck) error {
		_, err := b.foundation.projectCodeStep(ctx, p, id, &receipt, check)
		return err
	}); err != nil {
		b.projectCodeError(w, r, id, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+path.Base(selection.repository)+`.zip"`)
	w.Header().Set("Content-Length", strconv.Itoa(len(archive)))
	_, _ = w.Write(archive)
}

// projectCodeAccess runs one step and denies it when the session is no longer the captured one.
func (b *browser) projectCodeAccess(r *http.Request, session durableResponseSnapshot, step func(context.Context, Principal, workResponseCheck) error) error {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	return step(ctx, session.original.principal, func(ctx context.Context, tx pgx.Tx, client string) error {
		if !b.durableSnapshotAllowed(ctx, session, client, "client", tx) {
			return ErrDenied
		}
		return nil
	})
}

func (b *browser) projectCodeError(w http.ResponseWriter, r *http.Request, id string, err error) {
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		http.NotFound(w, r)
	case errors.Is(err, errCodeDownloadLimit):
		b.projectCodeProblem(w, r, id, http.StatusTooManyRequests, "project-code-limit")
	default:
		b.triageError(w, r, err)
	}
}

func (b *browser) projectCodeProblem(w http.ResponseWriter, r *http.Request, id string, status int, kind string) {
	page := b.data(r, kind, "", "")
	page.RequestID = id
	page.Title = "The code could not be downloaded"
	if page.Lang == "da" {
		page.Title = "Koden kunne ikke hentes"
	}
	b.renderPortalPage(w, status, page)
}

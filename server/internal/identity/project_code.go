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
	if s.projectCode() == nil || !s.projectProgressReady(ctx) {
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
// delivery, or from the end of the hosting when that is later.
func (s *Foundation) codeStillOwed(ctx context.Context, tx pgx.Tx, workspace string) (bool, error) {
	if !s.projectCodeReady(ctx) {
		return false, nil
	}
	var owed bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM portal_project_handoffs h
 CROSS JOIN LATERAL (SELECT greatest(h.verified_at,(SELECT max((e.last_month+interval '1 month') AT TIME ZONE 'Europe/Copenhagen')
   FROM `+effectiveOrderEnds+` e JOIN portal_orders o ON o.id=e.order_id WHERE (o.request_id,o.client_id)=(h.request_id,h.client_id))) AS at) since
 JOIN portal_memberships m ON m.client_id=h.client_id AND m.role='client' AND NOT m.revoked
 WHERE h.client_id=$1 AND since.at>now()-interval '30 days'
 AND public.portal_project_code(h.request_id,h.client_id,m.issuer,m.subject,m.incarnation) IS NOT NULL
 AND NOT EXISTS (SELECT 1 FROM portal_code_downloads d WHERE (d.request_id,d.client_id)=(h.request_id,h.client_id) AND d.downloaded_at>=since.at))`, workspace).Scan(&owed)
	return owed, err
}

// projectCodeAuthority returns the repository when the customer may download it now.
func (s *Foundation) projectCodeAuthority(ctx context.Context, p Principal, id string, check workResponseCheck) (string, error) {
	return s.projectCodeStep(ctx, p, id, check, func(context.Context, pgx.Tx, string, string) error { return nil })
}

// recordCodeDownload checks the customer's access again after the export and records
// the download, before anything is sent.
func (s *Foundation) recordCodeDownload(ctx context.Context, p Principal, id, exported, revision string, check workResponseCheck) error {
	_, err := s.projectCodeStep(ctx, p, id, check, func(ctx context.Context, tx pgx.Tx, client, repository string) error {
		if repository != exported {
			return pgx.ErrNoRows
		}
		if _, err := tx.Exec(ctx, `INSERT INTO portal_code_downloads(request_id,client_id,client_issuer,client_subject,repository,revision)
 VALUES($1,$2,$3,$4,$5,$6)`, id, client, p.issuer, p.subject, repository, revision); err != nil {
			return errTriageStorage
		}
		return nil
	})
	return err
}

func (s *Foundation) projectCodeStep(ctx context.Context, p Principal, id string, check workResponseCheck, step func(context.Context, pgx.Tx, string, string) error) (string, error) {
	tx, client, actor, err := s.beginClientServiceRequest(ctx, p, id, s.projectCodeReady)
	if err != nil {
		return "", err
	}
	defer rollbackProposalWrite(ctx, tx)
	var repository string
	var downloads int
	if err := tx.QueryRow(ctx, `SELECT `+projectCodeRepository+`,
 (SELECT count(*) FROM portal_code_downloads WHERE request_id=$1 AND downloaded_at>clock_timestamp()-interval '24 hours')`,
		id, client, actor.Issuer, actor.Subject, actor.Incarnation).Scan(&repository, &downloads); err != nil {
		return "", errTriageStorage
	}
	if repository == "" {
		return "", pgx.ErrNoRows
	}
	if downloads >= codeDownloadLimit {
		return "", errCodeDownloadLimit
	}
	if err := step(ctx, tx, client, repository); err != nil {
		return "", err
	}
	return repository, s.finishWorkResponse(ctx, p, tx, s.projectCodeReady, time.Time{}, client, check)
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

	var repository string
	if err := b.projectCodeAccess(r, session, func(ctx context.Context, p Principal, check workResponseCheck) (err error) {
		repository, err = b.foundation.projectCodeAuthority(ctx, p, id, check)
		return err
	}); err != nil {
		b.projectCodeError(w, r, id, err)
		return
	}
	archive, revision, err := b.foundation.projectCode().Export(r.Context(), repository)
	if err != nil {
		b.projectCodeProblem(w, r, id, http.StatusServiceUnavailable, "project-code-unavailable")
		return
	}
	if err := b.projectCodeAccess(r, session, func(ctx context.Context, p Principal, check workResponseCheck) error {
		return b.foundation.recordCodeDownload(ctx, p, id, repository, revision, check)
	}); err != nil {
		b.projectCodeError(w, r, id, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+path.Base(repository)+`.zip"`)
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

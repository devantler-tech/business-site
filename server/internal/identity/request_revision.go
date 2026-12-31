package identity

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

// Evaluate the commercial state independently of display flags. An earlier
// acceptance is still binding history after withdrawal or a gate change.
const requestRevisionOpen = `NOT ` + suggestionFeature + ` AND NOT EXISTS (
 SELECT 1 FROM portal_request_closures WHERE (request_id,client_id)=(q.id,q.client_id)
) AND NOT EXISTS (
 SELECT 1 FROM portal_orders WHERE (request_id,client_id)=(q.id,q.client_id)
) AND NOT EXISTS (
 SELECT 1 FROM portal_proposal_acceptances WHERE (request_id,client_id)=(q.id,q.client_id)
) AND NOT EXISTS (
 SELECT 1 FROM (
  SELECT action,proposal_version FROM portal_proposal_visibility
  WHERE (request_id,client_id)=(q.id,q.client_id) ORDER BY event DESC LIMIT 1
 ) v WHERE action='share' AND NOT EXISTS (
  SELECT 1 FROM portal_proposal_declines
  WHERE (request_id,client_id,proposal_version)=(q.id,q.client_id,v.proposal_version)
 )
)`

func currentRequestRevision(ctx context.Context, tx pgx.Tx, id, client string) (int, error) {
	var revision int
	err := tx.QueryRow(ctx, `SELECT COALESCE(max(revision),0) FROM portal_request_revisions
 WHERE request_id=$1 AND client_id=$2`, id, client).Scan(&revision)
	if err != nil {
		return 0, errTriageStorage
	}
	return revision, nil
}

func (s *Foundation) persistRequestRevision(ctx context.Context, p Principal, d projectRequest, check workResponseCheck) error {
	tx, client, viewer, err := s.beginClientServiceRequest(ctx, p, d.ID, s.requestsReady)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	if err := requireWorkViewer(ctx, tx, viewer); err != nil {
		return err
	}
	var saved projectRequest
	var by string
	err = tx.QueryRow(ctx, `SELECT revision,coalesce(client_incarnation::text,''),product,title,brief,request_hosting,request_pace,request_addons
 FROM portal_request_revisions WHERE request_id=$1 AND client_id=$2 AND submission_key=$3`, d.ID, client, d.Key).
		Scan(&saved.Revision, &by, &saved.Product, &saved.Title, &saved.Brief,
			&saved.Preferences.Hosting, &saved.Preferences.Pace, &saved.Preferences.Addons)
	if err == nil {
		if saved.Revision-1 != d.Revision || by != viewer.Incarnation || saved.Product != d.Product ||
			saved.Title != d.Title || saved.Brief != d.Brief || !saved.Preferences.Equal(d.Preferences) {
			return errRequestConflict
		}
	} else {
		if !errors.Is(err, pgx.ErrNoRows) {
			return errTriageStorage
		}
		if err = s.checkFeatureWrite(ctx, tx, d.ID, client, false); err != nil {
			return err
		}
		if err = appendRequestRevision(ctx, tx, client, viewer.Incarnation, d); err != nil {
			return err
		}
	}
	return s.finishProposalResponse(ctx, p, tx, s.requestsReady, time.Time{}, client, check)
}

func appendRequestRevision(ctx context.Context, tx pgx.Tx, client, incarnation string, d projectRequest) error {
	var current int
	var open, feature bool
	if err := tx.QueryRow(ctx, `SELECT COALESCE(r.revision,0),q.project_order_id IS NOT NULL,`+requestRevisionOpen+
		` FROM portal_requests q`+requestLatestRevision+` WHERE q.id=$1 AND q.client_id=$2`, d.ID, client).
		Scan(&current, &feature, &open); err != nil {
		return errTriageStorage
	}
	if !open || current != d.Revision {
		return errRequestConflict
	}
	// A feature request stays with its original project and has no quote options.
	if feature && !d.Preferences.Equal(requestPreferences{}) {
		return errRequestConflict
	}
	if _, err := tx.Exec(ctx, `INSERT INTO portal_request_revisions
 (request_id,client_id,revision,submission_key,client_incarnation,product,title,brief,request_hosting,request_pace,request_addons)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,COALESCE($11,'{}'::text[]))`,
		d.ID, client, current+1, d.Key, incarnation, d.Product, d.Title, d.Brief,
		d.Preferences.Hosting, d.Preferences.Pace, d.Preferences.Addons); err != nil {
		return errTriageStorage
	}
	return nil
}

func (b *browser) editRequest(w http.ResponseWriter, r *http.Request) {
	b.renderRequestEditor(w, r, http.StatusOK, nil, requestInputErrors{})
}

func (b *browser) renderRequestEditor(w http.ResponseWriter, r *http.Request, status int, draft *projectRequest, inputErrors requestInputErrors) {
	ctx, cancel, snapshot, current := b.captureWorkResponse(r)
	defer cancel()
	if !current {
		b.triageError(w, r, ErrDenied)
		return
	}
	r = r.WithContext(ctx)
	id := r.PathValue("id")
	client, err := b.foundation.requestClient(ctx, snapshot.original.principal)
	if err != nil {
		b.triageError(w, r, err)
		return
	}
	rows, err := b.foundation.readRequests(ctx, snapshot.original.principal, id)
	if missingProjectRequest(id, rows, err) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		b.triageError(w, r, err)
		return
	}
	saved := rows[0]
	kind, problem := "edit", ""
	switch {
	case !saved.Editable && status == http.StatusOK && draft == nil:
		// Opened, not saved: nothing the customer wrote was lost.
		kind, status = "edit-closed", http.StatusConflict
	case !saved.Editable || status == http.StatusConflict || draft != nil && saved.Revision != draft.Revision:
		kind, status = "edit-conflict", http.StatusConflict
	case draft != nil:
		problem = "invalid"
		saved.Product, saved.Title, saved.Brief, saved.Preferences = draft.Product, draft.Title, draft.Brief, draft.Preferences
	}
	saved.Key = secret()
	page := b.requestPage(r, kind, saved, nil, problem)
	page.InputErrors = inputErrors
	page.Title, page.Intro = "Edit request", "Update the brief and save your changes."
	if page.Lang == "da" {
		page.Title, page.Intro = "Rediger forespørgsel", "Ret din forespørgsel, og gem ændringerne."
	}
	if kind == "edit-closed" {
		page.Intro = ""
	}
	other := "da"
	if page.Lang == "da" {
		other = "en"
	}
	page.LanguageURL = b.visible("/portal/requests/" + saved.ID + "/edit?lang=" + other)
	page.ClientTasks = b.clientTasks(ctx, "requests")
	page.ClientTasks.Current = "location"
	var body bytes.Buffer
	if b.templates().ExecuteTemplate(&body, "requests.html", page) != nil || !b.foundation.requestsReady(ctx) {
		b.triageError(w, r, ErrDenied)
		return
	}
	b.writeRequestDocument(w, r, status, &body, snapshot, client)
}

func (b *browser) submitRequestRevision(w http.ResponseWriter, r *http.Request) {
	ctx, cancel, p, check, ok := b.beginDecision(w, r, b.foundation.requestsReady)
	defer cancel()
	if !ok {
		return
	}
	r = r.WithContext(ctx)
	d, inputErrors := parseProjectRequestFields(r, true)
	d.ID = r.PathValue("id")
	if inputErrors != (requestInputErrors{}) {
		b.renderRequestEditor(w, r, http.StatusBadRequest, &d, inputErrors)
		return
	}
	err := b.foundation.persistRequestRevision(ctx, p, d, check)
	if errors.Is(err, errRequestConflict) {
		b.renderRequestEditor(w, r, http.StatusConflict, nil, requestInputErrors{})
		return
	}
	if err != nil {
		b.triageError(w, r, err)
		return
	}
	http.Redirect(w, r, b.visible("/portal/requests/"+d.ID+"?lang="+language(r)), http.StatusSeeOther)
}

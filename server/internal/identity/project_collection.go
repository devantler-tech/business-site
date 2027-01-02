package identity

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/devantler-tech/business-site/server/internal/projectcode"
	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

type workExporter interface {
	ExportWithWork(ctx context.Context, repository string, paid []string, pulls []int) ([]byte, string, []string, bool, error)
}

func (s *Foundation) collectionEnabled(ctx context.Context) bool {
	on, err := s.flags.BooleanValue(ctx, "portal-project-handover", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && on && ctx.Err() == nil
}

// codeSelection is derived entirely from the portal, never from form fields.
// A change during the read requires a fresh download.
type codeSelection struct {
	repository string
	extended   bool
	paid       []string
	pulls      []int
	// recorded holds the revisions from when the work stopped, or nil. It isn't part of the
	// comparison below: a download that began before they were recorded is still complete.
	recorded *projectcode.Selection
}

func (c codeSelection) matches(other codeSelection) bool {
	return c.repository == other.repository && c.extended == other.extended &&
		slices.Equal(c.paid, other.paid) && slices.Equal(c.pulls, other.pulls)
}

// movedHosting follows the hosting of the project q. Hosting that moved to a new order for the
// same project ends with that order, so an earlier download of the collection a wasn't the last.
// Only one with the receipt for the whole collection counts, as in portal_project_collection.
const movedHosting = ` LEFT JOIN hosting x ON (x.request_id,x.client_id)=(q.request,q.client)
 CROSS JOIN LATERAL (SELECT greatest(a.collect_from,x.ends_at) AS at) since
 CROSS JOIN LATERAL (SELECT CASE WHEN a.state='collected' AND NOT EXISTS (SELECT 1 FROM portal_code_downloads d
  WHERE (d.request_id,d.client_id,d.repository)=(q.request,q.client,x.repository) AND d.downloaded_at>=since.at
   AND d.work_revisions IS NOT NULL) THEN 'ready' ELSE a.state END AS state) handover`

const collectionQuery = `WITH ` + projectHosting + ` SELECT coalesce(a.repository,''),handover.state,since.at+interval '30 days',a.paid,a.pulls,
 coalesce(x.monthly_minor>0 AND (x.ends_at IS NULL OR x.ends_at>statement_timestamp()),false)
 FROM (SELECT $1::text AS request,$2::text AS client) q
 CROSS JOIN LATERAL public.portal_project_collection(q.request,q.client,$3,$4,$5::uuid,$6) a` + movedHosting

func readCollection(ctx context.Context, db projectProgressReader, p Principal, client, id string, reviewing bool) (codeSelection, *projectCodeHandoff, error) {
	selection := codeSelection{extended: true}
	var info projectCodeHandoff
	err := db.QueryRow(ctx, collectionQuery, id, client, p.issuer, p.subject, p.membershipIncarnation, reviewing).
		Scan(&selection.repository, &info.State, &info.Until, &selection.paid, &selection.pulls, &info.Hosting)
	if errors.Is(err, pgx.ErrNoRows) {
		return selection, nil, nil
	}
	if err != nil {
		return codeSelection{}, nil, errTriageStorage
	}
	info.IncludeWork = len(selection.paid) > 0
	return selection, &info, nil
}

// A download before the end of hosting does not shorten the collection period.
// Closing leaves that right in place even during a pause. In that case
// check only archived work and still honor a receipt from the original download.
func collectionOwed(ctx context.Context, db queryRower, workspace string, extended bool) (bool, error) {
	var owed bool
	err := db.QueryRow(ctx, `WITH `+projectHosting+` SELECT EXISTS(
 SELECT 1 FROM (SELECT request_id AS request,client_id AS client FROM portal_orders o WHERE client_id=$1
   AND ($2 OR EXISTS (SELECT 1 FROM portal_workspace_archives WHERE workspace_id=$1)
           OR EXISTS (SELECT 1 FROM portal_project_archives WHERE request_id=o.request_id))) q
 CROSS JOIN LATERAL (SELECT issuer,subject,incarnation FROM portal_memberships
   WHERE client_id=$1 AND role='client' AND NOT revoked LIMIT 1) m
 CROSS JOIN LATERAL public.portal_project_collection(q.request,q.client,m.issuer,m.subject,m.incarnation,false) a`+movedHosting+`
 WHERE since.at>now()-interval '30 days' AND handover.state NOT IN ('collected','pending')
 AND ($2 OR handover.state<>'ready' OR NOT EXISTS (SELECT 1 FROM portal_code_downloads d
   WHERE (d.request_id,d.client_id,d.repository)=(q.request,q.client,a.repository)
    AND d.downloaded_at>=since.at AND d.work_revisions IS NULL)))`, workspace, extended).Scan(&owed)
	return owed, err
}

type codeReceipt struct {
	codeSelection
	revision string
	work     []string
	omitted  *bool
}

func (c codeSelection) pack(ctx context.Context, exporter ProjectCode) ([]byte, codeReceipt, error) {
	receipt := codeReceipt{codeSelection: c}
	var data []byte
	var err error
	if c.extended {
		ctx, cancel := context.WithTimeout(ctx, codeDownloadTime)
		defer cancel()
		var omitted bool
		if stopped, ok := exporter.(snapshotExporter); ok && c.recorded != nil {
			receipt.revision = c.recorded.Revision
			data, receipt.work, omitted, err = stopped.ExportSelection(ctx, c.repository, *c.recorded)
		} else if work, ok := exporter.(workExporter); ok {
			data, receipt.revision, receipt.work, omitted, err = work.ExportWithWork(ctx, c.repository, c.paid, c.pulls)
		} else {
			return nil, receipt, ErrDenied
		}
		receipt.omitted = &omitted
		if receipt.work == nil {
			receipt.work = []string{}
		}
		if err == nil {
			err = ctx.Err()
		}
	} else {
		data, receipt.revision, err = exporter.Export(ctx, c.repository)
	}
	return data, receipt, err
}

// projectCodeStep holds the ordinary request and membership locks for one
// authorization checkpoint. No database lock is held during the GitHub read.
func (s *Foundation) projectCodeStep(ctx context.Context, p Principal, id string, receipt *codeReceipt, check workResponseCheck) (codeSelection, error) {
	tx, client, actor, err := s.beginClientServiceRequest(ctx, p, id, s.projectCodeReady)
	if err != nil {
		return codeSelection{}, err
	}
	defer rollbackProposalWrite(ctx, tx)
	var selection codeSelection
	if s.collectionEnabled(ctx) {
		var info *projectCodeHandoff
		selection, info, err = readCollection(ctx, tx, p, client, id, false)
		if err == nil && info != nil && s.codeSnapshotsReady(ctx) {
			selection.recorded, err = readCodeSnapshot(ctx, tx, client, id, selection, info.Until)
		}
	} else {
		err = tx.QueryRow(ctx, `SELECT `+projectCodeRepository, id, client, actor.Issuer, actor.Subject, actor.Incarnation).Scan(&selection.repository)
	}
	if err != nil {
		return codeSelection{}, errTriageStorage
	}
	if selection.repository == "" || receipt != nil && !selection.matches(receipt.codeSelection) {
		return codeSelection{}, pgx.ErrNoRows
	}
	var downloads int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM portal_code_downloads WHERE request_id=$1 AND downloaded_at>clock_timestamp()-interval '24 hours'`, id).Scan(&downloads); err != nil {
		return codeSelection{}, errTriageStorage
	}
	if downloads >= codeDownloadLimit {
		return codeSelection{}, errCodeDownloadLimit
	}
	if receipt != nil {
		if _, err := tx.Exec(ctx, `INSERT INTO portal_code_downloads
 (request_id,client_id,client_issuer,client_subject,repository,revision,work_revisions,work_omitted)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, id, client, p.issuer, p.subject, selection.repository, receipt.revision, receipt.work, receipt.omitted); err != nil {
			return codeSelection{}, errTriageStorage
		}
	}
	ready := func(ctx context.Context) bool {
		return s.projectCodeReady(ctx) && s.collectionEnabled(ctx) == selection.extended
	}
	return selection, s.finishWorkResponse(ctx, p, tx, ready, time.Time{}, client, check)
}

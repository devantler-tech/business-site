package identity

import (
	"context"
	"errors"
	"slices"
	"time"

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
}

func (c codeSelection) matches(other codeSelection) bool {
	return c.repository == other.repository && c.extended == other.extended &&
		slices.Equal(c.paid, other.paid) && slices.Equal(c.pulls, other.pulls)
}

const collectionQuery = `SELECT coalesce(repository,''),state,collect_from+interval '30 days',paid,pulls
 FROM public.portal_project_collection($1,$2,$3,$4,$5::uuid,$6)`

func readCollection(ctx context.Context, db projectProgressReader, p Principal, client, id string, reviewing bool) (codeSelection, *projectCodeHandoff, error) {
	selection := codeSelection{extended: true}
	var info projectCodeHandoff
	err := db.QueryRow(ctx, collectionQuery, id, client, p.issuer, p.subject, p.membershipIncarnation, reviewing).
		Scan(&selection.repository, &info.State, &info.Until, &selection.paid, &selection.pulls)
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
// Missing or incomplete handovers stay on the operator's list for that period.
// Hosting that moved to a new order for the same project ends with that order.
func collectionOwed(ctx context.Context, tx pgx.Tx, workspace string) (bool, error) {
	var owed bool
	err := tx.QueryRow(ctx, `WITH `+projectHosting+` SELECT EXISTS(
 SELECT 1 FROM portal_orders o JOIN hosting x ON x.order_id=o.id
 CROSS JOIN LATERAL (SELECT issuer,subject,incarnation FROM portal_memberships
   WHERE client_id=$1 AND role='client' AND NOT revoked LIMIT 1) m
 CROSS JOIN LATERAL public.portal_project_collection(o.request_id,$1,m.issuer,m.subject,m.incarnation,false) a
 CROSS JOIN LATERAL (SELECT greatest(a.collect_from,x.ends_at) AS at) since
 WHERE o.client_id=$1 AND since.at>now()-interval '30 days' AND a.state<>'pending' AND (a.state<>'collected' OR NOT EXISTS (
  SELECT 1 FROM portal_code_downloads d WHERE (d.request_id,d.client_id)=(o.request_id,o.client_id) AND d.downloaded_at>=since.at)))`, workspace).Scan(&owed)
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
		work, ok := exporter.(workExporter)
		if !ok {
			return nil, receipt, ErrDenied
		}
		ctx, cancel := context.WithTimeout(ctx, codeDownloadTime)
		defer cancel()
		var omitted bool
		data, receipt.revision, receipt.work, omitted, err = work.ExportWithWork(ctx, c.repository, c.paid, c.pulls)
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
		selection, _, err = readCollection(ctx, tx, p, client, id, false)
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

package identity

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// applicationReading is what the portal found when it last read the application files.
type applicationReading struct {
	mistakes []applicationMistake
	listed   []string // the submission key of each application's request
}

func newApplicationReading(applications []internalApplication, mistakes []applicationMistake) *applicationReading {
	reading := &applicationReading{mistakes: mistakes, listed: make([]string, 0, len(applications))}
	for _, application := range applications {
		reading.listed = append(reading.listed, application.submissionKey("request"))
	}
	return reading
}

// applicationAttention is what the operator has to correct about our own applications.
type applicationAttention struct {
	Mistakes []applicationMistake
	Unlisted []unlistedApplication
}

// unlistedApplication is registered, but no file names it any more. Its order goes on
// until a person ends it.
type unlistedApplication struct {
	Request, Title string
}

// $1 and $2 are the operator, $3 their membership, $4 the company workspace, $5 how the
// brief of a registered application begins and $6 the applications that a file lists.
const unlistedApplicationRows = `SELECT q.id,` + requestDisplayTitle + `
 FROM portal_requests q` + requestLatestRevision + requestApplicationDetails + ` LEFT JOIN portal_orders o ON (o.request_id,o.client_id)=(q.id,q.client_id)
 WHERE q.client_id=$4 AND starts_with(q.brief,$5) AND q.submission_key<>ALL($6)
 AND NOT ` + projectArchived + `
 AND NOT EXISTS (SELECT 1 FROM portal_request_closures c WHERE (c.request_id,c.client_id)=(q.id,q.client_id))
 AND NOT EXISTS (SELECT 1 FROM portal_order_withdrawals w WHERE w.order_id=o.id)
 AND NOT EXISTS (SELECT 1 FROM portal_order_ends e WHERE e.order_id=o.id)
 AND EXISTS (SELECT 1 FROM portal_memberships m WHERE m.issuer=$1 AND m.subject=$2 AND m.role='operator' AND NOT m.revoked AND ($3='' OR m.incarnation::text=$3))
 ORDER BY q.submitted_at,q.id COLLATE "C"`

// readApplicationAttention shows the last reading. Without one there is nothing to say, and
// a reading with a mistake can't tell which applications are missing from the files.
func (s *Foundation) readApplicationAttention(ctx context.Context, p Principal) (applicationAttention, error) {
	reading := s.applicationReading.Load()
	if reading == nil || !s.internalRegistrationReady(ctx) {
		return applicationAttention{}, nil
	}
	if err := s.triageOperator(ctx, p); err != nil {
		return applicationAttention{}, err
	}
	if len(reading.mistakes) > 0 {
		return applicationAttention{Mistakes: reading.mistakes}, nil
	}
	rows, err := s.pool.Query(ctx, unlistedApplicationRows, p.issuer, p.subject, p.membershipIncarnation,
		operatorWorkspace, internalApplicationBrief, reading.listed)
	if err != nil {
		return applicationAttention{}, errTriageStorage
	}
	unlisted, err := pgx.CollectRows(rows, pgx.RowToStructByPos[unlistedApplication])
	if err != nil {
		return applicationAttention{}, errTriageStorage
	}
	return applicationAttention{Unlisted: unlisted}, s.triageOperator(ctx, p)
}

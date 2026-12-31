package identity

// cspell:words kode koden projekt klar hente portalen mindst arbejdet hostingen stoppet

import (
	"context"
	"strconv"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5"
)

// codeMailBatch bounds one run, so other queued email is not kept waiting.
const codeMailBatch = 20

// codeMail tells a customer that the code of a stopped project is ready to collect.
type codeMail struct {
	Request, Client, Lang string
	Event                 int64
	Until                 time.Time
}

// queueCodeMail waits until the code is recorded, so the customer is never sent to a download
// that doesn't work. The email about a complete delivery already says that the project is
// there. A stop from more than a week ago is old news.
const queueCodeMail = owedCode + ` INSERT INTO portal_code_mails(request_id,event,collect_until)
 SELECT DISTINCT ON (o.request) o.request,extract(epoch FROM o.until)::bigint,o.until FROM owed o
 WHERE o.state='ready' AND o.since>clock_timestamp()-interval '7 days' AND ` + recordedCode + `
 AND NOT EXISTS (SELECT 1 FROM portal_project_handoffs h WHERE h.request_id=o.request AND h.outcome='complete' AND h.verified_at=o.since)
 ORDER BY o.request,o.until DESC
 ON CONFLICT DO NOTHING`

// codeMailQueue leaves out an email that would no longer help: the customer has the code,
// can no longer reach it, or three days have passed.
func (s *Foundation) codeMailQueue() requestMailQueue {
	return requestMailQueue{table: "portal_code_mails", ready: s.codeSnapshotsReady, outdated: `(q.queued_at<clock_timestamp()-interval '3 days'
 OR q.collect_until<=clock_timestamp()
 OR EXISTS (SELECT 1 FROM portal_workspace_settings w WHERE w.workspace_id=r.client_id AND w.closed_at IS NOT NULL)
 OR NOT EXISTS (SELECT 1 FROM portal_memberships m WHERE m.client_id=r.client_id AND m.role='client' AND NOT m.revoked)
 OR EXISTS (SELECT 1 FROM portal_code_downloads d WHERE d.request_id=q.request_id AND d.work_revisions IS NOT NULL
  AND d.downloaded_at>=q.collect_until-interval '30 days'))`}
}

// sendCodeMail emails each customer whose code is ready, once for each stop. A customer
// without a known language gets Danish.
func (s *Foundation) sendCodeMail(ctx context.Context, conn *pgx.Conn, m Mailer) error {
	if !s.codeSnapshotsReady(ctx) {
		return nil
	}
	if _, err := conn.Exec(ctx, queueCodeMail); err != nil {
		return errTriageStorage
	}
	return sendRequestMails[codeMail](ctx, s, conn, m, s.codeMailQueue(), codeMailBatch, `SELECT q.request_id,r.client_id,coalesce(r.language,'da'),q.event,q.collect_until
 FROM portal_code_mails q JOIN portal_requests r ON r.id=q.request_id`)
}

func (item codeMail) mail() requestMail {
	return requestMail{Request: item.Request, Client: item.Client, Event: item.Event}
}

func (item codeMail) message(portal, to string) mail.Message {
	subject, text := "Your code is ready to collect", "The work on your project or its hosting has ended, and the code is ready for you. You can download it in the portal until at least "
	if item.Lang == "da" {
		subject, text = "Din kode er klar til at hente", "Arbejdet på dit projekt eller hostingen er stoppet, og koden er klar til dig. Du kan hente den i portalen mindst indtil "
	}
	return mail.Message{ID: "code-" + item.Request + "-" + strconv.FormatInt(item.Event, 10), To: to, Subject: subject,
		Body: text + danishTime(item.Until, item.Lang) + ".\n\n" + portal + "/requests/" + item.Request + "?lang=" + item.Lang + "#project-code\n\n" + mailContact(item.Lang) + "\n"}
}

// codeAttention is a stopped project whose customer can't collect the code yet, because the
// project has no usable repository or the code could not be recorded.
type codeAttention struct {
	Request, Title, Kind string
}

// codeAttentionRows gives the portal an hour to record the code before it asks for help.
// $1 and $2 are the operator and $3 their membership.
const codeAttentionRows = owedCode + ` SELECT l.request_id,` + requestCurrentTitle + `,l.kind FROM (
  SELECT DISTINCT o.request AS request_id,o.until,CASE WHEN o.state IN ('ready','omitted') THEN 'export' ELSE 'repository' END AS kind
  FROM owed o WHERE o.state IN ('missing-repository','unavailable')
   OR o.state IN ('ready','omitted') AND o.since<statement_timestamp()-interval '1 hour' AND NOT ` + recordedCode + `
 ) l JOIN portal_requests q ON q.id=l.request_id` + requestLatestRevision + `
 WHERE NOT ` + projectArchived + `
 AND EXISTS (SELECT 1 FROM portal_memberships m WHERE m.issuer=$1 AND m.subject=$2 AND m.role='operator' AND NOT m.revoked AND ($3='' OR m.incarnation::text=$3))
 ORDER BY l.until,l.request_id COLLATE "C",l.kind`

// readCodeAttention lists the stopped projects that need the operator, the most urgent first.
func (s *Foundation) readCodeAttention(ctx context.Context, p Principal) ([]codeAttention, error) {
	if !s.codeSnapshotsReady(ctx) {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, codeAttentionRows, p.issuer, p.subject, p.membershipIncarnation)
	if err != nil {
		return nil, errTriageStorage
	}
	result, err := pgx.CollectRows(rows, pgx.RowToStructByPos[codeAttention])
	if err != nil {
		return nil, errTriageStorage
	}
	return result, s.triageOperator(ctx, p)
}

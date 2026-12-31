package identity

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5"
)

// A morning edition covers events queued before 08:00 in Copenhagen.
// Events after that wait for tomorrow, including on 23- and 25-hour days.
func morningCutoff(now time.Time) time.Time {
	local := now.In(copenhagen)
	return time.Date(local.Year(), local.Month(), local.Day(), 8, 0, 0, 0, copenhagen)
}

const reserveMorning = `INSERT INTO portal_agent_mails AS receipt(digest_day,batch_day,state)
 VALUES ($1,$1,'unconfirmed') ON CONFLICT (digest_day) DO UPDATE SET state='unconfirmed',retry_at=clock_timestamp()
 WHERE receipt.state='queued' AND receipt.retry_at<=statement_timestamp()`

// Reuse the per-event freshness checks and sign-in deletion rules. Count
// only reserved rows. A concurrent new event waits in its own queue.
var reserveDailyEvents = `WITH notices AS (
 UPDATE portal_operator_mails SET batch_day=$1,state='unconfirmed',retry_at=clock_timestamp()
 WHERE state='queued' AND retry_at<=statement_timestamp() AND (retry_at<$6 OR failed_attempts>0)
 AND kind NOT IN ('feedback','hosting','website-down')
 AND NOT (kind IN ('request-waiting','offer-waiting','delivery-near','delivery-late')
  AND EXISTS (SELECT 1 FROM portal_requests q WHERE q.id=portal_operator_mails.request_id AND ` + projectArchived + `))
 AND (kind<>'sign-in-due' OR (subject,due_on) IN (SELECT * FROM unnest($7::text[],$8::date[])))
 ` + currentOperatorEvents + `
 RETURNING CASE WHEN kind='new-customer' AND request_id IS NOT NULL THEN 'request' ELSE kind END AS kind),
 work AS (
 UPDATE portal_agent_mails m SET batch_day=$1,state='unconfirmed',retry_at=clock_timestamp()
 FROM public.portal_agent_notices() a JOIN portal_requests q ON q.id=a.request_id
 LEFT JOIN portal_orders o ON (o.id,o.client_id)=(q.project_order_id,q.client_id)
 WHERE m.work_event=a.event_id AND m.state='queued' AND m.retry_at<=statement_timestamp()
 AND (m.retry_at<$6 OR m.failed_attempts>0) AND a.question IS NULL
 AND a.topic=ANY($9) AND a.scope=ANY($10)
 RETURNING coalesce(o.request_id,q.id) AS project)
 SELECT kind,count(*) FROM notices GROUP BY kind
 UNION ALL SELECT 'work',count(DISTINCT project) FROM work HAVING count(*)>0`

type dailyCounts map[string]int

// Keep the receipt and its exact rows together. An empty edition rolls back.
// No SQL transaction is held over the mail provider's network call.
func (s *Foundation) sendDailyMail(ctx context.Context, conn *pgx.Conn, m Mailer, portal, to string, now time.Time) error {
	cutoff := morningCutoff(now)
	if now.Before(cutoff) || !s.agentActivityReady(ctx) {
		return nil
	}
	day := cutoff.Format(time.DateOnly)
	tx, err := conn.Begin(ctx)
	if err != nil {
		return errTriageStorage
	}
	defer rollbackProposalWrite(ctx, tx)
	tag, err := tx.Exec(ctx, reserveMorning, day)
	if err != nil {
		return errTriageStorage
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	due, err := s.dueSignIns(ctx, conn)
	if err != nil {
		return err
	}
	topics, scopes := s.noticeGates(ctx)
	rows, err := tx.Query(ctx, reserveDailyEvents, day, s.newsReady(ctx), s.projectProgressReady(ctx), s.websiteReady(ctx),
		s.websiteMaterialsReady(ctx), cutoff, due.Subjects, due.Days, topics, scopes)
	if err != nil {
		return errTriageStorage
	}
	counts := dailyCounts{}
	var kind string
	var count int
	if _, err = pgx.ForEachRow(rows, []any{&kind, &count}, func() error {
		key, _, _ := strings.Cut(kind, ":")
		counts[key] += count
		return nil
	}); err != nil {
		return errTriageStorage
	}
	if len(counts) == 0 || !s.agentActivityReady(ctx) {
		return nil
	}
	if counts["work"] > 0 {
		allowed, enabled := s.noticeGates(ctx)
		if !slices.Equal(allowed, topics) || !slices.Equal(enabled, scopes) {
			return nil
		}
	}
	for key := range counts {
		if !s.operatorEventReady(ctx, key) {
			return nil
		}
	}
	if tx.Commit(ctx) != nil {
		return errTriageStorage
	}
	return sendReservedOperatorMessage(ctx, m, counts.message(portal, to, day), func(set string) error {
		return recordMailOutcome(ctx, conn, `WITH marked AS (UPDATE portal_operator_mails SET `+set+` WHERE batch_day=$1 AND state='unconfirmed')
 UPDATE portal_agent_mails SET `+set+` WHERE batch_day=$1 AND state='unconfirmed'`, day)
	})
}

// Keep the summary short even after a busy day. No subject, customer,
// request, note, website address or price appears in the message.
func (counts dailyCounts) message(portal, to, day string) mail.Message {
	var lines []string
	for _, group := range [][2]string{
		{"work", "Projekter med nyt fra agenter / Agent activity by project"},
		{"new-customer", "Nye kunder / New customers"},
		{"request accepted declined", "Forespørgsler og tilbud / Requests and offers"},
		{"order", "Bestillinger / Orders"},
		{"cancelled withdrawal hosting-ended addon-ended pace-ended pace-withdrawn", "Opsigelser og fortrydelser / Cancellations and withdrawals"},
		{"answer website-materials", "Svar og materiale / Replies and materials"},
		{"offer-waiting request-waiting delivery-near delivery-late news-late", "Frister / Deadlines"},
		{"website-up", "Hjemmesider svarer igen / Websites back online"},
		{"problem", "Meldte problemer / Reported problems"},
		{"sign-in-due", "Lukkede adgange skal slettes / Sign-ins due for deletion"},
	} {
		total := 0
		for _, kind := range strings.Fields(group[0]) {
			total += counts[kind]
		}
		if total > 0 {
			lines = append(lines, strconv.Itoa(total)+" · "+group[1])
		}
	}
	return mail.Message{ID: "operator-summary-" + day, To: to, Subject: "Dit overblik / Daily summary", Body: strings.Join(lines, "\n") + maintainerLinks(portal+"/operator", "")}
}

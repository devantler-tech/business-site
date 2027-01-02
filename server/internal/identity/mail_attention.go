package identity

import (
	"context"

	"github.com/jackc/pgx/v5"
)

const invoiceFileAttentionKind = "invoice-file"

// mailAttention is a customer email that keeps failing or an invoice email sent without its PDF.
type mailAttention struct {
	Request, Title, Kind string
}

type mailAttentionList []mailAttention

func (mails mailAttentionList) Undelivered() []mailAttention {
	return mails.filterByMissingPDF(false)
}

func (mails mailAttentionList) SentWithoutPDF() []mailAttention {
	return mails.filterByMissingPDF(true)
}

func (mails mailAttentionList) filterByMissingPDF(missingPDF bool) []mailAttention {
	var matches []mailAttention
	for _, mail := range mails {
		if (mail.Kind == invoiceFileAttentionKind) == missingPDF {
			matches = append(matches, mail)
		}
	}
	return matches
}

// mailAttentionRows leaves out the first two attempts, so a short outage shows nothing.
// An invoice email that went out without its file is listed for a week.
// $1 and $2 are the operator and $3 their membership.
const mailAttentionRows = `WITH failing AS (
 SELECT o.order_id,o.kind FROM portal_mail_outbox o JOIN portal_order_mail_retries r ON r.outbox_id=o.id
 WHERE r.failed_attempts>=3 AND NOT EXISTS (SELECT 1 FROM portal_mail_deliveries d WHERE d.outbox_id=o.id)
 UNION SELECT p.order_id,'pace-confirmation' FROM portal_pace_agreements p JOIN portal_order_mail_retries r ON r.pace_change_id=p.id
 WHERE r.failed_attempts>=3 AND NOT EXISTS (SELECT 1 FROM portal_pace_mail_deliveries d WHERE d.change_id=p.id AND d.kind='confirmation')
 UNION SELECT p.order_id,'pace-withdrawal' FROM portal_pace_withdrawals w JOIN portal_pace_agreements p ON p.id=w.change_id
 JOIN portal_order_mail_retries r ON r.pace_withdrawal_id=w.id
 WHERE r.failed_attempts>=3 AND NOT EXISTS (SELECT 1 FROM portal_pace_mail_deliveries d WHERE d.change_id=w.change_id AND d.kind='withdrawal')
 UNION SELECT order_id,'invoice' FROM portal_invoice_mails WHERE state='queued' AND failed_attempts>=3
 UNION SELECT order_id,'invoice-file' FROM portal_invoice_mails WHERE state='sent' AND last_failure LIKE 'invoice retrieval: file %' AND updated_at>statement_timestamp()-interval '7 days'
), listed AS (
 SELECT o.request_id,o.placed_at AS since,f.kind FROM failing f JOIN portal_orders o ON o.id=f.order_id
 UNION ALL SELECT request_id,queued_at,'offer' FROM portal_offer_mails WHERE state='queued' AND failed_attempts>=3
 UNION ALL SELECT request_id,queued_at,'progress' FROM portal_progress_mails WHERE state='queued' AND failed_attempts>=3
 UNION ALL SELECT request_id,queued_at,'code' FROM portal_code_mails WHERE state='queued' AND failed_attempts>=3
)
SELECT l.request_id,` + requestCurrentTitle + `,l.kind
 FROM listed l JOIN portal_requests q ON q.id=l.request_id` + requestLatestRevision + `
 WHERE EXISTS (SELECT 1 FROM portal_memberships m WHERE m.issuer=$1 AND m.subject=$2 AND m.role='operator' AND NOT m.revoked AND ($3='' OR m.incarnation::text=$3))
 ORDER BY l.since,l.request_id COLLATE "C",l.kind`

// readMailAttention lists customer email issues for the operator inbox and Overview.
func (s *Foundation) readMailAttention(ctx context.Context, p Principal) (mailAttentionList, error) {
	if err := s.triageOperator(ctx, p); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, mailAttentionRows, p.issuer, p.subject, p.membershipIncarnation)
	if err != nil {
		return nil, errTriageStorage
	}
	result, err := pgx.CollectRows(rows, pgx.RowToStructByPos[mailAttention])
	if err != nil {
		return nil, errTriageStorage
	}
	return result, s.triageOperator(ctx, p)
}

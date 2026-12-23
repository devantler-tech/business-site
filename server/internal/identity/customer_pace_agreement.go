package identity

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
)

// readCustomerPaceAgreement returns the original confirmation for the customer
// who accepted that change. Pass an empty change to find the newest confirmation
// without reading its contents.
func (s *Foundation) readCustomerPaceAgreement(ctx context.Context, p Principal, client, request, change string) (id, body string, err error) {
	if !opaqueRequestID.MatchString(request) || (change != "" && !opaqueRequestID.MatchString(change)) {
		return "", "", nil
	}
	err = s.pool.QueryRow(ctx, `SELECT p.id,CASE WHEN $5='' THEN '' ELSE p.mail_body END
 FROM portal_pace_agreements p JOIN portal_orders o ON o.id=p.order_id
 WHERE o.request_id=$1 AND o.client_id=$2 AND p.issuer=$3 AND p.subject=$4
   AND ($5='' OR p.id=$5) AND NOT o.company_test_checkout
 ORDER BY p.accepted_at DESC,p.id COLLATE "C" DESC LIMIT 1`,
		request, client, p.issuer, p.subject, change).Scan(&id, &body)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", errTriageStorage
	}
	return id, body, nil
}

func (b *browser) downloadPaceAgreement(w http.ResponseWriter, r *http.Request) {
	b.downloadCustomerAgreement(w, r, "devantler-tech-pace-confirmation.txt", func(ctx context.Context, p Principal, client string) (string, error) {
		_, body, err := b.foundation.readCustomerPaceAgreement(ctx, p, client, r.PathValue("id"), r.PathValue("change"))
		return body, err
	})
}

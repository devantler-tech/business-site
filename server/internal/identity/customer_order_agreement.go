package identity

import (
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/jackc/pgx/v5"
)

// readCustomerOrderAgreement reads the exact confirmation from one database
// snapshot. Only the original buyer in their current workspace can retrieve it.
func (s *Foundation) readCustomerOrderAgreement(ctx context.Context, p Principal, client, request string) (string, error) {
	if !opaqueRequestID.MatchString(request) {
		return "", nil
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead})
	if err != nil {
		return "", errTriageStorage
	}
	defer rollbackProposalWrite(ctx, tx)
	var order, acceptance string
	err = tx.QueryRow(ctx, `SELECT o.id, o.acceptance_id
 FROM portal_orders o JOIN portal_proposal_acceptances a
 ON (a.id,a.request_id,a.client_id)=(o.acceptance_id,o.request_id,o.client_id)
 WHERE o.request_id=$1 AND o.client_id=$2 AND a.client_issuer=$3 AND a.client_subject=$4`,
		request, client, p.issuer, p.subject).Scan(&order, &acceptance)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", errTriageStorage
	}
	evidence, err := readOriginalConfirmation(ctx, tx, request, client, acceptance, order)
	if err != nil || evidence.State == confirmationMissing {
		return "", err
	}
	var body string
	if err := tx.QueryRow(ctx, `SELECT body FROM portal_mail_outbox
 WHERE id=$1 AND body_sha256=$2 AND char_length(body) BETWEEN 1 AND 20000`,
		evidence.OutboxID, evidence.BodySHA256).Scan(&body); err != nil {
		return "", errTriageStorage
	}
	return body, nil
}

func (b *browser) downloadOrderAgreement(w http.ResponseWriter, r *http.Request) {
	ctx, cancel, snapshot, current := b.captureWorkResponse(r)
	defer cancel()
	if !current {
		b.triageError(w, r, ErrDenied)
		return
	}
	p := b.principal(ctx)
	client, err := b.foundation.requestClient(ctx, p)
	if err != nil {
		b.triageError(w, r, err)
		return
	}
	body, err := b.foundation.readCustomerOrderAgreement(ctx, p, client, r.PathValue("id"))
	if err != nil {
		b.triageError(w, r, err)
		return
	}
	if !b.foundation.requestsReady(ctx) || !b.durableSnapshotAllowed(ctx, snapshot, client, "client", b.foundation.pool) {
		b.triageError(w, r, ErrDenied)
		return
	}
	if body == "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="devantler-tech-order-confirmation.txt"`)
	_, _ = io.WriteString(w, body)
}

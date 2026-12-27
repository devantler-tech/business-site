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
	err = tx.QueryRow(ctx, `SELECT id, acceptance_id FROM portal_orders
 WHERE request_id=$1 AND client_id=$2 AND client_issuer=$3 AND client_subject=$4`,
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
 WHERE id=$1 AND body_sha256=$2 AND char_length(body) BETWEEN 1 AND $3`,
		evidence.OutboxID, evidence.BodySHA256, orderConfirmationMaxRunes).Scan(&body); err != nil {
		return "", errTriageStorage
	}
	return body, nil
}

// agreementHeldByAnother reports a confirmation that another member of the
// workspace ordered and can download. It reveals neither who nor what it says.
func (s *Foundation) agreementHeldByAnother(ctx context.Context, p Principal, client, request string) (bool, error) {
	var held bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM portal_orders o JOIN portal_mail_outbox m ON m.order_id=o.id AND m.kind='order-confirmation'
 WHERE o.request_id=$1 AND o.client_id=$2 AND (o.client_issuer,o.client_subject) <> ($3,$4))`,
		request, client, p.issuer, p.subject).Scan(&held)
	if err != nil {
		return false, errTriageStorage
	}
	return held, nil
}

func (b *browser) downloadOrderAgreement(w http.ResponseWriter, r *http.Request) {
	b.downloadCustomerAgreement(w, r, "devantler-tech-order-confirmation.txt", func(ctx context.Context, p Principal, client string) (string, error) {
		return b.foundation.readCustomerOrderAgreement(ctx, p, client, r.PathValue("id"))
	})
}

func (b *browser) downloadCustomerAgreement(w http.ResponseWriter, r *http.Request, filename string, read func(context.Context, Principal, string) (string, error)) {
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
	body, err := read(ctx, p, client)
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
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	_, _ = io.WriteString(w, body)
}

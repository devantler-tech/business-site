package identity

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// LinkOperators pins human Dex accounts. A list of several accounts does
// not identify the maintainer. Never infer one from a role or request text.
func (s *Foundation) workMaintainer() (issuer, subject string) {
	if s != nil && s.broker != nil && len(s.operators) == 1 {
		for account, linked := range s.operators {
			if linked {
				return s.broker.issuer, account
			}
		}
	}
	return "", ""
}

func (s *Foundation) projectApprover() workMember {
	issuer, subject := s.workMaintainer()
	return workMember{Issuer: issuer, Subject: subject, Client: operatorWorkspace, Role: "operator"}
}

func (m workMember) sharedProject(actor workMember) bool {
	return m.Issuer != "" && m.Subject != "" && m.Issuer == actor.Issuer &&
		m.Subject == actor.Subject && m.Client == actor.Client
}

// projectApproval is private to the transaction holding the request and
// membership locks. The inventory never writes it. Only a successful first
// claim commits the receipt with the existing software fulfillment.
type projectApproval struct {
	evidence workEvidence
	data     []byte
	hash     string
}

func (m workMember) projectApproval(ctx context.Context, tx pgx.Tx, id, client string, viewer *workMember) (*projectApproval, error) {
	review, acceptance, err := currentProposalAcceptance(ctx, tx, id, client)
	if err != nil {
		return nil, err
	}
	actor, err := readSharedServiceActor(ctx, tx, id, client, review.Proposal.Version, review.Event, review.Hash)
	if err != nil {
		return nil, err
	}
	if !m.sharedProject(actor) {
		return nil, errProposalConflict
	}
	seenBy := actor
	if viewer != nil {
		seenBy = *viewer
	}
	evidence, data, hash, err := collectAcceptedWorkEvidence(ctx, tx, id, client, actor, seenBy, review, acceptance)
	if viewer == nil && errors.Is(err, ErrDenied) {
		return nil, errProposalConflict
	}
	if err != nil {
		return nil, err
	}
	if err := evidence.checkProjectPrice(ctx, tx); err != nil {
		return nil, err
	}
	return &projectApproval{evidence, data, hash}, nil
}

// Reconcile the accepted offer with the order as placed. A customer may
// have chosen add-ons or taken a launch place. Use those stored prices and
// the order's tax treatment, even after the catalogue changes.
func (e workEvidence) checkProjectPrice(ctx context.Context, tx pgx.Tx) error {
	var sale saleVAT
	var discount int64
	err := tx.QueryRow(ctx, `SELECT o.vat_treatment, coalesce(l.discount_minor,0)
 FROM portal_orders o LEFT JOIN portal_launch_places l ON (l.order_id,l.client_id)=(o.id,o.client_id)
 WHERE o.id=$1 AND o.client_id=$2 AND o.collection IN ('invoice','card')`, e.Order.ID, e.Client).
		Scan(&sale.Treatment, &discount)
	if errors.Is(err, pgx.ErrNoRows) {
		return errProposalConflict
	}
	if err != nil {
		return errTriageStorage
	}
	addons, err := readOrderAddons(ctx, tx, e.Order.ID)
	if err != nil {
		return err
	}
	one, monthly := addonTotals(addons)
	quote := e.Proposal
	if sale.Reverse() && !withoutVAT(&quote.OneTimeMinor, &quote.MonthlyMinor) {
		return errProposalConflict
	}
	net, vat, ok := sale.split(e.Funding.GrossMinor)
	if quote.OneTimeMinor+one-discount != e.Order.OneTimeMinor || quote.MonthlyMinor+monthly != e.Order.MonthlyMinor ||
		!ok || net != e.Funding.NetMinor || vat != e.Funding.VATMinor {
		return errProposalConflict
	}
	return nil
}

func (a *projectApproval) record(ctx context.Context, tx pgx.Tx) (string, error) {
	saved, err := insertWorkApproval(ctx, tx, a.evidence, a.data, a.hash, secret(), 0, true, nil)
	if err != nil {
		return "", err
	}
	return saved.ID, moveWorkPointer(ctx, tx, saved.Request, saved.Client, saved.ID, 0)
}

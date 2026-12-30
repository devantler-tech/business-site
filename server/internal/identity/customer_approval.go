package identity

// cspell:words hjemmeside kunden navn privatperson ønsker virksomhed

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

const customerApproveAction = "customers.approve"

// errCustomerNotApproved keeps an offer from a customer that the operator has not approved.
var errCustomerNotApproved = errors.New("the customer has not been approved")

// customerApproval is what the operator reads before a new customer is approved.
type customerApproval struct {
	Name, Company, CVR, Email string
	Website, About            string // the customer's own answers
	Private                   bool   // a private person, by their own answer
	Summary                   string // the same and the request, in one text to copy
}

// customerApprovalSetting also returns a failed evaluation, so a caller that protects
// something can refuse instead of reading it as off.
func (s *Foundation) customerApprovalSetting(ctx context.Context) (bool, error) {
	result, err := s.flags.BooleanValueDetails(ctx, "portal-customer-approval", false, openfeature.NewEvaluationContext("", nil))
	if result.ErrorCode == openfeature.FlagNotFoundCode {
		return false, nil
	}
	return result.Value, err
}

func (s *Foundation) customerApprovalReady(ctx context.Context) bool {
	enabled, err := s.customerApprovalSetting(ctx)
	return err == nil && enabled && s.sharingReady(ctx) && ctx.Err() == nil
}

// customerAwaitsApproval finds a workspace that nobody has said yes to. A customer who ever
// ordered counts as approved, and so do our own workspace and the preview.
const customerAwaitsApproval = `SELECT $1<>$2
 AND NOT EXISTS (SELECT 1 FROM portal_customer_approvals a WHERE a.client_id=$1)
 AND NOT EXISTS (SELECT 1 FROM portal_orders o WHERE o.client_id=$1)
 AND NOT EXISTS (SELECT 1 FROM portal_internal_funding_workspaces i WHERE i.workspace_id=$1)`

var customerOfRequestAwaitsApproval = strings.NewReplacer("$1", "q.client_id").Replace(customerAwaitsApproval)

// waitingCustomer is a new customer the operator has not answered, with the oldest open request.
type waitingCustomer struct {
	Request, Title, Name string
	Since                time.Time
}

// readWaitingCustomers lists every new customer once, the one who has waited longest first.
func (s *Foundation) readWaitingCustomers(ctx context.Context, p Principal) ([]waitingCustomer, error) {
	if !s.customerApprovalReady(ctx) {
		return nil, nil
	}
	if err := s.sharingOperator(ctx, p); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT request_id,title,name,submitted_at FROM (
 SELECT DISTINCT ON (q.client_id) q.id AS request_id,`+requestCurrentTitle+` AS title,
  coalesce(nullif(c.company,''),c.name,nullif(i.company,''),i.name,'') AS name,q.submitted_at
 FROM portal_requests q`+requestLatestRevision+` LEFT JOIN portal_contacts c ON c.client_id=q.client_id
 LEFT JOIN portal_customer_introductions i ON i.client_id=q.client_id
 WHERE NOT EXISTS (SELECT 1 FROM portal_request_closures e WHERE (e.request_id,e.client_id)=(q.id,q.client_id))
  AND (`+strings.ReplaceAll(customerOfRequestAwaitsApproval, "$2", "$1")+`)
 ORDER BY q.client_id,q.submitted_at,q.id) waiting
 ORDER BY submitted_at,request_id COLLATE "C"`, previewWorkspace)
	if err != nil {
		return nil, errTriageStorage
	}
	waiting, err := pgx.CollectRows(rows, pgx.RowToStructByPos[waitingCustomer])
	if err != nil {
		return nil, errTriageStorage
	}
	if !s.customerApprovalReady(ctx) {
		return nil, ErrDenied
	}
	return waiting, s.sharingOperator(ctx, p)
}

// approvedCustomerGate guards the share of an offer. The caller holds the request lock and asks
// the returned gate again before it commits: for a customer who waits, the setting must still be off.
func (s *Foundation) approvedCustomerGate(ctx context.Context, tx pgx.Tx, client string, ready func(context.Context) bool) (func(context.Context) bool, error) {
	var waits bool
	if err := tx.QueryRow(ctx, customerAwaitsApproval, client, previewWorkspace).Scan(&waits); err != nil {
		return nil, errTriageStorage
	}
	if !waits {
		return ready, nil
	}
	enabled, err := s.customerApprovalSetting(ctx)
	if err != nil {
		return nil, ErrDenied
	}
	if enabled {
		return nil, errCustomerNotApproved
	}
	return func(ctx context.Context) bool {
		if !ready(ctx) {
			return false
		}
		enabled, err := s.customerApprovalSetting(ctx)
		return err == nil && !enabled
	}, nil
}

// readCustomerApproval returns nothing when the customer is already approved.
func (s *Foundation) readCustomerApproval(ctx context.Context, p Principal, request projectRequest, lang string) (*customerApproval, error) {
	if err := s.sharingOperator(ctx, p); err != nil {
		return nil, err
	}
	var approval customerApproval
	err := s.pool.QueryRow(ctx, `SELECT coalesce(c.name,i.name,''),coalesce(c.company,i.company,''),coalesce(c.cvr,i.cvr,''),coalesce(c.email,''),
 coalesce(i.website,''),coalesce(i.about,''),coalesce(i.kind='private',false)
 FROM portal_requests q LEFT JOIN portal_contacts c ON c.client_id=q.client_id
 LEFT JOIN portal_customer_introductions i ON i.client_id=q.client_id
 WHERE q.id=$1 AND (`+customerOfRequestAwaitsApproval+`)`, request.ID, previewWorkspace).
		Scan(&approval.Name, &approval.Company, &approval.CVR, &approval.Email, &approval.Website, &approval.About, &approval.Private)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, errTriageStorage
	}
	if err := s.sharingOperator(ctx, p); err != nil {
		return nil, err
	}
	approval.Summary = approval.summary(request, lang)
	return &approval, nil
}

func (a customerApproval) summary(request projectRequest, lang string) string {
	labels := [7]string{"Name", "Company", "Email", "Request", "Website", "About", "Private person"}
	if lang == "da" {
		labels = [7]string{"Navn", "Virksomhed", "E-mail", "Ønsker", "Hjemmeside", "Om kunden", "Privatperson"}
	}
	name := labels[0]
	if a.Private {
		name = labels[6]
	}
	var lines []string
	for _, line := range [][2]string{{name, a.Name}, {labels[1], a.Company}, {"CVR", a.CVR}, {labels[2], a.Email}, {labels[4], a.Website}, {labels[5], a.About}, {labels[3], request.Title}} {
		if line[1] != "" {
			lines = append(lines, line[0]+": "+line[1])
		}
	}
	return strings.Join(lines, "\n") + "\n\n" + request.Brief
}

// approveCustomer records the operator's yes. A second one changes nothing.
func (s *Foundation) approveCustomer(ctx context.Context, p Principal, id string, check workResponseCheck) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if !s.customerApprovalReady(ctx) {
		return ErrDenied
	}
	tx, client, viewer, err := s.beginSharingWrite(ctx, p, id)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	tag, err := tx.Exec(ctx, `INSERT INTO portal_customer_approvals(client_id,operator_issuer,operator_subject) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, client, p.issuer, p.subject)
	if err != nil {
		return errTriageStorage
	}
	if tag.RowsAffected() == 1 {
		if _, err := tx.Exec(ctx, operatorAuditInsert, p.issuer, p.subject, "operator", customerApproveAction, id, "allowed"); err != nil {
			return errTriageStorage
		}
	}
	return s.finishProposalResponse(ctx, p, tx, s.customerApprovalReady, time.Time{}, viewer.Client, check)
}

func (b *browser) submitCustomerApproval(w http.ResponseWriter, r *http.Request) {
	ctx, cancel, p, check, ok := b.captureProposalResponse(r, "operator")
	defer cancel()
	if !ok || !b.foundation.customerApprovalReady(ctx) {
		b.triageError(w, r, ErrDenied)
		return
	}
	if !singleFormFields(r, "csrf_token", "lang") {
		b.render(w, r, http.StatusBadRequest, "error", "", "")
		return
	}
	if err := b.foundation.approveCustomer(ctx, p, r.PathValue("id"), check); err != nil {
		b.proposalMutationResult(w, r, err, "sharing-conflict")
		return
	}
	http.Redirect(w, r, b.visible("/portal/operator/requests/"+r.PathValue("id"))+"?lang="+language(r), http.StatusSeeOther)
}

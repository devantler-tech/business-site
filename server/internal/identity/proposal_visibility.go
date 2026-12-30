package identity

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

type visibilityDecision struct {
	ExpectedEvent, Proposal, ExpectedProposal int
	Action, Key                               string
}

type proposalVisibility struct {
	Event, Active int
	Shared        map[int]*proposalShare
	FirstShared   time.Time
	Changed       time.Time
	Mail          string // the state of the email about the latest decision, if there is one
}

type proposalShare struct {
	Event    int
	Recorded time.Time
}

func (s *Foundation) sharingReady(ctx context.Context) bool {
	if !s.proposalsReady(ctx) {
		return false
	}
	enabled, err := s.flags.BooleanValue(ctx, "portal-proposal-sharing", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && enabled
}

func (s *Foundation) paidAppointmentsReady(ctx context.Context) bool {
	enabled, err := s.flags.BooleanValue(ctx, "portal-paid-appointments", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && enabled
}

func (s *Foundation) sharingOperator(ctx context.Context, p Principal) error {
	if !s.sharingReady(ctx) {
		return ErrDenied
	}
	return s.triageOperator(ctx, p)
}

func parseVisibility(r *http.Request) (visibilityDecision, bool) {
	if err := r.ParseForm(); err != nil {
		return visibilityDecision{}, false
	}
	for name, values := range r.PostForm {
		if len(values) != 1 {
			return visibilityDecision{}, false
		}
		switch name {
		case "submission_key", "expected_event", "expected_proposal", "proposal_version", "action", "csrf_token", "lang":
		case "inbox_offer", "inbox_search", "inbox_cursor":
		default:
			return visibilityDecision{}, false
		}
	}
	event, eok := proposalNumber(r.PostForm.Get("expected_event"), 99)
	latest, lok := proposalNumber(r.PostForm.Get("expected_proposal"), 50)
	version, vok := proposalNumber(r.PostForm.Get("proposal_version"), 50)
	d := visibilityDecision{ExpectedEvent: event, ExpectedProposal: latest, Proposal: version, Action: r.PostForm.Get("action"), Key: r.PostForm.Get("submission_key")}
	return d, eok && lok && vok && version > 0 && latest >= version && opaqueRequestID.MatchString(d.Key) && (d.Action == "share" || d.Action == "withdraw")
}

// visibilityState reads the complete bounded event history. A withdrawal clears
// the current selection; it never falls back to an older shared draft.
func visibilityState(ctx context.Context, tx interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, id string, p Principal) (proposalVisibility, error) {
	rows, err := tx.Query(ctx, `SELECT event,proposal_version,action,recorded_at,coalesce((SELECT `+requestMailState+` FROM portal_offer_mails q WHERE q.request_id=v.request_id AND q.event=v.event),'') FROM portal_proposal_visibility v WHERE request_id=$1 AND EXISTS(SELECT 1 FROM portal_memberships m WHERE m.issuer=$2 AND m.subject=$3 AND m.role='operator' AND NOT m.revoked AND ($4='' OR m.incarnation::text=$4)) ORDER BY event LIMIT 100`, id, p.issuer, p.subject, p.membershipIncarnation)
	if err != nil {
		return proposalVisibility{}, errTriageStorage
	}
	defer rows.Close()
	v := proposalVisibility{Shared: make(map[int]*proposalShare)}
	for rows.Next() {
		var version int
		var action string
		if err := rows.Scan(&v.Event, &version, &action, &v.Changed, &v.Mail); err != nil {
			return proposalVisibility{}, errTriageStorage
		}
		v.Active = 0
		if action == "share" {
			v.Shared[version] = &proposalShare{Event: v.Event, Recorded: v.Changed}
			v.Active = version
			if v.FirstShared.IsZero() {
				v.FirstShared = v.Changed
			}
		}
	}
	if rows.Err() != nil {
		return proposalVisibility{}, errTriageStorage
	}
	return v, nil
}

func (s *Foundation) readVisibility(ctx context.Context, p Principal, id string) (proposalVisibility, error) {
	if err := s.sharingOperator(ctx, p); err != nil {
		return proposalVisibility{}, err
	}
	v, err := visibilityState(ctx, s.pool, id, p)
	if err != nil {
		return proposalVisibility{}, err
	}
	// Independent SDK evaluations precede the final current-authority checkpoint.
	if !s.sharingReady(ctx) {
		return proposalVisibility{}, ErrDenied
	}
	if err := s.sharingOperator(ctx, p); err != nil {
		return proposalVisibility{}, err
	}
	if !time.Now().Before(p.expires) {
		return proposalVisibility{}, ErrDenied
	}
	return v, nil
}

// beginSharingWrite holds the operator's own membership and the request until the caller ends the transaction.
func (s *Foundation) beginSharingWrite(ctx context.Context, p Principal, id string) (pgx.Tx, string, workMember, error) {
	if err := s.sharingOperator(ctx, p); err != nil {
		return nil, "", workMember{}, err
	}
	tx, client, err := s.beginProposalWrite(ctx, p, id)
	if err != nil {
		return nil, "", workMember{}, err
	}
	viewer, err := heldProposalViewer(ctx, tx, p, "operator")
	if err != nil {
		rollbackProposalWrite(ctx, tx)
		return nil, "", workMember{}, err
	}
	return tx, client, viewer, nil
}

// persistVisibilityChecked shares the revision writer's per-request lock.
// It holds the membership lock through commit and binds retries to content and actor.
func (s *Foundation) persistVisibilityChecked(ctx context.Context, p Principal, id string, d visibilityDecision, check workResponseCheck) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	tx, client, viewer, err := s.beginSharingWrite(ctx, p, id)
	if err != nil {
		return err
	}
	defer rollbackProposalWrite(ctx, tx)
	var saved visibilityDecision
	var issuer, subject string
	ready := s.sharingReady
	err = tx.QueryRow(ctx, `SELECT expected_event,expected_proposal,proposal_version,action,operator_issuer,operator_subject FROM portal_proposal_visibility WHERE request_id=$1 AND submission_key=$2`, id, d.Key).Scan(&saved.ExpectedEvent, &saved.ExpectedProposal, &saved.Proposal, &saved.Action, &issuer, &subject)
	if err == nil {
		if saved.ExpectedEvent != d.ExpectedEvent || saved.ExpectedProposal != d.ExpectedProposal || saved.Proposal != d.Proposal || saved.Action != d.Action || issuer != p.issuer || subject != p.subject {
			return errProposalConflict
		}
	} else {
		if !errors.Is(err, pgx.ErrNoRows) {
			return errTriageStorage
		}
		if err := rejectOrderedProposalChange(ctx, tx, id, client); err != nil {
			return err
		}
		state, err := visibilityState(ctx, tx, id, p)
		if err != nil {
			return err
		}
		var latest int
		if err = tx.QueryRow(ctx, `SELECT COALESCE(max(version),0) FROM portal_proposals WHERE request_id=$1 AND client_id=$2`, id, client).Scan(&latest); err != nil {
			return errTriageStorage
		}
		cancelled, err := requestCancelled(ctx, tx, id, client)
		if err != nil {
			return err
		}
		if (cancelled && d.Action == "share") || state.Event != d.ExpectedEvent || latest != d.ExpectedProposal || d.Proposal < 1 || d.Proposal > latest || state.Event >= 100 || (d.Action == "share" && state.Shared[d.Proposal] != nil) || (d.Action == "withdraw" && state.Active != d.Proposal) {
			return errProposalConflict
		}
		proposal, err := scanProposal(tx.QueryRow(ctx, `SELECT `+proposalColumns+` FROM portal_proposals p WHERE p.request_id=$1 AND p.client_id=$2 AND p.version=$3`, id, client, d.Proposal))
		if err != nil {
			return errTriageStorage
		}
		if d.Action == "share" {
			revision, err := currentRequestRevision(ctx, tx, id, client)
			if err != nil {
				return err
			}
			if proposal.RequestRevision != revision {
				return errProposalConflict
			}
			ready, err = s.proposalDeliveryGate(ctx, proposal, ready)
			if err != nil {
				return err
			}
			if proposal.Service.DeliveryDays > 0 {
				ready = s.deliverySharingReady
				if !ready(ctx) {
					if check != nil && check(ctx, tx, viewer.Client) != nil {
						return ErrDenied
					}
					return errDeliverySharingUnavailable
				}
			}
			if err := proposalScheduleGate(client, proposal); err != nil {
				return err
			}
			ready, err = s.proposalUpdateTermsGate(ctx, proposal, ready)
			if err != nil {
				return err
			}
		}
		var operatorClient, operatorIncarnation, contentHash any
		if d.Action == "share" && proposal.ContentFormat == 2 {
			if proposal.Service.Kind == proposalServiceAppointment {
				ready = func(ctx context.Context) bool {
					return s.sharingReady(ctx) && s.paidAppointmentsReady(ctx)
				}
				if !s.paidAppointmentsReady(ctx) {
					return ErrDenied
				}
				if proposal.InvalidAppointmentPrice() {
					return errProposalConflict
				}
			}
			hash, err := proposalContentHash(proposal)
			if err != nil || hash != proposal.ContentSHA256 {
				return errProposalConflict
			}
			operatorClient, operatorIncarnation, contentHash = viewer.Client, viewer.Incarnation, hash
		}
		if d.Action == "share" {
			// Last, so that the final check also covers a setting that changes while the others are read.
			if ready, err = s.approvedCustomerGate(ctx, tx, client, ready); err != nil {
				return err
			}
		}
		if _, err = tx.Exec(ctx, `INSERT INTO portal_proposal_visibility(request_id,client_id,event,expected_event,proposal_version,expected_proposal,action,submission_key,operator_issuer,operator_subject,operator_client,operator_incarnation,content_hash) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, id, client, state.Event+1, d.ExpectedEvent, d.Proposal, d.ExpectedProposal, d.Action, d.Key, p.issuer, p.subject, operatorClient, operatorIncarnation, contentHash); err != nil {
			return errTriageStorage
		}
		action := auditOfferWithdraw
		if d.Action == "share" {
			action = auditOfferShare
			if err = s.queueOfferMail(ctx, tx, id, state.Event+1); err != nil {
				return err
			}
		}
		if err := recordOperatorOffer(ctx, tx, p, action, id, d.Proposal); err != nil {
			return err
		}
	}
	return s.finishProposalResponse(ctx, p, tx, ready, time.Time{}, viewer.Client, check)
}

func (s *Foundation) deliverySharingReady(ctx context.Context) bool {
	enabled, err := s.deliveryWindowSetting(ctx)
	return err == nil && enabled && s.sharingReady(ctx)
}

// readSharedProposal selects only the latest explicit decision for this client's
// request. It exposes neither draft history, internal retry keys nor attribution.
func (s *Foundation) readSharedProposal(ctx context.Context, p Principal, id string) (*projectProposal, error) {
	if !s.sharingReady(ctx) {
		return nil, ErrDenied
	}
	client, role, err := s.membership(ctx, p)
	if err != nil || role != "client" {
		if err != nil && !errors.Is(err, ErrDenied) {
			return nil, errTriageStorage
		}
		return nil, ErrDenied
	}
	d, err := scanProposal(s.pool.QueryRow(ctx, `SELECT `+proposalColumns+` FROM portal_proposals p JOIN (SELECT proposal_version,action FROM portal_proposal_visibility WHERE request_id=$1 AND client_id=$2 ORDER BY event DESC LIMIT 1) v ON p.version=v.proposal_version AND v.action='share' WHERE p.request_id=$1 AND p.client_id=$2 AND EXISTS(SELECT 1 FROM portal_memberships m WHERE m.issuer=$3 AND m.subject=$4 AND m.client_id=$2 AND m.role='client' AND NOT m.revoked AND ($5='' OR m.incarnation::text=$5))`, id, client, p.issuer, p.subject, p.membershipIncarnation))
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, errTriageStorage
	}
	if !s.sharingReady(ctx) {
		return nil, ErrDenied
	}
	current, currentRole, check := s.membership(ctx, p)
	if check != nil || currentRole != "client" || current != client || !time.Now().Before(p.expires) {
		if check != nil && !errors.Is(check, ErrDenied) {
			return nil, errTriageStorage
		}
		return nil, ErrDenied
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	d.Key, d.Expected = "", 0
	return &d, nil
}

func (b *browser) submitVisibility(w http.ResponseWriter, r *http.Request) {
	ctx, cancel, p, check, ok := b.captureProposalResponse(r, "operator")
	defer cancel()
	if !ok {
		b.triageError(w, r, ErrDenied)
		return
	}
	if err := b.foundation.sharingOperator(ctx, p); err != nil {
		b.triageError(w, r, err)
		return
	}
	d, valid := parseVisibility(r)
	if !valid {
		b.render(w, r, 400, "sharing-invalid", "", "")
		return
	}
	filter, valid := b.submittedInboxQuery(w, r)
	if !valid {
		return
	}
	err := b.foundation.persistVisibilityChecked(ctx, p, r.PathValue("id"), d, check)
	if errors.Is(err, errDeliveryWindowRequired) {
		b.renderDeliveryDraftError(w, r, http.StatusConflict, "delivery-window-share")
		return
	}
	if errors.Is(err, errDeliverySharingUnavailable) {
		b.renderDeliveryDraftError(w, r, http.StatusForbidden, "delivery-window-unavailable")
		return
	}
	if errors.Is(err, errProcessingScheduleRequired) {
		b.renderDeliveryDraftError(w, r, http.StatusConflict, "processing-schedule-share")
		return
	}
	if errors.Is(err, errUpdateTermsRequired) {
		b.renderDeliveryDraftError(w, r, http.StatusConflict, "update-terms-share")
		return
	}
	if errors.Is(err, errCustomerNotApproved) {
		// The project page shows who the customer is and asks for the approval.
		http.Redirect(w, r, filter.url(b.requestInbox()+"/"+r.PathValue("id"), language(r))+"#approve-customer", http.StatusSeeOther)
		return
	}
	if err != nil {
		b.proposalInboxError(w, r, err, "sharing-conflict", filter)
		return
	}
	http.Redirect(w, r, filter.url(b.requestInbox()+"/"+r.PathValue("id"), language(r)), http.StatusSeeOther)
}

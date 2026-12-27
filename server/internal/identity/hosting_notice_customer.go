package identity

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5"
)

type hostingNoticeRecipient struct {
	WorkspaceID, Workspace, Email string
	ContactRevision               int64
}

func (r hostingNoticeRecipient) statementFingerprint(lang string, msg mail.Message) string {
	return fmt.Sprintf("%x", digest(fmt.Sprintf("%q\n%d\n%q\n%q\n%q\n%q\n%q",
		r.WorkspaceID, r.ContactRevision, lang, msg.ID, msg.To, msg.Subject, msg.Body)))
}

// Render only the operator's recorded decision and the independently resolved
// customer contact. The public report's text, contact details and URL are excluded.
// cspell:words begrænsning hostingydelse indberetning Begrundelse gennemgået truffet Tiltag Fakta Regel aftalevilkår klager
func (r hostingNoticeRecipient) statement(reportID, lang string, decision hostingNoticeDecision) mail.Message {
	subject := "Reasons for a hosting restriction"
	intro := "We reviewed a report about content on your hosted service and made the decision below."
	workspace, reference := "Workspace", "Case reference"
	measure, facts, basis, redress := "Restriction, scope and duration", "Facts and reasoning", "Law or agreement term", "How to challenge the decision"
	if lang == "da" {
		subject = "Begrundelse for en begrænsning af hosting"
		intro = "Vi har gennemgået en indberetning om indhold på din hostingydelse og truffet beslutningen nedenfor."
		workspace, reference = "Arbejdsområde", "Sagens reference"
		measure, facts, basis, redress = "Tiltag, omfang og varighed", "Fakta og begrundelse", "Regel eller aftalevilkår", "Sådan klager du over beslutningen"
	}
	return mail.Message{
		ID: "hosting-statement-" + reportID + "-" + strconv.Itoa(decision.Revision),
		To: r.Email, Subject: subject,
		Body: strings.Join([]string{
			intro,
			workspace + ": " + r.Workspace + "\n" + reference + ": " + reportID,
			measure + "\n" + decision.Measure,
			facts + "\n" + decision.Facts,
			basis + "\n" + decision.Basis,
			redress + "\n" + decision.Redress,
			mailContact(lang),
		}, "\n\n") + "\n",
	}
}

// The operator confirms the workspace against the hosted project. The submitted
// URL and the reporter's address never participate in resolving a recipient.
func (s *Foundation) hostingNoticeRecipient(ctx context.Context, operator Principal, name string) (*hostingNoticeRecipient, error) {
	return resolveHostingNoticeRecipient(ctx, s.pool, operator, name, false)
}

func resolveHostingNoticeRecipient(ctx context.Context, q queryRower, operator Principal, key string, byID bool) (*hostingNoticeRecipient, error) {
	if operator.membershipIncarnation == "" {
		return nil, ErrDenied
	}
	var result hostingNoticeRecipient
	err := q.QueryRow(ctx, `WITH matching AS MATERIALIZED (
 SELECT w.id,COALESCE(ws.display_name,w.id) AS name,ws.closed_at
 FROM portal_workspaces w LEFT JOIN portal_workspace_settings ws ON ws.workspace_id=w.id
 WHERE CASE WHEN $5::boolean THEN w.id=$1 ELSE lower(COALESCE(ws.display_name,w.id))=lower($1) END LIMIT 2
 ) SELECT m.id,m.name,c.email,c.revision FROM matching m JOIN portal_contacts c ON c.client_id=m.id
 WHERE (SELECT count(*) FROM matching)=1 AND m.closed_at IS NULL AND c.email_verified
 AND EXISTS (SELECT 1 FROM portal_memberships u WHERE u.client_id=m.id AND u.issuer=$2 AND u.role='client' AND NOT u.revoked)
 AND EXISTS (SELECT 1 FROM portal_requests q
   CROSS JOIN LATERAL public.portal_operator_hosting_coverage(q.id,q.client_id,$2,$3,$4::uuid) h
   WHERE q.client_id=m.id AND h.state IN ('active','cancelled','disputed','ended')) FOR SHARE OF c`,
		key, operator.issuer, operator.subject, operator.membershipIncarnation, byID).Scan(&result.WorkspaceID, &result.Workspace, &result.Email, &result.ContactRevision)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, errTriageStorage
	}
	if !contactEmail(result.Email) {
		return nil, nil
	}
	return &result, nil
}

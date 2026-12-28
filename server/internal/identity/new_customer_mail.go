package identity

// cspell:words forespørgsel forespørgsler kunde kunder oprettet sig sendt

import (
	"context"
	"strconv"
	"strings"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/jackc/pgx/v5"
)

// newCustomerMail tells the operator about customers who opened a workspace themselves,
// and what they asked for before their first order. It carries nothing from them.
type newCustomerMail struct {
	Workspaces, Requests []string
}

// queueNewCustomerMail finds the new workspaces and requests that have no email yet. The
// ones that arrive within an hour of the latest email wait and then share one.
var queueNewCustomerMail = `WITH arrived AS (
 SELECT NULL::text AS request_id,workspace_id FROM portal_workspace_settings WHERE signed_up_at>clock_timestamp()-interval '7 days'
 UNION ALL
 SELECT q.id,NULL FROM portal_requests q WHERE NOT q.started_by_operator AND q.submitted_at>clock_timestamp()-interval '7 days' AND ` + newCustomer("q.client_id") + `)
 INSERT INTO portal_operator_mails(kind,request_id,workspace_id)
 SELECT 'new-customer',request_id,workspace_id FROM arrived
 WHERE NOT EXISTS (SELECT 1 FROM portal_operator_mails m WHERE m.kind='new-customer' AND m.retry_at>clock_timestamp()-interval '1 hour')
 ON CONFLICT DO NOTHING`

// sendNewCustomerMail sends one email for everything that waits.
func (s *Foundation) sendNewCustomerMail(ctx context.Context, conn *pgx.Conn, m Mailer, portal, to string) error {
	rows, err := conn.Query(ctx, `SELECT coalesce(array_agg(workspace_id ORDER BY workspace_id) FILTER (WHERE workspace_id IS NOT NULL),'{}'),
 coalesce(array_agg(request_id ORDER BY request_id) FILTER (WHERE request_id IS NOT NULL),'{}')
 FROM portal_operator_mails WHERE kind='new-customer' AND state='queued' HAVING max(retry_at)<=statement_timestamp()`)
	if err != nil {
		return errTriageStorage
	}
	queued, err := pgx.CollectRows(rows, pgx.RowToStructByPos[newCustomerMail])
	if err != nil {
		return errTriageStorage
	}
	return sendEachMail(ctx, queued, s.ready, func(item newCustomerMail) error {
		return sendOperatorMessage(ctx, m, item.message(portal, to), func(set string) error {
			return recordMailOutcome(ctx, conn, `UPDATE portal_operator_mails SET `+set+`
 WHERE kind='new-customer' AND (workspace_id=ANY($1) OR request_id=ANY($2))`, item.Workspaces, item.Requests)
		})
	})
}

func (item newCustomerMail) message(portal, to string) mail.Message {
	var text []string
	link := portal + strings.TrimPrefix(customerWorkspacePath, "/portal") + "?lang=da"
	switch count := len(item.Workspaces); {
	case count == 1:
		text = append(text, "En ny kunde har oprettet sig.")
	case count > 1:
		text = append(text, strconv.Itoa(count)+" nye kunder har oprettet sig.")
	}
	switch count := len(item.Requests); {
	case count == 1:
		text = append(text, "En ny kunde har sendt en forespørgsel.")
		link = portal + "/operator/requests/" + item.Requests[0] + "?lang=da"
	case count > 1:
		text = append(text, "Nye kunder har sendt "+strconv.Itoa(count)+" forespørgsler.")
		link = portal + "/operator/requests?lang=da&offer=" + newCustomerFilter
	}
	first := append(append([]string{}, item.Requests...), item.Workspaces...)[0]
	return mail.Message{ID: "operator-new-customer-" + first, To: to, Subject: "Nye kunder i portalen",
		Body: strings.Join(text, " ") + " Log ind i portalen for at se mere.\n\n" + link + "\n"}
}

package identity

import (
	"errors"

	"github.com/jackc/pgx/v5"
)

// Request reads already scope q by workspace. Resolve its linked project by
// the same client and display the project title, keeping the order ID private.
const requestCurrentProduct = `COALESCE(r.product,q.product)`
const projectTitle = `(SELECT t.title FROM public.portal_project_titles t
 WHERE (t.request_id,t.client_id)=(q.id,q.client_id) ORDER BY t.version DESC LIMIT 1)`
const projectRenamed = `EXISTS(SELECT 1 FROM public.portal_project_titles t
 WHERE (t.request_id,t.client_id)=(q.id,q.client_id))`
const requestCurrentTitle = `COALESCE(` + projectTitle + `,r.title,q.title)`
const requestCurrentHeading = requestCurrentProduct + `,` + requestCurrentTitle
const requestCurrentBrief = `COALESCE(r.brief,q.brief)`

// Request pages can show fresh application details while offers and orders
// keep the request version they were accepted against.
const requestDisplayTitle = `COALESCE(` + projectTitle + `,r.title,app.title,q.title)`
const requestDisplayBrief = `COALESCE(r.brief,app.brief,q.brief)`
const requestApplicationDetails = ` LEFT JOIN portal_application_details app ON (app.request_id,app.client_id)=(q.id,q.client_id)`

const requestLatestRevision = ` LEFT JOIN LATERAL (
 SELECT revision,product,title,brief,request_hosting,request_pace,request_addons,operator_incarnation
 FROM portal_request_revisions WHERE request_id=q.id AND client_id=q.client_id ORDER BY revision DESC LIMIT 1
) r ON true`

const requestProjectColumns = `coalesce(q.project_order_id,''),coalesce((
 SELECT COALESCE((SELECT t.title FROM public.portal_project_titles t
  WHERE (t.request_id,t.client_id)=(project.id,project.client_id) ORDER BY t.version DESC LIMIT 1),
  (SELECT revised.title FROM portal_request_revisions revised
  WHERE (revised.request_id,revised.client_id)=(project.id,project.client_id)
  ORDER BY revised.revision DESC LIMIT 1),app.title,project.title) FROM portal_orders o
 JOIN portal_requests project ON (project.id,project.client_id)=(o.request_id,o.client_id)
 LEFT JOIN portal_application_details app ON (app.request_id,app.client_id)=(project.id,project.client_id)
 WHERE (o.id,o.client_id)=(q.project_order_id,q.client_id)
),''),COALESCE(r.request_hosting,q.request_hosting),COALESCE(r.request_pace,q.request_pace),COALESCE(r.request_addons,q.request_addons),ARRAY(
 SELECT proposal_version FROM portal_proposal_declines
 WHERE request_id=q.id AND client_id=q.client_id ORDER BY proposal_version DESC
),COALESCE(r.revision,0),q.started_by_operator,c.request_id IS NULL AND ` + requestRevisionOpen + `,` + suggestionFeature

// scanProjectRequests decodes rows only; each caller retains its authority,
// query scope, resource cleanup and client-facing error policy.
func scanProjectRequests(rows pgx.Rows, operatorInbox bool) ([]projectRequest, error) {
	var result []projectRequest
	for rows.Next() {
		var d projectRequest
		fields := []any{&d.ID, &d.Product, &d.Title, &d.Brief, &d.Submitted, &d.Closed, &d.ByCustomer, &d.Ordered, &d.ProjectOrder, &d.ProjectTitle, &d.Preferences.Hosting, &d.Preferences.Pace, &d.Preferences.Addons, &d.DeclinedVersions, &d.Revision, &d.StartedByOperator, &d.Editable, &d.suggestion}
		if operatorInbox {
			fields = append(fields, &d.Inbox.OperatorRevision, &d.Inbox.TitleVersion, &d.Inbox.OfferEvent, &d.Inbox.Accepted)
			fields = append(fields, &d.Inbox.Workspace, &d.Inbox.Stage, &d.Inbox.Draft, &d.Inbox.Internal, &d.Inbox.NeedsSchedule, &d.Inbox.NewCustomer, &d.Inbox.NeedsAnswer, &d.Inbox.AskedKind, &d.lang, &d.Inbox.Reported, &d.Inbox.Archived)
		} else {
			fields = append(fields, &d.Inbox.Archived, &d.Renamed)
		}
		if err := rows.Scan(fields...); err != nil {
			return nil, err
		}
		result = append(result, d)
	}
	return result, rows.Err()
}

func missingProjectRequest(id string, rows []projectRequest, err error) bool {
	return errors.Is(err, pgx.ErrNoRows) || (err == nil && id != "" && len(rows) == 0)
}

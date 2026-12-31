package identity

// twoWorkingDaysAfter is the SQL for the same time of day in Denmark two working days
// after at. Saturdays and Sundays don't count. Public holidays do.
func twoWorkingDaysAfter(at string) string {
	return `(SELECT d.at AT TIME ZONE 'Europe/Copenhagen' FROM (SELECT ((` + at + `) AT TIME ZONE 'Europe/Copenhagen')+n*interval '1 day' AS at
  FROM generate_series(1,4) n) d WHERE extract(isodow FROM d.at)<=5 ORDER BY d.at LIMIT 1 OFFSET 1)`
}

// waitingSales finds sales that have gone quiet: an offer that the customer hasn't
// answered for a week, and a request that has waited two working days for its offer. The
// customer gets nothing, because a reminder to buy can need their permission first. The
// version is the offer's or the request's, so a new one can be announced again. What has
// waited for more than two weeks is old news.
var waitingSales = `SELECT CASE stage WHEN 'proposal-ready' THEN 'offer-waiting' ELSE 'request-waiting' END,id,version
 FROM (SELECT q.id,a.archived_at,q.started_by_operator,` + requestStageCase("true", false) + ` AS stage,
   CASE WHEN v.action='share' THEN v.proposal_version ELSE COALESCE(r.revision,0) END AS version,
   CASE WHEN v.action='share' THEN s.recorded_at ELSE COALESCE(u.recorded_at,q.submitted_at) END AS since
  FROM (SELECT * FROM portal_requests WHERE ` + weeklyCustomer + `) q` + requestLatestRevision + requestStageJoins("true", "true", false) + `
  LEFT JOIN portal_workspace_archives a ON a.workspace_id=q.client_id
  LEFT JOIN portal_proposal_visibility s ON (s.request_id,s.client_id,s.event)=(q.id,q.client_id,v.event)
  LEFT JOIN portal_request_revisions u ON (u.request_id,u.client_id,u.revision)=(q.id,q.client_id,r.revision)
  WHERE NOT ` + projectArchived + `
   AND NOT EXISTS (SELECT 1 FROM portal_workspace_settings x WHERE x.workspace_id=q.client_id AND x.closed_at IS NOT NULL)) waiting
 WHERE since>clock_timestamp()-interval '14 days'
  AND (archived_at IS NULL OR since>archived_at)
  AND (stage='proposal-ready' AND since<=clock_timestamp()-interval '7 days'
   OR stage='request-received' AND NOT started_by_operator AND ` + twoWorkingDaysAfter("since") + `<=clock_timestamp())`

// queueWaitingMail queues one email for each of them.
var queueWaitingMail = `INSERT INTO portal_operator_mails(kind,request_id,version)
 ` + waitingSales + `
 ON CONFLICT DO NOTHING`

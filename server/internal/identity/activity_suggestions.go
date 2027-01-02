package identity

// cspell:words forslaget kunden godkendte afviste ønskede ændring trukket tilbage svar

import "strings"

// The history function already checks the operator, project and pause scopes.
// Only an exact checked release can replace a pause. A generated request is
// never labelled as a customer request. Keep the consent and preview private.
const activityColumns = `
 f.project,f.request_key,f.project_title,f.title,f.customer,f.task,f.source,
 coalesce(choice.kind,f.kind) AS kind,
 CASE WHEN choice.kind IS NULL THEN f.reason ELSE '' END,
 CASE WHEN choice.kind IS NULL THEN f.detail ELSE coalesce(r.preview#>>'{EN,what}','') END,
 f.seq,coalesce(choice.decided,f.happened) AS happened,f.paused,
 CASE WHEN choice.kind IS NULL THEN f.danish ELSE coalesce(r.preview#>>'{DA,what}','') END,
 f.result_url,coalesce(choice.human,f.human),approval.recorded_at`

// The overview uses the time of the preview as the last agent action.
// A later answer changes what happens next, never the agent's clock. Expiry
// takes effect even if the withdrawal sweep has not run yet.
const activitySuggestions = `
 LEFT JOIN portal_suggestion_events b ON b.feature=f.request_key AND b.state='build'
 LEFT JOIN portal_suggestion_events r ON (r.feature,r.project,r.client_id)=(b.feature,b.project,b.client_id)
   AND r.state='ready' AND r.work_event=f.seq AND f.kind='paused' AND f.source='pace'
 ` + activityApproval + `
 LEFT JOIN LATERAL (
   SELECT CASE WHEN approval.seq IS NULL THEN 'suggestion-ready' ELSE 'suggestion-automatic' END,
          r.recorded_at,false WHERE r.seq IS NOT NULL
   UNION ALL
   SELECT 'suggestion-'||d.state,d.recorded_at,true FROM portal_suggestion_events d
   WHERE (d.feature,d.project,d.client_id)=(r.feature,r.project,r.client_id) AND d.seq>r.seq
     AND d.state IN ('accepted','refused','changed','withdrawn') AND d.recorded_at<=statement_timestamp()
   UNION ALL
   SELECT 'suggestion-withdrawn',r.recorded_at+interval '720 hours',true
   WHERE r.recorded_at<=statement_timestamp()-interval '720 hours'
     AND NOT EXISTS (SELECT 1 FROM portal_suggestion_events x WHERE x.feature=r.feature AND x.seq>r.seq)
 ) choice(kind,decided,human) ON true`

func (f agentFact) suggestionEvent() bool {
	return strings.HasPrefix(f.Kind, "suggestion-")
}

func (f agentFact) suggestionClosed() bool {
	switch f.Kind {
	case "suggestion-refused", "suggestion-withdrawn", "suggestion-changed":
		return true
	}
	return false
}

func (f agentFact) suggestionText(lang string) string {
	var text string
	switch f.Kind {
	case "suggestion-automatic":
		text = f.advanceApproval(lang)
	case "suggestion-ready":
		text = auditLabel(lang, "Suggestion ready for the customer", "Forslaget er klar til kunden")
	case "suggestion-accepted":
		text = auditLabel(lang, "The customer accepted the suggestion", "Kunden godkendte forslaget")
	case "suggestion-refused":
		text = auditLabel(lang, "The customer declined the suggestion", "Kunden afviste forslaget")
	case "suggestion-changed":
		text = auditLabel(lang, "The customer asked for a change to the suggestion", "Kunden ønskede en ændring af forslaget")
	case "suggestion-withdrawn":
		text = auditLabel(lang, "The suggestion was withdrawn after 30 days without a reply", "Forslaget blev trukket tilbage efter 30 dage uden svar")
	}
	if f.Detail != "" {
		text += ". " + f.Detail
	}
	return text
}

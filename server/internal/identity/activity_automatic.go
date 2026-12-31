package identity

// cspell:words kunden godkendte forslaget forhånd slog automatisk offentliggørelse

// Pending work still needs the original choice to be in force. After a
// verified publication, look up the exact grant that covered it, even if
// the customer has since changed the setting. Never use the latest opt-in.
const activityApproval = `
 LEFT JOIN portal_suggestion_events approval ON $11 AND r.automatic
   AND (approval.seq,approval.project,approval.client_id,approval.state)=(r.consent,r.project,r.client_id,'auto-on')
   AND approval.member IS NOT NULL AND approval.seq<r.seq AND approval.recorded_at<=r.recorded_at
   AND r.preview->>'SafeForAutomatic'='true'
   AND (public.portal_automatic_allowed(r.feature) OR EXISTS (
     SELECT 1 FROM portal_suggestion_events publication
     WHERE (publication.feature,publication.project,publication.client_id,publication.consent)=(r.feature,r.project,r.client_id,r.consent)
       AND publication.state='live' AND publication.automatic AND publication.seq>r.seq
       AND publication.recorded_at<=statement_timestamp()))`

func (f agentFact) advanceApproval(lang string) string {
	if f.Consent == nil {
		return auditLabel(lang, "Suggestion ready for the customer", "Forslaget er klar til kunden")
	}
	return auditLabel(lang, "The customer approved this suggestion in advance. They turned on automatic publishing on ",
		"Kunden godkendte forslaget på forhånd. Kunden slog automatisk offentliggørelse til den ") + agentDate(*f.Consent, lang)
}

package identity

import "testing"

func TestRetentionAutomaticLinkBeyondFirstPage(t *testing.T) {
	r, p := newSuggestion(t)
	live := automaticSuggestion(t, r, p)
	fixtureExec(t, r.owner, `WITH history AS (
 INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief)
 SELECT repeat('Q',24)||chr(65+i/26)||chr(65+i%26),'private-client-key',repeat('Z',24)||chr(65+i/26)||chr(65+i%26),'website','Earlier work','A small change' FROM generate_series(1,100) i
 RETURNING id,client_id)
 INSERT INTO portal_suggestion_events(project,client_id,feature,state) SELECT $1,client_id,id,'refused' FROM history`, proposalRequestID)
	panel, err := r.svc.suggestionsAt(t.Context(), p, proposalRequestID, live)
	if err != nil || len(panel.Items) != 100 || panel.Focus != live || panel.Items[0].WorkEvent != live {
		t.Fatal("mail lost its older change", err)
	}
	if suggestionState(t, r, p).Items[0].State != "refused" {
		t.Fatal("normal history changed order")
	}
}

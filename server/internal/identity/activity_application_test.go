package identity

import (
	"strings"
	"testing"
)

func TestWorkApprovalSuggestionDetailCompany(t *testing.T) {
	r, p, application := fileChoiceFixture(t)
	state, lease := beginApplicationSuggestion(t, r, p, application)
	releaseApplicationPreview(t, r, lease)
	suggestionActivityFlags(t, r, fileChoiceFlags())
	shown := suggestionActivity(t, r, "", "en")
	const advance = "The customer approved this suggestion in advance"
	if len(shown.Projects) != 1 || shown.Projects[0].Request != state.Request || !strings.Contains(shown.Projects[0].Now, advance) {
		t.Fatal("missing company project or incorrect actor")
	}
	expectText(t, suggestionTimeline(t, r, state.Request, "en"), advance)
	suggestionActivityFlags(t, r, without(fileChoiceFlags(), applicationSwitch))
	if r.svc.agentActivityCurrent(t.Context(), r.operator, shown) || strings.Contains(suggestionTimeline(t, r, state.Request, "en"), advance) {
		t.Fatal("company suggestion survived its file switch")
	}
	for _, project := range suggestionActivity(t, r, "", "en").Projects {
		if strings.Contains(project.Now, advance) {
			t.Fatal("company choice remained on the overview")
		}
	}
}

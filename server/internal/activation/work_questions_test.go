package activation

import "testing"

// Run the same full suite of production and staging checks for questions.
func init() {
	capabilityCases = append(capabilityCases, struct{ key, setting string }{
		"portal-work-questions", "PORTAL_WORK_QUESTIONS_FLAG",
	})
}

func TestQuestionsNeedTheirOwnSwitch(t *testing.T) {
	checkWorkSwitch(t, "portal-work-questions", "PORTAL_WORK_QUESTIONS_FLAG")
}

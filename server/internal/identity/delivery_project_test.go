package identity

import (
	"strings"
	"testing"
)

func TestOperatorOverviewDeliveryInProject(t *testing.T) {
	q, _ := deliveryPageFixture(t)
	q.release(t, q.claim(t), "ready")
	q.release(t, q.claim(t), "ready")
	fixtureExec(t, q.owner, archiveListedProject, proposalRequestID)
	triageSignIn(t, q.browserFixture, "fixture-reviewer", "operator-workspace", "operator")
	for lang, action := range map[string]string{"en": "Check delivery", "da": "Tjek levering"} {
		overview := mustPage(t, q.browserFixture, overviewPath+lang)
		expectText(t, overview, progressOperatorPath+"?lang="+lang+"#work-delivery", ">"+action+"</a>")
		page := mustPage(t, q.browserFixture, progressOperatorPath+"?lang="+lang)
		if strings.Count(page, `class="project-next"`) != 1 || strings.Count(page, `id="work-delivery"`) != 1 {
			t.Fatal("expected one project step and a single delivery destination")
		}
		expectText(t, page, `class="button" href="#work-delivery">`+action+"</a>")
	}
	flags := deliveryFlags()
	delete(flags, "portal-work-delivery")
	setEligibilityFlags(t, q.browserFixture, flags)
	for _, path := range []string{overviewPath + "en", progressOperatorPath + "?lang=en"} {
		if strings.Contains(mustPage(t, q.browserFixture, path), "work-delivery") {
			t.Fatal("delivery visible with the switch off")
		}
	}
}

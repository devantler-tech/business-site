package identity

// cspell:words spørgsmålet

import (
	"errors"
	"strings"
	"testing"
)

func TestWorkReviewQuestionClassAtCommit(t *testing.T) {
	for _, tc := range classFixtures() {
		t.Run(string(tc.class), func(t *testing.T) {
			key := tc.key
			q := tc.setup(t)
			ctx := t.Context()
			setEligibilityFlags(t, q.browserFixture, questionFlags())
			l := q.claim(t)
			if l == nil || l.Class != tc.class {
				t.Fatal("wrong class")
			}
			p := deliveryClient(t, q)
			event := askFixture(t, q, l, "Which heading should we keep?")
			for _, action := range []string{"resume", "answer"} {
				attempt := func() error {
					if action == "resume" {
						return q.svc.resumeQuestion(ctx, q.operator, l.Request, event, nil)
					}
					return q.svc.answerQuestion(ctx, p, l.Request, event, projectFeedback{Answer: "answer", Details: "Keep the second heading."}, nil)
				}
				setEligibilityFlags(t, q.browserFixture, without(questionFlags(), key))
				if err := attempt(); !errors.Is(err, ErrDenied) {
					t.Fatalf("%s allowed with %s disabled: %v", action, key, err)
				}
				checkClassAtCommit(t, q, questionFlags(), key, action, attempt)
			}
			if err := q.svc.answerQuestion(ctx, p, l.Request, event, projectFeedback{Answer: "answer", Details: "Keep the first heading."}, nil); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestOperatorOverviewQuestionInProject(t *testing.T) {
	q, _, event := questionMailFixture(t, "en")
	fixtureExec(t, q.owner, archiveListedProject, proposalRequestID)
	if err := q.svc.answerQuestion(t.Context(), deliveryClient(t, q), proposalRequestID, event, projectFeedback{Answer: "maintainer"}, nil); err != nil {
		t.Fatal(err)
	}
	triageSignIn(t, q.browserFixture, "fixture-reviewer", "operator-workspace", "operator")
	for lang, action := range map[string]string{"en": "Review question", "da": "Se spørgsmålet"} {
		page := mustPage(t, q.browserFixture, progressOperatorPath+"?lang="+lang)
		expectText(t, page, `class="button" href="#work-questions">`+action+"</a>")
		if strings.Count(page, `class="project-next"`) != 1 || strings.Count(page, `id="work-questions"`) != 1 {
			t.Fatal("expected one step and one question thread")
		}
		overview := mustPage(t, q.browserFixture, overviewPath+lang)
		expectText(t, overview, progressOperatorPath+"?lang="+lang+"#work-questions", ">"+action+"</a>")
	}
	setEligibilityFlags(t, q.browserFixture, deliveryFlags())
	for _, path := range []string{overviewPath + "en", progressOperatorPath + "?lang=en"} {
		if strings.Contains(mustPage(t, q.browserFixture, path), "work-questions") {
			t.Fatal("question visible with its switch off")
		}
	}
}

package identity

// cspell:words forslaget tabindex

import (
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestWorkReviewSuggestionSingleNextStep(t *testing.T) {
	r, p := newSuggestion(t)
	readySuggestion(t, r, p)
	b := r.browserFixture
	suggestionCustomer(b, p)
	for lang, label := range map[string]string{"en": "Review the suggestion", "da": "Se forslaget"} {
		body := mustPage(t, b, progressCustomerPath+"?lang="+lang)
		step := customerProjectStep(t, body)
		if strings.Count(step, `class="button`) != 1 || !strings.Contains(step, `href="#work-suggestions">`+label+"</a>") || strings.Count(body, `id="work-suggestions"`) != 1 {
			t.Fatalf("no single link to the ready preview in %s", lang)
		}
		expectText(t, body, `class="project-pane" tabindex="-1" id="work-suggestions"`)
	}
	setEligibilityFlags(t, b, deliveryFlags())
	if strings.Contains(mustPage(t, b, progressCustomerPath+"?lang=en"), "work-suggestions") {
		t.Fatal("suggestion tab survived switch-off")
	}
}

// Reproduce the gap between a scoped history read and the last SDK check.
// History is separate from direct answers on a suggestion's own lease.
func TestWorkLeaseSuggestionHistoryRechecksQuestionSwitch(t *testing.T) {
	r, p := newSuggestion(t)
	suggestionChoice(t, r, p, 0, "enable", "")
	lease := buildSuggestion(t, r)
	ctx, cancel, call, err := r.svc.beginWork(t.Context(), r.worker, admitted)
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	read := func(entry string) error {
		flags := suggestionFlags()
		flags["portal-work-questions"] = questionFlags()["portal-work-questions"]
		setEligibilityFlags(t, r.browserFixture, flags)
		_, err := call.attempt(ctx, func(pgx.Tx) (*workLease, error) {
			if !r.svc.questionsReady(ctx) {
				t.Fatal("question switch already closed")
			}
			lease.Suggestion.History = []string{entry}
			setEligibilityFlags(t, r.browserFixture, suggestionFlags())
			return lease, nil
		})
		return err
	}
	if err := read("request: Update the opening hours."); err != nil {
		t.Fatal(err)
	}
	if err := read("answer: Which day? Friday."); !errors.Is(err, ErrDenied) {
		t.Fatal("returned earlier answers after switch-off", err)
	}
}

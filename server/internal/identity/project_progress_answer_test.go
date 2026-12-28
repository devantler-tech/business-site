package identity

// cspell:words svar modtaget rettes rigtig rigtigt fint aftalen projektets allerede svaret nye tekst kunden spørge igen ventede projekt

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
)

const progressCustomerPath = "/portal/requests/" + proposalRequestID

// waitingProject is an ordered project with a signed-in customer and operator. The
// operator gets email, and the order's own emails have been sent.
type waitingProject struct {
	*browserFixture
	test               *testing.T
	mail               *fakeMailer
	customer, operator *http.Client
}

func waitingProjectFixture(t *testing.T) waitingProject {
	t.Helper()
	b, m := operatorMailFixture(t)
	placeInvoiceOrder(t, b)
	customer := b.client
	operator := triageSignIn(t, b, "answer-operator", "operator-workspace", "operator")
	setFixtureHandoffProgress(t, b, true)
	deliverFixtureMail(t, b, m)
	return waitingProject{browserFixture: b, test: t, mail: m, customer: customer, operator: operator}
}

// publish shares or corrects a status as the operator.
func (p waitingProject) publish(stage projectProgressStage, note, link string) {
	p.test.Helper()
	p.client = p.operator
	form := progressChoiceForm(p.test, p.browserFixture, stage)
	form.Set("note", note)
	form.Set("link", link)
	postProgressAction(p.test, p.browserFixture, "progress", form)
}

// ask shares a status with what it needs.
func (p waitingProject) ask(stage projectProgressStage) {
	p.test.Helper()
	form := url.Values{}
	setProgressStage(form, stage)
	p.publish(stage, form.Get("note"), form.Get("link"))
}

func (p waitingProject) operatorSees(lang string) string {
	p.test.Helper()
	p.client = p.operator
	_, section, _ := strings.Cut(mustPage(p.test, p.browserFixture, progressOperatorPath+"?lang="+lang), `id="project-progress"`)
	return section
}

func (p waitingProject) customerSees(lang string) string {
	p.test.Helper()
	p.client = p.customer
	_, section, _ := strings.Cut(mustPage(p.test, p.browserFixture, progressCustomerPath+"?lang="+lang), `id="project-progress"`)
	section, _, _ = strings.Cut(section, "</section>")
	return section
}

// form is the customer's form, filled in.
func (p waitingProject) form(lang, outcome, details string) url.Values {
	p.test.Helper()
	form := workNativeForm(p.test, p.customerSees(lang), "progress-answer")
	form.Set("outcome", outcome)
	form.Set("details", details)
	return form
}

// send posts an answer as the customer and returns the page that refuses it.
func (p waitingProject) send(form url.Values, want int) string {
	p.test.Helper()
	p.client = p.customer
	status, page, header := p.request(http.MethodPost, progressCustomerPath+"/progress-answer", form, p.site.URL)
	if status != want {
		p.test.Fatalf("the answer returned %d, want %d", status, want)
	}
	if location := header.Get("Location"); want == http.StatusSeeOther && location != progressCustomerPath+"?lang="+form.Get("lang")+"#project-progress" {
		p.test.Fatalf("the answer leads to %q", location)
	}
	return page
}

func (p waitingProject) answers() int {
	p.test.Helper()
	var count int
	if err := p.pool.QueryRow(p.test.Context(), `SELECT count(*) FROM portal_project_progress_answers`).Scan(&count); err != nil {
		p.test.Fatal(err)
	}
	return count
}

// TestTheCustomerAnswersWhenTheProjectWaits answers both statuses in both languages. The
// answer is saved once, changes nothing else, and stays readable.
func TestTheCustomerAnswersWhenTheProjectWaits(t *testing.T) {
	boundary := map[string]string{
		"en": "It does not change the project’s status, the price or the agreement.",
		"da": "Det ændrer ikke projektets status, prisen eller aftalen.",
	}
	received := map[string]string{"en": "Answer received", "da": "Svar modtaget"}
	for _, tc := range []struct {
		name, lang       string
		stage            projectProgressStage
		outcome, details string
		label, status    string
	}{
		{"a question in English", "en", progressAwaitInput, "answer", "Every day\r\nfrom <b>8</b> to 16", "", "Waiting for your input"},
		{"a question in Danish", "da", progressAwaitInput, "answer", strings.Repeat("🌊", 1000), "", "Vi afventer dit svar"},
		{"a review that is right in English", "en", progressReadyReview, "looks-right", "", "It looks right", "Ready for review"},
		{"a review that is right in Danish", "da", progressReadyReview, "looks-right", "Rigtig fint", "Det ser rigtigt ud", "Klar til gennemgang"},
		{"a change in English", "en", progressReadyReview, "change", "Use the blue logo", "Please change something", "Ready for review"},
		{"a change in Danish", "da", progressReadyReview, "change", "Brug det blå logo", "Noget skal rettes", "Klar til gennemgang"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := waitingProjectFixture(t)
			p.ask(tc.stage)
			if seen := p.customerSees(tc.lang); !strings.Contains(seen, boundary[tc.lang]) || strings.Contains(seen, received[tc.lang]) {
				t.Fatalf("the form does not say what an answer changes: %s", seen)
			}
			if strings.Contains(p.operatorSees(tc.lang), "/progress-answer") {
				t.Fatal("the operator is offered the customer's form")
			}
			form := p.form(tc.lang, tc.outcome, tc.details)
			for range 2 { // Sending the form twice saves one answer.
				p.send(form, http.StatusSeeOther)
			}
			if saved := p.answers(); saved != 1 {
				t.Fatalf("saved %d answers", saved)
			}
			text := strings.NewReplacer("\r\n", "\n", "<", "&lt;", ">", "&gt;").Replace(tc.details)
			assertAnswer := func(page string) {
				t.Helper()
				if strings.Count(page, received[tc.lang]) != 1 ||
					text != "" && strings.Count(page, text) != 1 ||
					tc.label != "" && !strings.Contains(page, `<p class="project-status-text">`+tc.label+`</p>`) ||
					strings.Count(page, "<strong>"+tc.status+"</strong> <time") != 1 {
					t.Fatalf("the answer is not shown once below its status: %s", page)
				}
			}
			seen := p.customerSees(tc.lang)
			assertAnswer(seen)
			if strings.Contains(seen, "<form") {
				t.Fatal("the customer is asked again after the answer")
			}
			assertAnswer(p.operatorSees(tc.lang))
			// A different second answer changes nothing, and its text is given back.
			second := url.Values{}
			for field := range form {
				second.Set(field, form.Get(field))
			}
			second.Set("details", "A second thought")
			title := map[string]string{"en": "You have already answered", "da": "Du har allerede svaret"}[tc.lang]
			expectText(t, p.send(second, http.StatusConflict), title, "A second thought", "?lang="+tc.lang+"#project-progress")
			// The answer stays with its status after the project moves on.
			p.publish(progressInProgress, "", "")
			assertAnswer(p.customerSees(tc.lang))
			p.send(form, http.StatusSeeOther)
			if saved := p.answers(); saved != 1 {
				t.Fatalf("saved %d answers", saved)
			}
			var revision int64
			if err := p.pool.QueryRow(t.Context(), `SELECT max(revision) FROM portal_project_progress`).Scan(&revision); err != nil || revision != 2 {
				t.Fatalf("an answer changed the status: %d %v", revision, err)
			}
		})
	}
}

// TestAnAnswerBelongsToTheTextTheCustomerSaw corrects a question while the customer writes.
func TestAnAnswerBelongsToTheTextTheCustomerSaw(t *testing.T) {
	for lang, words := range map[string][]string{
		"en": {"Your answer was not sent", "Read what is new first", "Your text"},
		"da": {"Dit svar blev ikke sendt", "Læs det nye først", "Din tekst"},
	} {
		t.Run(lang, func(t *testing.T) {
			p := waitingProjectFixture(t)
			p.publish(progressAwaitInput, "Which opening hours?", "")
			early := p.form(lang, "answer", "From 8 to 16")
			p.publish(progressAwaitInput, "Which opening hours in July?", "")
			expectText(t, p.send(early, http.StatusConflict), append(words, "From 8 to 16", progressCustomerPath+"?lang="+lang+"#project-progress")...)
			if p.answers() != 0 {
				t.Fatal("an answer to the old question was saved")
			}

			p.client = p.operator
			correction := progressChoiceForm(t, p.browserFixture, progressAwaitInput)
			p.send(p.form(lang, "answer", "From 9 to 15"), http.StatusSeeOther)
			var version int64
			if err := p.pool.QueryRow(t.Context(), `SELECT note_version FROM portal_project_progress_answers`).Scan(&version); err != nil || version != 2 {
				t.Fatalf("the answer belongs to version %d, want 2: %v", version, err)
			}
			// The question stays as the customer answered it.
			correction.Set("note", "Which opening hours in August?")
			p.client = p.operator
			if status, _, _ := p.request(http.MethodPost, progressOperatorPath+"/progress", correction, p.site.URL); status != http.StatusConflict {
				t.Fatalf("a correction after the answer returned %d", status)
			}
			page := p.operatorSees(lang)
			if strings.Contains(page, `name="stage" value="awaiting-input"`) || strings.Contains(page, "August") {
				t.Fatal("the operator can change a question that was answered")
			}
			expectText(t, page, map[string]string{"en": "Choose another status first if you want to ask again.", "da": "Vælg en anden status først, hvis du vil spørge igen."}[lang])
			// The next question takes its own answer.
			p.publish(progressInProgress, "", "")
			p.publish(progressAwaitInput, "Which opening hours in August?", "")
			p.send(p.form(lang, "answer", "From 10 to 14"), http.StatusSeeOther)
			if seen := p.customerSees(lang); p.answers() != 2 || !strings.Contains(seen, "From 9 to 15") || !strings.Contains(seen, "From 10 to 14") {
				t.Fatal("the customer cannot read both answers")
			}
		})
	}
}

// TestAnEarlierStatusWithoutATextTakesAnAnswer covers a status from before the texts existed.
func TestAnEarlierStatusWithoutATextTakesAnAnswer(t *testing.T) {
	p := waitingProjectFixture(t)
	p.ask(progressAwaitInput)
	fixtureExec(t, migrationDB(t), `DELETE FROM portal_project_progress_notes`)
	p.send(p.form("en", "answer", "The blue logo"), http.StatusSeeOther)
	expectText(t, p.customerSees("en"), "Answer received", "The blue logo")
}

// TestAnAnswerFitsItsStatus refuses the answer to a review for a question, and the reverse.
func TestAnAnswerFitsItsStatus(t *testing.T) {
	p := waitingProjectFixture(t)
	p.ask(progressAwaitInput)
	p.send(p.form("en", "looks-right", ""), http.StatusConflict)
	p.ask(progressReadyReview)
	p.send(p.form("en", "answer", "The blue logo"), http.StatusConflict)
	if p.answers() != 0 {
		t.Fatal("an answer to another kind of status was saved")
	}
}

// TestAProjectThatNoLongerWaitsTakesNoAnswer sends a form that was opened before the
// project moved on.
func TestAProjectThatNoLongerWaitsTakesNoAnswer(t *testing.T) {
	order := func(statement string) func(waitingProject) {
		return func(p waitingProject) {
			fixtureExec(p.test, migrationDB(p.test), statement+` FROM portal_orders WHERE request_id=$1`, proposalRequestID)
		}
	}
	for name, change := range map[string]func(waitingProject){
		"another status": func(p waitingProject) { p.publish(progressInProgress, "", "") },
		"delivered": func(p waitingProject) {
			p.client = p.operator
			recordDelivery(p.test, p.browserFixture, "complete")
		},
		"closed":    order(`INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject) SELECT request_id,client_id,'fixture','operator'`),
		"withdrawn": order(`INSERT INTO portal_order_withdrawals(order_id,client_issuer,client_subject) SELECT id,'fixture','client'`),
		"completed": order(`INSERT INTO portal_order_completions(order_id,operator_issuer,operator_subject) SELECT id,'fixture','operator'`),
	} {
		t.Run(name, func(t *testing.T) {
			p := waitingProjectFixture(t)
			p.ask(progressReadyReview)
			form := p.form("en", "change", "Use the blue logo")
			change(p)
			if strings.Contains(p.customerSees("en"), "/progress-answer") {
				t.Fatal("the customer is still asked for an answer")
			}
			expectText(t, p.send(form, http.StatusConflict), "Your answer was not sent", "Use the blue logo")
			if p.answers() != 0 {
				t.Fatal("the answer was saved")
			}
		})
	}
	t.Run("switched off", func(t *testing.T) {
		p := waitingProjectFixture(t)
		p.ask(progressAwaitInput)
		form := p.form("en", "answer", "The blue logo")
		setFixtureHandoffProgress(t, p.browserFixture, false)
		p.send(form, http.StatusNotFound)
	})
}

func TestAnotherWorkspaceSeesAndSendsNoAnswer(t *testing.T) {
	p := waitingProjectFixture(t)
	p.ask(progressAwaitInput)
	form := p.form("en", "answer", "A private answer")
	other := triageSignIn(t, p.browserFixture, "other-answer-customer", "other-answer-workspace", "client")
	form.Set("csrf_token", p.csrf("/portal/"))
	assertHidden := func() {
		t.Helper()
		p.client = other
		if status, page, _ := p.request(http.MethodGet, progressCustomerPath, nil, ""); status != http.StatusNotFound || strings.Contains(page, "A private answer") {
			t.Fatal("another workspace could open the project", status)
		}
		if status, page, _ := p.request(http.MethodPost, progressCustomerPath+"/progress-answer", form, p.site.URL); status != http.StatusNotFound || strings.Contains(page, "opening hours") {
			t.Fatal("another workspace could answer", status)
		}
	}
	assertHidden()
	if p.answers() != 0 {
		t.Fatal("another workspace's answer was saved")
	}
	p.send(p.form("en", "answer", "A private answer"), http.StatusSeeOther)
	assertHidden()
	// The operator reads the answer but cannot give one.
	p.client = p.operator
	form.Set("csrf_token", p.csrf(progressOperatorPath))
	if status, _, _ := p.request(http.MethodPost, progressCustomerPath+"/progress-answer", form, p.site.URL); status != http.StatusForbidden || p.answers() != 1 {
		t.Fatal("the operator could answer for the customer", status)
	}
}

// TestTheOperatorIsEmailedOnceAboutAnAnswer also drops the email that asks the customer
// for what they have just answered.
func TestTheOperatorIsEmailedOnceAboutAnAnswer(t *testing.T) {
	for stage, outcome := range map[projectProgressStage]string{progressAwaitInput: "answer", progressReadyReview: "looks-right"} {
		t.Run(string(stage), func(t *testing.T) {
			p := waitingProjectFixture(t)
			p.ask(stage)
			p.send(p.form("en", outcome, "Fictional answer about the menu"), http.StatusSeeOther)
			for range 2 {
				deliverFixtureMail(t, p.browserFixture, p.mail)
			}
			count := 0
			for _, message := range p.mail.messages() {
				if strings.HasPrefix(message.ID, "progress-") {
					t.Errorf("the customer is still asked: %q", message.Subject)
				}
				if message.Subject != "En kunde har svaret i et projekt" {
					continue
				}
				count++
				if want := "Et projekt ventede på en kunde, og kunden har nu svaret. Log ind i portalen for at se mere.\n\n" +
					p.site.URL + "/portal/operator/requests/" + proposalRequestID + "?lang=da\n"; message.To != operatorFixtureAddress || message.Body != want {
					t.Errorf("the operator got %q at %s", message.Body, message.To)
				}
			}
			if count != 1 {
				t.Fatalf("%d emails, want 1", count)
			}
		})
	}
}

// TestAnAssignedAgentReadsTheAnswers has the same rules as the answer to a delivery.
func TestAnAssignedAgentReadsTheAnswers(t *testing.T) {
	p := waitingProjectFixture(t)
	p.ask(progressAwaitInput)
	p.send(p.form("en", "answer", "Fictional opening hours"), http.StatusSeeOther)
	p.ask(progressReadyReview)
	p.send(p.form("en", "looks-right", ""), http.StatusSeeOther)
	const unassigned = "BBBBBBBBBBBBBBBBBBBBBBBBBB"
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief)
 VALUES($1,'other-answer-workspace',$1,'app','Fictional project','Fictional brief')`, unassigned)
	fixtureExec(t, owner, `INSERT INTO portal_project_progress(request_id,client_id,revision,submission_key,stage,operator_issuer,operator_subject)
 VALUES($1,'other-answer-workspace',1,$2,'awaiting-input','fixture','operator')`, unassigned, secret())
	fixtureExec(t, owner, `INSERT INTO portal_project_progress_answers(request_id,client_id,revision,note_version,outcome,details)
 VALUES($1,'other-answer-workspace',1,0,'answer','Fictional answer from another workspace')`, unassigned)
	subject := customeridentity.DexSubject(fixtureAgentAudience, "")
	policy, err := json.Marshal([]any{map[string]any{
		"issuer": p.f.issuer, "subject": subject, "grants": []string{agentProjectFeedbackRead}, "feedback_requests": []string{proposalRequestID},
	}})
	if err != nil || p.svc.LinkAgents(t.Context(), fixtureAgentAudience, string(policy)) != nil {
		t.Fatal("the agent could not be assigned to the project")
	}
	token := fixtureAgentToken(t, p.browserFixture, subject)
	read := func(id string) (int, string) {
		t.Helper()
		status, body, _ := agentRequest(t, p.browserFixture, p.site.Client(), http.MethodGet, operatorAPIRoot+"/projects/"+id+"/feedback", token)
		return status, body
	}
	status, body := read(proposalRequestID)
	var response agentProjectFeedbackResponse
	if err := json.Unmarshal([]byte(body), &response); status != http.StatusOK || err != nil || response.Feedback != nil || len(response.Answers) != 2 {
		t.Fatalf("the assigned agent got %d %s", status, body)
	}
	if review, question := response.Answers[0], response.Answers[1]; review.Status != progressReadyReview || review.Outcome != "looks-right" || review.Details != "" ||
		question.Status != progressAwaitInput || question.Outcome != "answer" || question.Details != "Fictional opening hours" || question.ReceivedAt.IsZero() {
		t.Fatalf("the assigned agent got %s", body)
	}
	if status, body := read(unassigned); status != http.StatusForbidden || strings.Contains(body, "Fictional") {
		t.Fatalf("an unassigned project returned %d %s", status, body)
	}
	fixtureExec(t, owner, `INSERT INTO portal_workspaces(id) SELECT client_id FROM portal_requests WHERE id=$1 ON CONFLICT DO NOTHING`, proposalRequestID)
	fixtureExec(t, owner, `INSERT INTO portal_workspace_settings(workspace_id,closed_at) SELECT client_id,now() FROM portal_requests WHERE id=$1
 ON CONFLICT(workspace_id) DO UPDATE SET closed_at=excluded.closed_at`, proposalRequestID)
	if status, body := read(proposalRequestID); status != http.StatusOK || strings.TrimSpace(body) != `{"feedback":null}` {
		t.Fatalf("a closed workspace returned %d %s", status, body)
	}
}

// TestAnAnswerNeedsWhatTheStatusAsksFor reads the form without a project.
func TestAnAnswerNeedsWhatTheStatusAsksFor(t *testing.T) {
	for _, tc := range []struct {
		name, outcome, details string
		change                 func(url.Values)
		valid                  bool
	}{
		{"an answer", "answer", "The blue logo", nil, true},
		{"no answer", "answer", " \r\n ", nil, false},
		{"an answer at the limit", "answer", strings.Repeat("a\r\n", 500), nil, true},
		{"an answer that is too long", "answer", strings.Repeat("a", 1001), nil, false},
		{"it looks right", "looks-right", "", nil, true},
		{"a change", "change", "Use the blue logo", nil, true},
		{"a change without a text", "change", "", nil, false},
		{"no choice", "", "Use the blue logo", nil, false},
		{"an answer to a delivery", "works", "", nil, false},
		{"no status", "answer", "The blue logo", func(form url.Values) { form.Del("expected_revision") }, false},
		{"a wrong version", "answer", "The blue logo", func(form url.Values) { form.Set("expected_note", "-1") }, false},
		{"two answers", "answer", "The blue logo", func(form url.Values) { form.Add("details", "The red logo") }, false},
		{"an unknown field", "answer", "The blue logo", func(form url.Values) { form.Set("price", "0") }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			form := url.Values{"expected_revision": {"1"}, "expected_note": {"1"}, "outcome": {tc.outcome}, "details": {tc.details}}
			if tc.change != nil {
				tc.change(form)
			}
			r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader(form.Encode()))
			if err != nil {
				t.Fatal(err)
			}
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if _, valid := parseProgressAnswer(r); valid != tc.valid {
				t.Fatalf("valid = %t, want %t", valid, tc.valid)
			}
		})
	}
	t.Run("the customer reads what is missing", func(t *testing.T) {
		p := waitingProjectFixture(t)
		p.ask(progressReadyReview)
		expectText(t, p.send(p.form("en", "change", ""), http.StatusBadRequest), "Check your answer", "Back to the project")
		expectText(t, p.send(p.form("da", "answer", strings.Repeat("a", 1001)), http.StatusBadRequest), "Kontrollér dit svar", strings.Repeat("a", 1001))
	})
}

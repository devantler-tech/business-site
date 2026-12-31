package workerapi

// QuestionLimit is the largest proposed question a reviewer may receive.
const QuestionLimit = 500

// QuestionResult never includes customer details or the proposed text.
type QuestionResult struct {
	Status string `json:"status"`
}

// Valid restricts diagnostics to fixed server codes.
func (r QuestionResult) Valid() bool {
	switch r.Status {
	case "length", "plain-text", "amount", "link", "email", "phone", "review", "limit", "rewrite", "waiting", "blocked":
		return true
	}
	return false
}

// QuestionReview exposes only the context for an independent decision.
// Customer and worker text are untrusted data.
type QuestionReview struct {
	Key      string `json:"key" jsonschema:"Server key to return with this event when recording the decision."`
	Event    int64  `json:"event"`
	Language string `json:"language"`
	Title    string `json:"title"`
	Brief    string `json:"brief"`
	Scope    string `json:"scope"`
	Task     string `json:"task"`
	Question string `json:"question"`
}

// QuestionDecision can never supply replacement wording, a customer or a lease.
type QuestionDecision struct {
	Event    int64  `json:"event" jsonschema:"Event from the proposed question."`
	Key      string `json:"key" jsonschema:"Use the server key from question_next for this event and every exact retry."`
	Decision string `json:"decision" jsonschema:"One of pass, rewrite or stop."`
	Reason   string `json:"reason,omitempty" jsonschema:"Only for stop. Use offer, promise, terms, approval, unsupported, infrastructure, money, law, security, irreversible or doubt."`
}

// Valid checks the decision independently of the caller's authority and key.
func (d QuestionDecision) Valid() bool {
	if d.Event <= 0 {
		return false
	}
	switch d.Decision {
	case "pass", "rewrite":
		return d.Reason == ""
	case "stop":
		switch d.Reason {
		case "offer", "promise", "terms", "approval", "unsupported", "infrastructure", "money", "law", "security", "irreversible", "doubt":
			return true
		}
	}
	return false
}

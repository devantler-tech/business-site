package workerapi

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ReceiptDomain keeps a delivery signature from being used for anything else.
const ReceiptDomain = "portal-delivery-v1."

// Receipt records what the release system saw for one lease. The release system
// signs it. The worker can carry it, never make it. The portal compares the
// signed bytes with this declaration order.
type Receipt struct {
	Item             string `json:"item"`
	Class            string `json:"class"`
	Fence            int64  `json:"fence"`
	Event            int64  `json:"event"`
	Worker           string `json:"worker"`
	Issued           int64  `json:"issued"`
	Reference        string `json:"reference"`
	Head             string `json:"head"`
	Author           string `json:"author"`
	ChecksPassed     string `json:"checksPassed"`
	Reviewer         string `json:"reviewer"`
	Approved         string `json:"approved"`
	Deployed         string `json:"deployed"`
	URL              string `json:"url"`
	AcceptancePassed string `json:"acceptancePassed"`
	RequestSHA256    string `json:"requestSHA256"`
	PageSHA256       string `json:"pageSHA256"`
	SummaryEN        string `json:"summaryEN"`
	SummaryDA        string `json:"summaryDA"`
}

// Sign returns the receipt in the form that the portal accepts.
func (r Receipt) Sign(key ed25519.PrivateKey) string {
	data, _ := json.Marshal(r) // Strings and numbers always encode.
	encode := base64.RawURLEncoding.EncodeToString
	body := encode(data)
	return body + "." + encode(ed25519.Sign(key, []byte(ReceiptDomain+body)))
}

// ValidSummary reports whether a customer can be shown the text: one short line of
// plain words. The signer and the portal must agree, or a signed delivery stays open.
func ValidSummary(text string) bool {
	return text != "" && strings.TrimSpace(text) == text && utf8.RuneCountInString(text) <= 180 &&
		!strings.ContainsAny(text, "<>:/@\\") && !strings.ContainsFunc(text, func(r rune) bool {
		return !unicode.IsPrint(r) || r == utf8.RuneError
	})
}

// Actor names an account without showing it. The portal and the release system
// must name the same account in the same way.
func Actor(issuer, subject string) string {
	return hash(strconv.Quote(issuer) + strconv.Quote(subject))
}

// RequestDigest binds the acceptance test to exactly the text the worker
// received, including the accepted scope or the maintenance task. Notes cannot
// redefine it.
func (l Lease) RequestDigest() string {
	fields := []string{l.CustomerTitle, l.CustomerBrief, l.Scope, l.Deliverables, l.TaskKind, l.Task, l.Instruction}
	if problem := l.DeliveryProblem; problem != nil {
		fields = append(fields, "delivery-problem", strconv.FormatInt(problem.Event, 10), problem.Details)
	}
	if len(l.CustomerAnswers) > 0 {
		fields = append(fields, "customer-answers")
		fields = append(fields, l.CustomerAnswers...)
	}
	if task := l.Suggestion; task != nil {
		fields = append(fields, task.Project, task.Step, task.Preview, task.Reference, task.Goals)
		if task.Automatic {
			fields = append(fields, "automatic")
		}
		fields = append(fields, task.History...)
	}
	body, _ := json.Marshal(fields) // A slice of strings always encodes.
	return hash(string(body))
}

func hash(input string) string {
	sum := sha256.Sum256([]byte(input))
	return hex.EncodeToString(sum[:])
}

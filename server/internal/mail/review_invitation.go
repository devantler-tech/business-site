package mail

import (
	"context"
	"encoding/json"
	"errors"
	"net/mail"
	"regexp"
	"strings"
)

var reviewReference = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// ErrReviewInvitationRefused means SMTP did not accept the review trigger.
var ErrReviewInvitationRefused = errors.New("mail: review invitation refused")

// ValidReviewInvitationAddress admits only a bare inbox at Trustpilot's
// Automatic Feedback Service domain.
func ValidReviewInvitationAddress(address string) bool {
	return plainAddress(address) && strings.HasSuffix(address, "@invite.trustpilot.com")
}

func plainAddress(address string) bool {
	parsed, err := mail.ParseAddress(address)
	return err == nil && parsed.Name == "" && parsed.Address == address && len(address) <= 254
}

// SendReviewInvitation submits one Automatic Feedback Service trigger. Only
// Trustpilot receives the SMTP envelope. The customer is named by email in
// the structured payload so transactional messages never reach that inbox.
func (s *Sender) SendReviewInvitation(ctx context.Context, address, recipient, reference, locale string) error {
	// The locale selects the review page. Trustpilot uses the template ID for
	// the email language. These are its standard service invitation templates.
	templateID := map[string]string{
		"da-DK": "59ce4b6c47b6c302701f7070",
		"en-GB": "59b5216816d43907c47445e2",
	}[locale]
	recipient, err := DeliveryAddress(recipient)
	if err != nil || !ValidReviewInvitationAddress(address) || recipient == address ||
		!reviewReference.MatchString(reference) || templateID == "" {
		return errors.New("mail: invalid review invitation")
	}
	fields := struct {
		Recipient string `json:"recipientEmail"`
		Reference string `json:"referenceId"`
		Locale    string `json:"locale"`
		Template  string `json:"templateId"`
	}{recipient, reference, locale, templateID}
	payload, err := json.Marshal(fields)
	if err != nil {
		return errors.New("mail: cannot format review invitation")
	}
	body := `<script type="application/json+trustpilot">` + string(payload) + `</script>`
	err = s.submit(ctx, Message{
		To: address, ID: "review-" + reference, Subject: "Devantler Tech review invitation trigger", Body: body,
	}, textPart("text/html", body))
	if err != nil && !errors.Is(err, ErrDeliveryUnconfirmed) {
		return ErrReviewInvitationRefused
	}
	return err
}

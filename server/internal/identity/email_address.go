package identity

// cspell:words adresse blåbærgård bogstaver mailudbyder orden

import (
	"errors"
	"net/url"
	"strings"

	"github.com/devantler-tech/business-site/server/internal/mail"
)

// contactEmail admits a bare address that we can send email to.
func contactEmail(email string) bool {
	_, err := emailAddress(email)
	return err == nil
}

// emailAddress returns the form of an address that email providers accept.
// mail.ErrAddressLetters means it has letters such as "ø" before the @.
func emailAddress(email string) (string, error) {
	if !contactText(email, 254, true) || email != strings.TrimSpace(email) {
		return "", ErrDenied
	}
	return mail.DeliveryAddress(email)
}

// deliveryEmail is what other services get for a saved address: the form they can send
// to, or the address as it is when there is none.
func deliveryEmail(email string) string {
	if delivery, err := emailAddress(email); err == nil {
		return delivery
	}
	return email
}

// emailCorrection says how to correct an address, or reports that it can be used.
func emailCorrection(input, email string) (contactFieldError, bool) {
	_, err := emailAddress(email)
	switch {
	case err == nil:
		return contactFieldError{}, false
	case errors.Is(err, mail.ErrAddressLetters):
		return contactFieldError{
			input,
			"We can’t send email to an address with letters such as æ, ø or å before the @. Use another address, or ask your email provider for one without them. After the @, they are fine.",
			"Vi kan ikke sende til en adresse med bogstaver som æ, ø eller å før @. Brug en anden adresse, eller bed din mailudbyder om en uden dem. Efter @ er de i orden.",
		}, true
	default:
		return contactFieldError{input, "Enter a valid email address, for example name@example.com.", "Skriv en gyldig e-mailadresse, for eksempel navn@example.com."}, true
	}
}

// optionalEmailErrors corrects an address in a field that may be empty.
func optionalEmailErrors(input, email string) []contactFieldError {
	correction, wrong := emailCorrection(input, email)
	if email == "" || !wrong {
		return nil
	}
	if _, err := emailAddress(email); errors.Is(err, mail.ErrAddressLetters) {
		correction.EN += " You can also leave the field empty."
		correction.DA += " Du kan også lade feltet stå tomt."
	} else {
		correction.EN = "Enter a valid email address, or leave the field empty."
		correction.DA = "Skriv en gyldig e-mailadresse, eller lad feltet stå tomt."
	}
	return []contactFieldError{correction}
}

// submittedEmail is the address in a form's email field, with its domain as people write
// it. Chrome sends the ASCII name of a domain such as "blåbærgård.example".
func submittedEmail(form url.Values) string { return mail.ReadableAddress(form.Get("email")) }

// confirmsEmail reports whether a verified address is the saved one. Only the spelling of
// a domain with letters such as "ø" may differ.
func confirmsEmail(verified, saved string) bool {
	return deliveryEmail(verified) == deliveryEmail(saved)
}

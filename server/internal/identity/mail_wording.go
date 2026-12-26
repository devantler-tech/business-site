package identity

import "time"

// cspell:words spørgsmål skriv

// danishTime is a moment in a customer's email as local Danish time. The
// withdrawal receipt proves a date (Consumer Contracts Act, section 20 a), so a
// UTC time could name the day before. The offset tells the two 02:30s of the
// last Sunday in October apart.
func danishTime(at time.Time, lang string) string {
	zone := "Danish time"
	if lang == "da" {
		zone = "dansk tid"
	}
	local := at.In(copenhagen)
	return local.Format("2006-01-02 15:04") + " (" + zone + ", " + local.Format("UTC-07:00") + ")"
}

// mailContact says where to write, because the emails come from an address that
// is not meant for replies.
func mailContact(lang string) string {
	if lang == "da" {
		return "Har du spørgsmål, så skriv til ned@devantler.tech."
	}
	return "Questions? Write to ned@devantler.tech."
}

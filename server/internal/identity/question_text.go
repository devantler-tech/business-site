package identity

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/devantler-tech/business-site/server/internal/workerapi"
)

// Match currency codes rather than every three-letter abbreviation near
// a number. The common words ALL, NOK, TOP and TRY require capitals.
const questionCurrency = `(?:ALL|NOK|TOP|TRY|(?i:kr|AED|AFN|AMD|ANG|AOA|ARS|AUD|AWG|AZN|` +
	`BAM|BBD|BDT|BGN|BHD|BIF|BMD|BND|BOB|BRL|BSD|BTN|BWP|BYN|BZD|CAD|CDF|CHF|CLP|CNY|COP|CRC|CUP|CVE|CZK|` +
	`DJF|DKK|DOP|DZD|EGP|ERN|ETB|EUR|FJD|FKP|GBP|GEL|GHS|GIP|GMD|GNF|GTQ|GYD|HKD|HNL|HTG|HUF|IDR|ILS|INR|IQD|IRR|ISK|` +
	`JMD|JOD|JPY|KES|KGS|KHR|KMF|KPW|KRW|KWD|KYD|KZT|LAK|LBP|LKR|LRD|LSL|LYD|MAD|MDL|MGA|MKD|MMK|MNT|MOP|MRU|MUR|MVR|MWK|MXN|MYR|MZN|` +
	`NAD|NGN|NIO|NPR|NZD|OMR|PAB|PEN|PGK|PHP|PKR|PLN|PYG|QAR|RON|RSD|RUB|RWF|SAR|SBD|SCR|SDG|SEK|SGD|SHP|SLE|SOS|SRD|SSP|STN|SYP|SZL|` +
	`THB|TJS|TMT|TND|TTD|TWD|TZS|UAH|UGX|USD|UYU|UZS|VED|VES|VND|VUV|WST|XAF|XCD|XCG|XOF|XPF|YER|ZAR|ZMW|ZWG))`

var (
	questionMarkup = regexp.MustCompile("(?i)[<>*`\\[\\]]|~~|_[^_]+_|&(?:lt|gt|#\\w+);|^ *(?:#{1,6}|[-+]) +")
	questionEmail  = regexp.MustCompile(`(?i)mailto:|[\pL\pN._%+-]\p{Zs}*[@＠]\p{Zs}*[\pL\pN]`)
	questionLink   = regexp.MustCompile(`(?i)://|(?:https?|ftp|tel):|www[.。．]|[\pL\pN][.。．]\pL{2,}`)
	questionPhone  = regexp.MustCompile(`\p{Nd}(?:[\p{Zs}()+.-]*\p{Nd}){6}`)
	questionAmount = regexp.MustCompile(`(?:\p{Sc}|(?:^|[^\pL])` + questionCurrency + `\.?)\p{Zs}*[-+−]?\pN|` +
		`\pN\p{Zs}*(?:\p{Sc}|` + questionCurrency + `(?:$|[^\pL]))`)
)

// This only screens the format. A separate reviewer must reject a price,
// a promised date, an offer, changed terms or the wrong language.
func questionRefusal(question string) string {
	switch {
	case strings.TrimSpace(question) == "" || utf8.RuneCountInString(question) > workerapi.QuestionLimit:
		return "length"
	case strings.ContainsFunc(question, func(r rune) bool { return r == utf8.RuneError || !unicode.IsGraphic(r) }):
		return "plain-text"
	case questionMarkup.MatchString(question):
		return "plain-text"
	case questionEmail.MatchString(question):
		return "email"
	case questionLink.MatchString(question):
		return "link"
	case questionAmount.MatchString(question):
		return "amount"
	case questionPhone.MatchString(question):
		return "phone"
	}
	return ""
}

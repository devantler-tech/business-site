package identity

// cspell:words tidligere længere ændres udført

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

var paceAfterWithdrawal = map[string]struct{ none, earlier, started string }{
	"da": {"Du har ikke længere en Pace-aftale. Din aftale om hosting og eventuelle øvrige tilvalg ændres ikke.", "Din tidligere Pace-aftale gælder.", "Du betaler for det arbejde i Pace, der er udført"},
	"en": {"You no longer have a Pace agreement. Your agreement for hosting and any other add-ons does not change.", "Your previous Pace agreement applies.", "You pay for the Pace work done"},
}

func TestPaceWithdrawalReceiptSaysWhichPaceApplies(t *testing.T) {
	for lang, want := range paceAfterWithdrawal {
		for _, started := range []bool{false, true} {
			for _, earlier := range []bool{false, true} {
				_, body := paceWithdrawalMail("Slow Pace", "order", "Fictional Buyer", time.Now(), started, earlier, lang)
				if strings.Contains(body, want.none) == earlier || strings.Contains(body, want.earlier) != earlier || strings.Contains(body, want.started) != started {
					t.Errorf("%s started=%t earlier=%t: %s", lang, started, earlier, body)
				}
			}
		}
	}
}

func TestPaceBeforeAWithdrawnChange(t *testing.T) {
	withdrawn, month := time.Now(), time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC)
	change := func(addon string, at *time.Time) orderPaceChange {
		return orderPaceChange{Addon: addon, Withdrawn: at, EffectiveMonth: month}
	}
	original := []orderAddon{{ID: "pace-slow", Kind: "monthly", Quantity: 1, UnitMinor: 50000}}
	for name, tc := range map[string]struct {
		addons  []orderAddon
		changes []orderPaceChange
		want    bool
	}{
		"first Pace":                        {nil, []orderPaceChange{change("pace-slow", nil)}, false},
		"Pace in the original order":        {original, []orderPaceChange{change("pace-fast", nil)}, true},
		"an earlier change":                 {nil, []orderPaceChange{change("pace-slow", nil), change("pace-fast", nil)}, true},
		"the earlier change was withdrawn":  {nil, []orderPaceChange{change("pace-slow", &withdrawn), change("pace-fast", nil)}, false},
		"the original Pace was ended first": {original, []orderPaceChange{change(endPaceID, nil), change("pace-fast", nil)}, false},
	} {
		o := projectOrder{Addons: tc.addons, PaceChanges: tc.changes}
		if got := o.hasPaceBefore(len(tc.changes) - 1); got != tc.want {
			t.Errorf("%s: earlier Pace = %t, want %t", name, got, tc.want)
		}
	}
}

func TestWithdrawingFromTheFirstPaceLeavesNone(t *testing.T) {
	for lang, want := range paceAfterWithdrawal {
		b, _ := orderWithCheckoutPace(t)
		completeFixtureOrder(t)
		if count := startedPaceChoices(t, b); count != 1 {
			t.Fatalf("agreements = %d, want the Pace from checkout", count)
		}
		_, form, found := strings.Cut(mustPage(t, b, invoicePacePath+"?lang="+lang), `action="`+invoicePacePath+`/pace-change/withdrawal"`)
		if !found {
			t.Fatal("the customer cannot withdraw from Pace")
		}
		form, _, _ = strings.Cut(form, "</form>")
		fields := url.Values{"lang": {lang}, "confirmation": {"yes"}, "name": {"Fictional Buyer"}}
		for _, field := range []string{"csrf_token", "order", "change"} {
			fields.Set(field, hostingFormField(t, form, field))
		}
		if status, _, _ := b.request(http.MethodPost, invoicePacePath+"/pace-change/withdrawal", fields, b.site.URL); status != http.StatusSeeOther {
			t.Fatalf("withdrawal returned %d", status)
		}
		var receipt string
		if err := b.pool.QueryRow(t.Context(), `SELECT mail_body FROM portal_pace_withdrawals`).Scan(&receipt); err != nil ||
			!strings.Contains(receipt, want.none) || strings.Contains(receipt, want.earlier) {
			t.Errorf("%s: the receipt names a Pace agreement the customer does not have: %v %s", lang, err, receipt)
		}
		if gross := monthCharge(t, b, currentMonth(time.Now()).AddDate(0, 1, 0)); gross != 17400 {
			t.Errorf("%s: the next month charged %d, want hosting and statistics only", lang, gross)
		}
	}
}

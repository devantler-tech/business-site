package identity

// cspell:words juli længere ophører ændres

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

var noPaceLeft = map[string]string{
	"da": "Du har ikke længere en Pace-aftale. Din aftale om hosting og eventuelle øvrige tilvalg ændres ikke.",
	"en": "You no longer have a Pace agreement. Your agreement for hosting and any other add-ons does not change.",
}

// The receipt must name the Pace that billing uses after the withdrawal.
func TestPaceAfterAWithdrawalFollowsBilling(t *testing.T) {
	now := time.Date(2027, 4, 10, 12, 0, 0, 0, time.UTC)
	month := func(m time.Month) time.Time { return time.Date(2027, m, 1, 0, 0, 0, 0, time.UTC) }
	change := func(addon string, starts time.Month) orderPaceChange {
		return orderPaceChange{Addon: addon, EffectiveMonth: month(starts)}
	}
	gone := change("pace-slow", 2)
	gone.Withdrawn = &now
	withdrawnEnd := change(endPaceID, 5)
	withdrawnEnd.Withdrawn = &now
	original := []orderAddon{{ID: "pace-slow", Kind: "monthly", Quantity: 1, UnitMinor: 50000}}
	slow, none := [2]string{"Your Slow Pace agreement applies.", "Din aftale om Slow Pace gælder."}, [2]string{noPaceLeft["en"], noPaceLeft["da"]}
	fast, ended := [2]string{"Your Fast Pace agreement applies.", "Din aftale om Fast Pace gælder."}, [2]string{"You no longer have a Pace agreement.", "Du har ikke længere en Pace-aftale."}
	fastMay := [2]string{"Your Fast Pace agreement applies from May 2027.", "Din aftale om Fast Pace gælder fra maj 2027."}
	slowMarch := [2]string{"Your Slow Pace agreement applies from March 2027.", "Din aftale om Slow Pace gælder fra marts 2027."}
	with := func(note, later [2]string) [2]string { return [2]string{note[0] + later[0], note[1] + later[1]} }
	endsMay, endsJuly := [2]string{" Pace ends from May 2027.", " Pace ophører fra maj 2027."}, [2]string{" Pace ends from July 2027.", " Pace ophører fra juli 2027."}
	mediumJuly := [2]string{" Medium Pace starts in July 2027.", " Medium Pace starter i juli 2027."}
	for name, tc := range map[string]struct {
		addons  []orderAddon
		changes []orderPaceChange
		index   int
		last    time.Month
		want    [2]string
	}{
		"first Pace, running":                {nil, []orderPaceChange{change("pace-slow", 4)}, 0, 0, none},
		"first Pace, not started":            {nil, []orderPaceChange{change("pace-slow", 5)}, 0, 0, none},
		"Pace in the original order":         {original, []orderPaceChange{change("pace-fast", 4)}, 0, 0, slow},
		"an earlier change":                  {nil, []orderPaceChange{change("pace-slow", 2), change("pace-fast", 5)}, 1, 0, slow},
		"the earlier change was withdrawn":   {nil, []orderPaceChange{gone, change("pace-fast", 4)}, 1, 0, none},
		"the original Pace was ended first":  {original, []orderPaceChange{change(endPaceID, 3), change("pace-fast", 4)}, 1, 0, none},
		"a newer Pace is running":            {nil, []orderPaceChange{change("pace-slow", 2), change("pace-fast", 4)}, 0, 0, fast},
		"a newer Pace starts next month":     {nil, []orderPaceChange{change("pace-slow", 4), change("pace-fast", 5)}, 0, 0, fastMay},
		"a newer Pace is ended at its start": {nil, []orderPaceChange{change("pace-slow", 4), change("pace-fast", 5), change(endPaceID, 5)}, 0, 0, none},
		"hosting ends before the newer Pace": {nil, []orderPaceChange{change("pace-slow", 4), change("pace-fast", 5)}, 0, 4, none},
		"the same Pace was bought again":     {nil, []orderPaceChange{change("pace-slow", 1), change(endPaceID, 2), change("pace-slow", 3)}, 0, 0, slowMarch},
		"Pace was ended after the change":    {nil, []orderPaceChange{change("pace-slow", 2), change("pace-fast", 4), change(endPaceID, 4)}, 1, 0, none},
		"hosting ends before the change":     {nil, []orderPaceChange{change("pace-slow", 2), change("pace-fast", 5)}, 1, 4, with(slow, endsMay)},
		"Pace ends in a later month":         {nil, []orderPaceChange{change("pace-slow", 2), change("pace-fast", 4), change(endPaceID, 5)}, 1, 0, with(slow, endsMay)},
		"the end was withdrawn too":          {nil, []orderPaceChange{change("pace-slow", 2), change("pace-fast", 4), withdrawnEnd}, 1, 0, slow},
		"hosting ends in a later month":      {original, []orderPaceChange{change("pace-fast", 4)}, 0, 6, with(slow, endsJuly)},
		"another Pace starts later":          {nil, []orderPaceChange{change("pace-slow", 2), change("pace-fast", 4), change("pace-medium", 7)}, 1, 0, with(slow, mediumJuly)},
		"hosting ends before another Pace":   {nil, []orderPaceChange{change("pace-slow", 2), change("pace-fast", 4), change("pace-medium", 7)}, 1, 6, with(slow, endsJuly)},
		"a newer Pace starts and ends":       {nil, []orderPaceChange{change("pace-slow", 4), change("pace-fast", 5), change(endPaceID, 7)}, 0, 0, with(fastMay, endsJuly)},
		"Pace ends and another starts":       {nil, []orderPaceChange{change("pace-slow", 2), change("pace-fast", 4), change(endPaceID, 5), change("pace-medium", 7)}, 1, 0, with(with(slow, endsMay), mediumJuly)},
		"Pace ends before hosting does":      {nil, []orderPaceChange{change("pace-slow", 2), change("pace-fast", 4), change(endPaceID, 5)}, 1, 8, with(slow, endsMay)},
		"hosting has ended":                  {nil, []orderPaceChange{change("pace-slow", 2), change("pace-fast", 3)}, 1, 3, ended},
	} {
		o := projectOrder{Collection: "invoice", Addons: tc.addons, PaceChanges: tc.changes}
		if tc.last != 0 {
			o.End = &orderEnd{LastMonth: month(tc.last)}
		}
		for i, lang := range []string{"en", "da"} {
			if got := o.paceNoteWithout(tc.index, now, lang); got != tc.want[i] {
				t.Errorf("%s (%s): %q, want %q", name, lang, got, tc.want[i])
			}
		}
		if tc.changes[tc.index].Withdrawn != nil {
			t.Errorf("%s: asking about a withdrawal recorded one", name)
		}
	}
}

func TestWithdrawingFromTheFirstPaceLeavesNone(t *testing.T) {
	for lang, want := range noPaceLeft {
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
			!strings.Contains(receipt, want) {
			t.Errorf("%s: the receipt names a Pace agreement the customer does not have: %v %s", lang, err, receipt)
		}
		if gross := monthCharge(t, b, currentMonth(time.Now()).AddDate(0, 1, 0)); gross != 17400 {
			t.Errorf("%s: the next month charged %d, want hosting and statistics only", lang, gross)
		}
	}
}

package identity

// cspell:words begyndte

import (
	"net/http"
	"strings"
	"testing"
)

func TestPaceReceiptWhenHostingEndsBeforePaceStarts(t *testing.T) {
	b, _, clock, renewal, _ := orderedCardPaceFixture(t)
	if !strings.Contains(mustPage(t, b, invoicePacePath+"?lang=en"), "Slow Pace starts in ") {
		t.Fatal("the receipt did not announce the planned start")
	}
	form := clientEndForm(t, b, "en", monthPeriod(*clock))
	if status, _, _ := b.request(http.MethodPost, clientEndPath, form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("ending monthly billing returned %d", status)
	}
	for _, day := range []int{-1, 1} {
		*clock = renewal.AddDate(0, 0, day)
		for lang, notes := range map[string][3]string{
			"en": {"Monthly billing ends", "Slow Pace starts in ", "Slow Pace started in "},
			"da": {"Månedlig betaling slutter", "Slow Pace starter i ", "Slow Pace begyndte i "},
		} {
			page := mustPage(t, b, invoicePacePath+"?lang="+lang)
			if !strings.Contains(page, notes[0]) || strings.Contains(page, notes[1]) || strings.Contains(page, notes[2]) {
				t.Errorf("%s on %s: the receipt promises Pace after hosting ends", lang, monthPeriod(*clock))
			}
			if !strings.Contains(page, "/pace-change/withdrawal") {
				t.Errorf("%s: the customer lost the right to withdraw", lang)
			}
		}
	}
}

func TestPaceReceiptAfterEndingPaceThenStatistics(t *testing.T) {
	b, current := invoicePaceFixture(t)
	submitPaceChange(t, b, paceInvoiceForm(t, b, endPaceID))
	form, _ := addonEndForm(t, b, "statistics")
	page := mustPage(t, b, invoicePacePath+"?lang=en")
	if !strings.Contains(page, "Your monthly total from then is 174 DKK") {
		t.Fatal("the total after ending only Pace should include statistics")
	}
	if status, _, _ := b.request(http.MethodPost, invoicePacePath+"/addon-end", form, b.site.URL); status != http.StatusSeeOther {
		t.Fatalf("ending statistics returned %d", status)
	}
	next := current.AddDate(0, 1, 0)
	if amount := monthCharge(t, b, next); amount != 9900 {
		t.Fatalf("expected hosting alone, got %d", amount)
	}
	for lang, labels := range map[string][2]string{
		"en": {"Monthly amount from ", "Your monthly total from then is "},
		"da": {"Månedsbeløb fra ", "Den samlede månedspris fra da af er "},
	} {
		page := mustPage(t, b, invoicePacePath+"?lang="+lang)
		if !strings.Contains(page, labels[0]+monthPeriod(next)+"</dt><dd>99 DKK") || !strings.Contains(page, labels[1]+"99 DKK") {
			t.Errorf("%s: both monthly totals should show hosting alone", lang)
		}
	}
}

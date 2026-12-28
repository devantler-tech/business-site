package identity

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestAmountsHaveAThousandsSeparator(t *testing.T) {
	for _, tt := range []struct {
		amount int64
		da, en string
	}{
		{0, "0 DKK", "0 DKK"},
		{75, "75 DKK", "75 DKK"},
		{999, "999 DKK", "999 DKK"},
		{1000, "1.000 DKK", "1,000 DKK"},
		{36000, "36.000 DKK", "36,000 DKK"},
		{123456, "123.456 DKK", "123,456 DKK"},
		{1234567, "1.234.567 DKK", "1,234,567 DKK"},
		{-500, "-500 DKK", "-500 DKK"},
		{-123456, "-123.456 DKK", "-123,456 DKK"},
	} {
		if da, en := dkk("da", tt.amount), dkk("en", tt.amount); da != tt.da || en != tt.en {
			t.Errorf("%d became %q and %q, want %q and %q", tt.amount, da, en, tt.da, tt.en)
		}
	}
	for _, tt := range []struct {
		minor  int64
		da, en string
	}{{5, "0,05 DKK", "0.05 DKK"}, {-50, "-0,50 DKK", "-0.50 DKK"}, {100050, "1.000,50 DKK", "1,000.50 DKK"}, {300000, "3.000 DKK", "3,000 DKK"}} {
		if da, en := dkkMinor("da", tt.minor), dkkMinor("en", tt.minor); da != tt.da || en != tt.en {
			t.Errorf("%d øre became %q and %q, want %q and %q", tt.minor, da, en, tt.da, tt.en)
		}
	}
}

// TestPeopleReadNoPlainAmount fails when a page or an email writes an amount without
// dkk. discountLine is an invoice line, which stays as it is recorded.
func TestPeopleReadNoPlainAmount(t *testing.T) {
	plain := regexp.MustCompile(`(?:\}\}|%d|, 10\) \+ ") ?DKK`)
	files, err := filepath.Glob("*_mail.go")
	if err != nil || len(files) < 5 {
		t.Fatalf("found %d files with emails: %v", len(files), err)
	}
	for _, name := range append(files, "billing_end_confirmation.go", "pace_agreement.go", "pace_choice.go", "proposal.go", "web/portal.html", "web/requests.html", "web/triage.html", "web/work-review.html") {
		source, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for number, line := range strings.Split(string(source), "\n") {
			if found := plain.FindString(line); found != "" {
				t.Errorf("%s:%d writes an amount as %q; use dkk", name, number+1, found)
			}
		}
	}
}

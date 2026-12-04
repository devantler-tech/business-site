package runtimeapp

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/identity"
)

func TestIntroductionCalendarAdmitsCompletePrivatePolicy(t *testing.T) {
	const valid = `{
 "version":1,"origin":"https://calendar.example.test","ownedCalendar":"/calendar/owned/",
 "accountId":"portal-id","principalId":"operator-id","username":"fixture-user","password":"fixture-password",
 "accessProofStart":"2000-03-29T21:15:00Z","accessProofEnd":"2000-03-29T21:30:00Z",
 "policy":{"horizonDays":7,"slotStepMinutes":30,"weeklyCapacityMinutes":120,"leadMinutes":0,
 "bufferBeforeMinutes":0,"bufferAfterMinutes":0,"cancellationMinutes":0,"cancellationTermsVersion":"example-v1"}
}`
	for _, trial := range []struct {
		name, text string
		mode       os.FileMode
		valid      bool
	}{
		{"complete", valid, 0o600, true},
		{"missing explicit duration", strings.Replace(valid, `"leadMinutes":0,`, "", 1), 0o600, false},
		{"unbounded duration", strings.Replace(valid, `"slotStepMinutes":30`, `"slotStepMinutes":999999999`, 1), 0o600, false},
		{"unknown field", strings.Replace(valid, `"version":1`, `"version":1,"unexpected":true`, 1), 0o600, false},
		{"unconfined mode", valid, 0o644, false},
	} {
		t.Run(trial.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "calendar.json")
			if err := os.WriteFile(file, []byte(trial.text), trial.mode); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(file, trial.mode); err != nil {
				t.Fatal(err)
			}
			foundation := identity.New(nil, nil, nil)
			err := configureIntroductionCalendar(t.Context(), foundation, file)
			if trial.valid && err != nil {
				t.Fatal("complete private calendar settings were refused", err)
			}
			if !trial.valid && !errors.Is(err, ErrConfig) {
				t.Fatal("the invalid private calendar configuration was accepted")
			}
		})
	}
}

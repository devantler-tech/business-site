package runtimeapp

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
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

	const personalAvailability = `"personalAvailability":{
 "username":"fixture-delegate","password":"fixture-delegate-password",
 "calendars":[
  {"origin":"https://p123-caldav.icloud.com","collection":"/calendars/first/"},
  {"origin":"https://p124-caldav.icloud.com","collection":"/calendars/second/"}
 ]
}`
	linking := strings.Replace(valid, `"version":1,`, `"version":2,`+personalAvailability+",", 1)
	const secondICloud = `,
  {"origin":"https://p124-caldav.icloud.com","collection":"/calendars/second/"}`
	apple := strings.Replace(personalAvailability, secondICloud, "", 1)
	google := fixtureGoogleCalendar(t)
	mixed := strings.Replace(valid, `"version":1,`, `"version":3,`+apple+","+google+",", 1)
	for _, trial := range []struct {
		name, text string
		mode       os.FileMode
		valid      bool
	}{
		{"complete", valid, 0o600, true},
		{"both selected calendar collections", linking, 0o600, true},
		{"v2 requires both sources", strings.Replace(valid, `"version":1`, `"version":2`, 1), 0o600, false},
		{"one source refused", strings.Replace(linking, secondICloud, "", 1), 0o600, false},
		{"duplicate source refused", strings.Replace(linking, `p124-caldav.icloud.com","collection":"/calendars/second/`, `p123-caldav.icloud.com","collection":"/calendars/first/`, 1), 0o600, false},
		{"unrelated destination refused", strings.Replace(linking, "p124-caldav.icloud.com", "calendar.example.test", 1), 0o600, false},
		{"apple suffix is exact", strings.Replace(linking, "p124-caldav.icloud.com", "p124-caldav.icloud.com.example.test", 1), 0o600, false},
		{"v1 refuses personal settings", strings.Replace(linking, `"version":2`, `"version":1`, 1), 0o600, false},
		{"one iCloud and one Google calendar", mixed, 0o600, true},
		{"v3 requires iCloud", strings.Replace(mixed, apple+",", "", 1), 0o600, false},
		{"v3 requires Google", strings.Replace(mixed, google+",", "", 1), 0o600, false},
		{"v3 requires exactly one iCloud", strings.Replace(mixed, apple, personalAvailability, 1), 0o600, false},
		{"v3 rejects invalid Google credentials", strings.Replace(mixed, "https://oauth2.googleapis.com/token", "https://outside.example.invalid/token", 1), 0o600, false},
		{"v2 refuses Google alongside two Apple calendars", strings.Replace(linking, `"version":2,`, `"version":2,`+google+",", 1), 0o600, false},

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

func fixtureGoogleCalendar(t *testing.T) string {
	t.Helper()
	certificate := httptest.NewTLSServer(nil)
	t.Cleanup(certificate.Close)
	key, err := x509.MarshalPKCS8PrivateKey(certificate.TLS.Certificates[0].PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	privateKey := strconv.Quote(string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key})))
	return `"googleAvailability":{"calendarId":"fictional@example.invalid","serviceAccount":{"type":"service_account",` +
		`"client_email":"fixture@testing.iam.gserviceaccount.com","token_uri":"https://oauth2.googleapis.com/token",` +
		`"private_key_id":"test-key","private_key":` + privateKey + "}}"
}

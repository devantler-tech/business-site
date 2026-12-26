package caldav

// cspell:words VEVENT VTODO VALARM CALNAME allprop novalue multiget propstat getetag multistatus

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/booking"
)

const iCloudFixturePath = "/calendars/selected/"
const iCloudFixtureHref = iCloudFixturePath + "event.ics"
const iCloudFixtureTag = "&quot;version-1&quot;"

func TestICloudReadsMovedAndAllDayOccurrencesFromStableInventory(t *testing.T) {
	coverage := booking.Interval{
		Start: time.Date(2027, 3, 27, 21, 0, 0, 0, time.UTC),
		End:   time.Date(2027, 3, 29, 1, 0, 0, 0, time.UTC),
	}
	const expanded = "BEGIN:VCALENDAR\nVERSION:2.0\n" +
		"BEGIN:VEVENT\nRECURRENCE-ID:20270120T190000Z\nDTSTART:20270327T223000Z\nDTEND:20270327T230000Z\nEND:VEVENT\n" +
		"BEGIN:VEVENT\nRECURRENCE-ID;VALUE=DATE:20270328\nDTSTART:20270327T230000Z\nDTEND:20270328T220000Z\nEND:VEVENT\n" +
		"BEGIN:VEVENT\nDTSTART:20270328T223000Z\nDTEND:20270328T230000Z\nTRANSP:TRANSPARENT\nEND:VEVENT\n" +
		"BEGIN:VEVENT\nDTSTART:20270328T230000Z\nDTEND:20270328T233000Z\nSTATUS:CANCELLED\nEND:VEVENT\nEND:VCALENDAR\n"
	fixture := newTransportFixture(t, selectedCalendarHost)
	fixture.handler = func(w http.ResponseWriter, r *http.Request) {
		payload, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error("read synthetic request")
		}
		switch request := fixture.requests.Load(); request {
		case 1, 3:
			var syncQuery iCloudSyncRequest
			if xml.Unmarshal(payload, &syncQuery) != nil || syncQuery.Level != 1 || r.Header.Get("Depth") != "0" ||
				strings.Contains(string(payload), "calendar-data") || strings.Contains(string(payload), "time-range") {
				t.Error("inventory must request only collection metadata without a date filter")
			}
			switch {
			case request == 1 && syncQuery.Token == "":
				writeICloudFixture(w, "fictional-token", iCloudFixtureRow("https://"+selectedCalendarHost+iCloudFixtureHref, iCloudFixtureTag, ""))
			case request == 3 && syncQuery.Token == "fictional-token":
				writeICloudFixture(w, "fictional-token", "")
			default:
				t.Error("inventory token did not bind the final check")
			}
		case 2:
			var query iCloudMultiGet
			if xml.Unmarshal(payload, &query) != nil || len(query.Hrefs) != 1 || query.Hrefs[0] != iCloudFixtureHref ||
				query.Props.Data.Expand.Start != "20270327T210000Z" || query.Props.Data.Expand.End != "20270329T010000Z" ||
				strings.Contains(string(payload), "time-range") || strings.Contains(string(payload), "allprop") ||
				!strings.Contains(string(payload), "RECURRENCE-ID") ||
				!strings.Contains(string(payload), `name="RRULE" novalue="yes"`) || strings.Contains(string(payload), "SUMMARY") ||
				strings.Contains(string(payload), "ATTENDEE") {
				t.Error("expansion must use the exact inventory and timing fields only")
			}
			writeICloudFixture(w, "", iCloudFixtureRow(iCloudFixtureHref, iCloudFixtureTag, expanded))
		default:
			t.Error("unexpected calendar operation")
		}
	}
	client := selectedTransportClient(t, fixture)
	client.iCloud = true
	snapshot, err := client.busy(t.Context(), coverage)
	moved := booking.Interval{Start: time.Date(2027, 3, 27, 22, 30, 0, 0, time.UTC), End: time.Date(2027, 3, 27, 23, 0, 0, 0, time.UTC)}
	allDay := booking.Interval{Start: moved.End, End: time.Date(2027, 3, 28, 22, 0, 0, 0, time.UTC)}
	if err != nil || !snapshot.Complete || snapshot.Coverage != coverage || len(snapshot.Busy) != 2 ||
		snapshot.Busy[0] != moved || snapshot.Busy[1] != allDay || fixture.requests.Load() != 3 {
		t.Fatalf("moved occurrence and spring DST day must block exactly their covered intervals: %+v, %v", snapshot, err)
	}
}

func TestICloudReadsEntriesUnderEquivalentAddresses(t *testing.T) {
	const event = "BEGIN:VCALENDAR\nVERSION:2.0\nBEGIN:VEVENT\nDTSTART:20270327T211500Z\nDTEND:20270327T213000Z\nEND:VEVENT\nEND:VCALENDAR\n"
	const plain = iCloudFixturePath + "event@example.test.ics"
	const encoded = iCloudFixturePath + "event%40example.test.ics"
	itself := iCloudFixtureRow(iCloudFixturePath, iCloudFixtureTag, "")
	withoutVersion := strings.Replace(itself, "200 OK", "404 Not Found", 1)
	for _, trial := range []struct{ name, listed, returned, itself string }{
		{"encoded name", encoded, encoded, ""},
		{"name encoded only in the listing", encoded, plain, ""},
		{"public name with the default port", "https://caldav.icloud.com:443" + encoded, plain, ""},
		{"selected host with the default port", "https://" + selectedCalendarHost + ":443" + plain, encoded, ""},
		{"collection listed beside its event", encoded, encoded, itself},
		{"collection listed without a version", encoded, encoded, withoutVersion},
	} {
		t.Run(trial.name, func(t *testing.T) {
			fixture := newTransportFixture(t, selectedCalendarHost)
			fixture.handler = func(w http.ResponseWriter, r *http.Request) {
				switch fixture.requests.Load() {
				case 1:
					writeICloudFixture(w, "fictional-token", trial.itself+iCloudFixtureRow(trial.listed, iCloudFixtureTag, ""))
				case 2:
					var query iCloudMultiGet
					if xml.NewDecoder(r.Body).Decode(&query) != nil || len(query.Hrefs) != 1 || query.Hrefs[0] != plain {
						t.Errorf("the event must be requested by its plain path: %v", query.Hrefs)
					}
					writeICloudFixture(w, "", iCloudFixtureRow(trial.returned, iCloudFixtureTag, event))
				default:
					writeICloudFixture(w, "fictional-token", trial.itself)
				}
			}
			snapshot, err := iCloudFixtureHour(t, fixture)
			if err != nil || !snapshot.Complete || len(snapshot.Busy) != 1 || fixture.requests.Load() != 3 {
				t.Fatalf("an equivalent address must stay readable: %+v, %v (%s)", snapshot, err, FreeBusyFailure(err))
			}
		})
	}
}

func TestICloudRejectsPartialOrUnscopedAvailability(t *testing.T) {
	const stable = "fictional-token"
	const withoutToken = "final reply without a token"
	const event = "BEGIN:VCALENDAR\nVERSION:2.0\nBEGIN:VEVENT\nDTSTART:20270327T211500Z\nDTEND:20270327T213000Z\nEND:VEVENT\nEND:VCALENDAR\n"
	row := iCloudFixtureRow(iCloudFixtureHref, iCloudFixtureTag, "")
	projection := iCloudFixtureRow(iCloudFixtureHref, iCloudFixtureTag, event)
	itself := iCloudFixtureRow(iCloudFixturePath, iCloudFixtureTag, "")
	for _, trial := range []struct {
		name       string
		token      string
		listing    string
		projection string
		delta      string
		calls      int32
		failure    string
	}{
		{"initial token missing", "", row, projection, "", 1, "calendar listing empty or invalid"},
		{"empty selected collection", stable, "", "", "", 1, "calendar listing empty or invalid"},
		{"foreign collection", stable, iCloudFixtureRow("/calendars/other/event.ics", iCloudFixtureTag, ""), projection, "", 1, "entry address unexpected"},
		{"foreign origin", stable, iCloudFixtureRow("https://unrelated.example"+iCloudFixtureHref, iCloudFixtureTag, ""), projection, "", 1, "entry host unexpected"},
		{"encoded separator", stable, iCloudFixtureRow(iCloudFixturePath+"nested%2F"+"event.ics", iCloudFixtureTag, ""), projection, "", 1, "entry address unexpected"},
		{"encoded parent directory", stable, iCloudFixtureRow(iCloudFixturePath+"%2E%2E", iCloudFixtureTag, ""), projection, "", 1, "entry address unexpected"},
		{"doubly encoded name", stable, iCloudFixtureRow(iCloudFixturePath+"event%2540.ics", iCloudFixtureTag, ""), projection, "", 1, "entry address unexpected"},
		{"another port", stable, iCloudFixtureRow("https://"+selectedCalendarHost+":8443"+iCloudFixtureHref, iCloudFixtureTag, ""), projection, "", 1, "entry host unexpected"},
		{"one object under two spellings", stable, iCloudFixtureRow(iCloudFixturePath+"a%40b.ics", iCloudFixtureTag, "") + iCloudFixtureRow(iCloudFixturePath+"a@b.ics", iCloudFixtureTag, ""), projection, "", 1, "calendar listing empty or invalid"},
		{"only the collection itself", stable, iCloudFixtureRow(iCloudFixturePath, iCloudFixtureTag, ""), projection, "", 1, "calendar listing empty or invalid"},
		{"encoded separator in the collection", stable, iCloudFixtureRow("/calendars%2F"+"selected/event.ics", iCloudFixtureTag, ""), projection, "", 1, "entry address unexpected"},
		{"collection row reports a truncated listing", stable, row + strings.Replace(itself, "200 OK", "507 Insufficient Storage", 1), projection, "", 1, "entry status unexpected"},
		{"collection row reports an error", stable, row + strings.Replace(itself, "</D:propstat>", "<D:error/></D:propstat>", 1), projection, "", 1, "entry status unexpected"},
		{"collection row reports a truncated final check", stable, row, projection, strings.Replace(itself, "200 OK", "507 Insufficient Storage", 1), 3, "calendar changed during the check"},
		{"duplicate object", stable, row + row, projection, "", 1, "calendar listing empty or invalid"},
		{"truncated sync", stable, row + "<D:response><D:href>" + iCloudFixturePath + "</D:href><D:status>HTTP/1.1 507 Insufficient Storage</D:status></D:response>", projection, "", 1, "entry status unexpected"},
		{"missing multiget object", stable, row, "", "", 2, "event set mismatch"},
		{"revision changed", stable, row, iCloudFixtureRow(iCloudFixtureHref, "&quot;version-2&quot;", event), "", 2, "calendar changed during the check"},
		{"provider returned an unexpanded recurrence marker", stable, row, iCloudFixtureRow(iCloudFixtureHref, iCloudFixtureTag, strings.Replace(event, "END:VEVENT", "RRULE:\nEND:VEVENT", 1)), "", 2, "event recurrence not expanded"},
		{"provider returned event content", stable, row, iCloudFixtureRow(iCloudFixtureHref, iCloudFixtureTag, strings.Replace(event, "END:VEVENT", "SUMMARY:fictional sensitive data\nEND:VEVENT", 1)), "", 2, "event field unexpected"},
		{"provider left an all-day value unconverted", stable, row, iCloudFixtureRow(iCloudFixtureHref, iCloudFixtureTag, strings.Replace(event, "DTSTART:20270327T211500Z", "DTSTART;VALUE=DATE:20270327", 1)), "", 2, "event time not usable as UTC"},
		{"provider omitted the end of a converted event", stable, row, iCloudFixtureRow(iCloudFixtureHref, iCloudFixtureTag, strings.Replace(event, "DTEND:20270327T213000Z\n", "", 1)), "", 2, "event start or end unusable"},
		{"provider returned a nominal day without a UTC end", stable, row, iCloudFixtureRow(iCloudFixtureHref, iCloudFixtureTag, strings.Replace(event, "DTEND:20270327T213000Z", "DURATION:P1D", 1)), "", 2, "event start or end unusable"},
		{"weak version", stable, iCloudFixtureRow(iCloudFixtureHref, "W/"+iCloudFixtureTag, ""), projection, "", 1, "entry version unexpected"},
		{"provider withheld event timing", stable, row, row, "", 2, "event timing missing or repeated"},
		{"provider returned unreadable timing", stable, row, iCloudFixtureRow(iCloudFixtureHref, iCloudFixtureTag, "fictional sensitive data"), "", 2, "event timing unreadable"},
		{"provider returned another object", stable, row, iCloudFixtureRow(iCloudFixturePath+"other.ics", iCloudFixtureTag, event), "", 2, "event set mismatch"},
		{"provider returned another component", stable, row, iCloudFixtureRow(iCloudFixtureHref, iCloudFixtureTag, strings.ReplaceAll(event, "VEVENT", "VTODO")), "", 2, "event component unexpected"},
		{"calendar name included", stable, row, iCloudFixtureRow(iCloudFixtureHref, iCloudFixtureTag, strings.Replace(event, "VERSION:2.0", "VERSION:2.0\nX-WR-CALNAME:fictional", 1)), "", 2, "event field unexpected"},
		{"second calendar appended", stable, row, iCloudFixtureRow(iCloudFixtureHref, iCloudFixtureTag, strings.Replace(event, "END:VCALENDAR\n", "END:VCALENDAR\nBEGIN:VCALENDAR\nVERSION:2.0\nEND:VCALENDAR\n", 1)), "", 2, "event timing unreadable"},
		{"unknown status", stable, row, iCloudFixtureRow(iCloudFixtureHref, iCloudFixtureTag, strings.Replace(event, "END:VEVENT", "STATUS:FICTIONAL\nEND:VEVENT", 1)), "", 2, "event field unexpected"},
		{"alarm included", stable, row, iCloudFixtureRow(iCloudFixtureHref, iCloudFixtureTag, strings.Replace(event, "END:VEVENT", "BEGIN:VALARM\nEND:VALARM\nEND:VEVENT", 1)), "", 2, "event component unexpected"},
		{"local recurrence identity", stable, row, iCloudFixtureRow(iCloudFixtureHref, iCloudFixtureTag, strings.Replace(event, "END:VEVENT", "RECURRENCE-ID:20270327T211500\nEND:VEVENT", 1)), "", 2, "event time not usable as UTC"},
		{"zero duration", stable, row, iCloudFixtureRow(iCloudFixtureHref, iCloudFixtureTag, strings.Replace(event, "DTEND:20270327T213000Z", "DURATION:PT0S", 1)), "", 2, "event start or end unusable"},
		{"local end", stable, row, iCloudFixtureRow(iCloudFixtureHref, iCloudFixtureTag, strings.Replace(event, "DTEND:20270327T213000Z", "DTEND:20270327T213000", 1)), "", 2, "event time not usable as UTC"},
		{"end before start", stable, row, iCloudFixtureRow(iCloudFixtureHref, iCloudFixtureTag, strings.Replace(event, "DTEND:20270327T213000Z", "DTEND:20270327T201500Z", 1)), "", 2, "event start or end unusable"},
		{"start missing", stable, row, iCloudFixtureRow(iCloudFixtureHref, iCloudFixtureTag, strings.Replace(event, "DTSTART:20270327T211500Z\n", "", 1)), "", 2, "event start or end unusable"},
		{"listing entry not found", stable, strings.Replace(row, "200 OK", "404 Not Found", 1), projection, "", 1, "entry status unexpected"},
		{"listing included event data", stable, projection, projection, "", 1, "calendar listing empty or invalid"},
		{"final token missing", stable, row, projection, withoutToken, 3, "calendar listing empty or invalid"},
		{"collection changed before completion", stable, row, projection, iCloudFixtureRow(iCloudFixturePath+"new.ics", iCloudFixtureTag, ""), 3, "calendar changed during the check"},
	} {
		t.Run(trial.name, func(t *testing.T) {
			fixture := newTransportFixture(t, selectedCalendarHost)
			fixture.handler = func(w http.ResponseWriter, _ *http.Request) {
				switch fixture.requests.Load() {
				case 1:
					writeICloudFixture(w, trial.token, trial.listing)
				case 2:
					writeICloudFixture(w, "", trial.projection)
				case 3:
					if trial.delta == withoutToken {
						writeICloudFixture(w, "", "")
						return
					}
					writeICloudFixture(w, "next-token", trial.delta)
				default:
					t.Error("unexpected calendar operation")
				}
			}
			snapshot, err := iCloudFixtureHour(t, fixture)
			if !errors.Is(err, booking.ErrUnavailable) || FreeBusyFailure(err) != trial.failure ||
				snapshot.Complete || len(snapshot.Busy) != 0 || fixture.requests.Load() != trial.calls {
				t.Fatalf("ambiguous response must produce no availability: %+v, %v (%d requests)", snapshot, err, fixture.requests.Load())
			}
		})
	}
}

func iCloudFixtureHour(t *testing.T, fixture *transportFixture) (booking.BusySnapshot, error) {
	t.Helper()
	client := selectedTransportClient(t, fixture)
	client.iCloud = true
	start := time.Date(2027, 3, 27, 21, 0, 0, 0, time.UTC)
	return client.busy(t.Context(), booking.Interval{Start: start, End: start.Add(time.Hour)})
}

func iCloudFixtureRow(href, etag, calendar string) string {
	projected := ""
	if calendar != "" {
		projected = "<C:calendar-data><![CDATA[" + calendar + "]]></C:calendar-data>"
	}
	return "<D:response><D:href>" + href + "</D:href><D:propstat><D:prop><D:getetag>" + etag +
		"</D:getetag>" + projected + "</D:prop><D:status>HTTP/1.1 200 OK</D:status></D:propstat></D:response>"
}

func writeICloudFixture(w http.ResponseWriter, token, rows string) {
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	w.WriteHeader(http.StatusMultiStatus)
	if token != "" {
		token = "<D:sync-token>" + token + "</D:sync-token>"
	}
	_, _ = fmt.Fprintf(w, "<D:multistatus xmlns:D=\"DAV:\" xmlns:C=\"urn:ietf:params:xml:ns:caldav\">%s%s</D:multistatus>", rows, token)
}

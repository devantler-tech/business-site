package caldav

// cspell:words VEVENT VTODO allprop novalue multiget propstat getetag multistatus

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

func TestICloudRejectsPartialOrUnscopedAvailability(t *testing.T) {
	const stable = "fictional-token"
	const event = "BEGIN:VCALENDAR\nVERSION:2.0\nBEGIN:VEVENT\nDTSTART:20270327T211500Z\nDTEND:20270327T213000Z\nEND:VEVENT\nEND:VCALENDAR\n"
	row := iCloudFixtureRow(iCloudFixtureHref, iCloudFixtureTag, "")
	projection := iCloudFixtureRow(iCloudFixtureHref, iCloudFixtureTag, event)
	for _, trial := range []struct {
		name       string
		token      string
		listing    string
		projection string
		delta      string
		calls      int32
		failure    freeBusyFailure
	}{
		{"initial token missing", "", row, projection, "", 1, freeBusyListingInvalid},
		{"empty selected collection", stable, "", "", "", 1, freeBusyListingInvalid},
		{"foreign collection", stable, iCloudFixtureRow("/calendars/other/event.ics", iCloudFixtureTag, ""), projection, "", 1, freeBusyEntryAddressInvalid},
		{"foreign origin", stable, iCloudFixtureRow("https://unrelated.example"+iCloudFixtureHref, iCloudFixtureTag, ""), projection, "", 1, freeBusyEntryAddressInvalid},
		{"duplicate object", stable, row + row, projection, "", 1, freeBusyListingInvalid},
		{"truncated sync", stable, row + "<D:response><D:href>" + iCloudFixturePath + "</D:href><D:status>HTTP/1.1 507 Insufficient Storage</D:status></D:response>", projection, "", 1, freeBusyEntryStatusInvalid},
		{"missing multiget object", stable, row, "", "", 2, freeBusyEventSetInvalid},
		{"revision changed", stable, row, iCloudFixtureRow(iCloudFixtureHref, "&quot;version-2&quot;", event), "", 2, freeBusyCalendarChanged},
		{"provider returned an unexpanded recurrence marker", stable, row, iCloudFixtureRow(iCloudFixtureHref, iCloudFixtureTag, strings.Replace(event, "END:VEVENT", "RRULE:\nEND:VEVENT", 1)), "", 2, freeBusyEventNotExpanded},
		{"provider returned event content", stable, row, iCloudFixtureRow(iCloudFixtureHref, iCloudFixtureTag, strings.Replace(event, "END:VEVENT", "SUMMARY:fictional sensitive data\nEND:VEVENT", 1)), "", 2, freeBusyEventFieldInvalid},
		{"provider left an all-day value unconverted", stable, row, iCloudFixtureRow(iCloudFixtureHref, iCloudFixtureTag, strings.Replace(event, "DTSTART:20270327T211500Z", "DTSTART;VALUE=DATE:20270327", 1)), "", 2, freeBusyEventTimeInvalid},
		{"provider omitted the end of a converted event", stable, row, iCloudFixtureRow(iCloudFixtureHref, iCloudFixtureTag, strings.Replace(event, "DTEND:20270327T213000Z\n", "", 1)), "", 2, freeBusyEventTimeInvalid},
		{"provider returned a nominal day without a UTC end", stable, row, iCloudFixtureRow(iCloudFixtureHref, iCloudFixtureTag, strings.Replace(event, "DTEND:20270327T213000Z", "DURATION:P1D", 1)), "", 2, freeBusyEventTimeInvalid},
		{"weak version", stable, iCloudFixtureRow(iCloudFixtureHref, "W/"+iCloudFixtureTag, ""), projection, "", 1, freeBusyEntryVersionInvalid},
		{"provider withheld event timing", stable, row, row, "", 2, freeBusyEventDataMissing},
		{"provider returned unreadable timing", stable, row, iCloudFixtureRow(iCloudFixtureHref, iCloudFixtureTag, "fictional sensitive data"), "", 2, freeBusyEventDataInvalid},
		{"provider returned another object", stable, row, iCloudFixtureRow(iCloudFixturePath+"other.ics", iCloudFixtureTag, event), "", 2, freeBusyEventSetInvalid},
		{"provider returned another component", stable, row, iCloudFixtureRow(iCloudFixtureHref, iCloudFixtureTag, strings.ReplaceAll(event, "VEVENT", "VTODO")), "", 2, freeBusyEventKindInvalid},
		{"collection changed before completion", stable, row, projection, iCloudFixtureRow(iCloudFixturePath+"new.ics", iCloudFixtureTag, ""), 3, freeBusyCalendarChanged},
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
					writeICloudFixture(w, "next-token", trial.delta)
				default:
					t.Error("unexpected calendar operation")
				}
			}
			client := selectedTransportClient(t, fixture)
			client.iCloud = true
			start := time.Date(2027, 3, 27, 21, 0, 0, 0, time.UTC)
			snapshot, err := client.busy(t.Context(), booking.Interval{Start: start, End: start.Add(time.Hour)})
			if !errors.Is(err, booking.ErrUnavailable) || FreeBusyFailure(err) != string(trial.failure) ||
				snapshot.Complete || len(snapshot.Busy) != 0 || fixture.requests.Load() != trial.calls {
				t.Fatalf("ambiguous response must produce no availability: %+v, %v (%d requests)", snapshot, err, fixture.requests.Load())
			}
		})
	}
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

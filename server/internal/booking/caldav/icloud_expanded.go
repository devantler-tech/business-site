package caldav

// cspell:words multiget getetag novalue VEVENT CALSCALE

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/booking"
	"github.com/emersion/go-ical"
)

const iCloudBatchSize = 64

type iCloudMultiGet struct {
	XMLName xml.Name `xml:"urn:ietf:params:xml:ns:caldav calendar-multiget"`
	Props   struct {
		ETag struct{} `xml:"DAV: getetag"`
		Data struct {
			Component iCloudComponent `xml:"urn:ietf:params:xml:ns:caldav comp"`
			Expand    reportRange     `xml:"urn:ietf:params:xml:ns:caldav expand"`
		} `xml:"urn:ietf:params:xml:ns:caldav calendar-data"`
	} `xml:"DAV: prop"`
	Hrefs []string `xml:"DAV: href"`
}

type iCloudComponent struct {
	Name       string            `xml:"name,attr"`
	Properties []iCloudProperty  `xml:"urn:ietf:params:xml:ns:caldav prop"`
	Components []iCloudComponent `xml:"urn:ietf:params:xml:ns:caldav comp"`
}

type iCloudProperty struct {
	Name    string `xml:"name,attr"`
	NoValue string `xml:"novalue,attr,omitempty"`
}

func (c *Client) iCloudBusy(ctx context.Context, client *http.Client, coverage booking.Interval) ([]booking.Interval, error) {
	collection := c.calendars[0]
	inventory, token, err := c.iCloudInventory(ctx, client, collection)
	if err != nil {
		return nil, err
	}
	query := iCloudMultiGet{}
	query.Props.Data.Component = iCloudComponent{
		Name: "VCALENDAR", Properties: []iCloudProperty{{Name: "VERSION"}},
		Components: []iCloudComponent{{
			Name: "VEVENT",
			Properties: []iCloudProperty{
				{Name: "DTSTART"}, {Name: "DTEND"}, {Name: "DURATION"}, {Name: "RECURRENCE-ID"},
				{Name: "STATUS"}, {Name: "TRANSP"},
				// Expansion removes these. Asking for their presence lets
				// us detect a provider that honors projection but ignores
				// expansion, without collecting the rules themselves.
				{Name: "RRULE", NoValue: "yes"}, {Name: "EXRULE", NoValue: "yes"},
				{Name: "RDATE", NoValue: "yes"}, {Name: "EXDATE", NoValue: "yes"},
			},
		}},
	}
	start, end := coverage.Start.UTC().Truncate(time.Second), coverage.End.UTC().Truncate(time.Second)
	if end.Before(coverage.End) {
		end = end.Add(time.Second)
	}
	query.Props.Data.Expand = reportRange{Start: start.Format(calendarUTCLayout), End: end.Format(calendarUTCLayout)}

	busy := make([]booking.Interval, 0)
	for batch := range slices.Chunk(slices.Sorted(maps.Keys(inventory)), iCloudBatchSize) {
		query.Hrefs = batch
		report, err := c.iCloudReport(ctx, client, collection, "0", query)
		if err != nil {
			return nil, err
		}
		if len(report.Responses) != len(batch) || len(report.Tokens) != 0 {
			return nil, freeBusyResponseInvalid
		}
		remaining := make(map[string]string, len(batch))
		for _, href := range batch {
			remaining[href] = inventory[href]
		}
		for _, row := range report.Responses {
			href, resource, ok := c.iCloudResource(row, collection)
			if !ok || remaining[href] != resource.ETags[0] || len(resource.Data) != 1 {
				return nil, freeBusyResponseInvalid
			}
			delete(remaining, href)
			periods, err := readICloudExpanded(resource.Data[0], coverage)
			if err != nil || len(periods) > maxBusyPeriods-len(busy) {
				return nil, freeBusyResponseInvalid
			}
			busy = append(busy, periods...)
		}
	}

	// An update, deletion or new resource during the read invalidates the
	// whole snapshot.
	changes, err := c.iCloudSync(ctx, client, collection, token)
	if err != nil {
		return nil, err
	}
	if _, ok := changes.syncToken(); !ok || len(changes.Responses) != 0 {
		return nil, freeBusyResponseInvalid
	}
	return busy, nil
}

func readICloudExpanded(data string, coverage booking.Interval) ([]booking.Interval, error) {
	decoder := ical.NewDecoder(strings.NewReader(data))
	calendar, err := decoder.Decode()
	if err != nil || calendar == nil || !onlyProjected(calendar.Props, "VERSION", "PRODID", "CALSCALE") ||
		len(calendar.Children) > maxBusyPeriods {
		return nil, booking.ErrUnavailable
	}
	if _, err := decoder.Decode(); !errors.Is(err, io.EOF) {
		return nil, booking.ErrUnavailable
	}
	periods := make([]booking.Interval, 0)
	for _, component := range calendar.Children {
		period, busy, err := expandedICloudPeriod(component)
		if err != nil {
			return nil, err
		}
		if !busy || !period.Start.Before(coverage.End) || !coverage.Start.Before(period.End) {
			continue
		}
		if period.Start.Before(coverage.Start) {
			period.Start = coverage.Start
		}
		if period.End.After(coverage.End) {
			period.End = coverage.End
		}
		periods = append(periods, period)
	}
	return periods, nil
}

func expandedICloudPeriod(component *ical.Component) (booking.Interval, bool, error) {
	if component.Name != ical.CompEvent || len(component.Children) != 0 ||
		!onlyProjected(component.Props, "DTSTART", "DTEND", "DURATION", "RECURRENCE-ID", "STATUS", "TRANSP", "UID", "DTSTAMP") {
		return booking.Interval{}, false, booking.ErrUnavailable
	}
	properties := component.Props
	status, statusOK := projectedEnum(properties, "STATUS", "TENTATIVE", "CONFIRMED", "CANCELLED")
	transparency, transpOK := projectedEnum(properties, "TRANSP", "OPAQUE", "TRANSPARENT")
	if !statusOK || !transpOK {
		return booking.Interval{}, false, booking.ErrUnavailable
	}
	if ids := properties.Values("RECURRENCE-ID"); len(ids) != 0 {
		id := ids[0]
		if len(id.Params.Values("RANGE")) != 0 || !expandedRecurrenceID(id) {
			return booking.Interval{}, false, booking.ErrUnavailable
		}
	}
	if status == "CANCELLED" || transparency == "TRANSPARENT" {
		return booking.Interval{}, false, nil
	}
	start, err := utcProperty(properties, "DTSTART")
	if err != nil {
		return booking.Interval{}, false, err
	}
	durations, ends := properties.Values("DURATION"), properties.Values("DTEND")
	switch {
	case len(durations) == 1 && len(ends) == 0 && strings.HasPrefix(durations[0].Value, "PT"):
		period, err := utcPeriod(start.Format(calendarUTCLayout) + "/" + durations[0].Value)
		return period, err == nil, err
	case len(durations) == 0 && len(ends) == 1:
		end, err := utcProperty(properties, "DTEND")
		if err != nil || end.Before(start) {
			return booking.Interval{}, false, booking.ErrUnavailable
		}
		return booking.Interval{Start: start, End: end}, start.Before(end), nil
	default:
		// A projection may have converted an all-day start to UTC.
		// Its implicit end or nominal day length no longer establishes an
		// exact UTC end, especially on a daylight saving transition.
		return booking.Interval{}, false, booking.ErrUnavailable
	}
}

func expandedRecurrenceID(id ical.Prop) bool {
	if id.ValueType() == ical.ValueDate && id.Params.Get(ical.PropTimezoneID) == "" {
		// The recurrence identity can still name an original all-day
		// date. Only the effective UTC start/end establish the interval.
		_, err := time.Parse("20060102", id.Value)
		return err == nil
	}
	_, err := utcValue(id.Value)
	return err == nil && id.ValueType() == ical.ValueDateTime && id.Params.Get(ical.PropTimezoneID) == ""
}

func onlyProjected(properties ical.Props, names ...string) bool {
	for name, values := range properties {
		if len(values) != 1 || !slices.Contains(names, name) {
			return false
		}
	}
	return true
}

func projectedEnum(properties ical.Props, name string, allowed ...string) (string, bool) {
	values := properties.Values(name)
	if len(values) == 0 {
		return "", true
	}
	value := strings.ToUpper(values[0].Value)
	return value, len(values[0].Params) == 0 && slices.Contains(allowed, value)
}

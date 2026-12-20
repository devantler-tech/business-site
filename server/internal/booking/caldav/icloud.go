package caldav

import (
	"context"
	"regexp"
	"strings"

	"github.com/devantler-tech/business-site/server/internal/booking"
)

var iCloudCalDAVOrigin = regexp.MustCompile(`^https://(p[0-9]{1,4}-)?caldav\.icloud\.com/?$`)

type readOnlyCalendar struct{ client *Client }

func (c readOnlyCalendar) Busy(ctx context.Context, coverage booking.Interval) (booking.BusySnapshot, error) {
	return c.client.Busy(ctx, coverage)
}

func (c readOnlyCalendar) VerifyBusy(ctx context.Context, coverage booking.Interval) (booking.BusySnapshot, error) {
	return c.client.busy(ctx, coverage)
}

// NewICloudBusy binds one explicitly selected collection to a read-only
// calendar inventory and a server-expanded timing projection.
func NewICloudBusy(origin, collection string, credentials func(context.Context) (string, string, error)) (booking.BusyProvider, error) {
	origin = strings.ToLower(origin)
	if !iCloudCalDAVOrigin.MatchString(origin) {
		return nil, booking.ErrUnavailable
	}
	client, err := New(Config{Origin: origin, Calendars: []string{collection}}, credentials)
	if err != nil {
		return nil, err
	}
	client.iCloud = true
	return readOnlyCalendar{client: withPublicNetwork(client)}, nil
}

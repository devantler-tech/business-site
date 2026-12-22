// Package caldav defines private operator-selected calendar observations and
// confined updates to events owned by the portal.
package caldav

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/devantler-tech/business-site/server/internal/booking"
)

// Client admits a private source selection. Provider operations stay closed
// until connection confinement is configured.
type Client struct {
	origin        *url.URL
	calendars     []string
	ownedCalendar string
	ownedBinding  string
	httpClient    *http.Client
	network       *sourceNetwork
	stalwart      *stalwartAvailability
	iCloud        bool
	credentials   func(context.Context) (string, string, error)
	now           func() time.Time
}

var _ booking.BusyProvider = (*Client)(nil)

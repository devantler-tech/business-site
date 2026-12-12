// Package google reads busy intervals from one Google calendar.
package google

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"regexp"
	"time"

	"github.com/devantler-tech/business-site/server/internal/booking"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/jwt"
)

const (
	tokenURL       = "https://oauth2.googleapis.com/token"
	legacyTokenURL = "https://accounts.google.com/o/oauth2/token"
	busyURL        = "https://www.googleapis.com/calendar/v3/freeBusy"
	scope          = "https://www.googleapis.com/auth/calendar.events.freebusy"
	maxBody        = 1 << 20
)

// Configuration errors identify only the rejected input category.
var (
	ErrCalendarID     = fmt.Errorf("%w: Google Calendar ID rejected", booking.ErrUnavailable)
	ErrServiceAccount = fmt.Errorf("%w: Google service-account key rejected", booking.ErrUnavailable)
)

var calendarID = regexp.MustCompile(`^[A-Za-z0-9._%+-]{1,253}@[A-Za-z0-9.-]{1,253}$`)
var accountEmail = regexp.MustCompile(`^[a-z0-9-]+@[a-z0-9-]+\.iam\.gserviceaccount\.com$`)

type busyClient struct {
	calendar string
	auth     jwt.Config
	http     *http.Client
}

type calendarSelection struct {
	ID string `json:"id"`
}

// NewBusy binds an explicit calendar ID and a Google service account. It makes
// no network requests and exposes only free/busy reads.
func NewBusy(id string, credential json.RawMessage) (booking.BusyProvider, error) {
	client, err := newBusy(id, credential)
	if err != nil {
		return nil, err
	}
	return client, nil
}

func newBusy(id string, credential json.RawMessage) (*busyClient, error) {
	if !calendarID.MatchString(id) || len(id) > 254 {
		return nil, ErrCalendarID
	}
	var key struct {
		Type       string `json:"type"`
		Email      string `json:"client_email"`
		PrivateKey string `json:"private_key"`
		KeyID      string `json:"private_key_id"`
		TokenURL   string `json:"token_uri"`
	}
	// Older key files list the former OAuth endpoint. The actual JWT audience
	// and network destination always use the pinned current endpoint below.
	if json.Unmarshal(credential, &key) != nil || key.Type != "service_account" ||
		!accountEmail.MatchString(key.Email) || key.KeyID == "" ||
		(key.TokenURL != tokenURL && key.TokenURL != legacyTokenURL) {
		return nil, ErrServiceAccount
	}
	block, tail := pem.Decode([]byte(key.PrivateKey))
	if block == nil || block.Type != "PRIVATE KEY" || len(bytes.TrimSpace(tail)) != 0 {
		return nil, ErrServiceAccount
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	signingKey, ok := parsed.(*rsa.PrivateKey)
	if err != nil || !ok || signingKey.N.BitLen() < 2048 {
		return nil, ErrServiceAccount
	}
	return &busyClient{
		calendar: id,
		auth: jwt.Config{
			Email: key.Email, PrivateKey: []byte(key.PrivateKey), PrivateKeyID: key.KeyID,
			TokenURL: tokenURL, Scopes: []string{scope},
		},
		http: &http.Client{
			Transport: &http.Transport{
				TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
				TLSHandshakeTimeout:    5 * time.Second,
				ResponseHeaderTimeout:  5 * time.Second,
				MaxResponseHeaderBytes: 16 << 10,
				DialContext:            dialGoogle,
				IdleConnTimeout:        30 * time.Second,
				MaxIdleConnsPerHost:    2,
				MaxConnsPerHost:        4,
			},
			Timeout:       10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

func dialGoogle(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || (network != "tcp" && network != "tcp4" && network != "tcp6") ||
		port != "443" || (host != "www.googleapis.com" && host != "oauth2.googleapis.com") {
		return nil, booking.ErrUnavailable
	}
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host+".")
	if err != nil || len(addresses) == 0 || len(addresses) > 32 {
		return nil, booking.ErrUnavailable
	}
	for _, address := range addresses {
		address = address.Unmap()
		if !address.IsGlobalUnicast() || address.IsPrivate() {
			return nil, booking.ErrUnavailable
		}
	}
	dialer := net.Dialer{Timeout: 2 * time.Second}
	for _, ip := range addresses {
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		if err == nil {
			return conn, nil
		}
	}
	return nil, booking.ErrUnavailable
}

func (c *busyClient) Busy(ctx context.Context, window booking.Interval) (booking.BusySnapshot, error) {
	if window.Start.IsZero() || !window.Start.Before(window.End) || window.End.Sub(window.Start) > 31*24*time.Hour {
		return booking.BusySnapshot{}, booking.ErrUnavailable
	}
	observed := time.Now().UTC()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	token, err := c.auth.TokenSource(context.WithValue(ctx, oauth2.HTTPClient, c.http)).Token()
	if err != nil || !token.Valid() || token.Type() != "Bearer" {
		return booking.BusySnapshot{}, booking.ErrUnavailable
	}
	body, err := json.Marshal(struct {
		TimeMin              string              `json:"timeMin"`
		TimeMax              string              `json:"timeMax"`
		CalendarExpansionMax int                 `json:"calendarExpansionMax"`
		GroupExpansionMax    int                 `json:"groupExpansionMax"`
		Items                []calendarSelection `json:"items"`
	}{
		TimeMin:              window.Start.UTC().Format(time.RFC3339Nano),
		TimeMax:              window.End.UTC().Format(time.RFC3339Nano),
		CalendarExpansionMax: 1,
		GroupExpansionMax:    1,
		Items:                []calendarSelection{{ID: c.calendar}},
	})
	if err != nil {
		return booking.BusySnapshot{}, booking.ErrUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, busyURL, bytes.NewReader(body))
	if err != nil {
		return booking.BusySnapshot{}, booking.ErrUnavailable
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	token.SetAuthHeader(req)
	response, err := c.http.Do(req)
	if err != nil {
		return booking.BusySnapshot{}, booking.ErrUnavailable
	}
	defer func() { _ = response.Body.Close() }()
	media, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || response.StatusCode != http.StatusOK || response.ContentLength > maxBody {
		return booking.BusySnapshot{}, booking.ErrUnavailable
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxBody+1))
	if err != nil || ctx.Err() != nil || len(data) > maxBody {
		return booking.BusySnapshot{}, booking.ErrUnavailable
	}
	periods, err := parseBusy(data, c.calendar, window)
	if err != nil {
		return booking.BusySnapshot{}, err
	}
	return booking.BusySnapshot{Coverage: window, ObservedAt: observed, Busy: periods, Complete: true}, nil
}

func parseBusy(data []byte, id string, window booking.Interval) ([]booking.Interval, error) {
	var result struct {
		Kind      string
		TimeMin   time.Time
		TimeMax   time.Time
		Groups    map[string]json.RawMessage
		Calendars map[string]struct {
			Errors []json.RawMessage
			Busy   []booking.Interval
		}
	}
	if json.Unmarshal(data, &result) != nil || result.Kind != "calendar#freeBusy" || result.TimeMin.IsZero() || result.TimeMax.IsZero() ||
		result.TimeMin.After(window.Start) || result.TimeMax.Before(window.End) || len(result.Groups) != 0 || len(result.Calendars) != 1 {
		return nil, booking.ErrUnavailable
	}
	calendar, ok := result.Calendars[id]
	if !ok || len(calendar.Errors) != 0 || calendar.Busy == nil || len(calendar.Busy) > booking.MaxIntervals {
		return nil, booking.ErrUnavailable
	}
	for _, interval := range calendar.Busy {
		if interval.Start.IsZero() || !interval.Start.Before(interval.End) ||
			!interval.End.After(window.Start) || !interval.Start.Before(window.End) {
			return nil, booking.ErrUnavailable
		}
	}
	return calendar.Busy, nil
}

package caldav

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/booking"
	"github.com/devantler-tech/business-site/server/internal/publicip"
	"github.com/emersion/go-ical"
)

// sourceNetwork is private to the adapter. Tests map checked public addresses to
// their owned TLS listener; there is no public client, resolver or TLS override.
type sourceNetwork struct {
	resolve func(context.Context, string) ([]netip.Addr, error)
	dial    func(context.Context, string, string) (net.Conn, error)
	roots   *x509.CertPool
}

func withPublicNetwork(client *Client) *Client {
	dialer := net.Dialer{Timeout: 5 * time.Second}
	return withSourceNetwork(client, sourceNetwork{
		resolve: func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		},
		dial: dialer.DialContext,
	})
}

// withSourceNetwork binds private connection dependencies to a copied selection.
// New does not install them; production composition remains separately closed.
func withSourceNetwork(client *Client, network sourceNetwork) *Client {
	if client == nil {
		return nil
	}
	selected := *client
	if client.origin != nil {
		origin := *client.origin
		selected.origin = &origin
	}
	selected.calendars = append([]string(nil), client.calendars...)
	selected.httpClient = nil
	selected.network = nil
	if network.resolve == nil || network.dial == nil {
		return &selected
	}
	if network.roots != nil {
		network.roots = network.roots.Clone()
	}
	selected.network = &network
	return &selected
}

func (c *Client) sourceClient(ctx context.Context) (*http.Client, func(), error) {
	if c.network == nil {
		if c.httpClient == nil || c.httpClient.Transport == nil {
			return nil, nil, booking.ErrUnavailable
		}
		return &http.Client{Transport: c.httpClient.Transport, Timeout: c.httpClient.Timeout, CheckRedirect: refuseRedirect}, func() {}, nil
	}
	addresses, err := c.network.resolve(ctx, c.origin.Hostname())
	if err != nil || ctx.Err() != nil || len(addresses) == 0 || len(addresses) > 16 {
		return nil, nil, booking.ErrUnavailable
	}
	checked := make([]netip.Addr, 0, len(addresses))
	seen := make(map[netip.Addr]bool, len(addresses))
	for _, address := range addresses {
		if !publicip.Allowed(address) {
			return nil, nil, booking.ErrUnavailable
		}
		address = address.Unmap()
		if !seen[address] {
			checked = append(checked, address)
			seen[address] = true
		}
	}
	transport := &http.Transport{
		Proxy:                  nil,
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, ServerName: c.origin.Hostname(), RootCAs: c.network.roots},
		TLSHandshakeTimeout:    5 * time.Second,
		ResponseHeaderTimeout:  5 * time.Second,
		MaxResponseHeaderBytes: 16 << 10,
		MaxConnsPerHost:        1,
		DisableKeepAlives:      true,
		DisableCompression:     true,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			return c.dialChecked(ctx, checked, network, address)
		},
	}
	return &http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: refuseRedirect}, transport.CloseIdleConnections, nil
}

func (c *Client) sourceRequest(ctx context.Context, method, resource string, body io.Reader) (*http.Request, error) {
	address := url.URL{Scheme: "https", Host: c.origin.Host, Path: resource}
	request, err := http.NewRequestWithContext(ctx, method, address.String(), body)
	if err != nil {
		return nil, booking.ErrUnavailable
	}
	if err := c.authorizeSourceRequest(request); err != nil {
		return nil, err
	}
	return request, nil
}

func (c *Client) authorizeSourceRequest(request *http.Request) error {
	user, password, err := c.sourceCredentials(request.Context())
	if err != nil {
		return err
	}
	if c.ownedBinding != "" && c.bindingForAccount(user) != c.ownedBinding {
		return ErrOwnedEventConflict
	}
	request.SetBasicAuth(user, password)
	request.Header.Set("Accept", ical.MIMEType)
	return nil
}

func (c *Client) sourceCredentials(ctx context.Context) (string, string, error) {
	if c.credentials == nil || ctx.Err() != nil {
		return "", "", booking.ErrUnavailable
	}
	user, password, err := c.credentials(ctx)
	if err != nil || user == "" || password == "" || strings.ContainsRune(user, ':') || ctx.Err() != nil {
		return "", "", booking.ErrUnavailable
	}
	return user, password, nil
}

func readCalendarBody(ctx context.Context, response *http.Response, limit int64) ([]byte, error) {
	mediaType, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || mediaType != ical.MIMEType || response.StatusCode != http.StatusOK || response.ContentLength > limit {
		return nil, booking.ErrUnavailable
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil || int64(len(body)) > limit || ctx.Err() != nil {
		return nil, booking.ErrUnavailable
	}
	return body, nil
}

func (c *Client) dialChecked(ctx context.Context, checked []netip.Addr, network, address string) (net.Conn, error) {
	if network != "tcp" || address != net.JoinHostPort(c.origin.Hostname(), "443") {
		return nil, booking.ErrUnavailable
	}
	for _, candidate := range checked {
		if ctx.Err() != nil {
			break
		}
		conn, err := c.network.dial(ctx, "tcp", net.JoinHostPort(candidate.String(), "443"))
		if err == nil && conn != nil {
			return conn, nil
		}
		if conn != nil {
			// A failed dial may return a connection; this operation owns it.
			_ = conn.Close()
		}
	}
	return nil, booking.ErrUnavailable
}

func refuseRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

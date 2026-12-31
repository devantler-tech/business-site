// Package websitecheck checks a recorded website without keeping its content.
package websitecheck

// cspell:words Alives

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/publicip"
)

// Result is the only information a check returns.
type Result string

const (
	// Answered means the website returned a successful response.
	Answered Result = "answered"
	// Failed means a visitor could not get the website.
	Failed Result = "failed"
	// Unchecked means the check could not tell, so it says nothing about the website.
	Unchecked Result = "unchecked"
)

var (
	domain       = regexp.MustCompile(`^([A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?\.)+[A-Za-z]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
	errUnchecked = errors.New("no public destination")
)

// ValidAddress checks the operator's input. Each connection checks DNS separately.
func ValidAddress(raw string) bool {
	if len(raw) > 2048 || !strings.HasPrefix(raw, "https://") || strings.ContainsAny(raw, " #\\") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || len(u.Hostname()) > 253 || !domain.MatchString(u.Hostname()) {
		return false
	}
	return u.Host == u.Hostname() || u.Host == u.Hostname()+":443"
}

// Check requests a public website directly. Each check has its own transport.
func Check(ctx context.Context, raw string) Result {
	return WithTransport(ctx, raw, publicTransport())
}

func publicTransport() *http.Transport { return publicNetwork().transport() }

func publicNetwork() network {
	dialer := net.Dialer{Timeout: time.Second}
	return network{lookup: net.DefaultResolver.LookupNetIP, dial: dialer.DialContext}
}

// WithTransport applies the same check to a supplied transport. The worker uses
// Check, which owns DNS and dialing. Handler tests supply fictional responses.
func WithTransport(ctx context.Context, raw string, rt http.RoundTripper) Result {
	if ctx.Err() != nil || rt == nil || !ValidAddress(raw) {
		return Unchecked
	}
	response, result := fetch(ctx, raw, rt, func(next *http.Request, via []*http.Request) error {
		target := *next.URL
		target.Fragment, target.RawFragment = "", "" // A place on the page is never sent.
		if len(via) > 3 || !ValidAddress(target.String()) || !strings.EqualFold(next.URL.Hostname(), via[0].URL.Hostname()) {
			return http.ErrUseLastResponse
		}
		return nil
	})
	if result == Answered && response.StatusCode/100 != 2 {
		return Failed
	}
	return result
}

// fetch returns the last response with its body read and closed. There is none
// unless the result is Answered.
func fetch(ctx context.Context, raw string, rt http.RoundTripper, redirect func(*http.Request, []*http.Request) error) (*http.Response, Result) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, Unchecked
	}
	client := http.Client{Transport: rt, Timeout: 5 * time.Second, CheckRedirect: redirect}
	response, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, errUnchecked) {
			return nil, Unchecked
		}
		return nil, Failed
	}
	_, readErr := io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
	closeErr := response.Body.Close()
	if ctx.Err() != nil {
		return nil, Unchecked
	}
	if readErr != nil || closeErr != nil {
		return nil, Failed
	}
	return response, Answered
}

type network struct {
	lookup func(context.Context, string, string) ([]netip.Addr, error)
	dial   func(context.Context, string, string) (net.Conn, error)
}

func (n network) transport() *http.Transport {
	return &http.Transport{
		DialContext:            n.connect,
		DisableKeepAlives:      true,
		DisableCompression:     true,
		MaxResponseHeaderBytes: 16 << 10,
		TLSHandshakeTimeout:    2 * time.Second,
		ResponseHeaderTimeout:  3 * time.Second,
	}
}

// connect resolves the absolute name once per connection, then dials only the
// checked numeric addresses. HTTP and TLS still use the recorded hostname.
func (n network) connect(ctx context.Context, protocol, destination string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(destination)
	if err != nil || protocol != "tcp" || port != "443" {
		return nil, errUnchecked
	}
	// The HTTP transport can detach the dial from the request deadline.
	deadline := time.Now().Add(3 * time.Second)
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	answers, err := n.lookup(ctx, "ip", host+".")
	if err != nil {
		if noAddress(err) {
			return nil, err
		}
		return nil, errUnchecked
	}
	if len(answers) == 0 || len(answers) > 32 {
		return nil, errUnchecked
	}
	for _, ip := range answers {
		if !publicip.Allowed(ip) {
			return nil, errUnchecked
		}
	}
	for i, ip := range answers {
		target := netip.AddrPortFrom(ip.Unmap(), 443)
		// An address that never answers must leave time for the ones after it.
		attempt, stop := context.WithTimeout(ctx, time.Until(deadline)/time.Duration(len(answers)-i))
		conn, err := n.dial(attempt, protocol, target.String())
		stop()
		if err != nil {
			continue
		}
		peer, ok := conn.RemoteAddr().(*net.TCPAddr)
		if !ok || peer.AddrPort().Addr().Unmap() != target.Addr() || peer.Port != 443 {
			_ = conn.Close() // Refuse the connection before sending anything.
			return nil, errUnchecked
		}
		return conn, nil
	}
	return nil, errors.New("website did not answer")
}

// noAddress says that DNS answered and the name has no address. Go also sets
// IsNotFound when the name exists but has no A or AAAA records. Visitors cannot
// reach the website in either case.
func noAddress(err error) bool {
	var dns *net.DNSError
	return errors.As(err, &dns) && dns.IsNotFound && !dns.IsTimeout && !dns.IsTemporary
}

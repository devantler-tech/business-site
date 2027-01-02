package websitecheck

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"testing"
)

func TestDomainStates(t *testing.T) {
	ours := []netip.Addr{netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr("2606:4700::1111")}
	answers := func(status int, location string) responseFunc {
		return func(r *http.Request) (*http.Response, error) {
			if r.URL.String() != "https://bakery.example/" {
				status, location = 200, ""
			}
			return &http.Response{StatusCode: status, Header: http.Header{"Location": {location}}, Body: http.NoBody, Request: r}, nil
		}
	}
	fails := func(err error) responseFunc {
		return func(*http.Request) (*http.Response, error) { return nil, err }
	}
	redirects := func(to map[string]string) responseFunc {
		return func(r *http.Request) (*http.Response, error) {
			next, known := to[r.URL.String()]
			if !known {
				return &http.Response{StatusCode: 404, Body: http.NoBody, Request: r}, nil
			}
			return &http.Response{StatusCode: 301, Header: http.Header{"Location": {next}}, Body: http.NoBody, Request: r}, nil
		}
	}
	for name, tc := range map[string]struct {
		dns  []string
		www  string // where www points, when not at the same addresses
		err  error
		site responseFunc // nil when nothing may be requested
		want DomainState
	}{
		"both our addresses":    {dns: []string{"1.1.1.1", "2606:4700::1111"}, site: answers(200, ""), want: DomainWorks},
		"only our IPv4 address": {dns: []string{"::ffff:1.1.1.1"}, site: answers(204, ""), want: DomainWorks},
		"redirect to www":       {dns: []string{"1.1.1.1"}, site: answers(301, "https://www.bakery.example/"), want: DomainWorks},
		"redirect on the site":  {dns: []string{"1.1.1.1"}, site: answers(302, "/da/"), want: DomainWorks},
		"two names in a loop": {dns: []string{"1.1.1.1"}, site: redirects(map[string]string{
			"https://bakery.example/": "https://www.bakery.example/", "https://www.bakery.example/": "https://bakery.example/"}), want: DomainWaiting},
		"redirect to no page":     {dns: []string{"1.1.1.1"}, site: redirects(map[string]string{"https://bakery.example/": "/da/"}), want: DomainWaiting},
		"other name elsewhere":    {dns: []string{"1.1.1.1"}, www: "9.9.9.9", site: answers(301, "https://www.bakery.example/"), want: DomainWaiting},
		"redirect without HTTPS":  {dns: []string{"1.1.1.1"}, site: answers(301, "http://www.bakery.example/"), want: DomainWaiting},
		"redirect to others":      {dns: []string{"1.1.1.1"}, site: answers(301, "https://other.example/"), want: DomainWaiting},
		"no certificate":          {dns: []string{"1.1.1.1"}, site: fails(x509.HostnameError{}), want: DomainWaiting},
		"nothing served yet":      {dns: []string{"1.1.1.1"}, site: answers(404, ""), want: DomainWaiting},
		"request could not run":   {dns: []string{"1.1.1.1"}, site: fails(errUnchecked), want: DomainUnchecked},
		"somebody else's address": {dns: []string{"9.9.9.9"}, want: DomainElsewhere},
		"an old record left":      {dns: []string{"1.1.1.1", "9.9.9.9"}, want: DomainElsewhere},
		"only our IPv6 address":   {dns: []string{"2606:4700::1111"}, want: DomainElsewhere},
		"no record":               {err: &net.DNSError{IsNotFound: true}, want: DomainElsewhere},
		"DNS did not answer":      {err: &net.DNSError{IsTimeout: true}, want: DomainUnchecked},
		"DNS refused":             {err: errors.New("query refused"), want: DomainUnchecked},
		"empty answer":            {want: DomainUnchecked},
	} {
		t.Run(name, func(t *testing.T) {
			n := network{lookup: func(_ context.Context, _, host string) ([]netip.Addr, error) {
				if host == "www.bakery.example." && tc.www != "" {
					return []netip.Addr{netip.MustParseAddr(tc.www)}, nil
				}
				if host != "bakery.example." && host != "www.bakery.example." {
					t.Errorf("looked up %q", host)
				}
				var found []netip.Addr
				for _, ip := range tc.dns {
					found = append(found, netip.MustParseAddr(ip))
				}
				return found, tc.err
			}}
			site := tc.site
			if site == nil {
				site = func(r *http.Request) (*http.Response, error) {
					t.Errorf("requested %s although it doesn't point at us", r.URL)
					return nil, errors.New("unexpected request")
				}
			}
			if got := n.domain(t.Context(), "bakery.example", ours, site); got != tc.want {
				t.Errorf("got %s, want %s", got, tc.want)
			}
		})
	}
}

func TestDomainWithoutAnAddressOrTimeStaysUnchecked(t *testing.T) {
	n := network{lookup: func(context.Context, string, string) ([]netip.Addr, error) {
		t.Error("unexpected DNS lookup")
		return nil, errors.New("unexpected lookup")
	}}
	ours := []netip.Addr{netip.MustParseAddr("1.1.1.1")}
	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	for name, got := range map[string]DomainState{
		"no address of ours": n.domain(t.Context(), "bakery.example", nil, nil),
		"not a public name":  n.domain(t.Context(), "localhost", ours, nil),
		"stopped run":        n.domain(stopped, "bakery.example", ours, nil),
	} {
		if got != DomainUnchecked {
			t.Errorf("%s gave %s", name, got)
		}
	}
}

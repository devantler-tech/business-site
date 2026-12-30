package websitecheck

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

const site = "https://example.com/start"

func TestOnlyWebsiteAddressesOnHTTPS(t *testing.T) {
	for _, raw := range []string{site, "https://www.example.com:443/", "https://example.com/da/nyheder"} {
		if !ValidAddress(raw) {
			t.Errorf("refused %q", raw)
		}
	}
	for _, raw := range []string{
		"http://example.com", "//example.com", "https://", "https://localhost/",
		"https://127.0.0.1", "https://[::1]", "https://example.com:80/",
		"https://example.com:/", "https://person@example.com/", site + "#part",
		"https://bad..example.com", "https://example.com/" + strings.Repeat("x", 2048),
	} {
		if ValidAddress(raw) {
			t.Errorf("accepted %q", raw)
		}
	}
	if Check(t.Context(), "http://example.com") != Unchecked {
		t.Error("an invalid address should remain unchecked")
	}
}

func TestDNSLookupResults(t *testing.T) {
	for _, tc := range []struct {
		name    string
		answers []netip.Addr
		err     error
		want    Result
	}{
		{"missing name", nil, &net.DNSError{IsNotFound: true}, Failed},
		{"timeout", nil, &net.DNSError{IsTimeout: true}, Unchecked},
		{"refused", nil, &net.DNSError{Err: "query refused"}, Unchecked},
		{"temporary", nil, &net.DNSError{IsTemporary: true}, Unchecked},
		{"missing with timeout", nil, &net.DNSError{IsNotFound: true, IsTimeout: true}, Unchecked},
		{"missing with temporary error", nil, &net.DNSError{IsNotFound: true, IsTemporary: true}, Unchecked},
		{"empty answer", nil, nil, Unchecked},
		{"too many addresses", slices.Repeat([]netip.Addr{netip.MustParseAddr("1.1.1.1")}, 33), nil, Unchecked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := network{
				lookup: func(context.Context, string, string) ([]netip.Addr, error) {
					return tc.answers, tc.err
				},
				dial: func(context.Context, string, string) (net.Conn, error) {
					t.Error("unexpected connection after DNS lookup")
					return nil, errors.New("unexpected connection")
				},
			}
			if got := WithTransport(t.Context(), site, n.transport()); got != tc.want {
				t.Errorf("got %s, want %s", got, tc.want)
			}
		})
	}
}

func TestNoConnectionWithoutPublicAnswers(t *testing.T) {
	for _, ip := range []string{"", "127.0.0.1", "::ffff:10.1.1.1", "169.254.169.254", "100.64.1.1", "192.0.2.1", "fd00::1", "2001:db8::1", "64:ff9b::1"} {
		n := network{
			lookup: func(context.Context, string, string) ([]netip.Addr, error) {
				if ip == "" {
					return nil, errors.New("no DNS answer")
				}
				return []netip.Addr{netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr(ip)}, nil
			},
			dial: func(context.Context, string, string) (net.Conn, error) {
				t.Error("opened a connection without a public destination")
				return nil, errors.New("unexpected connection")
			},
		}
		if result := WithTransport(t.Context(), site, n.transport()); result != Unchecked {
			t.Errorf("DNS answer %q gave %s", ip, result)
		}
	}
}

// The fixture maps one checked public address to a local TLS listener.
type testConnection struct{ net.Conn }

func (testConnection) RemoteAddr() net.Addr { return &net.TCPAddr{IP: net.IPv4(1, 1, 1, 1), Port: 443} }

func TestAnAddressThatNeverAnswersLeavesTimeForTheNext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var tried int
		n := network{
			lookup: func(context.Context, string, string) ([]netip.Addr, error) {
				return []netip.Addr{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("9.9.9.9"), netip.MustParseAddr("1.0.0.1"), netip.MustParseAddr("1.1.1.1")}, nil
			},
			dial: func(ctx context.Context, _, destination string) (net.Conn, error) {
				tried++
				if destination == "1.1.1.1:443" {
					return testConnection{}, ctx.Err()
				}
				<-ctx.Done()
				return nil, ctx.Err()
			},
		}
		start := time.Now()
		if _, err := n.connect(t.Context(), "tcp", "example.com:443"); err != nil || tried != 4 || time.Since(start) >= 3*time.Second {
			t.Errorf("the last address was not reached in time: %v after %d attempts and %s", err, tried, time.Since(start))
		}
	})
}

func TestVerifiedDestinationAndRedirects(t *testing.T) {
	for _, tc := range []struct {
		name, target      string
		rebind, wrongPeer bool
		want              Result
		requests          int32
	}{
		{"same host", "/end", false, false, Answered, 2},
		{"place on a page", "/end#top", false, false, Answered, 2},
		{"different host", "https://other.example.com/", false, false, Failed, 1},
		{"downgrade", "http://example.com/", false, false, Failed, 1},
		{"different port", "https://example.com:444/", false, false, Failed, 1},
		{"redirect loop", "/start", false, false, Failed, 4},
		{"changed DNS answer", "/end", true, false, Unchecked, 1},
		{"unexpected peer", "/end", false, true, Unchecked, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests, lookups atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Host != "example.com" || r.TLS.ServerName != "example.com" || r.Method != http.MethodGet {
					t.Error("the GET did not use the recorded host for HTTP and TLS")
				}
				if r.URL.Path == "/start" {
					http.Redirect(w, r, tc.target, http.StatusFound)
				}
			}))
			t.Cleanup(server.Close)
			n := network{
				lookup: func(_ context.Context, family, host string) ([]netip.Addr, error) {
					if family != "ip" || host != "example.com." {
						t.Error("unexpected DNS lookup")
					}
					if lookups.Add(1) > 1 && tc.rebind {
						return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
					}
					return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
				},
				dial: func(ctx context.Context, protocol, destination string) (net.Conn, error) {
					if protocol != "tcp" || destination != "1.1.1.1:443" {
						t.Error("dial did not use the public numeric address")
					}
					conn, err := new(net.Dialer).DialContext(ctx, "tcp", server.Listener.Addr().String())
					if err != nil || tc.wrongPeer {
						return conn, err
					}
					return testConnection{conn}, nil
				},
			}
			transport := n.transport()
			transport.TLSClientConfig = server.Client().Transport.(*http.Transport).TLSClientConfig
			if got := WithTransport(t.Context(), site, transport); got != tc.want || requests.Load() != tc.requests {
				t.Errorf("got %s with %d requests, want %s with %d", got, requests.Load(), tc.want, tc.requests)
			}
		})
	}
}

type responseFunc func(*http.Request) (*http.Response, error)

func (f responseFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRequestHasOneDeadlineAndReadsOnlyAPrefix(t *testing.T) {
	body := strings.NewReader(strings.Repeat("a", 8192))
	rt := responseFunc(func(r *http.Request) (*http.Response, error) {
		if deadline, ok := r.Context().Deadline(); !ok || time.Until(deadline) > 5*time.Second {
			t.Error("the check needs a short overall deadline")
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(body)}, nil
	})
	if got := WithTransport(t.Context(), site, rt); got != Answered || body.Len() != 4096 {
		t.Errorf("got %s with %d bytes left", got, body.Len())
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if got := WithTransport(cancelled, site, rt); got != Unchecked {
		t.Errorf("cancelled check gave %s", got)
	}
}

package websitecheck

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"
)

// DomainState says how far one name of a customer's domain has come.
type DomainState string

const (
	// DomainUnchecked means the check could not run, so it says nothing about the name.
	DomainUnchecked DomainState = "unchecked"
	// DomainElsewhere means the name doesn't point at us, or not only at us.
	DomainElsewhere DomainState = "elsewhere"
	// DomainWaiting means the name points at us, but a visitor can't open it safely yet.
	DomainWaiting DomainState = "waiting"
	// DomainWorks means a visitor gets the website over HTTPS.
	DomainWorks DomainState = "works"
)

var errRedirect = errors.New("redirect leaves the domain")

// Domain looks one name up and opens it when it points at our addresses. The first
// of them is the IPv4 address, which every name needs.
func Domain(ctx context.Context, name string, ours []netip.Addr) DomainState {
	n := publicNetwork()
	return n.domain(ctx, name, ours, n.transport())
}

func (n network) domain(ctx context.Context, name string, ours []netip.Addr, rt http.RoundTripper) DomainState {
	address := "https://" + name + "/"
	if ctx.Err() != nil || len(ours) == 0 || !ValidAddress(address) {
		return DomainUnchecked
	}
	if state := n.direction(ctx, name, ours); state != DomainWaiting {
		return state
	}
	// The page a visitor ends on decides, so a loop or a missing page never counts as working.
	response, result := fetch(ctx, address, rt, func(next *http.Request, via []*http.Request) error {
		host := strings.ToLower(next.URL.Hostname())
		if len(via) > 3 || !ValidAddress(next.URL.Scheme+"://"+next.URL.Host+"/") ||
			strings.TrimPrefix(host, "www.") != strings.TrimPrefix(name, "www.") {
			return errRedirect
		}
		switch n.direction(ctx, host, ours) {
		case DomainWaiting:
			return nil
		case DomainUnchecked:
			return errUnchecked
		default:
			return errRedirect
		}
	})
	switch {
	case result == Unchecked:
		return DomainUnchecked
	case result == Answered && response.StatusCode/100 == 2:
		return DomainWorks
	default:
		return DomainWaiting
	}
}

// direction says where a name points. Waiting means at us, so it is worth opening.
func (n network) direction(ctx context.Context, name string, ours []netip.Addr) DomainState {
	lookup, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	answers, err := n.lookup(lookup, "ip", name+".")
	switch {
	case ctx.Err() != nil:
		return DomainUnchecked
	case err != nil && noAddress(err):
		return DomainElsewhere
	case err != nil || len(answers) == 0:
		return DomainUnchecked
	case !pointsAt(answers, ours):
		return DomainElsewhere
	default:
		return DomainWaiting
	}
}

// pointsAt refuses a name with one foreign address too: some visitors would end there.
func pointsAt(answers, ours []netip.Addr) bool {
	reachesIPv4 := false
	for _, answer := range answers {
		answer = answer.Unmap()
		if !slices.Contains(ours, answer) {
			return false
		}
		reachesIPv4 = reachesIPv4 || answer == ours[0]
	}
	return reachesIPv4
}

package websitecheck

import (
	"context"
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
	}
	response, result := fetch(ctx, address, rt, func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse })
	switch {
	case result == Unchecked:
		return DomainUnchecked
	case result == Answered && (response.StatusCode/100 == 2 || sendsToTheOtherName(response, name)):
		return DomainWorks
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

// sendsToTheOtherName accepts the usual redirect between the names with and without www.
func sendsToTheOtherName(response *http.Response, name string) bool {
	next, err := response.Location()
	if response.StatusCode/100 != 3 || err != nil || !ValidAddress(next.Scheme+"://"+next.Host+"/") {
		return false
	}
	return strings.TrimPrefix(strings.ToLower(next.Hostname()), "www.") == strings.TrimPrefix(name, "www.")
}

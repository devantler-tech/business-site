package identity

import "net/http"

// Company sessions and redacted agent pages check each route’s audience.
type routeAudience uint8

const (
	// operatorAudience is the operator's own work.
	operatorAudience routeAudience = iota + 1
	// customerAudience is what a customer sees and does.
	customerAudience
	// companyCustomerAudience is available to an approved company session as well.
	companyCustomerAudience
	// entryAudience is available before a workspace opens.
	entryAudience
	// sharedAudience acts on the session itself or serves an asset, in every view alike.
	sharedAudience
)

type routeTable struct {
	*http.ServeMux
	audiences map[string]routeAudience
}

func newRouteTable() *routeTable {
	return &routeTable{http.NewServeMux(), map[string]routeAudience{}}
}

func (t *routeTable) handle(audience routeAudience, pattern string, handler http.HandlerFunc) {
	t.audiences[pattern] = audience
	t.HandleFunc(pattern, handler)
}

// audience is whose route answers r, or zero when none does.
func (t *routeTable) audience(r *http.Request) routeAudience {
	_, pattern := t.Handler(r)
	return t.audiences[pattern]
}

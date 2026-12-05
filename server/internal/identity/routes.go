package identity

import "net/http"

// A route's audience says whose it is. Every route is registered with one, so a new
// customer page is in the operator's customer view without being listed a second time.
type routeAudience uint8

const (
	// operatorAudience is the operator's own work. It never answers in the customer view.
	operatorAudience routeAudience = iota + 1
	// customerAudience is what a customer sees and does.
	customerAudience
	// companyCustomerAudience is available to an approved company session as well.
	companyCustomerAudience
	// entryAudience is signing in, which is over before a workspace opens.
	entryAudience
	// sharedAudience acts on the session itself or serves an asset, in every view alike.
	sharedAudience
)

// routeTable is the one registration of the portal's routes. A customer view's table
// takes the customer's routes only, so no other handler exists in it.
type routeTable struct {
	*http.ServeMux
	audiences    map[string]routeAudience
	customerView bool
}

func newRouteTable(customerView bool) *routeTable {
	return &routeTable{http.NewServeMux(), map[string]routeAudience{}, customerView}
}

func (t *routeTable) handle(audience routeAudience, pattern string, handler http.HandlerFunc) {
	t.audiences[pattern] = audience
	if !t.customerView || audience.availableInCustomerView() {
		t.HandleFunc(pattern, handler)
	}
}

func (a routeAudience) availableInCustomerView() bool {
	return a == customerAudience || a == companyCustomerAudience
}

// audience is whose route answers r, or zero when none does.
func (t *routeTable) audience(r *http.Request) routeAudience {
	_, pattern := t.Handler(r)
	return t.audiences[pattern]
}

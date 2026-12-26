package identity

import (
	"net/http"
	"net/url"
	"strconv"
)

type checkoutContact struct {
	request  string
	addons   []orderAddon
	fromPace bool
}

func (c checkoutContact) selection(lang string) url.Values {
	query := url.Values{"lang": {lang}}
	for _, addon := range c.addons {
		query.Add("addon", addon.ID)
		query.Set("units-"+addon.ID, strconv.Itoa(addon.Quantity))
	}
	return query
}

func (c checkoutContact) contactQuery(lang string) string {
	query := c.selection(lang)
	query.Set("checkout", c.request)
	if c.fromPace {
		query.Set("from", "pace")
	}
	return query.Encode()
}

func (c checkoutContact) orderURL(lang string) string {
	target := "#order-summary"
	if c.fromPace {
		// The receipt keeps its billing section even when no new plan is available.
		target = "#order-payment"
	}
	return "/portal/requests/" + c.request + "?" + c.selection(lang).Encode() + target
}

// resolveCheckoutContact accepts only a local request the current workspace
// can read. That request binds the form to the workspace that issued it, and it
// is where the form returns. The request page alone decides whether its order
// review is still available: it reloads checkout, evaluates the current terms,
// billing eligibility and available selections, and shows the request's
// current state once the review has ended, for example after a withdrawn offer,
// a cancellation or an order placed by another participant. This form never
// re-derives that decision, so the binding cannot end while the request is
// readable.
func (b *browser) resolveCheckoutContact(r *http.Request, p Principal) (checkoutContact, bool) {
	if len(r.URL.RawQuery) > 2048 {
		return checkoutContact{}, false
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	id := query.Get("checkout")
	if err != nil || len(query["checkout"]) != 1 || !opaqueRequestID.MatchString(id) {
		return checkoutContact{}, false
	}
	rows, err := b.foundation.readRequests(r.Context(), p, id)
	if err != nil || len(rows) != 1 {
		return checkoutContact{}, false
	}
	if rows[0].Ordered && len(query["from"]) == 1 && query.Get("from") == "pace" {
		return checkoutContact{request: id, fromPace: true}, true
	}
	// Contact carries catalogue choices. The request page decides whether each
	// choice still applies to the current accepted offer, including its hosting.
	// A selection that no longer parses is dropped, never the binding.
	_, addons, valid := selectedAddons(query, rows[0].Product, true)
	if !valid {
		addons = nil
	}
	return checkoutContact{request: id, addons: addons}, true
}

// checkoutContactForeign reports whether a contact form names a checkout that
// does not bind it to the current workspace. Such a form was issued to another
// workspace, for example one left open across a sign-out and sign-in in the
// same browser, so saving it would write that workspace's details here. A
// failed read also refuses the save; the reload drops the checkout context.
// It is the complement of resolveCheckoutContact for a form that names a
// checkout, so the refusal and the binding cannot disagree.
func (b *browser) checkoutContactForeign(r *http.Request, p Principal) bool {
	query, _ := url.ParseQuery(r.URL.RawQuery)
	if len(query["checkout"]) == 0 {
		return false
	}
	_, bound := b.resolveCheckoutContact(r, p)
	return !bound
}

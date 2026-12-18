package identity

import (
	"net/http"
	"net/url"
	"strconv"
)

type checkoutContact struct {
	request string
	addons  []orderAddon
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
	return query.Encode()
}

func (c checkoutContact) orderURL(lang string) string {
	return "/portal/requests/" + c.request + "?" + c.selection(lang).Encode() + "#order-summary"
}

// resolveCheckoutContact accepts only a local request owned by the current
// workspace. The destination reloads checkout and evaluates its current terms,
// billing eligibility and available selections.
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
	// An order placed meanwhile, for example by another participant, ends the
	// review this form would return to.
	if err != nil || len(rows) != 1 || rows[0].ProjectOrder != "" || rows[0].Ordered {
		return checkoutContact{}, false
	}
	// Contact carries catalogue choices. The checkout read decides whether each
	// choice still applies to the current accepted offer, including its hosting.
	_, addons, valid := selectedAddons(query, rows[0].Product, true)
	return checkoutContact{request: id, addons: addons}, valid
}

// checkoutContactForeign reports whether a contact form names a checkout that
// the current workspace cannot read. Such a form was issued to another
// workspace, for example one left open across a sign-out and sign-in in the
// same browser, so saving it would write that workspace's details here. A
// failed read also refuses the save; the reload drops the checkout context.
func (b *browser) checkoutContactForeign(r *http.Request, p Principal) bool {
	query, err := url.ParseQuery(r.URL.RawQuery)
	ids := query["checkout"]
	if len(ids) == 0 {
		return false
	}
	if err != nil || len(r.URL.RawQuery) > 2048 || len(ids) != 1 || !opaqueRequestID.MatchString(ids[0]) {
		return true
	}
	rows, err := b.foundation.readRequests(r.Context(), p, ids[0])
	return err != nil || len(rows) != 1
}

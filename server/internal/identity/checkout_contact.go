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
	if err != nil || len(rows) != 1 || rows[0].ProjectOrder != "" {
		return checkoutContact{}, false
	}
	// Contact carries catalogue choices. The checkout read decides whether each
	// choice still applies to the current accepted offer, including its hosting.
	_, addons, valid := selectedAddons(query, rows[0].Product, true)
	return checkoutContact{request: id, addons: addons}, valid
}

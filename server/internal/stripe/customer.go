package stripe

import (
	"context"
	"errors"
	"net/http"
	"net/url"
)

// ReverseChargeCustomer is a company in another EU country with a verified VAT
// number. Stripe prints these details, the VAT number and the footer on each of
// its invoices, and adds no VAT.
type ReverseChargeCustomer struct {
	Name, Email, Street, Zip, City, Country string
	VATNumber, Footer, Locale               string
	Metadata                                map[string]string
}

// SaveReverseChargeCustomer creates the customer, or updates the one with the given
// ID, and returns its ID. Without an ID it first looks for the order's customer from
// an attempt that failed. An update keeps the VAT number it was created with.
func (c *Client) SaveReverseChargeCustomer(ctx context.Context, key, id string, customer ReverseChargeCustomer) (string, error) {
	if customer.Name == "" || customer.Country == "" || customer.VATNumber == "" || (id != "" && !customerID.MatchString(id)) {
		return "", errors.New("stripe: invalid reverse charge customer")
	}
	if id == "" {
		var err error
		id, err = c.orderCustomer(ctx, customer)
		if err != nil {
			return "", err
		}
	}
	f := url.Values{
		"name": {customer.Name}, "email": {customer.Email},
		"address[line1]": {customer.Street}, "address[postal_code]": {customer.Zip},
		"address[city]": {customer.City}, "address[country]": {customer.Country},
		"tax_exempt":               {"reverse"},
		"invoice_settings[footer]": {customer.Footer}, "preferred_locales[0]": {customer.Locale},
	}
	for k, v := range customer.Metadata {
		f.Set("metadata["+k+"]", v)
	}
	path := "/v1/customers"
	if id == "" {
		f.Set("tax_id_data[0][type]", "eu_vat")
		f.Set("tax_id_data[0][value]", customer.VATNumber)
	} else {
		path += "/" + id
	}
	var saved struct {
		ID        string `json:"id"`
		TaxExempt string `json:"tax_exempt"`
		LiveMode  *bool  `json:"livemode"`
	}
	if err := c.call(ctx, http.MethodPost, path, f, key, &saved); err != nil {
		return "", err
	}
	if !customerID.MatchString(saved.ID) || (id != "" && saved.ID != id) || saved.TaxExempt != "reverse" ||
		c.sandbox && (saved.LiveMode == nil || *saved.LiveMode) {
		return "", errors.New("stripe: response malformed")
	}
	return saved.ID, nil
}

// orderCustomer finds the reverse charge customer an earlier attempt created for the
// same order. Stripe's list is current at once, unlike its search.
func (c *Client) orderCustomer(ctx context.Context, customer ReverseChargeCustomer) (string, error) {
	order := customer.Metadata["portal_order"]
	if order == "" || customer.Email == "" {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(ctx, c.http.Timeout)
	defer cancel()
	query := url.Values{"email": {customer.Email}, "limit": {"100"}}
	seen := make(map[string]bool)
	for {
		var list struct {
			HasMore *bool `json:"has_more"`
			Data    []struct {
				ID        string            `json:"id"`
				TaxExempt string            `json:"tax_exempt"`
				Metadata  map[string]string `json:"metadata"`
			} `json:"data"`
		}
		if err := c.call(ctx, http.MethodGet, "/v1/customers", query, "", &list); err != nil {
			// Live checkout supports keys that Stripe denies access to the list.
			// An interrupted lookup cannot establish that the customer is absent.
			var refusal *Error
			if !c.sandbox && query.Get("starting_after") == "" && errors.As(err, &refusal) && refusal.Status == http.StatusForbidden {
				return "", nil
			}
			return "", err
		}
		if list.Data == nil || list.HasMore == nil || *list.HasMore && len(list.Data) == 0 {
			return "", errors.New("stripe: malformed customer list")
		}
		for _, found := range list.Data {
			if !customerID.MatchString(found.ID) || seen[found.ID] {
				return "", errors.New("stripe: malformed customer list")
			}
			seen[found.ID] = true
			if found.Metadata["portal_order"] == order && found.TaxExempt == "reverse" {
				return found.ID, nil
			}
		}
		if !*list.HasMore {
			return "", nil
		}
		query.Set("starting_after", list.Data[len(list.Data)-1].ID)
	}
}

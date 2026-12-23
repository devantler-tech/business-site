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
// ID, and returns its ID. An update keeps the VAT number it was created with.
func (c *Client) SaveReverseChargeCustomer(ctx context.Context, key, id string, customer ReverseChargeCustomer) (string, error) {
	if customer.Name == "" || customer.Country == "" || customer.VATNumber == "" || (id != "" && !customerID.MatchString(id)) {
		return "", errors.New("stripe: invalid reverse charge customer")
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
	}
	if err := c.call(ctx, http.MethodPost, path, f, key, &saved); err != nil {
		return "", err
	}
	if !customerID.MatchString(saved.ID) || (id != "" && saved.ID != id) || saved.TaxExempt != "reverse" {
		return "", errors.New("stripe: response malformed")
	}
	return saved.ID, nil
}

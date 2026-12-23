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

// CreateReverseChargeCustomer returns the new customer's ID.
func (c *Client) CreateReverseChargeCustomer(ctx context.Context, key string, customer ReverseChargeCustomer) (string, error) {
	if customer.Name == "" || customer.Country == "" || customer.VATNumber == "" {
		return "", errors.New("stripe: invalid reverse charge customer")
	}
	f := url.Values{
		"name": {customer.Name}, "email": {customer.Email},
		"address[line1]": {customer.Street}, "address[postal_code]": {customer.Zip},
		"address[city]": {customer.City}, "address[country]": {customer.Country},
		"tax_exempt": {"reverse"}, "tax_id_data[0][type]": {"eu_vat"}, "tax_id_data[0][value]": {customer.VATNumber},
		"invoice_settings[footer]": {customer.Footer}, "preferred_locales[0]": {customer.Locale},
	}
	for k, v := range customer.Metadata {
		f.Set("metadata["+k+"]", v)
	}
	var created struct {
		ID        string `json:"id"`
		TaxExempt string `json:"tax_exempt"`
	}
	if err := c.call(ctx, http.MethodPost, "/v1/customers", f, key, &created); err != nil {
		return "", err
	}
	if !customerID.MatchString(created.ID) || created.TaxExempt != "reverse" {
		return "", errors.New("stripe: response malformed")
	}
	return created.ID, nil
}

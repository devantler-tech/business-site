package identity

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
)

var errContactDetailsRequired = errors.New("contact details are required to order")

// contactGaps are the details a customer still has to give before ordering.
type contactGaps struct {
	Contact bool // name and email, for the order confirmation
	Email   bool // another email: the saved one cannot get the order confirmation
	Billing bool // country and address, for the invoice
}

func (g contactGaps) Any() bool { return g.Contact || g.Email || g.Billing }

// missingContactDetails reads what an order needs. Denmark and EU countries are
// saved only with an address. A linked Numina contact does not replace the
// country: only the saved one tells whether the project needs an assessment first.
func missingContactDetails(ctx context.Context, db queryRower, client string) (contactGaps, error) {
	var g contactGaps
	var email string
	err := db.QueryRow(ctx, `SELECT NOT EXISTS(SELECT FROM portal_contacts WHERE client_id=$1),
 coalesce((SELECT email FROM portal_contacts WHERE client_id=$1),''),
 NOT EXISTS(SELECT FROM portal_contacts WHERE client_id=$1 AND billing_country<>'')`, client).Scan(&g.Contact, &email, &g.Billing)
	if err != nil {
		return contactGaps{}, errTriageStorage
	}
	g.Email = !g.Contact && !contactEmail(email)
	return g, nil
}

// returnToOrder says that the order was not placed and shows the order page again
// with the add-ons the refused form carried. That page checks every choice itself.
func (b *browser) returnToOrder(w http.ResponseWriter, r *http.Request) {
	checkout := checkoutContact{request: r.PathValue("id")}
	for _, value := range r.PostForm["addon"] {
		id, rest, _ := strings.Cut(value, ":")
		units, _, _ := strings.Cut(rest, ":")
		if quantity, err := strconv.Atoi(units); err == nil {
			checkout.addons = append(checkout.addons, orderAddon{ID: id, Quantity: quantity})
		}
	}
	page, _, _ := strings.Cut(checkout.orderURL(language(r)), "#")
	http.Redirect(w, r, page+"&vat=changed", http.StatusSeeOther)
}

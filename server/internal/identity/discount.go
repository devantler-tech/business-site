package identity

import (
	"fmt"
	"unicode/utf8"
)

// priceDiscount is an agreed discount: the operator quoted less than the
// catalogue price the quote started from. ListMinor is that catalogue price.
type priceDiscount struct {
	ListMinor, PriceMinor int64
}

// agreedDiscount returns nil unless the price is below a stored catalogue price.
func agreedDiscount(listMinor, priceMinor int64) *priceDiscount {
	if listMinor <= priceMinor {
		return nil
	}
	return &priceDiscount{ListMinor: listMinor, PriceMinor: priceMinor}
}

func (d priceDiscount) ListDKK() int64     { return d.ListMinor / 100 }
func (d priceDiscount) DiscountDKK() int64 { return (d.ListMinor - d.PriceMinor) / 100 }

// OneTimeDiscount and MonthlyDiscount are what the customer sees and what the
// payment and invoice lines name. They never change an amount. A consultation
// is not the catalogue product, so its price is never compared with it, and an
// application that already runs is not built at a discount.
func (d projectProposal) OneTimeDiscount() *priceDiscount {
	if d.Service.Kind == proposalServiceAppointment || d.AlreadyRuns() {
		return nil
	}
	return agreedDiscount(d.CatalogueOneTimeMinor, d.OneTimeMinor)
}

// MonthlyDiscount is nil without a monthly price: that quote has no hosting, so
// it gives no hosting away.
func (d projectProposal) MonthlyDiscount() *priceDiscount {
	if d.Service.Kind == proposalServiceAppointment || d.MonthlyMinor == 0 {
		return nil
	}
	return agreedDiscount(d.CatalogueMonthlyMinor, d.MonthlyMinor)
}

// discountLine adds the catalogue price and each discount taken off it to an
// invoice or payment line, keeping it at most 200 characters. The launch
// discount comes off the quoted price, so it follows an agreed one.
func discountLine(line, lang string, agreed *priceDiscount, launch *launchPlace) string {
	return periodDiscountLine(line, "", lang, agreed, launch)
}

// periodDiscountLine keeps the billing period whole: only the scope is shortened.
func periodDiscountLine(line, period, lang string, agreed *priceDiscount, launch *launchPlace) string {
	if agreed == nil && launch == nil {
		return line + period
	}
	list, off, launchOff := "list price", "discount", "%d%% introductory discount"
	if lang == "da" {
		list, off, launchOff = "normalpris", "rabat", "introduktionsrabat %d %%"
	}
	var suffix string
	if agreed != nil {
		suffix = fmt.Sprintf(" — %s %d DKK, %s −%d DKK", list, agreed.ListDKK(), off, agreed.DiscountDKK())
	} else {
		suffix = fmt.Sprintf(" — %s %d DKK", list, launch.ListDKK())
	}
	if launch != nil {
		suffix += fmt.Sprintf(", "+launchOff+" −%d DKK", launch.Percent, launch.DiscountDKK())
	}
	suffix = period + suffix
	for utf8.RuneCountInString(line)+utf8.RuneCountInString(suffix) > 200 {
		_, size := utf8.DecodeLastRuneInString(line)
		line = line[:len(line)-size]
	}
	return line + suffix
}

// Note names the normal price and the discount for the customer.
func (d priceDiscount) Note(lang string) string {
	if lang == "da" {
		return fmt.Sprintf("Normalpris %s, rabat −%s", dkk(lang, d.ListDKK()), dkk(lang, d.DiscountDKK()))
	}
	return fmt.Sprintf("Normal price %s, discount −%s", dkk(lang, d.ListDKK()), dkk(lang, d.DiscountDKK()))
}

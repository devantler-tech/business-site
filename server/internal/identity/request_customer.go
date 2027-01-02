package identity

// cspell:words adresse hjemmeside kunden kundens laver navn privatperson virksomhed ønsker

import (
	"context"
	"slices"
	"strings"
)

// requestCustomer tells the operator who asks for a project, before they answer with an offer.
type requestCustomer struct {
	Name, Company, CVR, Email string
	Website, About            string // the customer's own answers
	Private                   bool   // a private person, by their own answer
	Summary                   string // the same and the request, in one text to copy
}

// awaitsOffer is a project that the operator still has to decide on.
func (d projectRequest) awaitsOffer(v proposalVisibility) bool {
	return d.Closed == nil && !d.Ordered && (v.Active == 0 || slices.Contains(d.DeclinedVersions, int32(v.Active)))
}

// readRequestCustomer prefers the contact details, which the customer can correct.
func (s *Foundation) readRequestCustomer(ctx context.Context, p Principal, request projectRequest, lang string) (*requestCustomer, error) {
	if err := s.sharingOperator(ctx, p); err != nil {
		return nil, err
	}
	var c requestCustomer
	if err := s.pool.QueryRow(ctx, `SELECT coalesce(c.name,i.name,''),coalesce(c.company,i.company,''),coalesce(c.cvr,i.cvr,''),coalesce(c.email,''),
 coalesce(i.website,''),coalesce(i.about,''),coalesce(i.kind='private',false)
 FROM portal_requests q LEFT JOIN portal_contacts c ON c.client_id=q.client_id
 LEFT JOIN portal_customer_introductions i ON i.client_id=q.client_id WHERE q.id=$1`, request.ID).
		Scan(&c.Name, &c.Company, &c.CVR, &c.Email, &c.Website, &c.About, &c.Private); err != nil {
		return nil, errTriageStorage
	}
	if err := s.sharingOperator(ctx, p); err != nil {
		return nil, err
	}
	c.Summary = c.summary(request, lang)
	return &c, nil
}

// Missing names what we don't know yet. Customers from before the question have not answered it.
func (c requestCustomer) Missing(lang string) string {
	labels := [3]string{"name", "email address", "what they do"}
	if lang == "da" {
		labels = [3]string{"navn", "e-mailadresse", "hvad kunden laver"}
	}
	var missing []string
	for i, known := range [3]string{c.Name, c.Email, c.About} {
		if known == "" {
			missing = append(missing, labels[i])
		}
	}
	return strings.Join(missing, ", ")
}

func (c requestCustomer) summary(request projectRequest, lang string) string {
	labels := [7]string{"Name", "Company", "Email", "Request", "Website", "About", "Private person"}
	if lang == "da" {
		labels = [7]string{"Navn", "Virksomhed", "E-mail", "Ønsker", "Hjemmeside", "Om kunden", "Privatperson"}
	}
	name := labels[0]
	if c.Private {
		name = labels[6]
	}
	var lines []string
	for _, line := range [][2]string{{name, c.Name}, {labels[1], c.Company}, {"CVR", c.CVR}, {labels[2], c.Email}, {labels[4], c.Website}, {labels[5], c.About}, {labels[3], request.Title}} {
		if line[1] != "" {
			lines = append(lines, line[0]+": "+line[1])
		}
	}
	return strings.Join(lines, "\n") + "\n\n" + request.Brief
}

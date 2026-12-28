// cspell:words Freja
package identity

import (
	"maps"
	"testing"
)

// TestKnownPeople tells a customer from someone who only signed in. An invoice address counts
// like the contact address, and one agreement is enough when two workspaces share an address.
func TestKnownPeople(t *testing.T) {
	weeklyTrial(t, func(s weeklySeed) {
		s.exec(`DELETE FROM portal_contacts`)
		contact := func(client, email, invoice string) {
			s.exec(`INSERT INTO portal_contacts(client_id,name,email,company,revision,invoice_email) VALUES($1,'Fictional Freja',$2,'',1,$3)`, client, email, invoice)
		}
		contact("signed-in", "Curious@example.invalid", "")
		contact("ordered", "Buyer@example.invalid", "Invoices@example.invalid")
		order := s.order("ordered", "card", 9900, weeklyDay(1))
		s.exec(`INSERT INTO portal_mail_outbox(id,order_id,kind,recipient,subject,body) VALUES($1,$2,'order-confirmation','Before@example.invalid','s','b')`, secret(), order)
		contact("accepted", "accepted@example.invalid", "")
		s.exec(`INSERT INTO portal_proposal_acceptances(id,request_id,client_id,client_issuer,client_subject,context_key,proposal_version,visibility_event,content_hash,recorded_at)
 VALUES($1,$2,'accepted','https://fixture.invalid','Fictional Freja',$3,1,1,encode(sha256('offer'),'hex'),$4)`, secret(), secret(), secret(), weeklyDay(7))
		contact("second-workspace", "buyer@example.invalid", "")
		known, err := KnownPeople(t.Context(), s.tx)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]bool{
			"curious@example.invalid": false, "buyer@example.invalid": true,
			"invoices@example.invalid": true, "accepted@example.invalid": true,
			"before@example.invalid": true,
		}
		if !maps.Equal(known, want) {
			t.Errorf("the portal knows %v instead of %v", known, want)
		}
		s.exec(`DROP TABLE portal_contacts CASCADE`)
		if known, err := KnownPeople(t.Context(), s.tx); err == nil || known != nil {
			t.Error("a missing table looks like a portal without people")
		}
	})
}

package identity

import (
	"fmt"
	"testing"
	"time"
)

func TestCardEUPrivateLimitReservesPaceUntilStripeConfirmsRemoval(t *testing.T) {
	const (
		hostingMinor = 12_500
		slowMinor    = 50_000
		baselineRoom = 700_000
		paceRoom     = baselineRoom - 12*slowMinor
		orderMinor   = euPrivateLimitMinor*(100+vatPercent)/100 - 12*hostingMinor - baselineRoom
	)
	b, _ := cardOrderWithoutCountryFixture(t, orderMinor, hostingMinor)
	owner := migrationDB(t)
	order := secret()
	month := billingMonth("card", time.Now())
	firstMonth := month.AddDate(0, -3, 0)
	placed := firstMonth.AddDate(0, -1, 0)
	fixtureExec(t, owner, `WITH placed AS (
 INSERT INTO portal_orders(id,request_id,client_id,acceptance_id,client_issuer,client_subject,collection,
   one_time_minor,monthly_minor,monthly_from,placed_at,service_content_format,vat_treatment,vat_country)
 SELECT $1,a.request_id,a.client_id,a.id,a.client_issuer,a.client_subject,'card',
   p.one_time_minor,p.monthly_minor,$2,$3,CASE WHEN p.content_format=2 THEN 2 END,'eu-private','DE'
 FROM portal_proposal_acceptances a JOIN portal_proposals p ON p.request_id=a.request_id AND p.version=a.proposal_version
 WHERE a.request_id=$4 RETURNING id,placed_at
 ) INSERT INTO portal_card_checkouts(session_id,order_id,purpose,attempt,url,expires_at,state,subscription_id)
 SELECT 'cs_room_fixture',id,'monthly',1,'https://fixture.invalid',placed_at+interval '1 day','paid','sub_room_fixture' FROM placed`,
		order, firstMonth, placed, proposalRequestID)
	fixtureExec(t, owner, `INSERT INTO portal_order_completions(order_id,operator_issuer,operator_subject,completed_at)
 VALUES($1,'https://fixture.invalid','fixture-operator',$2)`, order, firstMonth.AddDate(0, 0, 1))

	recordAgreement := func(tier string, addonMinor int64, renewal time.Time) string {
		t.Helper()
		change := secret()
		accepted := renewal.AddDate(0, 0, -1)
		fixtureExec(t, owner, `WITH agreement AS (
 INSERT INTO portal_pace_agreements(id,order_id,addon_id,addon_minor,monthly_minor,effective_month,accepted_at,
   issuer,subject,lang,review_sha256,terms_sha256,recipient,mail_subject,mail_body,notice_required,early_start_at)
 VALUES($1,$2,$3,$4,$4::bigint+$5::bigint,$6,$7,'https://fixture.invalid','fixture-customer','en',$8,
   repeat('a',64),'client@example.invalid','Fixture agreement','Fixture receipt',$4>0,CASE WHEN $4>0 THEN $7::timestamptz END)
 RETURNING id,order_id,addon_minor,accepted_at
 ) INSERT INTO portal_card_pace_intents(change_id,order_id,subscription_id,price_id,ready_at)
 SELECT id,order_id,'sub_room_fixture',CASE WHEN addon_minor>0 THEN 'price_slow' ELSE '' END,accepted_at FROM agreement`,
			change, order, tier, addonMinor, hostingMinor, renewal, accepted, fmt.Sprintf("%x", digest(change)))
		return change
	}
	confirmApplication := func(change string, renewal time.Time) {
		t.Helper()
		fixtureExec(t, owner, `INSERT INTO portal_card_pace_applications(change_id,applied_at) VALUES($1,$2)`, change, renewal.Add(-time.Hour))
	}
	checkRoom := func(stage string, room int64) {
		t.Run(stage, func(t *testing.T) { assertEURoomLeft(t, b, room) })
	}

	checkRoom("hosting only", baselineRoom)
	slowMonth := month.AddDate(0, -2, 0)
	slow := recordAgreement("pace-slow", slowMinor, slowMonth)
	checkRoom("Pace agreed before Stripe applies it", paceRoom)
	endMonth := month.AddDate(0, -1, 0)
	end := recordAgreement(endPaceID, 0, endMonth)
	checkRoom("Pace end and earlier application both awaiting Stripe", paceRoom)
	confirmApplication(slow, slowMonth)
	seedPaceSettlement(t, b, order, monthPeriod(slowMonth), slowMonth.Add(time.Hour), hostingMinor+slowMinor)
	checkRoom("first Pace renewal paid", paceRoom)

	checkRoom("Pace end awaiting Stripe confirmation", paceRoom)
	confirmApplication(end, endMonth)
	checkRoom("Pace end confirmed by Stripe", baselineRoom)

	// The application may have reached Stripe even when its confirmation was lost.
	restarted := recordAgreement("pace-slow", slowMinor, month)
	fixtureExec(t, owner, `WITH withdrawal AS (
 INSERT INTO portal_pace_withdrawals(id,change_id,withdrawn_at,issuer,subject,recipient,mail_subject,mail_body)
 VALUES($1,$2,$3,'https://fixture.invalid','fixture-customer','client@example.invalid','Fixture withdrawal','Fixture receipt')
 RETURNING change_id
 ) INSERT INTO portal_card_pace_reversions(change_id,renew_month) SELECT change_id,$4 FROM withdrawal`,
		secret(), restarted, month.Add(-2*time.Hour), month)
	checkRoom("Pace withdrawal awaiting Stripe reversion", paceRoom)
	fixtureExec(t, owner, `INSERT INTO portal_card_pace_reversion_applications(change_id,applied_at) VALUES($1,$2)`, restarted, month.Add(-time.Hour))
	checkRoom("Pace withdrawal reverted by Stripe", baselineRoom)
}

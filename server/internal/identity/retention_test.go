package identity

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestRetentionPurgesSupportAuditAfterNinetyDays(t *testing.T) {
	_ = fixtureDB(t)
	migrator := migrationDB(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Second)
	if _, err := migrator.Exec(ctx, `INSERT INTO portal_operator_audit(at,actor_issuer,actor_subject,actor_kind,action,outcome)
 VALUES($1,'https://retention.example.invalid','operator','operator','support.view','allowed'),
       ($1,'https://retention.example.invalid','operator','operator','support.request-recorded','allowed'),
       ($1,'https://retention.example.invalid','operator','operator','customers.view','allowed'),
       ($2,'https://retention.example.invalid','operator','operator','support.view','allowed')`,
		now.AddDate(0, 0, -91), now.AddDate(0, 0, -90)); err != nil {
		t.Fatal(err)
	}
	if _, err := PurgeExpiredClients(ctx, migrator, now); err != nil {
		t.Fatal(err)
	}
	var support, other int
	if err := migrator.QueryRow(ctx, `SELECT count(*) FILTER (WHERE action LIKE 'support.%'),
 count(*) FILTER (WHERE action='customers.view') FROM portal_operator_audit`).Scan(&support, &other); err != nil || support != 1 || other != 1 {
		t.Fatalf("support audit retention applied to the wrong records: %d support, %d other, %v", support, other, err)
	}
}

func TestRetentionPurgesOnlyExpiredProblemReports(t *testing.T) {
	_ = fixtureDB(t)
	migrator := migrationDB(t)
	now := time.Now().UTC().Truncate(time.Second)
	if _, err := migrator.Exec(t.Context(), `INSERT INTO portal_issue_reports
 (id, received_at, kind, locale, category, location, reason, reporter_name, reporter_email, input_hash)
 VALUES ($1,$4,'problem','en','display','','Expired report','','',decode(repeat('00',32),'hex')),
        ($2,$5,'problem','en','other','','Current report','','',decode(repeat('00',32),'hex')),
        ($3,$4,'hosting','en','child-safety','https://fixture.invalid','Hosted content report','','',decode(repeat('00',32),'hex'))`,
		secret(), secret(), secret(), now.AddDate(0, 0, -90), now.AddDate(0, 0, -89)); err != nil {
		t.Fatal(err)
	}
	if _, err := PurgeExpiredClients(t.Context(), migrator, now); err != nil {
		t.Fatal(err)
	}
	var problems, notices int
	if err := migrator.QueryRow(t.Context(), `SELECT count(*) FILTER (WHERE kind='problem'),count(*) FILTER (WHERE kind='hosting')
 FROM portal_issue_reports`).Scan(&problems, &notices); err != nil || problems != 1 || notices != 1 {
		t.Fatalf("retention left %d everyday reports and %d hosted content reports: %v", problems, notices, err)
	}
}

// TestRetentionPurgesFormerClientsAfterThreeYears deletes every portal record
// of a client whose memberships all ended more than three years ago, and
// nothing of a client who is still a member, an operator workspace or a
// client who left more recently.
func TestRetentionPurgesFormerClientsAfterThreeYears(t *testing.T) {
	_, _ = seedEveryRelation(t)
	migrator := migrationDB(t)
	ctx := t.Context()
	var client, order string
	if err := migrator.QueryRow(ctx, `SELECT client_id,id FROM portal_orders`).Scan(&client, &order); err != nil {
		t.Fatal(err)
	}
	if _, err := migrator.Exec(ctx, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief,project_order_id)
 VALUES($1,$2,$3,'website','Fictional feature','Update the fictional booking form',$4)`, secret(), client, secret(), order); err != nil {
		t.Fatal("seed the feature linked to the former workspace", err)
	}
	if _, err := migrator.Exec(ctx, `INSERT INTO portal_numina_contacts(client_id,contact_id) VALUES($1,'fixture-former-contact')`, client); err != nil {
		t.Fatal(err)
	}
	if _, err := migrator.Exec(ctx, `INSERT INTO portal_workspaces(id) VALUES($1)`, client); err != nil {
		t.Fatal(err)
	}
	if _, err := migrator.Exec(ctx, `UPDATE portal_memberships SET revoked=true WHERE client_id=$1`, client); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if n, err := PurgeExpiredClients(ctx, migrator, now); err != nil || n != 0 {
		t.Fatalf("a client who left today was purged: %d %v", n, err)
	}
	// Everyone's history now lies more than three years back; only the client
	// with no active membership is due.
	if _, err := migrator.Exec(ctx, `UPDATE portal_membership_transitions SET recorded_at=$1`, now.AddDate(-RetentionYears, 0, -1)); err != nil {
		t.Fatal(err)
	}
	if n, err := PurgeExpiredClients(ctx, migrator, now.AddDate(0, 0, -2)); err != nil || n != 0 {
		t.Fatalf("a client purged before three years had passed: %d %v", n, err)
	}
	if n, err := PurgeExpiredClients(ctx, migrator, now); err != nil || n != 1 {
		t.Fatalf("the former client was not purged once: %d %v", n, err)
	}
	var workspaces int
	if err := migrator.QueryRow(ctx, `SELECT count(*) FROM portal_workspaces WHERE id=$1`, client).Scan(&workspaces); err != nil || workspaces != 0 {
		t.Fatal("the former client's workspace identifier was retained", workspaces, err)
	}
	for _, table := range []string{"portal_memberships", "portal_membership_transitions", "portal_invitations", "portal_contacts", "portal_requests", "portal_proposals",
		"portal_hosted_websites", "portal_hosted_domains",
		"portal_proposal_visibility", "portal_proposal_reviews", "portal_proposal_acceptances", "portal_invoices", "portal_credit_transfers", "portal_credit_revisions",
		"portal_work_approvals", "portal_work_revocations", "portal_work_current", "portal_orders", "portal_numina_contacts", "portal_request_closures", "portal_asked_kinds", "portal_project_progress_answers", "portal_news_sites", "portal_news_posts"} {
		var left int
		if err := migrator.QueryRow(ctx, "SELECT count(*) FROM public."+table+" WHERE client_id=$1", client).Scan(&left); err != nil || left != 0 {
			t.Errorf("%s kept %d of the former client's records: %v", table, left, err)
		}
	}
	for _, table := range []string{"portal_order_charges", "portal_invoice_mails", "portal_card_checkouts", "portal_order_ends", "portal_card_cancellations", "portal_charge_reversals", "portal_card_money",
		"portal_earlier_order_ends", "portal_earlier_card_cancellations",
		"portal_order_withdrawals", "portal_withdrawal_cancellations", "portal_order_completions", "portal_withdrawal_settlements", "portal_mail_outbox", "portal_mail_deliveries", "portal_order_addons", "portal_addon_ends", "portal_addon_removals"} {
		var left int
		if err := migrator.QueryRow(ctx, "SELECT count(*) FROM public."+table).Scan(&left); err != nil || left != 0 {
			t.Errorf("%s kept %d of the former client's order records: %v", table, left, err)
		}
	}
	// The launch place stays taken, without who took it.
	var places int
	if err := migrator.QueryRow(ctx, `SELECT count(*) FROM portal_launch_places WHERE client_id IS NULL AND order_id IS NULL`).Scan(&places); err != nil || places != 1 {
		t.Errorf("the former client's launch place was not kept anonymously: %d %v", places, err)
	}
	var others, operators, events int
	if err := migrator.QueryRow(ctx, `SELECT (SELECT count(*) FROM portal_memberships WHERE client_id='reset-contact-client' AND NOT revoked)+(SELECT count(*) FROM portal_contacts WHERE client_id='reset-contact-client'),
 (SELECT count(*) FROM portal_memberships WHERE role='operator'),(SELECT count(*) FROM portal_stripe_events)`).Scan(&others, &operators, &events); err != nil || others != 2 || operators == 0 || events != 1 {
		t.Fatalf("records of others were purged: client=%d operators=%d events=%d %v", others, operators, events, err)
	}
	if n, err := PurgeExpiredClients(ctx, migrator, now); err != nil || n != 0 {
		t.Fatalf("a second purge found more: %d %v", n, err)
	}
}

// formerClient seeds a client whose only member left long ago, with one
// record the purge would delete.
func formerClient(t *testing.T, migrator *pgxpool.Pool, client string) {
	t.Helper()
	ctx := t.Context()
	for _, seed := range []string{
		`INSERT INTO portal_memberships(issuer,subject,client_id,role,revoked) VALUES('https://retention.example.invalid',$1||'-member',$1,'client',true)`,
		`UPDATE portal_membership_transitions SET recorded_at=now()-interval '4 years' WHERE client_id=$1`,
		`INSERT INTO portal_numina_contacts(client_id,contact_id) VALUES($1,$1||'-contact')`,
	} {
		if _, err := migrator.Exec(ctx, seed, client); err != nil {
			t.Fatal(err)
		}
	}
}

func numinaContacts(t *testing.T, migrator *pgxpool.Pool, client string) int {
	t.Helper()
	var n int
	if err := migrator.QueryRow(t.Context(), `SELECT count(*) FROM portal_numina_contacts WHERE client_id=$1`, client).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestRetentionRechecksUnderLock serializes the purge against a membership
// written after the candidate query: the purge waits for the writer, then
// finds the client active again and deletes nothing. A pending invitation
// keeps a former client as well.
func TestRetentionRechecksUnderLock(t *testing.T) {
	runtime := fixtureDB(t)
	migrator := migrationDB(t)
	ctx := t.Context()
	formerClient(t, migrator, "returning-client")
	formerClient(t, migrator, "invited-client")
	if _, err := migrator.Exec(ctx, `INSERT INTO portal_invitations(token_digest,issuer,subject,client_id,role,expires_at) VALUES(sha256('retention-invitation'),'https://retention.example.invalid','invited','invited-client','client',now()+interval '1 hour')`); err != nil {
		t.Fatal(err)
	}
	cutoff := time.Now().AddDate(-RetentionYears, 0, 0)
	redeem, err := runtime.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = redeem.Rollback(ctx) }()
	if _, err = redeem.Exec(ctx, `INSERT INTO portal_memberships(issuer,subject,client_id,role) VALUES('https://retention.example.invalid','returning','returning-client','client')`); err != nil {
		t.Fatal(err)
	}
	type result struct {
		deleted bool
		err     error
	}
	done := make(chan result, 1)
	go func() {
		deleted, err := purgeOne(ctx, migrator, "returning-client", cutoff)
		done <- result{deleted, err}
	}()
	for waiting := 0; waiting == 0; {
		select {
		case r := <-done:
			t.Fatalf("the purge did not wait for the membership writer: %+v", r)
		case <-time.After(20 * time.Millisecond):
		}
		if err = migrator.QueryRow(ctx, `SELECT count(*) FROM pg_locks WHERE NOT granted AND relation='public.portal_memberships'::regclass`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
	}
	if err = redeem.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if r := <-done; r.err != nil || r.deleted {
		t.Fatalf("a client who returned during the purge was purged: %+v", r)
	}
	if n, err := PurgeExpiredClients(ctx, migrator, time.Now()); err != nil || n != 0 {
		t.Fatalf("an active or invited client was purged: %d %v", n, err)
	}
	if numinaContacts(t, migrator, "returning-client") != 1 || numinaContacts(t, migrator, "invited-client") != 1 {
		t.Fatal("records of an active or invited client were deleted")
	}
}

// TestRetentionCountsMoveToAnotherClient dates a client's last membership by
// the member's move to another client, which is recorded under the new client.
func TestRetentionCountsMoveToAnotherClient(t *testing.T) {
	_ = fixtureDB(t)
	migrator := migrationDB(t)
	ctx := t.Context()
	formerClient(t, migrator, "left-client")
	if _, err := migrator.Exec(ctx, `UPDATE portal_memberships SET client_id='new-client',revoked=false WHERE client_id='left-client'`); err != nil {
		t.Fatal(err)
	}
	if n, err := PurgeExpiredClients(ctx, migrator, time.Now()); err != nil || n != 0 || numinaContacts(t, migrator, "left-client") != 1 {
		t.Fatalf("a client whose member moved away today was purged: %d %v", n, err)
	}
	if n := purgeAged(t, migrator); n != 1 || numinaContacts(t, migrator, "left-client") != 0 {
		t.Fatalf("the former client was not purged three years after the move: %d", n)
	}
	var members, history int
	if err := migrator.QueryRow(ctx, `SELECT (SELECT count(*) FROM portal_memberships WHERE client_id='new-client' AND NOT revoked),(SELECT count(*) FROM portal_membership_transitions WHERE client_id='new-client')`).Scan(&members, &history); err != nil || members != 1 || history == 0 {
		t.Fatalf("the moved member's membership or history was deleted: %d %d %v", members, history, err)
	}
}

// TestRetentionKeepsHistoryOtherApprovalsCite purges a former client whose
// member once approved another client's work as operator, and keeps the
// history that approval cites.
func TestRetentionKeepsHistoryOtherApprovalsCite(t *testing.T) {
	b, op := approvalFixture(t)
	_ = savedApproval(t, b, op)
	migrator := migrationDB(t)
	ctx := t.Context()
	if _, err := migrator.Exec(ctx, `UPDATE portal_memberships SET client_id='retired-operator-client',role='client',revoked=true WHERE (issuer,subject) IN (SELECT operator_issuer,operator_subject FROM portal_work_approvals)`); err != nil {
		t.Fatal(err)
	}
	if n := purgeAged(t, migrator); n != 1 {
		t.Fatalf("the former client was not purged: %d", n)
	}
	var approvals, cited, members int
	if err := migrator.QueryRow(ctx, `SELECT (SELECT count(*) FROM portal_work_approvals),
 (SELECT count(*) FROM portal_work_approvals w JOIN portal_membership_transitions x ON x.incarnation=w.operator_incarnation),
 (SELECT count(*) FROM portal_memberships WHERE client_id='retired-operator-client')`).Scan(&approvals, &cited, &members); err != nil || approvals != 1 || cited != 1 || members != 0 {
		t.Fatalf("approvals=%d cited=%d retired memberships=%d %v", approvals, cited, members, err)
	}
}

func TestRetentionKeepsHistoryOtherProposalSharesCite(t *testing.T) {
	acceptedServiceQuoteFixture(t, proposalServiceSoftware)
	migrator := migrationDB(t)
	ctx := t.Context()
	if _, err := migrator.Exec(ctx, `UPDATE portal_memberships SET client_id='retired-operator-client',role='client',revoked=true
 WHERE incarnation IN (SELECT operator_incarnation FROM portal_proposal_visibility)`); err != nil {
		t.Fatal("prepare the former client's membership", err)
	}
	if n := purgeAged(t, migrator); n != 1 {
		t.Fatalf("the former client was not purged: %d", n)
	}
	var retained, membership bool
	if err := migrator.QueryRow(ctx, `SELECT
 EXISTS (SELECT 1 FROM portal_proposal_visibility v JOIN portal_membership_transitions t ON t.incarnation=v.operator_incarnation),
 EXISTS (SELECT 1 FROM portal_memberships WHERE client_id='retired-operator-client')`).Scan(&retained, &membership); err != nil || !retained || membership {
		t.Fatalf("share provenance retained=%t, former membership retained=%t: %v", retained, membership, err)
	}
}

func TestRetentionPurgesServiceFulfillmentAndConsumer(t *testing.T) {
	b := acceptedServiceQuoteFixture(t, proposalServiceSoftware)
	placeInvoiceOrder(t, b)
	migrator := migrationDB(t)
	ctx := t.Context()
	tag, err := migrator.Exec(ctx, `WITH fulfillment AS (
 INSERT INTO portal_service_fulfillments(id,request_id,client_id,order_id,acceptance_id,proposal_version,proposal_sha256,service_kind)
 SELECT $1,o.request_id,o.client_id,o.id,o.acceptance_id,a.proposal_version,a.content_hash,'software'
 FROM portal_orders o JOIN portal_proposal_acceptances a ON a.id=o.acceptance_id RETURNING id
 )
 INSERT INTO portal_service_consumers(fulfillment_id,service_kind,aggregate_id)
 SELECT id,'software','fictional-work' FROM fulfillment`, secret())
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatal("prepare a fulfillment with its consumer", err)
	}
	if _, err := migrator.Exec(ctx, `INSERT INTO portal_order_ends(order_id,last_month,source)
 SELECT id,(date_trunc('month',now() AT TIME ZONE 'Europe/Copenhagen')-interval '1 month')::date,'stripe' FROM portal_orders;
 UPDATE portal_memberships SET revoked=true WHERE client_id='private-client-key'`); err != nil {
		t.Fatal("retire the fictional client's order and membership", err)
	}
	if n := purgeAged(t, migrator); n != 1 {
		t.Fatalf("the former client was not purged: %d", n)
	}
	var remains bool
	if err := migrator.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM portal_service_fulfillments)
 OR EXISTS (SELECT 1 FROM portal_service_consumers) OR EXISTS (SELECT 1 FROM portal_orders)`).Scan(&remains); err != nil || remains {
		t.Fatalf("retired order or service evidence remains=%t: %v", remains, err)
	}
}

func TestRetentionPurgesHostingPeriodsForFormerWorkspace(t *testing.T) {
	b := acceptedServiceQuoteFixture(t, proposalServiceSoftware)
	enroll(t, b.svc, b.f, "active-hosting-member", "active-hosting-client", "client")
	migrator := migrationDB(t)
	ctx := t.Context()
	const otherRequest = "HHHHHHHHHHHHHHHHHHHHHHHHHH"
	if _, err := migrator.Exec(ctx, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief)
 VALUES($1,'active-hosting-client',$1,'website','Fictional hosted site','Hosting fixture')`, otherRequest); err != nil {
		t.Fatal("prepare a second workspace with a hosted project", err)
	}
	if _, err := migrator.Exec(ctx, `INSERT INTO portal_hosting_entitlements(request_id,client_id)
 SELECT id,client_id FROM portal_requests WHERE id=$1 OR id=$2`, proposalRequestID, otherRequest); err != nil {
		t.Fatal("prepare the two workspace entitlements", err)
	}
	tag, err := migrator.Exec(ctx, `WITH saved AS (
 INSERT INTO portal_hosting_period_revisions(request_id,client_id,period_id,revision,acceptance_id,
  proposal_version,content_hash,starts_at,ends_at,scope,operator_incarnation)
 SELECT a.request_id,a.client_id,$2,1,a.id,a.proposal_version,a.content_hash,
  '2024-01-01T00:00:00Z','2024-02-01T00:00:00Z','Agreed fictional hosting scope',m.incarnation
 FROM portal_proposal_acceptances a CROSS JOIN portal_memberships m
 WHERE a.request_id=$1 AND m.subject='proposal-operator' AND m.role='operator'
 RETURNING request_id,client_id,period_id,revision
 )
 INSERT INTO portal_hosting_period_heads(request_id,client_id,period_id,revision)
 SELECT request_id,client_id,period_id,revision FROM saved`, proposalRequestID, secret())
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatal("record the former workspace's hosting period", err)
	}
	if _, err := migrator.Exec(ctx, `UPDATE portal_memberships SET revoked=true WHERE client_id='private-client-key'`); err != nil {
		t.Fatal("close the former workspace's membership", err)
	}
	if n := purgeAged(t, migrator); n != 1 {
		t.Fatalf("expected only the former workspace to be purged, purged %d", n)
	}
	var formerEvidence, activeEntitlement bool
	err = migrator.QueryRow(ctx, `SELECT
 EXISTS (SELECT 1 FROM portal_hosting_period_heads WHERE request_id=$1)
 OR EXISTS (SELECT 1 FROM portal_hosting_period_revisions WHERE request_id=$1)
 OR EXISTS (SELECT 1 FROM portal_hosting_entitlements WHERE request_id=$1)
 OR EXISTS (SELECT 1 FROM portal_proposal_acceptances WHERE request_id=$1),
 EXISTS (SELECT 1 FROM portal_hosting_entitlements WHERE request_id=$2 AND client_id='active-hosting-client')`,
		proposalRequestID, otherRequest).Scan(&formerEvidence, &activeEntitlement)
	if err != nil || formerEvidence || !activeEntitlement {
		t.Fatalf("hosting retention changed the wrong records: former=%t active=%t: %v", formerEvidence, activeEntitlement, err)
	}
}

func TestRetentionPurgesOnlyFormerClientsAppointmentRevisions(t *testing.T) {
	b := newBrowserFixture(t)
	ctx := t.Context()
	for _, client := range []string{"former-booking-client", "active-booking-client"} {
		if _, err := b.pool.Exec(ctx, `INSERT INTO portal_workspaces(id) VALUES($1)`, client); err != nil {
			t.Fatal("prepare a fictional booking workspace", err)
		}
		enroll(t, b.svc, b.f, client, client, "client")
		root := secret()
		if _, err := b.pool.Exec(ctx, `INSERT INTO portal_appointment_reservations(id,client_id) VALUES($1,$2)`, root, client); err != nil {
			t.Fatal("prepare a fictional reservation", err)
		}
		start := time.Now().UTC().Truncate(time.Minute).Add(48 * time.Hour)
		if _, err := b.pool.Exec(ctx, insertAppointmentRevision, root, client, 1, start, start.Add(30*time.Minute), start.Add(-time.Hour)); err != nil {
			t.Fatal("prepare a fictional reservation revision", err)
		}
		if _, err := b.pool.Exec(ctx, `INSERT INTO portal_appointment_introductions
 (client_id,sequence,reservation_id,revision,cancellation_notice_minutes,cancellation_terms_version)
 VALUES($1,1,$2,1,1440,'synthetic-policy-v1')`, client, root); err != nil {
			t.Fatal("prepare the fictional introduction", err)
		}
		if client == "former-booking-client" {
			policy := appointmentHoldPolicy{calendarBinding: fixtureCalendarDestination}
			if err := pgx.BeginFunc(ctx, b.pool, func(tx pgx.Tx) error {
				return policy.queueCalendarCreation(ctx, tx, root, 1)
			}); err != nil {
				t.Fatal("prepare the former client's calendar intent", err)
			}
			if _, err := b.pool.Exec(ctx, `INSERT INTO portal_appointment_calendar_observations
 (reservation_id,outcome,provider_tag) VALUES($1,'created','"retention-version"')`, root); err != nil {
				t.Fatal("prepare the former client's calendar observation", err)
			}
			if _, err := b.pool.Exec(ctx, `INSERT INTO portal_appointment_introduction_cancellations(reservation_id) VALUES($1)`, root); err != nil {
				t.Fatal("prepare the former client's cancellation", err)
			}
			if _, err := b.pool.Exec(ctx, `INSERT INTO portal_appointment_calendar_removals
 (reservation_id,outcome) VALUES($1,'removed')`, root); err != nil {
				t.Fatal("prepare the former client's calendar removal", err)
			}
		}
	}
	migrator := migrationDB(t)
	if _, err := migrator.Exec(ctx, `UPDATE portal_memberships SET revoked=true WHERE client_id='former-booking-client'`); err != nil {
		t.Fatal(err)
	}
	if n := purgeAged(t, migrator); n != 1 {
		t.Fatalf("expected to erase one former client, erased %d", n)
	}
	var reservations, revisions, introductions, cancellations int
	var active, calendarEvidence bool
	err := b.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM portal_appointment_reservations),
 (SELECT count(*) FROM portal_appointment_revisions), (SELECT count(*) FROM portal_appointment_introductions),
 (SELECT count(*) FROM portal_appointment_introduction_cancellations), EXISTS(
 SELECT 1 FROM portal_appointment_introductions WHERE client_id='active-booking-client'),
 EXISTS (SELECT 1 FROM portal_appointment_calendar_removals)`).Scan(&reservations, &revisions, &introductions, &cancellations, &active, &calendarEvidence)
	if err != nil || reservations != 1 || revisions != 1 || introductions != 1 || cancellations != 0 || !active || calendarEvidence {
		t.Fatalf("reservation retention crossed clients: roots=%d revisions=%d introductions=%d cancellations=%d active=%t calendar=%t err=%v",
			reservations, revisions, introductions, cancellations, active, calendarEvidence, err)
	}
}

// purgeAged dates every membership event four years back and purges.
func purgeAged(t *testing.T, migrator *pgxpool.Pool) int {
	t.Helper()
	if _, err := migrator.Exec(t.Context(), `UPDATE portal_membership_transitions SET recorded_at=now()-interval '4 years'`); err != nil {
		t.Fatal(err)
	}
	n, err := PurgeExpiredClients(t.Context(), migrator, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// TestRetentionKeepsEvidenceOtherClientsNeed purges two former clients that
// share one member's history: purging the first keeps the history the second
// needs to be found, and purging the second then deletes it.
func TestRetentionKeepsEvidenceOtherClientsNeed(t *testing.T) {
	_ = fixtureDB(t)
	migrator := migrationDB(t)
	ctx := t.Context()
	formerClient(t, migrator, "chain-a")
	if _, err := migrator.Exec(ctx, `INSERT INTO portal_numina_contacts(client_id,contact_id) VALUES('chain-b','chain-b-contact')`); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		`UPDATE portal_memberships SET client_id='chain-b' WHERE client_id='chain-a'`,
		`DELETE FROM portal_memberships WHERE client_id='chain-b'`,
	} {
		if _, err := migrator.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	if n := purgeAged(t, migrator); n != 2 || numinaContacts(t, migrator, "chain-a") != 0 || numinaContacts(t, migrator, "chain-b") != 0 {
		t.Fatalf("both former clients were not purged: %d", n)
	}
	var history int
	if err := migrator.QueryRow(ctx, `SELECT count(*) FROM portal_membership_transitions WHERE client_id IN ('chain-a','chain-b')`).Scan(&history); err != nil || history != 0 {
		t.Fatalf("the shared history was kept: %d %v", history, err)
	}
}

// TestRetentionKeepsHistoryARenamedIdentityContinues purges a former client
// whose member was renamed into another client's membership, and keeps the
// history the renamed membership continues from.
func TestRetentionKeepsHistoryARenamedIdentityContinues(t *testing.T) {
	_ = fixtureDB(t)
	migrator := migrationDB(t)
	ctx := t.Context()
	formerClient(t, migrator, "renamed-from")
	if _, err := migrator.Exec(ctx, `UPDATE portal_memberships SET subject='renamed-member',client_id='renamed-to',revoked=false WHERE client_id='renamed-from'`); err != nil {
		t.Fatal(err)
	}
	if n := purgeAged(t, migrator); n != 1 || numinaContacts(t, migrator, "renamed-from") != 0 {
		t.Fatalf("the former client was not purged: %d", n)
	}
	var history, members int
	if err := migrator.QueryRow(ctx, `SELECT (SELECT count(*) FROM portal_membership_transitions WHERE client_id='renamed-from'),(SELECT count(*) FROM portal_memberships WHERE client_id='renamed-to' AND NOT revoked)`).Scan(&history, &members); err != nil || history == 0 || members != 1 {
		t.Fatalf("history=%d members=%d %v", history, members, err)
	}
}

// TestRetentionDeletesARenamedMembershipsWholeHistory purges a former client
// whose member was renamed and renamed back: the membership's history is one
// chain of events across both names, and it goes as a whole.
func TestRetentionDeletesARenamedMembershipsWholeHistory(t *testing.T) {
	_ = fixtureDB(t)
	migrator := migrationDB(t)
	ctx := t.Context()
	formerClient(t, migrator, "cycle-client")
	for _, statement := range []string{
		`UPDATE portal_memberships SET subject='cycle-renamed' WHERE client_id='cycle-client'`,
		`UPDATE portal_memberships SET subject='cycle-client-member' WHERE client_id='cycle-client'`,
	} {
		if _, err := migrator.Exec(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	if n := purgeAged(t, migrator); n != 1 || numinaContacts(t, migrator, "cycle-client") != 0 {
		t.Fatalf("the former client was not purged: %d", n)
	}
	var history int
	if err := migrator.QueryRow(ctx, `SELECT count(*) FROM portal_membership_transitions WHERE client_id='cycle-client'`).Scan(&history); err != nil || history != 0 {
		t.Fatalf("the renamed membership's history was kept: %d %v", history, err)
	}
}

// TestRetentionWaitsForLiveSubscriptions keeps a former client whose card
// subscription has no confirmed end, so the purge never strands a
// subscription the portal could no longer stop.
func TestRetentionWaitsForLiveSubscriptions(t *testing.T) {
	_, order := seedEveryRelation(t)
	migrator := migrationDB(t)
	ctx := t.Context()
	for _, seed := range []string{
		`INSERT INTO portal_card_checkouts(order_id,purpose,session_id,url,expires_at,attempt,state,subscription_id) VALUES($1,'monthly','cs_test_live','https://checkout.stripe.invalid/live',clock_timestamp(),2,'paid','sub_live')`,
		`UPDATE portal_memberships SET revoked=true WHERE client_id=(SELECT client_id FROM portal_orders WHERE id=$1)`,
	} {
		if _, err := migrator.Exec(ctx, seed, order); err != nil {
			t.Fatal(err)
		}
	}
	if n := purgeAged(t, migrator); n != 0 {
		t.Fatalf("a client with a live subscription was purged: %d", n)
	}
	if _, err := migrator.Exec(ctx, `INSERT INTO portal_withdrawal_cancellations(subscription_id,order_id,cancel_at) VALUES('sub_live',$1,clock_timestamp()-interval '1 day')`, order); err != nil {
		t.Fatal(err)
	}
	if n := purgeAged(t, migrator); n != 1 {
		t.Fatalf("the former client was not purged once its subscription ended: %d", n)
	}
}

// TestRetentionDeletionDoesNotRestartTheClock purges two former clients that
// share a member who moved from the second to the first: deleting the first
// client's revoked membership records an event today, which must not keep the
// shared history for three more years.
func TestRetentionDeletionDoesNotRestartTheClock(t *testing.T) {
	_ = fixtureDB(t)
	migrator := migrationDB(t)
	ctx := t.Context()
	formerClient(t, migrator, "clock-b")
	if _, err := migrator.Exec(ctx, `INSERT INTO portal_numina_contacts(client_id,contact_id) VALUES('clock-a','clock-a-contact')`); err != nil {
		t.Fatal(err)
	}
	if _, err := migrator.Exec(ctx, `UPDATE portal_memberships SET client_id='clock-a' WHERE client_id='clock-b'`); err != nil {
		t.Fatal(err)
	}
	if n := purgeAged(t, migrator); n != 2 {
		t.Fatalf("both former clients were not purged: %d", n)
	}
	var history int
	if err := migrator.QueryRow(ctx, `SELECT count(*) FROM portal_membership_transitions WHERE client_id IN ('clock-a','clock-b')`).Scan(&history); err != nil || history != 0 {
		t.Fatalf("the purge's own deletion kept the shared history: %d %v", history, err)
	}
}

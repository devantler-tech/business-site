// cspell:words conname connamespace Freja
package identity

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// weeklyFixture lets one rolled-back transaction hold bare rows: the numbers read
// single columns, so the rules between tables only stand in the way here.
const weeklyFixture = `DO $$ DECLARE r record; BEGIN
 FOR r IN SELECT conrelid::regclass AS t,conname FROM pg_constraint WHERE contype='f' AND connamespace='public'::regnamespace LOOP
  EXECUTE format('ALTER TABLE %s DROP CONSTRAINT %I',r.t,r.conname);
 END LOOP;
 FOR r IN SELECT DISTINCT c.oid::regclass AS t FROM pg_trigger g JOIN pg_class c ON c.oid=g.tgrelid WHERE NOT g.tgisinternal AND c.relkind='r' LOOP
  EXECUTE format('ALTER TABLE %s DISABLE TRIGGER USER',r.t);
 END LOOP;
END $$`

// weeklyNow lies on the day after the week 4 to 10 January 2027.
var weeklyNow = time.Date(2027, 1, 11, 4, 17, 0, 0, copenhagen)

func weeklyDay(day int) time.Time { return time.Date(2027, 1, day, 12, 0, 0, 0, copenhagen) }

type weeklySeed struct {
	t  *testing.T
	tx pgx.Tx
}

func (s weeklySeed) exec(sql string, args ...any) {
	s.t.Helper()
	fixtureExec(s.t, s.tx, sql, args...)
}

func (s weeklySeed) request(client string, at time.Time, project any) string {
	id := secret()
	s.exec(`INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief,submitted_at,project_order_id)
 VALUES($1,$2,$3,'website','Fictional Freja','freja@example.invalid',$4,$5)`, id, client, secret(), at, project)
	return id
}

func (s weeklySeed) share(request, client string, at time.Time) {
	s.exec(`INSERT INTO portal_proposals(request_id,client_id,version,expected_version,submission_key,operator_issuer,operator_subject,
 scope,deliverables,currency,one_time_minor,monthly_minor,one_time_terms,monthly_terms,prepared_at)
 VALUES($1,$2,1,0,$3,'i','s','scope','deliverables','DKK',0,0,'once','monthly',$4)`, request, client, secret(), at)
	s.exec(`INSERT INTO portal_proposal_visibility(request_id,client_id,event,expected_event,proposal_version,expected_proposal,action,submission_key,operator_issuer,operator_subject,recorded_at)
 VALUES($1,$2,1,0,1,1,'share',$3,'i','s',$4)`, request, client, secret(), at)
}

// asked marks a request, or counts a question when there is no client.
func (s weeklySeed) asked(id string, client any, kind string, at time.Time) {
	s.exec(`INSERT INTO portal_asked_kinds(id,client_id,kind,counted_at) VALUES($1,$2,$3,$4)`, id, client, kind, at)
}

func (s weeklySeed) order(client, collection string, monthly int64, at time.Time) string {
	id := secret()
	s.exec(`INSERT INTO portal_orders(id,request_id,client_id,acceptance_id,client_issuer,client_subject,collection,one_time_minor,monthly_minor,monthly_from,placed_at)
 VALUES($1,$2,$3,$4,'https://fixture.invalid','Fictional Freja',$5,299500,$6,'2027-02-01',$7)`, id, secret(), client, secret(), collection, monthly, at)
	return id
}

func (s weeklySeed) charge(order, period string, gross int64, settled any) {
	state := "settled"
	if settled == nil {
		state = "booked"
	}
	s.exec(`INSERT INTO portal_order_charges(order_id,period,identity,gross_minor,net_minor,vat_minor,state,provider_ref,settled_at)
 VALUES($1,$2,'portal-'||$1||'-'||$2,$3,$3,0,$4,'fixture',$5)`, order, period, gross, state, settled)
}

func (s weeklySeed) money(order, reference, kind string, minor int64, at time.Time) {
	dispute := ""
	if kind == "lost" || kind == "disputed" {
		dispute = "du_" + reference
	}
	s.exec(`INSERT INTO portal_card_money(order_id,reference,kind,amount_minor,dispute,recorded_at) VALUES($1,$2,$3,$4,$5,$6)`, order, reference, kind, minor, dispute, at)
}

func (s weeklySeed) pace(order, addon string, at time.Time) string {
	id, minor := secret(), int64(100000)
	if addon == endPaceID {
		minor = 0
	}
	s.exec(`INSERT INTO portal_pace_agreements(id,order_id,addon_id,addon_minor,monthly_minor,effective_month,accepted_at,issuer,subject,lang,
 review_sha256,terms_sha256,recipient,mail_subject,mail_body,notice_required)
 VALUES($1,$2,$3,$4,$4,'2027-02-01',$5,'i','Fictional Freja','en',$6,$6,'freja@example.invalid','s','b',$7)`,
		id, order, addon, minor, at, fmt.Sprintf("%x", sha256.Sum256([]byte(id))), addon != endPaceID)
	return id
}

// week records one of every event for a client; collection says who pays.
func (s weeklySeed) week(client, collection string) {
	request := s.request(client, weeklyDay(5), nil)
	s.asked(request, client, "phone-app", weeklyDay(9))
	// A project that the operator started is not a request from the customer.
	s.exec(`UPDATE portal_requests SET started_by_operator=true WHERE id=$1`, s.request(client, weeklyDay(5), nil))
	s.share(request, client, weeklyDay(6))
	s.exec(`INSERT INTO portal_proposal_visibility(request_id,client_id,event,expected_event,proposal_version,expected_proposal,action,submission_key,operator_issuer,operator_subject,recorded_at)
 VALUES($1,$2,2,1,1,1,'withdraw',$3,'i','s',$4)`, request, client, secret(), weeklyDay(6))
	s.exec(`INSERT INTO portal_proposal_acceptances(id,request_id,client_id,client_issuer,client_subject,context_key,proposal_version,visibility_event,content_hash,recorded_at)
 VALUES($1,$2,$3,'https://fixture.invalid','Fictional Freja',$4,1,1,encode(sha256('offer'),'hex'),$5)`, secret(), request, client, secret(), weeklyDay(7))
	order := s.order(client, collection, 9900, weeklyDay(7))
	s.request(client, weeklyDay(8), order)
	s.charge(order, "acceptance", 299500, weeklyDay(8))
	s.charge(order, "2027-02", 9900, nil)
	s.exec(`INSERT INTO portal_order_completions(order_id,operator_issuer,operator_subject,completed_at) VALUES($1,'i','s',$2)`, order, weeklyDay(9))
	s.pace(order, "pace-slow", weeklyDay(9))

	// Refunded twice in the week, and once more after it.
	s.money(order, "cs_"+order, "returned", 1000, weeklyDay(8))
	s.money(order, "cs_"+order, "returned", 2550, weeklyDay(9))
	s.money(order, "cs_"+order, "returned", 9000, weeklyDay(11))
	s.money(order, "in_"+order, "disputed", 700, weeklyDay(8))
	s.money(order, "in_"+order, "lost", 700, weeklyDay(9))
	// Payments that paid for nothing: neither paid nor refunded nor lost.
	s.money(order, "in_unfunded"+order, "unfunded", 5000, weeklyDay(8))
	s.money(order, "in_unfunded"+order, "returned", 5000, weeklyDay(9))
	s.money(order, "in_unfunded_lost"+order, "unfunded", 9000, weeklyDay(8))
	s.money(order, "in_unfunded_lost"+order, "lost", 9000, weeklyDay(9))

	withdrawn := s.order(client, collection, 9900, weeklyDay(4))
	s.exec(`INSERT INTO portal_order_withdrawals(order_id,client_issuer,client_subject,withdrawn_at) VALUES($1,'i','s',$2)`, withdrawn, weeklyDay(10))
}

func readWeek(t *testing.T, tx pgx.Tx) map[string]string {
	t.Helper()
	got := map[string]string{}
	for line := range strings.Lines(ReadWeeklyNumbers(t.Context(), tx, weeklyNow).String()) {
		name, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		got[name] = value
	}
	return got
}

func weeklyTrial(t *testing.T, run func(weeklySeed)) {
	t.Helper()
	_ = fixtureDB(t)
	tx, err := migrationDB(t).Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	s := weeklySeed{t, tx}
	s.exec(weeklyFixture)
	run(s)
}

func wantWeek(t *testing.T, got, want map[string]string) {
	t.Helper()
	for name, value := range want {
		if got[name] != value {
			t.Errorf("%s is %q instead of %q", name, got[name], value)
		}
	}
}

// TestWeeklyNumbersCountOneOfEach gives a customer and our own workspace the same
// week. Only the customer's events count, and no text of theirs reaches the output.
func TestWeeklyNumbersCountOneOfEach(t *testing.T) {
	weeklyTrial(t, func(s weeklySeed) {
		s.exec(`INSERT INTO portal_internal_funding_workspaces(workspace_id) VALUES('devantler-tech')`)
		s.week("devantler-tech", "internal")
		s.week("fictional-client", "card")
		report := ReadWeeklyNumbers(t.Context(), s.tx, weeklyNow)
		if !report.Complete() {
			t.Error("a complete report says that numbers are missing")
		}
		got := readWeek(t, s.tx)
		wantWeek(t, got, map[string]string{
			"weekly-numbers/v1": "week=2027-01-04..2027-01-10 before=2026-12-28..2027-01-03",
			"requests":          "1 0", "pace-requests": "1 0", "offers-shared": "1 0", "offers-accepted": "1 0",
			"requests-waiting": "0 0", "offers-waiting": "0 0",
			"orders": "2 0", "orders-withdrawn": "1 0", "orders-delivered": "1 0",
			"hosting-running": "1 0", "hosting-started": "1 0", "hosting-ended": "0 0",
			"pace-running": "1 0", "pace-started": "1 0", "pace-ended": "0 0",
			"paid-dkk": "2995.00 0.00", "card-refunded-dkk": "25.50 0.00", "card-lost-dkk": "7.00 0.00",
			"asked-phone-app": "1 0", "asked-desktop": "0 0", "asked-shop": "0 0", "asked-other": "0 0",
		})
		if len(got) != 23 {
			t.Errorf("the report has %d lines, and this test knows 23", len(got))
		}
		_, lines, _ := strings.Cut(report.String(), "\n")
		if !regexp.MustCompile(`\A([a-z-]+ [0-9.]+ [0-9.]+\n)+\z`).MatchString(lines) || len(report.String()) > 4096 {
			t.Error("the report holds more than fixed names and numbers, or doesn't fit the job's status")
		}
	})
}

func TestWeeklyNumbersSnapshotsWaitingAtWeekEnds(t *testing.T) {
	weeklyTrial(t, func(s weeklySeed) {
		const client = "fictional-client"
		old := weeklyDay(1).AddDate(0, 0, -7)
		answered := s.request(client, old, nil)
		s.share(answered, client, old)
		s.exec(`INSERT INTO portal_proposal_acceptances(id,request_id,client_id,client_issuer,client_subject,context_key,proposal_version,visibility_event,content_hash,recorded_at)
 VALUES($1,$2,$3,'https://fixture.invalid','Fictional Freja',$4,1,1,encode(sha256('offer'),'hex'),$5)`, secret(), answered, client, secret(), weeklyDay(5))
		s.share(s.request(client, weeklyDay(2), nil), client, weeklyDay(2))
		closed := s.request(client, old, nil)
		s.exec(`INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject,closed_at)
 VALUES($1,$2,'i','s',$3)`, closed, client, weeklyDay(5))
		s.request(client, weeklyDay(6), nil)
		s.request(client, weeklyDay(7), nil)
		s.request(client, weeklyDay(8), nil)
		wantWeek(t, readWeek(t, s.tx), map[string]string{"requests-waiting": "1 1", "offers-waiting": "1 1"})
	})
}

// TestWeeklyNumbersFollowHostingAndPace takes customers through two weeks. Their
// own decision counts, on the day they made it.
func TestWeeklyNumbersFollowHostingAndPace(t *testing.T) {
	weeklyTrial(t, func(s weeklySeed) {
		old := time.Date(2026, 11, 2, 12, 0, 0, 0, copenhagen)
		end := func(order string, at time.Time) {
			s.exec(`INSERT INTO portal_order_ends(order_id,last_month,source,operator_issuer,operator_subject,recorded_at) VALUES($1,'2027-03-01','operator','i','s',$2)`, order, at)
		}
		s.order("no-hosting", "invoice", 0, weeklyDay(5))
		s.order("stays", "invoice", 9900, old)
		end(s.order("ended-this-week", "invoice", 9900, old), weeklyDay(6))
		end(s.order("ended-before", "invoice", 9900, old), weeklyDay(2))
		s.order("started-before", "invoice", 9900, weeklyDay(2))

		changed := s.order("changes-pace", "card", 9900, old)
		s.pace(changed, "pace-slow", old)
		s.pace(changed, "pace-fast", weeklyDay(5))
		stopped := s.order("stops-pace", "card", 9900, old)
		addon := func(order string) {
			s.exec(`INSERT INTO portal_order_addons(order_id,addon_id,kind,quantity,unit_minor) VALUES($1,'pace-medium','monthly',1,100000)`, order)
		}
		addon(stopped)
		s.pace(stopped, endPaceID, weeklyDay(6))
		cancelled := s.order("cancels-pace", "card", 9900, old)
		s.pace(cancelled, "pace-slow", old)
		s.pace(cancelled, endPaceID, weeklyDay(6))
		ended := s.order("ends-its-addon", "invoice", 9900, old)
		addon(ended)
		s.exec(`INSERT INTO portal_addon_ends(order_id,addon_id,last_month,client_issuer,client_subject,recorded_at) VALUES($1,'pace-medium','2027-02-01','i','s',$2)`, ended, weeklyDay(6))
		regretted := s.pace(s.order("regrets-pace", "card", 9900, old), "pace-slow", weeklyDay(2))
		s.exec(`INSERT INTO portal_pace_withdrawals(id,change_id,withdrawn_at,issuer,subject,recipient,mail_subject,mail_body) VALUES($1,$2,$3,'i','s','r','s','b')`, secret(), regretted, weeklyDay(5))

		wantWeek(t, readWeek(t, s.tx), map[string]string{
			"hosting-running": "7 8", "hosting-started": "0 1", "hosting-ended": "1 1",
			"pace-running": "1 5", "pace-started": "0 1", "pace-ended": "4 0",
		})
	})
}

// TestWeeklyNumbersSplitDaysAndRefunds puts events on both sides of midnight in
// Denmark, and one refund in each week.
func TestWeeklyNumbersSplitDaysAndRefunds(t *testing.T) {
	weeklyTrial(t, func(s weeklySeed) {
		monday := time.Date(2027, 1, 4, 0, 0, 0, 0, copenhagen)
		for _, at := range []time.Time{
			monday.AddDate(0, 0, -7).Add(-time.Second),         // too old
			monday.AddDate(0, 0, -7), monday.Add(-time.Second), // the week before
			monday, monday, monday.AddDate(0, 0, 3), monday.AddDate(0, 0, 7).Add(-time.Second), // the week
			monday.AddDate(0, 0, 7), // today
		} {
			s.request("fictional-client", at, nil)
		}
		order := s.order("fictional-client", "card", 0, weeklyDay(1))
		s.money(order, "cs_twice", "returned", 40000, weeklyDay(2))
		s.money(order, "cs_twice", "returned", 100000, weeklyDay(6))
		s.money(order, "cs_late", "returned", 10000, weeklyDay(6))
		s.money(order, "cs_late", "returned", 3000, weeklyDay(7))
		s.money(order, "cs_late", "returned", 4000, weeklyDay(12)) // older totals that arrive late, in the week and after it
		wantWeek(t, readWeek(t, s.tx), map[string]string{"requests": "4 2", "card-refunded-dkk": "700.00 400.00"})
	})
}

// TestWeeklyNumbersCountWhatPeopleAskFor counts a request in the week it came, whenever
// the operator marked it, and a question in the week the operator counted it.
func TestWeeklyNumbersCountWhatPeopleAskFor(t *testing.T) {
	weeklyTrial(t, func(s weeklySeed) {
		thisWeek, weekBefore := weeklyDay(5), weeklyDay(1)
		s.asked(s.request("fictional-client", thisWeek, nil), "fictional-client", "phone-app", weeklyDay(11))
		s.asked(s.request("fictional-client", weekBefore, nil), "fictional-client", "phone-app", thisWeek)
		s.asked(secret(), nil, "phone-app", thisWeek)
		s.asked(secret(), nil, "phone-app", weeklyDay(11)) // today
		s.asked(secret(), nil, "shop", weekBefore)
		s.asked(secret(), nil, "other", thisWeek)
		s.request("fictional-client", thisWeek, nil) // without a mark
		wantWeek(t, readWeek(t, s.tx), map[string]string{"asked-phone-app": "2 1", "asked-desktop": "0 0", "asked-shop": "0 1", "asked-other": "1 0", "requests": "2 1"})
	})
}

// TestWeeklyNumbersCountADeliveryOnce verifies deliveries and finishes work in either
// order. The first of the two is the delivery, and part of the work is none.
func TestWeeklyNumbersCountADeliveryOnce(t *testing.T) {
	weeklyTrial(t, func(s weeklySeed) {
		for i, order := range []struct {
			outcome            string
			verified, finished int
		}{
			{"complete", 5, 12}, // the week, although the work was marked finished later
			{"complete", 5, 6},  // the week, once
			{"complete", 5, 0},  // the week, without the other mark
			{"complete", 5, 1},  // the week before
			{"partial", 1, 6},   // the week, when the rest was finished
			{"partial", 5, 0},   // not delivered
		} {
			id := s.order("fictional-client", "card", 0, weeklyDay(1))
			s.exec(`INSERT INTO portal_project_handoffs(request_id,client_id,finished_event,outcome,verified_at)
 SELECT request_id,client_id,$2::bigint,$3,$4 FROM portal_orders WHERE id=$1`, id, i+1, order.outcome, weeklyDay(order.verified))
			if order.finished > 0 {
				s.exec(`INSERT INTO portal_order_completions(order_id,operator_issuer,operator_subject,completed_at) VALUES($1,'i','s',$2)`, id, weeklyDay(order.finished))
			}
		}
		wantWeek(t, readWeek(t, s.tx), map[string]string{"orders-delivered": "4 1"})
	})
}

// TestWeeklyNumbersSayUnknown takes one table away: its number is unknown, never 0,
// and the others still arrive.
func TestWeeklyNumbersSayUnknown(t *testing.T) {
	weeklyTrial(t, func(s weeklySeed) {
		s.week("fictional-client", "invoice")
		s.exec(`DROP TABLE portal_order_completions CASCADE`)
		if ReadWeeklyNumbers(t.Context(), s.tx, weeklyNow).Complete() {
			t.Error("a report without one of its numbers says it is complete")
		}
		wantWeek(t, readWeek(t, s.tx), map[string]string{"orders-delivered": "unknown unknown", "orders": "2 0", "paid-dkk": "2995.00 0.00"})
	})
}

// TestWeeklyNumbersReadWhatThePortalWrites runs against rows from the portal's own
// writers, so a changed schema can't leave a number unknown unnoticed.
func TestWeeklyNumbersReadWhatThePortalWrites(t *testing.T) {
	_, _ = seedEveryRelation(t)
	report := ReadWeeklyNumbers(t.Context(), migrationDB(t), time.Now().AddDate(0, 0, 1))
	if text := report.String(); !report.Complete() || !strings.Contains(text, "\norders 1 0\n") {
		t.Errorf("the portal's own records are not counted:\n%s", text)
	}
}

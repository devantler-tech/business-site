package identity

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/devantler-tech/business-site/server/internal/mail"
	"github.com/devantler-tech/business-site/server/internal/webapp"
)

func askStatus(h http.Handler, method, target string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, target, nil))
	return w
}

func statusOf(s *Foundation) *httptest.ResponseRecorder {
	return askStatus(s.StatusPage(http.NotFoundHandler()), http.MethodGet, StatusPath)
}

func wantStatus(t *testing.T, w *httptest.ResponseRecorder, status int, body string) {
	t.Helper()
	if w.Code != status || w.Body.String() != body {
		t.Fatalf("answer %d %q, want %d %q", w.Code, w.Body, status, body)
	}
}

// keepLog returns what the test writes to the log.
func keepLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var kept bytes.Buffer
	log.SetOutput(&kept)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &kept
}

func TestStatusPageAnswersOnlyItsOwnAddress(t *testing.T) {
	page := &statusPage{fault: func(context.Context) string { return "" }}
	for method, want := range map[string]struct {
		status      int
		body, allow string
	}{
		http.MethodGet: {200, "ok", ""}, http.MethodHead: {200, "", ""},
		http.MethodPost: {405, "", "GET, HEAD"}, http.MethodDelete: {405, "", "GET, HEAD"}, http.MethodOptions: {405, "", "GET, HEAD"},
	} {
		w := askStatus(page, method, StatusPath+"?verbose=1&order=secret")
		wantStatus(t, w, want.status, want.body)
		if h := w.Header(); h.Get("Allow") != want.allow || h.Get("Cache-Control") != "no-store" ||
			h.Get("Content-Type") != "text/plain; charset=utf-8" || h.Get("Set-Cookie") != "" {
			t.Fatalf("%s headers: %v", method, h)
		}
	}
	portal := (&Foundation{}).StatusPage(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	for _, path := range []string{"/", "/statusz/", "/statusz.txt", "/portal/statusz"} {
		if got := askStatus(portal, http.MethodGet, path).Code; got != http.StatusTeapot {
			t.Errorf("%s did not reach the portal: %d", path, got)
		}
	}
}

func TestStatusPageIsOnThePortalHostOnly(t *testing.T) {
	page := &statusPage{fault: func(context.Context) string { return "" }}
	h := fixturePublic(t).HostHandler(page, webapp.Hosts{Public: "public.example.test", Portal: "portal.example.test"})
	wantStatus(t, askStatus(h, http.MethodGet, "https://portal.example.test"+StatusPath), 200, "ok")
	if got := askStatus(h, http.MethodGet, "https://public.example.test"+StatusPath).Code; got != http.StatusNotFound {
		t.Fatalf("the public host answered %d", got)
	}
}

func TestStatusPageAsksOnceForManyVisitors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		keepLog(t)
		var asked atomic.Int32
		fault := ""
		page := &statusPage{fault: func(context.Context) string {
			asked.Add(1)
			time.Sleep(time.Second)
			return fault
		}}
		var well, unwell atomic.Int32
		visit := func() {
			well.Store(0)
			unwell.Store(0)
			var visitors sync.WaitGroup
			for range 1000 {
				visitors.Go(func() {
					if askStatus(page, http.MethodGet, StatusPath).Code == 200 {
						well.Add(1)
					} else {
						unwell.Add(1)
					}
				})
			}
			visitors.Wait()
		}
		// Before the first answer only the visitor who asked learns that all is well.
		if visit(); asked.Load() != 1 || well.Load() != 1 {
			t.Fatalf("asked %d times, %d were told ok", asked.Load(), well.Load())
		}
		// Later the others get the kept answer while one visitor asks again.
		time.Sleep(statusKept)
		if visit(); asked.Load() != 2 || unwell.Load() != 0 {
			t.Fatalf("asked %d times, %d were told not ok", asked.Load(), unwell.Load())
		}
		fault = "database"
		time.Sleep(statusKept - time.Second)
		wantStatus(t, askStatus(page, http.MethodGet, StatusPath), 200, "ok")
		time.Sleep(time.Second)
		wantStatus(t, askStatus(page, http.MethodGet, StatusPath), 503, "not ok: database")
		fault = ""
		wantStatus(t, askStatus(page, http.MethodGet, StatusPath), 503, "not ok: database")
		time.Sleep(statusKept)
		wantStatus(t, askStatus(page, http.MethodGet, StatusPath), 200, "ok")
		if asked.Load() != 4 {
			t.Fatalf("asked %d times, want 4", asked.Load())
		}
	})
}

// A database that refuses, and one that accepts the connection and never answers.
func TestStatusPageReportsADatabaseItCannotReach(t *testing.T) {
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = silent.Close() }()
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	refused := closed.Addr().String()
	_ = closed.Close()
	for name, address := range map[string]string{"refuses": refused, "hangs": silent.Addr().String()} {
		t.Run(name, func(t *testing.T) {
			logged := keepLog(t)
			pool, err := pgxpool.New(t.Context(), "postgres://nobody@"+address+"/none?sslmode=disable&connect_timeout=5")
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			started := time.Now()
			wantStatus(t, statusOf(&Foundation{pool: pool}), 503, "not ok: database")
			if took := time.Since(started); took > 3*time.Second {
				t.Fatalf("the answer took %s", took)
			}
			if !strings.HasSuffix(logged.String(), "portal: status: database\n") || strings.Count(logged.String(), "\n") != 1 {
				t.Fatalf("log: %q", logged)
			}
		})
	}
}

func TestStatusPageDoesNotWaitForABusyPool(t *testing.T) {
	keepLog(t)
	b := openOrderMailFixture(t)
	for range b.pool.Config().MaxConns {
		conn, err := b.pool.Acquire(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Release()
	}
	started := time.Now()
	wantStatus(t, statusOf(b.svc), 503, "not ok: database")
	if took := time.Since(started); took > 3*time.Second {
		t.Fatalf("the answer took %s", took)
	}
}

func TestStatusPageReportsOrderMailThatWaits(t *testing.T) {
	b := openOrderMailFixture(t)
	owner := migrationDB(t)
	superuser := fixtureOwnerDB(t)
	change, withdrawal := strings.Repeat("B", 25)+"A", strings.Repeat("W", 26)
	deliver := func(t *testing.T) {
		t.Helper()
		fixtureExec(t, owner, `INSERT INTO portal_mail_deliveries(outbox_id) SELECT id FROM portal_mail_outbox ON CONFLICT DO NOTHING`)
	}
	age := func(table, column string) func(*testing.T, string) {
		return func(t *testing.T, waited string) {
			t.Helper()
			tx, err := superuser.Begin(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(context.Background()) }()
			// Only this session skips the rules that keep the rows unchanged.
			fixtureExec(t, tx, `SET LOCAL session_replication_role=replica`)
			fixtureExec(t, tx, `UPDATE `+table+` SET `+column+`=clock_timestamp()-$1::interval`, waited)
			if err := tx.Commit(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
	}
	onOrderPage := func(t *testing.T, want string) {
		t.Helper()
		_, page, _ := b.request(http.MethodGet, "/portal/operator/requests/"+proposalRequestID+"?lang=en", nil, "")
		if !regexp.MustCompile("<li>" + want).MatchString(page) {
			t.Fatalf("the order page does not show %q", want)
		}
	}
	operatorOrderForm(t, b, "status-mail-operator")
	for _, mail := range []struct {
		name         string
		shown        string // on the order page, before its state, as a pattern
		table, retry string // the mail's table, and its column in portal_order_mail_retries
		queue        func(*testing.T)
		age          func(*testing.T, string)
		sent         func(*testing.T)
	}{
		{"order confirmation or withdrawal receipt", "Order confirmation", "portal_mail_outbox", "outbox_id", func(*testing.T) {}, age("portal_mail_outbox", "queued_at"), deliver},
		{"agreement confirmation", `Pace change confirmation \d{4}-\d\d-\d\d`, "portal_pace_agreements", "pace_change_id", func(t *testing.T) {
			fixtureExec(t, owner, `INSERT INTO portal_pace_agreements(id,order_id,addon_id,addon_minor,monthly_minor,
 effective_month,accepted_at,issuer,subject,lang,review_sha256,terms_sha256,recipient,mail_subject,mail_body,notice_required)
 VALUES($1,$2,'pace-slow',50000,59900,'2027-01-01',statement_timestamp(),'https://fixture.invalid','fixture-customer','en',
 repeat('b',64),repeat('a',64),'client@example.invalid','Fixture','Fixture agreement',true)`, change, orderID(t, b))
		}, age("portal_pace_agreements", "accepted_at"), func(t *testing.T) {
			fixtureExec(t, owner, `INSERT INTO portal_pace_mail_deliveries(change_id,kind) VALUES($1,'confirmation')`, change)
		}},
		{"agreement withdrawal", `Pace withdrawal receipt \d{4}-\d\d-\d\d`, "portal_pace_withdrawals", "pace_withdrawal_id", func(t *testing.T) {
			fixtureExec(t, owner, `INSERT INTO portal_pace_withdrawals(id,change_id,withdrawn_at,issuer,subject,recipient,mail_subject,mail_body)
 VALUES($1,$2,clock_timestamp(),'https://fixture.invalid','fixture-customer','client@example.invalid','Fixture','Fixture receipt')`, withdrawal, change)
		}, age("portal_pace_withdrawals", "withdrawn_at"), func(t *testing.T) {
			fixtureExec(t, owner, `INSERT INTO portal_pace_mail_deliveries(change_id,kind) VALUES($1,'withdrawal')`, change)
		}},
	} {
		t.Run(mail.name, func(t *testing.T) {
			mail.queue(t)
			for waited, want := range map[string]int{"4 minutes": 200, "6 minutes": 503, "23 hours": 503, "25 hours": 200} {
				mail.age(t, waited)
				logged := keepLog(t)
				w := statusOf(b.svc)
				if w.Code != want || want == 503 && w.Body.String() != "not ok: order-mail" {
					t.Fatalf("waiting %s: %d %q, want %d", waited, w.Code, w.Body, want)
				}
				if line := logged.String(); (want == 503) != strings.HasSuffix(line, "portal: status: order-mail\n") || strings.Contains(line, "client@") {
					t.Fatalf("waiting %s: log %q", waited, line)
				}
			}
			// The status page stops counting a mail after 24 hours, so the order page has to show it.
			mail.age(t, "25 hours")
			onOrderPage(t, mail.shown+": queued</li>")
			fixtureExec(t, owner, `INSERT INTO portal_order_mail_retries(`+mail.retry+`,retry_at) SELECT id,clock_timestamp() FROM `+mail.table)
			onOrderPage(t, mail.shown+": retry scheduled</li>")
			mail.age(t, "6 minutes")
			mail.sent(t)
			wantStatus(t, statusOf(b.svc), 200, "ok")
			onOrderPage(t, mail.shown+": sent ")
		})
	}
	// A withdrawal receipt that was sent does not stand in for the confirmation.
	keepLog(t)
	fixtureExec(t, owner, `DELETE FROM portal_pace_mail_deliveries WHERE change_id=$1 AND kind='confirmation'`, change)
	wantStatus(t, statusOf(b.svc), 503, "not ok: order-mail")
}

// wantMailFault checks the status and log after each wait.
func wantMailFault(t *testing.T, b *browserFixture, kind, set string, waited map[string]int) {
	t.Helper()
	for wait, want := range waited {
		fixtureExec(t, migrationDB(t), set, wait)
		wantCustomerMailStatus(t, b.svc, want, kind)
	}
}

func wantCustomerMailStatus(t *testing.T, s *Foundation, want int, kind string) {
	t.Helper()
	logged := keepLog(t)
	if want == 200 {
		wantStatus(t, statusOf(s), want, "ok")
		if logged.Len() != 0 {
			t.Fatalf("healthy status logged %q", logged)
		}
		return
	}
	fault := "customer-mail " + kind
	wantStatus(t, statusOf(s), want, "not ok: "+fault)
	if line := logged.String(); !strings.HasSuffix(line, "portal: status: "+fault+"\n") || strings.Count(line, "\n") != 1 || strings.Contains(line, "@") {
		t.Fatalf("unexpected status log %q", line)
	}
}

func TestStatusPageReportsAnInvoiceThatKeepsFailing(t *testing.T) {
	b, fake := subscribedCardOrder(t)
	m := mailFixture(t, b)
	deliverFixtureMail(t, b, m)
	const settled = `UPDATE portal_order_charges SET settled_at=clock_timestamp()-$3::interval WHERE order_id=$1 AND period=$2`
	period := renewal(t, b, fake, "in_retry", nextMonth())
	order := orderID(t, b)
	owner := migrationDB(t)
	// Not tried yet, for example because card payments are switched off.
	fixtureExec(t, owner, settled, order, period, "6 minutes")
	wantCustomerMailStatus(t, b.svc, 200, "invoice")
	m.fail = true
	if err := b.svc.SendQueuedMail(t.Context()); err == nil {
		t.Fatal("a refused invoice was not reported")
	}
	const failure = "invoice: mail transport: server unreachable"
	for _, check := range []struct {
		wait string
		want int
	}{
		{"4 minutes", 200}, {"6 minutes", 503}, {"23 hours", 503}, {"25 hours", 503},
	} {
		t.Run(check.wait, func(t *testing.T) {
			fixtureExec(t, owner, settled, order, period, check.wait)
			wantCustomerMailStatus(t, b.svc, check.want, failure)
		})
	}
	// A status server that never sent this invoice reads the same category.
	replica := &Foundation{pool: b.svc.pool}
	wantCustomerMailStatus(t, replica, 503, failure)

	fixtureExec(t, owner, `UPDATE portal_invoice_mails SET last_failure='',retry_at=clock_timestamp()+interval '1 hour'
 WHERE order_id=$1 AND period=$2`, order, period)
	wantCustomerMailStatus(t, replica, 503, "invoice: retry scheduled")
	fixtureExec(t, owner, `UPDATE portal_invoice_mails SET last_failure='mail transport: fixture@example.invalid',retry_at=clock_timestamp()
 WHERE order_id=$1 AND period=$2`, order, period)
	wantCustomerMailStatus(t, replica, 503, "invoice: retry due")

	const setState = `UPDATE portal_invoice_mails SET state=$3 WHERE order_id=$1 AND period=$2`
	for _, state := range []string{"declined", "unconfirmed"} {
		t.Run(state, func(t *testing.T) {
			fixtureExec(t, owner, setState, order, period, state)
			wantCustomerMailStatus(t, replica, 200, "invoice")
			fixtureExec(t, owner, setState, order, period, "queued")
			wantCustomerMailStatus(t, replica, 503, "invoice: retry due")
		})
	}

	m.fail = false
	deliverFixtureMail(t, b, m)
	if state := invoiceMailState(t, b, period); state != "sent" {
		t.Fatalf("invoice state %q, want sent", state)
	}
	wantCustomerMailStatus(t, replica, 200, "invoice")
}

func TestStatusPageReportsAnOfferEmailThatKeepsFailing(t *testing.T) {
	b, m := offerMailFixture(t)
	const queued = `UPDATE portal_offer_mails SET queued_at=clock_timestamp()-$1::interval,retry_at=clock_timestamp()-interval '1 second'`
	shareFixtureOffer(t, b, "0", "1")
	// Not tried yet, for example because sharing is switched off.
	wantMailFault(t, b, "offer", queued, map[string]int{"6 minutes": 200})
	m.fail = true
	if err := b.svc.SendQueuedMail(t.Context()); err == nil {
		t.Fatal("a refused email was not reported")
	}
	wantMailFault(t, b, "offer", queued, map[string]int{"4 minutes": 200, "6 minutes": 503, "23 hours": 503, "25 hours": 200})
	m.fail = false
	deliverFixtureMail(t, b, m)
	wantMailFault(t, b, "offer", queued, map[string]int{"6 minutes": 200})
}

func TestStatusPageReportsAnInvitationEmailThatWasGivenUp(t *testing.T) {
	refused := errors.New("fixture recipient refused")
	b := queueReturningCustomerNotice(t, func(context.Context, mail.Message) error { return refused })
	for attempt := range 3 {
		keepLog(t)
		if got := statusOf(b.svc).Code; got != 200 {
			t.Fatalf("after %d refusals: %d", attempt, got)
		}
		if err := b.svc.SendQueuedMail(t.Context()); !errors.Is(err, refused) {
			t.Fatal(err)
		}
	}
	logged := keepLog(t)
	wantStatus(t, statusOf(b.svc), 503, "not ok: customer-mail invitation")
	if !strings.HasSuffix(logged.String(), "portal: status: customer-mail invitation\n") {
		t.Fatalf("log %q", logged)
	}
	fixtureExec(t, migrationDB(t), `UPDATE portal_invitations SET revoked=true`)
	wantStatus(t, statusOf(b.svc), 200, "ok")
}

// TestStatusPageIgnoresALateServiceNote: a note that asks nothing of the customer is not a fault.
func TestStatusPageIgnoresALateServiceNote(t *testing.T) {
	b := openOrderMailFixture(t)
	owner := migrationDB(t)
	fixtureExec(t, owner, `INSERT INTO portal_mail_deliveries(outbox_id) SELECT id FROM portal_mail_outbox ON CONFLICT DO NOTHING`)
	fixtureExec(t, owner, `INSERT INTO portal_mail_outbox(id,order_id,kind,recipient,subject,body,queued_at)
 SELECT repeat('N',26),order_id,'billing-end',recipient,'Fixture','Fixture',clock_timestamp()-interval '6 minutes' FROM portal_mail_outbox LIMIT 1`)
	wantStatus(t, statusOf(b.svc), 200, "ok")
}

func TestStatusPageIsNotOKAfterACheckThatPanics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var crash bool
		page := &statusPage{fault: func(context.Context) string {
			if crash {
				panic("fixture")
			}
			return ""
		}}
		wantStatus(t, askStatus(page, http.MethodGet, StatusPath), 200, "ok")
		time.Sleep(statusKept)
		crash = true
		func() {
			defer func() { _ = recover() }()
			askStatus(page, http.MethodGet, StatusPath)
		}()
		wantStatus(t, askStatus(page, http.MethodGet, StatusPath), 503, "not ok")
		time.Sleep(statusKept)
		crash = false
		wantStatus(t, askStatus(page, http.MethodGet, StatusPath), 200, "ok")
	})
}

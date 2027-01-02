package identity

// cspell:words ændringsønsker gået

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestHostingEndClosureBindsTheExactFeature(t *testing.T) {
	b, feature, order := paidPaceFixture(t)
	for _, tc := range []struct {
		request, order string
		operator       any
		code           string
	}{
		{feature, order, "operator", "23514"},
		{feature, secret(), nil, "23503"},
		{proposalRequestID, order, nil, "23503"},
	} {
		_, err := b.pool.Exec(t.Context(), `INSERT INTO portal_request_closures(request_id,client_id,ended_project_order,operator_issuer,operator_subject)
 SELECT id,client_id,$2,$3,$3 FROM portal_requests WHERE id=$1`, tc.request, tc.order, tc.operator)
		var failure *pgconn.PgError
		if !errors.As(err, &failure) || failure.Code != tc.code {
			t.Fatalf("expected the closure constraint to refuse the row with %s", tc.code)
		}
	}
}

const shortenHostingNotice = `INSERT INTO portal_earlier_order_ends
 (order_id,original_last_month,last_month,client_issuer,client_subject,client_confirmation)
 SELECT e.order_id,e.last_month,$1,o.client_issuer,o.client_subject,'End earlier'
 FROM portal_order_ends e JOIN portal_orders o ON o.id=e.order_id`

func TestHostingEndClosesOnlyFeaturesThatNeverHadATurn(t *testing.T) {
	q := newPaceQueueFixture(t)
	const workspace = "slow-customer"
	order := q.paceCustomer(t, workspace, "slow", 50_000)
	ctx, now := t.Context(), time.Now()
	started := q.feature(t, order, now.Add(-time.Hour))
	q.releaseFeature(t, "recorded", started, 0)
	q.release(t, q.claims(t, started, ""), "operator")
	closed := q.feature(t, order, now)
	if err := q.svc.closeRequest(ctx, q.operator, closed); err != nil {
		t.Fatal(err)
	}
	// Releasing a feature for work does not mean work has started.
	waiting := q.feature(t, order, now)
	q.releaseFeature(t, "recorded", waiting, 0)
	for range paceRequestLimit - 2 {
		q.feature(t, order, now)
	}

	last := currentMonth(now).AddDate(0, 2, 0)
	end := time.Date(last.Year(), last.Month()+1, 1, 0, 0, 0, 0, copenhagen)
	fixtureExec(t, q.owner, `INSERT INTO portal_order_ends(order_id,last_month,source,operator_issuer,operator_subject)
 VALUES($1,$2,'operator',$3,$4)`, order, last.AddDate(0, 1, 0), q.operator.issuer, q.operator.subject)
	fixtureExec(t, q.owner, shortenHostingNotice, last)
	for _, tc := range []struct {
		at        time.Time
		limit     error
		automatic int
	}{
		{end.Add(-time.Microsecond), errPaceRequestLimit, 0},
		{end, nil, paceRequestLimit - 1},
		{end.AddDate(0, 0, 1), nil, paceRequestLimit - 1},
	} {
		if _, err := PurgeExpiredClients(ctx, q.owner, tc.at); err != nil {
			t.Fatal(err)
		}
		tx, err := q.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		err = checkPaceRequestLimit(ctx, tx, workspace, secret())
		rollbackProposalWrite(ctx, tx)
		if !errors.Is(err, tc.limit) {
			t.Fatalf("unexpected feature limit at %s: %v", tc.at, err)
		}
		var preserved, automatic, worked int
		err = q.pool.QueryRow(ctx, `SELECT
 count(*) FILTER (WHERE request_id=$1 AND operator_subject=$2),
 count(*) FILTER (WHERE ended_project_order=$3 AND operator_subject IS NULL AND client_subject IS NULL AND closed_at=$4),
 count(*) FILTER (WHERE request_id=$5)
 FROM portal_request_closures WHERE client_id=$6`, closed, q.operator.subject, order, end, started, workspace).Scan(&preserved, &automatic, &worked)
		if err != nil || preserved != 1 || automatic != tc.automatic || worked != 0 {
			t.Fatalf("at %s, operator closures %d, automatic %d, started requests closed %d: %v", tc.at, preserved, automatic, worked, err)
		}
	}
}

var featureEndText = map[string]string{
	"en": "When hosting ends, we cancel feature requests for this project that we have not started.",
	"da": "Når hostingen ophører, annullerer vi de ændringsønsker til projektet, som vi ikke er gået i gang med.",
}

func TestHostingEndWithdrawalKeepsTheClosedFeatureReceipt(t *testing.T) {
	for lang, closed := range map[string]string{"en": "Request closed", "da": "Forespørgsel afsluttet"} {
		b, order := paceRequestFixture(t)
		_, receipt := submitPaceRequest(t, b, order)
		if status, _, _ := b.request("POST", withdrawalPath, withdrawalForm(t, b, lang), b.site.URL); status != 303 {
			t.Fatal("withdrawal refused", status)
		}
		assertCloseReason(t, b, "")
		// The database keeps its own clock, which can run slightly ahead of this one.
		if _, err := PurgeExpiredClients(t.Context(), migrationDB(t), time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		path, _, _ := strings.Cut(receipt, "?")
		for _, page := range []string{path, "/portal/requests"} {
			if !strings.Contains(mustPage(t, b, page+"?lang="+lang), closed) {
				t.Errorf("the %s receipt or history did not show a closed feature", lang)
			}
		}
		var body string
		if err := b.pool.QueryRow(t.Context(), `SELECT body FROM portal_mail_outbox WHERE order_id=$1 AND kind='withdrawal-receipt'`, order).Scan(&body); err != nil {
			t.Fatal(err)
		}
		expectText(t, body, featureEndText[lang])
	}
}

func TestHostingEndMailExplainsWhichFeaturesAreCancelled(t *testing.T) {
	for lang, want := range featureEndText {
		now := time.Now()
		m := endingMail{last: currentMonth(now)}
		_, body := m.text(lang, now)
		expectText(t, body, want)
		_, stopped := stripeEndText(m.order.ID, lang)
		expectText(t, stopped, want)
		m.addon = &orderAddon{ID: "statistics"}
		if _, addon := m.text(lang, now); strings.Contains(addon, want) {
			t.Error("ending an add-on does not end hosting")
		}
	}
}

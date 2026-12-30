package identity

import (
	"net/http"
	"testing"
	"time"
)

// An operator records the same repository on the replacement order. Another
// project, even in the same workspace, must not keep this site's content live.
func TestHostingContinuationKeepsOnlyTheSameProject(t *testing.T) {
	b, operator, feed := newsFixture(t, "da")
	postNews(t, b, newsForm(t, b, "", "Nyt", "Nyt om projektet."), http.StatusSeeOther)
	enablePaceRequestFixture(t, b)
	order := orderID(t, b)
	submitPaceRequest(t, b, order)
	b.client = operator
	q := &queueFixture{browserFixture: b, owner: migrationDB(t), operator: authenticateExistingMember(t, b, "news-operator")}
	next := secret()
	q.project(t, next, "private-client-key", time.Now())
	q.target(t, next, "devantler-tech/fictional-project")
	setNewsFlags(t, b, true)
	last := billingMonth("invoice", time.Now()).AddDate(0, -3, 0)
	fixtureExec(t, q.owner, `UPDATE portal_orders SET placed_at=$1 WHERE id=$2`, last.AddDate(0, -1, 0), order)
	fixtureExec(t, q.owner, `UPDATE portal_orders SET placed_at=$1 WHERE request_id=$2`, last.AddDate(0, 0, 1), next)
	fixtureExec(t, q.owner, `INSERT INTO portal_order_ends(order_id,last_month,source,operator_issuer,operator_subject)
 VALUES($1,$2,'operator','i','s')`, order, last)

	check := func(wantPosts, wantClosed int) {
		t.Helper()
		if _, err := PurgeExpiredClients(t.Context(), q.owner, time.Now()); err != nil {
			t.Fatal(err)
		}
		var posts, closed int
		err := b.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_news_posts WHERE request_id=$1),
 (SELECT count(*) FROM portal_request_closures c JOIN portal_requests r ON r.id=c.request_id WHERE r.project_order_id=$2)`, proposalRequestID, order).Scan(&posts, &closed)
		if err != nil || posts != wantPosts || closed != wantClosed {
			t.Fatalf("posts and closed requests = %d, %d, want %d, %d: %v", posts, closed, wantPosts, wantClosed, err)
		}
	}
	check(1, 0)
	if len(fetchedNews(t, b, feed)) != 1 {
		t.Fatal("the replacement order lost its news")
	}
	// A later order after a gap does not bring the old site back.
	fixtureExec(t, q.owner, `UPDATE portal_orders SET placed_at=$1 WHERE request_id=$2`, last.AddDate(0, 1, 1), next)
	if status, _, _ := b.request(http.MethodGet, feed, nil, ""); status != http.StatusNotFound {
		t.Fatal("an order after a gap restored the old feed", status)
	}
	fixtureExec(t, q.owner, `UPDATE portal_orders SET placed_at=$1 WHERE request_id=$2`, last.AddDate(0, 0, 1), next)
	// The newest repository is the one that counts, even after a correction.
	q.target(t, next, "devantler-tech/another-project")
	var other string
	if err := q.owner.QueryRow(t.Context(), `SELECT id FROM portal_orders WHERE request_id=$1`, next).Scan(&other); err != nil {
		t.Fatal(err)
	}
	feature := q.feature(t, other, time.Now())
	address := secret()
	fixtureExec(t, q.owner, `INSERT INTO portal_news_sites(request_id,client_id,address,languages)
 SELECT request_id,client_id,$1,'da' FROM portal_orders WHERE id=$2`, address, other)
	check(0, 1)
	var closed bool
	if err := q.owner.QueryRow(t.Context(), `SELECT EXISTS(SELECT 1 FROM portal_request_closures WHERE request_id=$1)`, feature).Scan(&closed); err != nil || closed {
		t.Fatal("the other project's feature must stay open", err)
	}
	if status, _, _ := b.request(http.MethodGet, "/portal/news/"+address, nil, ""); status != http.StatusOK {
		t.Fatal("the other project's news disappeared", status)
	}
}

func TestHostingEndsAtCardRenewal(t *testing.T) {
	b, _ := subscribedCardOrder(t)
	endOrderNow(t)
	var end, last time.Time
	err := b.pool.QueryRow(t.Context(), `WITH `+projectHosting+`
 SELECT ends_at,last_month FROM hosting JOIN portal_order_ends USING (order_id)`).Scan(&end, &last)
	if err != nil || !end.Equal(last.AddDate(0, 1, 0)) {
		t.Fatalf("card hosting should end at midnight UTC after %s, got %s: %v", last, end, err)
	}
}

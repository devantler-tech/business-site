package identity

import (
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type hostingRetentionCase struct {
	name             string
	email            string
	outcome          string        // The newest decision; none leaves the report undecided.
	decided          time.Duration // Relative to the last day a closed case is kept.
	message, letter  string        // The state of the reporter's email and the customer's statement.
	messaged, posted time.Duration
	earlier          bool // An older decision whose messages were sent long ago.
	followUps        []hostingFollowUpCase
	deleted          bool
}

// hostingFollowUpCase is one thing recorded on a decision: the newest, or the older one.
type hostingFollowUpCase struct {
	kind    string
	at      time.Duration // Relative to the last day a closed case is kept.
	earlier bool
}

// addHostingRetentionCase stores one made-up report and its case history.
func addHostingRetentionCase(t *testing.T, db *pgxpool.Pool, due time.Time, c hostingRetentionCase) string {
	t.Helper()
	id, revision := secret(), 1
	received := due.AddDate(-2, 0, 0)
	fixtureExec(t, db, `INSERT INTO portal_issue_reports(id,received_at,kind,locale,category,location,reason,reporter_name,reporter_email,input_hash)
 VALUES($1,$2,'hosting','en','child-safety','https://hosting.example.invalid/item','Fictional report','',$3,decode(repeat('00',32),'hex'))`, id, received, c.email)
	decide := func(outcome string, at time.Time) {
		fixtureExec(t, db, `INSERT INTO portal_hosting_notice_decisions(report_id,revision,outcome,facts,basis,measure,redress,recorded_at)
 VALUES($1,$2,$3,'Fictional facts','Fictional ground','Fictional measure','Fictional redress',$4)`, id, revision, outcome, at)
	}
	post := func(state string, at time.Time) {
		fixtureExec(t, db, `INSERT INTO portal_hosting_notice_statements(report_id,revision,workspace_id,contact_revision,recipient_sha256,locale,subject,body,attempt_count,state,state_changed_at)
 VALUES($1,$2,'fixture-workspace',1,decode(repeat('00',32),'hex'),'en','Fictional statement','Fictional message',1,$3,$4)`, id, revision, state, at)
	}
	tell := func(state string, at time.Time) {
		fixtureExec(t, db, `INSERT INTO portal_hosting_notice_outcomes(report_id,revision,attempt_count,state,state_changed_at)
 VALUES($1,$2,1,$3,$4)`, id, revision, state, at)
	}
	if c.earlier {
		decide("restriction", received)
		tell("sent", received)
		post("sent", received)
		revision++
	}
	if c.outcome != "" {
		decide(c.outcome, due.Add(c.decided))
	}
	if c.message != "" {
		tell(c.message, due.Add(c.messaged))
	}
	if c.letter != "" {
		post(c.letter, due.Add(c.posted))
	}
	for _, f := range c.followUps {
		on := revision
		if f.earlier {
			on--
		}
		fixtureExec(t, db, `INSERT INTO portal_hosting_notice_follow_ups(report_id,revision,kind,happened_on,note)
 VALUES($1,$2,$3,$4::text::date,'Fictional note')`, id, on, f.kind, due.Add(f.at).In(copenhagen).Format(time.DateOnly))
	}
	return id
}

func hostingReportExists(t *testing.T, db *pgxpool.Pool, id string) bool {
	t.Helper()
	var exists bool
	if err := db.QueryRow(t.Context(), `SELECT EXISTS(SELECT 1 FROM portal_issue_reports WHERE id=$1)`, id).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	return exists
}

// TestRetentionDeletesHostingReportsOneYearAfterTheCaseClosed keeps every case
// that closed less than a year ago or still needs somebody, however old it is.
func TestRetentionDeletesHostingReportsOneYearAfterTheCaseClosed(t *testing.T) {
	_ = fixtureDB(t)
	db := migrationDB(t)
	now := time.Now().UTC().Truncate(time.Second)
	due := now.AddDate(-1, 0, 0)
	const day, old, email = 24 * time.Hour, -400 * 24 * time.Hour, "reporter@example.invalid"
	cases := []hostingRetentionCase{
		{name: "closed exactly one year ago", outcome: "no-restriction", deleted: true},
		{name: "one day too young", outcome: "no-restriction", decided: day},
		{name: "never decided"},
		{name: "reporter told one year ago", email: email, outcome: "no-restriction", decided: old, message: "sent", deleted: true},
		{name: "reporter told one day too late", email: email, outcome: "no-restriction", decided: old, message: "sent", messaged: day},
		{name: "reporter never told", email: email, outcome: "no-restriction", decided: old},
		{name: "reporter's email waiting", email: email, outcome: "no-restriction", decided: old, message: "pending", messaged: old},
		{name: "reporter's email unconfirmed", email: email, outcome: "no-restriction", decided: old, message: "unconfirmed", messaged: old},
		{name: "customer told one year ago", outcome: "restriction", decided: old, letter: "sent", deleted: true},
		{name: "customer told one day too late", outcome: "restriction", decided: old, letter: "sent", posted: day},
		{name: "customer never told", outcome: "restriction", decided: old},
		{name: "customer's statement waiting", outcome: "restriction", decided: old, letter: "pending", posted: old},
		{name: "customer's statement blocked", outcome: "restriction", decided: old, letter: "blocked", posted: old},
		{name: "customer's statement unconfirmed", outcome: "restriction", decided: old, letter: "unconfirmed", posted: old},
		{name: "customer told but not the reporter", email: email, outcome: "restriction", decided: old, letter: "sent", posted: old},
		{name: "both told one year ago", email: email, outcome: "restriction", decided: old, message: "sent", messaged: old, letter: "sent", deleted: true},
		{name: "both told, the reporter one day too late", email: email, outcome: "restriction", decided: old, message: "sent", messaged: day, letter: "sent", posted: old},
		{name: "both told, the customer one day too late", email: email, outcome: "restriction", decided: old, message: "sent", messaged: old, letter: "sent", posted: day},
		{name: "new restriction not sent to the customer", outcome: "restriction", decided: old, earlier: true},
		{name: "new decision one day too young", outcome: "no-restriction", decided: day, earlier: true},
		{name: "new decision not sent", email: email, outcome: "no-restriction", decided: old, earlier: true},
		{name: "new decision closed one year ago", outcome: "no-restriction", earlier: true, deleted: true},
		{name: "reporter phoned the day before", email: email, outcome: "no-restriction", decided: old, message: "unconfirmed", messaged: old,
			followUps: []hostingFollowUpCase{{kind: reporterTold, at: -day}}, deleted: true},
		{name: "reporter phoned on the last day", email: email, outcome: "no-restriction", decided: old, message: "unconfirmed", messaged: old,
			followUps: []hostingFollowUpCase{{kind: reporterTold}}},
		{name: "customer got a letter the day before", outcome: "restriction", decided: old, letter: "blocked", posted: old,
			followUps: []hostingFollowUpCase{{kind: customerTold, at: -day}}, deleted: true},
		{name: "customer got a letter on the last day", outcome: "restriction", decided: old, letter: "blocked", posted: old,
			followUps: []hostingFollowUpCase{{kind: customerTold}}},
		{name: "customer got a letter but not the reporter", email: email, outcome: "restriction", decided: old, message: "unconfirmed", messaged: old, letter: "blocked", posted: old,
			followUps: []hostingFollowUpCase{{kind: customerTold, at: old}}},
		{name: "reporter phoned but not the customer", email: email, outcome: "restriction", decided: old, message: "unconfirmed", messaged: old, letter: "blocked", posted: old,
			followUps: []hostingFollowUpCase{{kind: reporterTold, at: old}}},
		{name: "both told in another way", email: email, outcome: "restriction", decided: old, message: "unconfirmed", messaged: old, letter: "blocked", posted: old,
			followUps: []hostingFollowUpCase{{kind: reporterTold, at: old}, {kind: customerTold, at: -day}}, deleted: true},
		{name: "complaint waiting", outcome: "no-restriction", decided: old, followUps: []hostingFollowUpCase{{kind: hostingComplaint, at: old}}},
		{name: "complaint waiting after both were told", email: email, outcome: "restriction", decided: old, message: "sent", messaged: old, letter: "sent", posted: old,
			followUps: []hostingFollowUpCase{{kind: hostingComplaint, at: old}}},
		{name: "complaint answered by a new decision", outcome: "no-restriction", decided: old, earlier: true,
			followUps: []hostingFollowUpCase{{kind: hostingComplaint, at: old, earlier: true}}, deleted: true},
		{name: "complaint answered, new decision not sent", email: email, outcome: "no-restriction", decided: old, earlier: true,
			followUps: []hostingFollowUpCase{{kind: hostingComplaint, at: old, earlier: true}}},
	}
	ids, want := make([]string, len(cases)), 0
	for i, c := range cases {
		ids[i] = addHostingRetentionCase(t, db, due, c)
		if c.deleted {
			want++
		}
	}
	problem := secret()
	fixtureExec(t, db, `INSERT INTO portal_issue_reports(id,received_at,kind,locale,category,location,reason,reporter_name,reporter_email,input_hash)
 VALUES($1,$2,'problem','en','display','','Fictional problem','','',decode(repeat('00',32),'hex'))`, problem, due.AddDate(-1, 0, 0))
	fixtureExec(t, db, `INSERT INTO portal_hosting_notice_decisions(report_id,revision,outcome,facts,basis,measure,redress,recorded_at)
 VALUES($1,1,'no-restriction','Fictional facts','','','Fictional redress',$2)`, problem, due.AddDate(-1, 0, 0))
	if n, err := PurgeClosedHostingReports(t.Context(), db, now); err != nil || n != want {
		t.Fatalf("the purge reported %d reports, want %d: %v", n, want, err)
	}
	for i, c := range cases {
		if hostingReportExists(t, db, ids[i]) == c.deleted {
			t.Errorf("%s: deleted=%t, want %t", c.name, !c.deleted, c.deleted)
		}
	}
	if !hostingReportExists(t, db, problem) {
		t.Error("the purge deleted an everyday problem report")
	}
	var orphans int
	if err := db.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM portal_hosting_notice_decisions d WHERE NOT EXISTS(SELECT 1 FROM portal_issue_reports r WHERE r.id=d.report_id))
 +(SELECT count(*) FROM portal_hosting_notice_outcomes o WHERE NOT EXISTS(SELECT 1 FROM portal_issue_reports r WHERE r.id=o.report_id))
 +(SELECT count(*) FROM portal_hosting_notice_statements s WHERE NOT EXISTS(SELECT 1 FROM portal_issue_reports r WHERE r.id=s.report_id))
 +(SELECT count(*) FROM portal_hosting_notice_follow_ups f WHERE NOT EXISTS(SELECT 1 FROM portal_issue_reports r WHERE r.id=f.report_id))`).Scan(&orphans); err != nil || orphans != 0 {
		t.Fatalf("a deleted report left %d case records: %v", orphans, err)
	}
	if n, err := PurgeClosedHostingReports(t.Context(), db, now); err != nil || n != 0 {
		t.Fatalf("a second purge deleted %d reports: %v", n, err)
	}
}

// TestRetentionKeepsAHostingReportDecidedAgainDuringThePurge records a new
// decision while the purge waits for the case, which opens the case again.
func TestRetentionKeepsAHostingReportDecidedAgainDuringThePurge(t *testing.T) {
	runtime := fixtureDB(t)
	db := migrationDB(t)
	ctx := t.Context()
	now := time.Now().UTC()
	id := addHostingRetentionCase(t, db, now.AddDate(-1, 0, 0), hostingRetentionCase{outcome: "no-restriction", decided: -time.Hour})
	decision, err := runtime.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = decision.Rollback(ctx) }()
	if err := lockHostingDecision(ctx, decision, id); err != nil {
		t.Fatal(err)
	}
	if _, err := decision.Exec(ctx, `INSERT INTO portal_hosting_notice_decisions(report_id,revision,outcome,facts,basis,measure,redress)
 VALUES($1,2,'no-restriction','Fictional review','','','Fictional redress')`, id); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		n, err := PurgeClosedHostingReports(ctx, db, now)
		if err == nil && n != 0 {
			err = fmt.Errorf("deleted %d reports", n)
		}
		done <- err
	}()
	for waiting := 0; waiting == 0; {
		select {
		case err := <-done:
			t.Fatalf("the purge did not wait for the new decision: %v", err)
		case <-time.After(20 * time.Millisecond):
		}
		if err := db.QueryRow(ctx, `SELECT count(*) FROM pg_locks WHERE NOT granted AND locktype='advisory' AND classid=$1::int`, hostingDecisionLock).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
	}
	if err := decision.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !hostingReportExists(t, db, id) {
		t.Fatal("the purge deleted a report whose case was opened again")
	}
}

// TestRetentionReportsAFailedHostingReportDeletion returns the error and keeps
// every report when one of them cannot be deleted.
func TestRetentionReportsAFailedHostingReportDeletion(t *testing.T) {
	runtime := fixtureDB(t)
	db := migrationDB(t)
	now := time.Now().UTC()
	id := addHostingRetentionCase(t, db, now.AddDate(-1, 0, 0), hostingRetentionCase{outcome: "no-restriction", decided: -time.Hour})
	if n, err := PurgeClosedHostingReports(t.Context(), runtime, now); err == nil || n != 0 {
		t.Fatalf("a refused deletion passed as success: %d %v", n, err)
	}
	if !hostingReportExists(t, db, id) {
		t.Fatal("a refused deletion removed the report")
	}
}

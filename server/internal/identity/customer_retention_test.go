package identity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/devantler-tech/business-site/server/internal/customeridentity"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const retentionIssuer = customeridentity.PortalIssuer

type retentionDirectory struct {
	ids       []string
	reads     []uint64
	controls  int
	fault     string
	roleReads []string
	// during changes the portal after its snapshot, before the first page.
	during func()
}

func (d *retentionDirectory) CheckRetentionVisibility(_ context.Context, control string) error {
	d.controls++
	if control != "control" || d.fault == "last control" && d.controls > 1 {
		return errors.New("private control")
	}
	return nil
}
func (d *retentionDirectory) NoProviderRoles(_ context.Context, id string) (bool, error) {
	d.roleReads = append(d.roleReads, id)
	if d.fault == "role" {
		return false, errors.New("private role")
	}
	return id != "staff", nil
}
func (d *retentionDirectory) RetentionPage(_ context.Context, offset uint64) ([]customeridentity.Account, uint64, error) {
	if offset == 0 && d.during != nil {
		d.during()
	}
	d.reads = append(d.reads, offset)
	n := uint64(len(d.ids))
	var page []customeridentity.Account
	for _, id := range d.ids[offset:min(n, offset+customeridentity.AccountPageSize+1)] {
		page = append(page, customeridentity.Account{ID: id, Profile: customeridentity.Profile{Name: "private", Email: "private@example.invalid"}})
	}
	if offset > 0 {
		switch d.fault {
		case "later failure":
			return nil, 0, errors.New("private diagnostic")
		case "shift":
			page[0].ID = "shift"
		case "lookahead":
			page[1].ID = "replacement"
		case "cycle":
			page[2].ID = d.ids[0]
		case "short":
			page = page[:1]
		case "changed total":
			n++
		}
	}
	return page, n, nil
}

// Use a distinct connection to the same disposable fixture. Never change
// the web login's grants to make the check pass.
func retentionFixtureReader(t *testing.T, pool *pgxpool.Pool) (*pgxpool.Pool, *pgx.Conn, string) {
	t.Helper()
	cfg := pool.Config()
	if cfg.ConnConfig.Database != "portal_identity_test" || cfg.ConnConfig.User != "portal_runtime" {
		t.Fatal("expected disposable portal fixture")
	}
	owner := cfg.ConnConfig.Copy()
	owner.User = "portal_fixture_owner"
	admin, err := pgx.ConnectConfig(t.Context(), owner)
	if err != nil {
		t.Fatal("fixture administrator unavailable")
	}
	t.Cleanup(func() {
		if err := admin.Close(context.Background()); err != nil {
			t.Error("fixture administrator cleanup failed")
		}
	})
	cfg.ConnConfig.User = fmt.Sprintf("portal_reader_fixture_%d", time.Now().UnixNano())
	name := pgx.Identifier{cfg.ConnConfig.User}.Sanitize()
	if _, err := admin.Exec(t.Context(), "CREATE ROLE "+name+" LOGIN NOINHERIT PASSWORD 'fixture-only'"); err != nil {
		t.Fatal("reader fixture unavailable")
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "DROP OWNED BY "+name+"; DROP ROLE "+name); err != nil {
			t.Error("reader fixture cleanup failed")
		}
	})
	for _, read := range []string{
		"(version,checksum) ON portal_schema_version",
		"(issuer,subject,confirmed_at) ON portal_customer_deletions",
		"(issuer,subject) ON portal_memberships",
		"(issuer,subject,role,client_id,expires_at,revoked) ON portal_invitations",
		"(issuer,subject,role,client_id,kind,incarnation,recorded_at) ON portal_membership_transitions",
		"(membership_event,remove_by) ON portal_customer_account_closures",
	} {
		if _, err := admin.Exec(t.Context(), "GRANT SELECT"+read+" TO "+name); err != nil {
			t.Fatal(err)
		}
	}
	cfg.ConnConfig.RuntimeParams["default_transaction_read_only"] = "on"
	cfg.ConnConfig.RuntimeParams["row_security"] = "off"
	reader, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal("fixture reader unavailable")
	}
	t.Cleanup(reader.Close)
	return reader, admin, name
}

// rollbackFixture fails the test when its changes could outlive it.
func rollbackFixture(t *testing.T, tx pgx.Tx) {
	t.Helper()
	if err := tx.Rollback(context.Background()); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
		t.Error("fixture rollback failed")
	}
}

func TestRetentionCheckDatabaseAccess(t *testing.T) {
	pool := fixtureDB(t)
	reader, admin, role := retentionFixtureReader(t, pool)
	operators := []string{customeridentity.DexSubject("configured", customeridentity.ZitadelConnectorID)}
	check := func(t *testing.T, db *pgxpool.Pool, valid bool) {
		t.Helper()
		d := &retentionDirectory{}
		got, err := CheckCustomerRetention(t.Context(), db, retentionIssuer, operators, d, "control")
		if valid && (err != nil || d.controls != 2) ||
			!valid && (err != ErrDenied || got != (CustomerRetention{}) || d.controls != 0) {
			t.Fatalf("unexpected database decision, valid=%v error=%v controls=%d", valid, err, d.controls)
		}
	}
	check(t, reader, true)
	check(t, pool, false)
	if CheckRuntimeRole(t.Context(), reader) == nil {
		t.Fatal("reader admitted as web login")
	}
	for _, tc := range []struct{ name, change, undo string }{
		{"missing invitation read", "REVOKE SELECT(revoked) ON portal_invitations FROM " + role, "GRANT SELECT(revoked) ON portal_invitations TO " + role},
		{"excess invitation read", "GRANT SELECT(token_digest) ON portal_invitations TO " + role, "REVOKE SELECT(token_digest) ON portal_invitations FROM " + role},
		{"whole table", "GRANT SELECT ON portal_schema_version TO " + role, "REVOKE SELECT ON portal_schema_version FROM " + role + "; GRANT SELECT(version,checksum) ON portal_schema_version TO " + role},
		{"missing pending read", "REVOKE SELECT(confirmed_at) ON portal_customer_deletions FROM " + role, "GRANT SELECT(confirmed_at) ON portal_customer_deletions TO " + role},
		{"column writer", "GRANT UPDATE(confirmed_at) ON portal_customer_deletions TO " + role, "REVOKE UPDATE(confirmed_at) ON portal_customer_deletions FROM " + role},
		{"other writer", "GRANT INSERT ON portal_contacts TO " + role, "REVOKE INSERT ON portal_contacts FROM " + role},
		{"other reader", "GRANT SELECT ON portal_contacts TO " + role, "REVOKE SELECT ON portal_contacts FROM " + role},
		{"delegation", "GRANT SELECT(subject) ON portal_memberships TO " + role + " WITH GRANT OPTION", "REVOKE GRANT OPTION FOR SELECT(subject) ON portal_memberships FROM " + role},
		{"assumable", "GRANT portal_runtime TO " + role, "REVOKE portal_runtime FROM " + role},
		{"privileged", "ALTER ROLE " + role + " BYPASSRLS", "ALTER ROLE " + role + " NOBYPASSRLS"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			set := func(q string) {
				if _, err := admin.Exec(t.Context(), q); err != nil {
					t.Fatal(err)
				}
			}
			set(tc.change)
			defer set(tc.undo)
			check(t, reader, false)
		})
	}
	t.Run("filtered or substituted reader", func(t *testing.T) {
		ctx := t.Context()
		tx, err := admin.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer rollbackFixture(t, tx)
		login := reader.Config().ConnConfig.User
		if _, err := tx.Exec(ctx, "SET LOCAL ROLE "+role); err != nil || retentionReaderAllowed(ctx, tx, login) {
			t.Fatal("administrator assuming the reader was not refused")
		}
		if _, err := tx.Exec(ctx, "SET LOCAL SESSION AUTHORIZATION "+role); err != nil ||
			!retentionReaderAllowed(ctx, tx, login) || retentionReaderAllowed(ctx, tx, "other") {
			t.Fatal("configured login did not match both identities")
		}
		if _, err := tx.Exec(ctx, "RESET SESSION AUTHORIZATION; ALTER TABLE portal_customer_deletions ENABLE ROW LEVEL SECURITY; SET LOCAL SESSION AUTHORIZATION "+role); err != nil ||
			retentionReaderAllowed(ctx, tx, login) {
			t.Fatal("could not rule out a filtered pending count")
		}
	})
	check(t, reader, true)
}

func TestRetentionCheckStatisticsViews(t *testing.T) {
	reader, admin, role := retentionFixtureReader(t, fixtureDB(t))
	ctx := t.Context()
	tx, err := admin.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rollbackFixture(t, tx)
	exec := func(sql string) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want bool) {
		t.Helper()
		exec("SET LOCAL SESSION AUTHORIZATION " + role)
		if retentionReaderAllowed(ctx, tx, reader.Config().ConnConfig.User) != want {
			t.Fatalf("unexpected statistics view decision, want allowed=%v", want)
		}
		exec("RESET SESSION AUTHORIZATION")
	}
	// No statistics query or preload is needed. The real extension supplies
	// both views and their original PUBLIC read grants in this transaction.
	exec("CREATE EXTENSION IF NOT EXISTS pg_stat_statements WITH SCHEMA public")
	check(true)
	for _, view := range []string{"pg_stat_statements", "pg_stat_statements_info"} {
		exec("SAVEPOINT genuine")
		exec("ALTER EXTENSION pg_stat_statements DROP VIEW public." + view)
		check(false)
		exec("ROLLBACK TO genuine")
		exec("GRANT UPDATE ON public." + view + " TO " + role)
		check(false)
		exec("ROLLBACK TO genuine")
		exec("RELEASE genuine")
	}
	exec("CREATE SCHEMA imitation; CREATE VIEW imitation.pg_stat_statements AS SELECT 1 AS calls; GRANT SELECT ON imitation.pg_stat_statements TO PUBLIC")
	check(false)
}

// closeFixtureAccount lets somebody join client-a and then leave it at that time, with
// the closure that the portal records. Their sign-in's last day is 30 days later.
func closeFixtureAccount(t *testing.T, pool *pgxpool.Pool, subject string, at time.Time) {
	t.Helper()
	fixtureExec(t, pool, `INSERT INTO portal_memberships(issuer,subject,client_id,role) VALUES($1,$2,'client-a','client')`, retentionIssuer, subject)
	if err := pgx.BeginFunc(t.Context(), pool, func(tx pgx.Tx) error {
		var prior string
		if err := tx.QueryRow(t.Context(), `DELETE FROM portal_memberships WHERE issuer=$1 AND subject=$2 RETURNING incarnation::text`, retentionIssuer, subject).Scan(&prior); err != nil {
			return err
		}
		return recordClosedCustomerAccounts(t.Context(), tx, retentionIssuer, "client-a", []string{prior})
	}); err != nil {
		t.Fatal(err)
	}
	owner := migrationDB(t)
	fixtureExec(t, owner, `UPDATE portal_customer_account_closures c SET closed_at=$2::timestamptz,remove_by=$2::timestamptz+interval '720 hours' FROM portal_membership_transitions h WHERE h.incarnation=c.membership_event AND h.subject=$1`, subject, at)
	fixtureExec(t, owner, `UPDATE portal_membership_transitions SET recorded_at=$2 WHERE subject=$1`, subject, at)
	owner.Close()
}

func TestRetentionCheckPortalSnapshot(t *testing.T) {
	pool := fixtureDB(t)
	reader, _, _ := retentionFixtureReader(t, pool)
	ctx := t.Context()
	subject := func(id string) string { return customeridentity.DexSubject(id, customeridentity.ZitadelConnectorID) }
	operators := []string{subject("configured")}
	read := func(d *retentionDirectory) (CustomerRetention, error) {
		return CheckCustomerRetention(ctx, reader, retentionIssuer, operators, d, "control")
	}
	var now time.Time
	if err := pool.QueryRow(ctx, "SELECT now()").Scan(&now); err != nil {
		t.Fatal(err)
	}
	// Local noon keeps the date stable even across a daylight-saving boundary.
	today := now.In(copenhagen)
	noon := time.Date(today.Year(), today.Month(), today.Day(), 12, 0, 0, 0, copenhagen)
	day := func(offset int) string { return noon.AddDate(0, 0, offset).Format(time.DateOnly) }
	member := func(id, workspace string, suspended bool) {
		fixtureExec(t, pool, `INSERT INTO portal_memberships(issuer,subject,client_id,role,revoked) VALUES($1,$2,$3,'client',$4)`, retentionIssuer, subject(id), workspace, suspended)
	}
	invite := func(id, workspace string, offset int, withdrawn bool) {
		fixtureExec(t, pool, `INSERT INTO portal_invitations(token_digest,issuer,subject,client_id,role,expires_at,revoked) VALUES($1,$2,$3,$4,'client',$5,$6)`, digest(secret()), retentionIssuer, subject(id), workspace, noon.AddDate(0, 0, offset), withdrawn)
	}
	closeAccount := func(id string, offset int) { closeFixtureAccount(t, pool, subject(id), noon.AddDate(0, 0, offset)) }
	closeAccount("closing", -29)
	// A later removal without its closure cannot borrow the first deadline
	// or become dated through an expired invitation.
	closeAccount("unrecorded", -12)
	member("unrecorded", "client-b", false)
	fixtureExec(t, pool, `DELETE FROM portal_memberships WHERE subject=$1`, subject("unrecorded"))
	invite("unrecorded", "client-b", -1, false)
	closeAccount("tied", -12)
	member("tied", "client-b", false)
	fixtureExec(t, pool, `DELETE FROM portal_memberships WHERE subject=$1`, subject("tied"))
	fixtureExec(t, migrationDB(t), `UPDATE portal_membership_transitions SET recorded_at=$2 WHERE subject=$1 AND client_id='client-b'`, subject("tied"), noon.AddDate(0, 0, -12))
	closeAccount("former", -41)
	invite("former", "client-b", -2, false)
	closeAccount("back", -38)
	member("back", "client-b", false)
	closeAccount("invited-again", -36)
	invite("invited-again", "client-b", 2, false)
	member("suspended", "client-a", true)
	invite("suspended", "client-b", -38, false)
	invite("expired", "client-a", -30, false)
	invite("withdrawn", "client-b", 2, true)
	invite("demo-only", previewWorkspace, -40, false)
	invite("internal-only", operatorWorkspace, -40, false)
	member("elsewhere", "client-b", false)
	invite("elsewhere", "client-a", -46, false)
	fixtureExec(t, pool, `INSERT INTO portal_memberships(issuer,subject,client_id,role) VALUES($1,$2,$3,'operator'),($1,$4,$3,'operator')`, retentionIssuer, subject("operator"), operatorWorkspace, subject("past-operator"))
	fixtureExec(t, pool, `DELETE FROM portal_memberships WHERE subject=$1`, subject("past-operator"))

	for _, tc := range []struct {
		name string
		ids  []string
		want CustomerRetention
	}{
		{"empty", nil, CustomerRetention{}},
		{"fictional and internal access", []string{"demo-only", "internal-only"}, CustomerRetention{Inspected: 2, Protected: 2}},
		{"approaching", []string{"withdrawn", "closing"}, CustomerRetention{Inspected: 2, Upcoming: 2, NextActionOn: day(1)}},
		{"withdrawal bound", []string{"withdrawn"}, CustomerRetention{Inspected: 1, Upcoming: 1, NextActionOn: day(25)}},
		{"last day", []string{"expired"}, CustomerRetention{Inspected: 1, DueToday: 1, NextActionOn: day(0)}},
		{"expired reinvitation", []string{"former"}, CustomerRetention{Inspected: 1, Overdue: 1, NextActionOn: day(0)}},
		{"unknown date", []string{"unknown"}, CustomerRetention{Inspected: 1, Undated: 1, NextActionOn: day(0)}},
		{"missing latest closure", []string{"unrecorded"}, CustomerRetention{Inspected: 1, Undated: 1, NextActionOn: day(0)}},
		{"ambiguous latest closure", []string{"tied"}, CustomerRetention{Inspected: 1, Undated: 1, NextActionOn: day(0)}},
		{"protected", []string{"back", "invited-again", "suspended", "elsewhere", "configured", "operator", "past-operator", "staff"}, CustomerRetention{Inspected: 8, Protected: 8}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &retentionDirectory{ids: tc.ids}
			got, err := read(d)
			if err != nil || got != tc.want || d.controls != 2 {
				t.Fatalf("aggregate=%+v error=%v controls=%d", got, err, d.controls)
			}
			if tc.name == "protected" && !slices.Equal(d.roleReads, []string{"staff"}) {
				t.Fatal("checked a protected identity")
			}
		})
	}
	ids := []string{"closing", "withdrawn", "expired", "former", "back", "invited-again", "elsewhere", "staff", "operator", "configured", "past-operator", "suspended"}
	for n := range 42 {
		ids = append(ids, fmt.Sprintf("private-%02d", n))
	}
	wanted := CustomerRetention{Inspected: 54, Protected: 8, Upcoming: 2, DueToday: 1, Overdue: 1, Undated: 42, NextActionOn: day(0)}
	t.Run("replacement at unchanged total", func(t *testing.T) {
		d := &retentionDirectory{ids: ids[:26], fault: "lookahead"}
		if got, err := read(d); err != ErrDenied || got != (CustomerRetention{}) {
			t.Fatal("the 26th identity changed without invalidating the scan")
		}
	})
	for _, fault := range []string{"later failure", "short", "shift", "cycle", "changed total", "role", "last control"} {
		t.Run(fault, func(t *testing.T) {
			d := &retentionDirectory{ids: ids, fault: fault}
			if got, err := read(d); err != ErrDenied || got != (CustomerRetention{}) {
				t.Fatal("failure leaked a diagnostic or partial result")
			}
			d.fault = ""
			d.reads = nil
			got, err := read(d)
			if err != nil || got != wanted || !slices.Equal(d.reads, []uint64{0, 24, 48}) {
				t.Fatalf("retry=%+v pages=%v error=%v", got, d.reads, err)
			}
			data, err := json.Marshal(got)
			if err != nil || strings.Contains(string(data), "private") || strings.Contains(string(data), retentionIssuer) {
				t.Fatal("identity escaped into receipt")
			}
		})
	}
	fixtureExec(t, pool, `INSERT INTO portal_customer_deletions(issuer,subject,provider_organization,provider_created_at) VALUES($1,$2,'test-org','2026-01-01T00:00:00Z')`, retentionIssuer, subject("former"))
	for _, badIssuer := range []string{retentionIssuer + "/", "https://wrong.example.invalid"} {
		d := &retentionDirectory{ids: []string{"former"}}
		if got, err := CheckCustomerRetention(ctx, reader, badIssuer, operators, d, "control"); err != ErrDenied || got != (CustomerRetention{}) || d.controls != 0 {
			t.Error("wrong issuer hid an outstanding request")
		}
	}
	for _, ids := range [][]string{nil, {"former"}} {
		got, err := read(&retentionDirectory{ids: ids})
		if err != nil || !got.NeedsAction() || got.Pending != 1 || got.NextActionOn != day(0) || got.Overdue != 0 {
			t.Fatal("lost or duplicated an outstanding removal")
		}
	}
	fixtureExec(t, migrationDB(t), `UPDATE portal_customer_deletions SET confirmed_at=now() WHERE issuer=$1`, retentionIssuer)
	if got, err := read(&retentionDirectory{ids: []string{"former"}}); err != ErrDenied || got != (CustomerRetention{}) {
		t.Fatal("confirmed removal reappeared")
	}
	if _, err := CheckCustomerRetention(ctx, reader, retentionIssuer, nil, &retentionDirectory{}, "control"); err != ErrDenied {
		t.Fatal("missing operator configuration accepted")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := CheckCustomerRetention(canceled, reader, retentionIssuer, operators, &retentionDirectory{}, "control"); err != ErrDenied {
		t.Fatal("interruption accepted")
	}
	reader.Close()
	if got, err := read(&retentionDirectory{}); err != ErrDenied || got != (CustomerRetention{}) {
		t.Fatal("database failure appeared to be a complete empty scan")
	}
}

// The directory is read after the portal snapshot. A removal in between can
// take its account out of every page, so only a new check may report it.
func TestRetentionCheckConcurrentRemoval(t *testing.T) {
	pool := fixtureDB(t)
	reader, _, _ := retentionFixtureReader(t, pool)
	ctx := t.Context()
	operators := []string{customeridentity.DexSubject("configured", customeridentity.ZitadelConnectorID)}
	read := func(d *retentionDirectory) (CustomerRetention, error) {
		return CheckCustomerRetention(ctx, reader, retentionIssuer, operators, d, "control")
	}
	request := func(issuer, id string) {
		fixtureExec(t, pool, `INSERT INTO portal_customer_deletions(issuer,subject,provider_organization,provider_created_at) VALUES($1,$2,'test-org','2026-01-01T00:00:00Z')`,
			issuer, customeridentity.DexSubject(id, customeridentity.ZitadelConnectorID))
	}
	confirm := func(id string) {
		fixtureExec(t, pool, `UPDATE portal_customer_deletions SET confirmed_at=clock_timestamp() WHERE issuer=$1 AND subject=$2`,
			retentionIssuer, customeridentity.DexSubject(id, customeridentity.ZitadelConnectorID))
	}
	// Each step starts from the state the one before it left behind.
	for _, tc := range []struct {
		name    string
		during  func()
		pending int
	}{
		{"requested, removed and not confirmed", func() { request(retentionIssuer, "first") }, 1},
		{"confirmed", func() { confirm("first") }, 0},
		{"requested and confirmed", func() { request(retentionIssuer, "second"); confirm("second") }, 0},
		{"requested again", func() { request(retentionIssuer, "third") }, 1},
		{"one confirmed and another requested", func() { confirm("third"); request(retentionIssuer, "fourth") }, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := false
			d := &retentionDirectory{during: func() { tc.during(); changed = true }}
			if got, err := read(d); err != ErrDenied || got != (CustomerRetention{}) || !changed {
				t.Fatalf("a removal during the check was missed: %+v error=%v changed=%v", got, err, changed)
			}
			got, err := read(&retentionDirectory{})
			if err != nil || got.Pending != tc.pending || got.NeedsAction() != (tc.pending > 0) {
				t.Fatalf("a new check reported %+v error=%v, want pending=%d", got, err, tc.pending)
			}
		})
	}
	// Another issuer's requests say nothing about this directory.
	got, err := read(&retentionDirectory{during: func() { request("https://other.example.invalid", "fifth") }})
	if err != nil || got.Pending != 1 {
		t.Fatalf("an unrelated request stopped the check: %+v error=%v", got, err)
	}
}

func TestRetentionCheckCalendarDay(t *testing.T) {
	for want, start := range map[string]time.Time{
		"2027-03-30": time.Date(2027, time.February, 27, 23, 30, 0, 0, copenhagen),
		"2027-11-18": time.Date(2027, time.October, 20, 0, 30, 0, 0, copenhagen),
	} {
		end := start.Add(720 * time.Hour)
		var report CustomerRetention
		report.record(want, &end)
		if report.DueToday != 1 || report.NextActionOn != want || !report.NeedsAction() {
			t.Error("clock change moved deadline")
		}
	}
}

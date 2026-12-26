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
)

const retentionIssuer = customeridentity.PortalIssuer

type retentionDirectory struct {
	ids       []string
	reads     []uint64
	controls  int
	fault     string
	roleReads []string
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

func TestRetentionCheckPortalSnapshot(t *testing.T) {
	pool := fixtureDB(t)
	ctx := t.Context()
	subject := func(id string) string { return customeridentity.DexSubject(id, customeridentity.ZitadelConnectorID) }
	operators := []string{subject("configured")}
	read := func(d *retentionDirectory) (CustomerRetention, error) {
		return CheckCustomerRetention(ctx, pool, retentionIssuer, operators, d, "control")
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
	closeAccount := func(id string, offset int) {
		member(id, "client-a", false)
		if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			var prior string
			if err := tx.QueryRow(ctx, `DELETE FROM portal_memberships WHERE issuer=$1 AND subject=$2 RETURNING incarnation::text`, retentionIssuer, subject(id)).Scan(&prior); err != nil {
				return err
			}
			return recordClosedCustomerAccounts(ctx, tx, retentionIssuer, "client-a", []string{prior})
		}); err != nil {
			t.Fatal(err)
		}
		owner := migrationDB(t)
		fixtureExec(t, owner, `UPDATE portal_customer_account_closures c SET closed_at=$2::timestamptz,remove_by=$2::timestamptz+interval '720 hours' FROM portal_membership_transitions h WHERE h.incarnation=c.membership_event AND h.subject=$1`, subject(id), noon.AddDate(0, 0, offset))
		fixtureExec(t, owner, `UPDATE portal_membership_transitions SET recorded_at=$2 WHERE subject=$1`, subject(id), noon.AddDate(0, 0, offset))
		owner.Close()
	}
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
		if got, err := CheckCustomerRetention(ctx, pool, badIssuer, operators, d, "control"); err != ErrDenied || got != (CustomerRetention{}) || d.controls != 0 {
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
	if _, err := CheckCustomerRetention(ctx, pool, retentionIssuer, nil, &retentionDirectory{}, "control"); err != ErrDenied {
		t.Fatal("missing operator configuration accepted")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := CheckCustomerRetention(canceled, pool, retentionIssuer, operators, &retentionDirectory{}, "control"); err != ErrDenied {
		t.Fatal("interruption accepted")
	}
	pool.Close()
	if got, err := read(&retentionDirectory{}); err != ErrDenied || got != (CustomerRetention{}) {
		t.Fatal("database failure appeared to be a complete empty scan")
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

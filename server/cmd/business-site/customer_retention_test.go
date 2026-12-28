package main

import (
	"bytes"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/devantler-tech/business-site/server/internal/identity"
	"github.com/devantler-tech/business-site/server/internal/runtimeapp"
)

func TestRetentionCheckExclusiveAndPrivate(t *testing.T) {
	configuredPublicArtifact(t)
	const flag = "--check-customer-retention-projection=/private-fixture-missing"
	for _, args := range [][]string{{flag, flag}, {flag, "--version"}, {flag, "--retention-purge"}, {flag, "--migrate"}, {flag, "--listen=127.0.0.1:0"}, {flag, "--replay-customer-removals-projection=/private"}, {flag, "--portal-settings-projection=/private"}} {
		var out bytes.Buffer
		err := runWithListen(t.Context(), args, &out, func(string, string) (net.Listener, error) { t.Fatal("check opened listener"); return nil, nil })
		if err != runtimeapp.ErrCustomerRetention || out.Len() != 0 || strings.Contains(err.Error(), "private") {
			t.Fatal("mixed or missing command inputs accepted or disclosed")
		}
	}
}

func TestRetentionCheckFixedTerminationStatus(t *testing.T) {
	for _, tc := range []struct {
		outcome error
		status  string
		want    error // what the command ends with: nil is exit code 0
	}{
		{nil, "customer-retention/v1 clear", nil},
		{errRetentionAction, "customer-retention/v1 action", nil},
		{runtimeapp.ErrCustomerRetention, "customer-retention/v1 incomplete", runtimeapp.ErrCustomerRetention},
	} {
		path := filepath.Join(t.TempDir(), "termination-log")
		if finishRetentionCheck(path, tc.outcome) != tc.want {
			t.Fatal("missing mount changed exit")
		}
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("created output")
		}
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, path+"-link"); err != nil {
			t.Fatal(err)
		}
		if finishRetentionCheck(path+"-link", nil) != runtimeapp.ErrCustomerRetention {
			t.Fatal("followed symlink")
		}
		if got := finishRetentionCheck(path, tc.outcome); got != tc.want {
			t.Fatal("incorrect outcome")
		}
		if finishRetentionCheck(path, nil) != runtimeapp.ErrCustomerRetention {
			t.Fatal("accepted stale status")
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != tc.status {
			t.Fatal("unexpected termination status")
		}
	}
}

func TestRetentionCheckReceipts(t *testing.T) {
	var out bytes.Buffer
	if err := writeRetentionCheck(&out, identity.CustomerRetention{Upcoming: 1}, errors.New("private@example.invalid")); err != runtimeapp.ErrCustomerRetention || out.Len() != 0 {
		t.Fatal("partial receipt escaped")
	}
	if err := writeRetentionCheck(writeFunc(func([]byte) (int, error) { return 0, errors.New("private") }), identity.CustomerRetention{}, nil); err != runtimeapp.ErrCustomerRetention {
		t.Fatal("lost output reported success")
	}
	for _, tc := range []struct {
		report identity.CustomerRetention
		want   error
	}{
		{identity.CustomerRetention{}, nil},
		{identity.CustomerRetention{Upcoming: 1, NextActionOn: "2027-01-03"}, nil},
		{identity.CustomerRetention{DueToday: 1}, errRetentionAction},
		{identity.CustomerRetention{Overdue: 1}, errRetentionAction},
		{identity.CustomerRetention{Pending: 1}, errRetentionAction},
		{identity.CustomerRetention{Undated: 1}, errRetentionAction},
	} {
		out.Reset()
		if got := writeRetentionCheck(&out, tc.report, nil); got != tc.want || strings.Count(out.String(), "\n") != 1 {
			t.Fatal("ambiguous check status")
		}
		if tc.report.Upcoming == 1 && out.String() != `{"inspected":0,"protected":0,"upcoming":1,"dueToday":0,"overdue":0,"undated":0,"pending":0,"nextActionOn":"2027-01-03"}`+"\n" {
			t.Fatal("report schema changed")
		}
	}
}

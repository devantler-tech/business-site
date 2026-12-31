package identity

// cspell:words hostedzone

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const (
	trialZoneARN     = "arn:aws:route53:::hostedzone/Z000000000000000000000"
	trialRecordNames = "route53:ChangeResourceRecordSetsNormalizedRecordNames"
	trialRecordTypes = "route53:ChangeResourceRecordSetsRecordTypes"
	trialActions     = "route53:ChangeResourceRecordSetsActions"
)

type managedDNSTrialPolicy struct {
	Version   string
	Statement []managedDNSTrialGrant
}

type managedDNSTrialGrant struct {
	Effect, Action, Resource string
	Condition                struct {
		All  map[string][]string `json:"ForAllValues:StringEquals"`
		Null map[string]string
	}
}

type managedDNSTrialTarget struct {
	workspace, project, domain string
	revision                   int
}

type managedDNSTrialRecord struct{ name, kind string }

type managedDNSTrialChange struct {
	record        managedDNSTrialRecord
	action, value string
}

type managedDNSTrialApproval struct {
	target managedDNSTrialTarget
	zone   string
	before map[managedDNSTrialRecord]string // what the customer saw would be replaced
	values map[managedDNSTrialRecord]string
}

type managedDNSTrialResult int

const (
	trialRefused managedDNSTrialResult = iota
	trialUseManualSetup
	trialApplied
)

// managedDNSTrial models the proposed checks in memory. It does not exercise IAM,
// Route 53, or the portal's real authorization and DNS paths.
type managedDNSTrial struct {
	target   managedDNSTrialTarget
	approval *managedDNSTrialApproval
	grant    *managedDNSTrialGrant
	records  map[managedDNSTrialRecord]string
}

func (trial managedDNSTrial) apply(target managedDNSTrialTarget, zone string, changes ...managedDNSTrialChange) managedDNSTrialResult {
	if target != trial.target || trial.approval == nil || trial.approval.target != target ||
		trial.approval.zone != zone || len(changes) == 0 {
		return trialRefused
	}
	if trial.grant == nil {
		return trialUseManualSetup
	}
	if zone != trial.grant.Resource {
		return trialRefused
	}
	// The fixture requires all three batch attributes to be present. Each change
	// must match all three allowlists before any record can be updated.
	all := trial.grant.Condition.All
	for _, change := range changes {
		record := change.record
		record.name = trialNormalizedName(record.name)
		approvedValue, approved := trial.approval.values[record]
		if !approved || approvedValue != change.value ||
			!slices.Contains(all[trialRecordNames], record.name) ||
			!slices.Contains(all[trialRecordTypes], change.record.kind) ||
			!slices.Contains(all[trialActions], change.action) {
			return trialRefused
		}
	}
	// Compare the whole batch with the zone first. A plan that is already in place needs no
	// update, and somebody else's change since the approval is never overwritten.
	inPlace, asApproved := true, true
	for _, change := range changes {
		record := change.record
		record.name = trialNormalizedName(record.name)
		inPlace = inPlace && trial.records[record] == change.value
		asApproved = asApproved && trial.records[record] == trial.approval.before[record]
	}
	if inPlace {
		return trialApplied
	}
	if !asApproved {
		return trialUseManualSetup
	}
	for _, change := range changes {
		record := change.record
		record.name = trialNormalizedName(record.name)
		trial.records[record] = change.value
	}
	return trialApplied
}

func trialNormalizedName(name string) string {
	return strings.ToLower(strings.TrimSuffix(name, "."))
}

func loadManagedDNSTrialGrant(t *testing.T) *managedDNSTrialGrant {
	t.Helper()
	file, err := os.ReadFile("testdata/managed-dns-route53-policy.json")
	if err != nil {
		t.Fatal(err)
	}
	if !json.Valid(file) {
		t.Fatal("expected a single JSON policy document")
	}
	var policy managedDNSTrialPolicy
	decoder := json.NewDecoder(bytes.NewReader(file))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&policy); err != nil {
		t.Fatal(err)
	}
	if policy.Version != "2012-10-17" || len(policy.Statement) != 1 {
		t.Fatalf("expected one IAM statement with the 2012-10-17 policy format, got %+v", policy)
	}
	grant := &policy.Statement[0]
	if grant.Effect != "Allow" || grant.Action != "route53:ChangeResourceRecordSets" || grant.Resource != trialZoneARN {
		t.Fatalf("expected only record changes in the fictional hosted zone, got %+v", grant)
	}
	if !reflect.DeepEqual(grant.Condition.All, map[string][]string{
		trialRecordNames: {"example.com", "www.example.com"},
		trialRecordTypes: {"A", "AAAA"},
		trialActions:     {"UPSERT"},
	}) || !maps.Equal(grant.Condition.Null, map[string]string{
		trialRecordNames: "false", trialRecordTypes: "false", trialActions: "false",
	}) {
		t.Fatalf("expected only present apex and www A/AAAA UPSERT attributes, got %+v", grant.Condition)
	}
	return grant
}

func TestTheManagedDNSTrialRequiresAnExactApprovalAndGrant(t *testing.T) {
	target := managedDNSTrialTarget{"fictional-workspace", "fictional-project", "example.com", 7}
	apex := managedDNSTrialRecord{"example.com", "A"}
	www := managedDNSTrialRecord{"www.example.com", "AAAA"}
	mail := managedDNSTrialRecord{"example.com", "MX"}
	other := managedDNSTrialRecord{"other.example.com", "A"}
	trial := managedDNSTrial{
		target: target,
		grant:  loadManagedDNSTrialGrant(t),
		records: map[managedDNSTrialRecord]string{
			apex:  "192.0.2.1",
			www:   "2001:db8::1",
			mail:  "10 mail.example.com.",
			other: "192.0.2.2",
		},
	}
	updateApex := managedDNSTrialChange{managedDNSTrialRecord{"EXAMPLE.COM.", "A"}, "UPSERT", "192.0.2.10"}
	updateWWW := managedDNSTrialChange{www, "UPSERT", "2001:db8::10"}
	assertRefused := func(t *testing.T, attempt managedDNSTrial, request managedDNSTrialTarget, zone string, changes ...managedDNSTrialChange) {
		t.Helper()
		before := maps.Clone(attempt.records)
		if attempt.apply(request, zone, changes...) == trialApplied {
			t.Fatal("operation unexpectedly allowed")
		}
		if !maps.Equal(attempt.records, before) {
			t.Fatalf("refused operation must preserve all records, got %v, want %v", attempt.records, before)
		}
	}
	assertRefused(t, trial, target, trialZoneARN, updateApex)
	trial.approval = &managedDNSTrialApproval{
		target: target,
		zone:   trialZoneARN,
		before: map[managedDNSTrialRecord]string{apex: trial.records[apex], www: trial.records[www]},
		values: map[managedDNSTrialRecord]string{apex: updateApex.value, www: updateWWW.value},
	}

	for label, changeTarget := range map[string]func(*managedDNSTrialTarget){
		"workspace": func(other *managedDNSTrialTarget) { other.workspace = "other-workspace" },
		"project":   func(other *managedDNSTrialTarget) { other.project = "other-project" },
		"domain":    func(other *managedDNSTrialTarget) { other.domain = "example.net" },
		"revision":  func(other *managedDNSTrialTarget) { other.revision++ },
	} {
		t.Run("wrong "+label, func(t *testing.T) {
			other := target
			changeTarget(&other)
			assertRefused(t, trial, other, trialZoneARN, updateApex)
			wrongApproval := trial
			wrongApproval.approval = &managedDNSTrialApproval{other, trialZoneARN, trial.approval.before, trial.approval.values}
			assertRefused(t, wrongApproval, target, trialZoneARN, updateApex)
			assertRefused(t, wrongApproval, other, trialZoneARN, updateApex)
		})
	}
	otherZone := trial
	otherZone.approval = &managedDNSTrialApproval{target, trialZoneARN + "OTHER", trial.approval.before, trial.approval.values}
	assertRefused(t, otherZone, target, trialZoneARN+"OTHER", updateApex)
	assertRefused(t, trial, target, trialZoneARN)
	changedValue := updateApex
	changedValue.value = "192.0.2.20"
	assertRefused(t, trial, target, trialZoneARN, changedValue, updateWWW)
	for label, change := range map[string]managedDNSTrialChange{
		"other name":   {other, "UPSERT", "192.0.2.99"},
		"email record": {mail, "UPSERT", "10 other.example.com."},
		"delete":       {www, "DELETE", trial.records[www]},
		"create":       {www, "CREATE", updateWWW.value},
	} {
		t.Run("batch contains "+label, func(t *testing.T) {
			// A malformed approval still cannot expand the provider grant.
			approvedValues := maps.Clone(trial.approval.values)
			approvedValues[change.record] = change.value
			malformedApproval := trial
			malformedApproval.approval = &managedDNSTrialApproval{target, trialZoneARN, trial.records, approvedValues}
			assertRefused(t, malformedApproval, target, trialZoneARN, updateApex, change)
		})
	}

	assertEditKept := func(t *testing.T, label string, record managedDNSTrialRecord) {
		t.Helper()
		edited := trial
		edited.records = maps.Clone(trial.records)
		edited.records[record] = "192.0.2.77"
		kept := maps.Clone(edited.records)
		if edited.apply(target, trialZoneARN, updateApex, updateWWW) != trialUseManualSetup || !maps.Equal(edited.records, kept) {
			t.Errorf("%s: the customer's own change must stay and lead to manual setup, got %v", label, edited.records)
		}
	}
	assertEditKept(t, "changed after approval", apex)
	assertEditKept(t, "second record changed after approval", www)

	want := maps.Clone(trial.records)
	want[apex], want[www] = updateApex.value, updateWWW.value
	for range 2 {
		if trial.apply(target, trialZoneARN, updateApex, updateWWW) != trialApplied || !maps.Equal(trial.records, want) {
			t.Fatalf("approved UPSERT and its replay must produce %v, got %v", want, trial.records)
		}
	}
	assertEditKept(t, "changed before a retry", apex)
	trial.grant = nil
	if trial.apply(target, trialZoneARN, updateApex, updateWWW) != trialUseManualSetup {
		t.Fatal("withdrawing the grant must return the customer to manual setup")
	}
	if !maps.Equal(trial.records, want) {
		t.Fatalf("withdrawing the grant must preserve the website and email records, got %v, want %v", trial.records, want)
	}
}

package delivery

import "testing"

func TestApprovedDeliveryRecordUsesTheSignersExistingInput(t *testing.T) {
	configured := fictionalRecord()
	policy := ProjectPolicy{
		Repository: configured.Lease.Repository, Origin: "https://bakery.example.com",
		WorkerLogin: configured.WorkerLogin, Reviewers: configured.Reviewers, Checks: configured.Checks,
		Rollout: configured.Rollout, Deployer: configured.Deployer,
	}
	acceptance := Approval{
		URL: configured.URL, Shows: configured.Shows, Gone: configured.Gone,
		SummaryEN: configured.SummaryEN, SummaryDA: configured.SummaryDA,
	}
	approved, err := policy.Approve(acceptance)
	if err != nil {
		t.Fatal(err)
	}
	record, err := approved.ForLease(configured.Lease, configured.Worker, configured.Pull)
	if err != nil {
		t.Fatal(err)
	}
	if receipt, err := sign(t, newFakeGitHub(), record, livePage); err != nil || receipt == "" {
		t.Fatalf("the signer rejected the approved evidence: %v", err)
	}
	lease := configured.Lease
	lease.Repository = "example/another-project"
	if _, err := approved.ForLease(lease, configured.Worker, configured.Pull); err == nil {
		t.Fatal("approval for one repository was attached to another repository's lease")
	}
	acceptance.URL = "https://another.example.com/hours"
	if _, err := policy.Approve(acceptance); err == nil {
		t.Fatal("approved page escaped the configured project origin")
	}
	acceptance.URL, acceptance.Shows = configured.URL, nil
	if _, err := policy.Approve(acceptance); err == nil {
		t.Fatal("a reachable page without acceptance text was approved")
	}
}

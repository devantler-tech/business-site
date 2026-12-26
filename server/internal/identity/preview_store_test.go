package identity

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestOrdinaryRuntimeRefusesPracticeReceiptPrivileges(t *testing.T) {
	b := newBrowserFixture(t)
	ctx := t.Context()
	if err := CheckPreviewReceiptRole(ctx, b.pool, false); err != nil {
		t.Fatal("ordinary runtime was refused with its restricted grants", err)
	}
	migrator := migrationDB(t)
	if _, err := migrator.Exec(ctx, "GRANT SELECT,INSERT ON portal_preview_receipts TO portal_runtime"); err != nil {
		t.Fatal("could not grant practice receipt privileges in the disposable fixture", err)
	}
	t.Cleanup(func() {
		if _, err := migrator.Exec(context.Background(), "REVOKE SELECT,INSERT ON portal_preview_receipts FROM portal_runtime"); err != nil {
			t.Error("could not restore the disposable fixture's runtime grants", err)
		}
	})
	if err := CheckPreviewReceiptRole(ctx, b.pool, false); !errors.Is(err, ErrDenied) {
		t.Fatal("ordinary runtime with practice receipt privileges was accepted", err)
	}
}

func TestServiceContractUpgradePreservesHistoricalPracticeReceipt(t *testing.T) {
	b := newOperatorBrowserFixture(t)
	confirmationFixture(t, b)
	setFixturePortalFlags(t, b, append(acceptanceFlagNames(), "portal-invoice-billing"), []any{true, true, true, true, true, true, true})
	operator := authenticateExistingMember(t, b, operatorSubject)
	ctx := t.Context()
	migrator := migrationDB(t)
	// Model the durable rows a former standalone deployment left behind. The
	// current portal never enters practice or creates its receipts in this store.
	if _, err := migrator.Exec(ctx, `INSERT INTO portal_requests(id,client_id,submission_key,product,title,brief)
 VALUES($1,$2,$3,'website','Sample website','A historical practice example')`, proposalRequestID, previewWorkspace, secret()); err != nil {
		t.Fatal(err)
	}
	proposal := projectProposal{Key: secret(), Scope: "Sample site", Deliverables: "Prototype",
		Currency: "DKK", OneTimeMinor: 299500, MonthlyMinor: 9900,
		OneTimeTerms: "One agreed iteration", MonthlyTerms: "Hosting", Processing: fixtureProcessingSchedule}
	if err := b.svc.persistProposal(ctx, operator, proposalRequestID, proposal); err != nil {
		t.Fatal(err)
	}
	share := visibilityDecision{Proposal: 1, ExpectedProposal: 1, Action: "share", Key: secret()}
	if err := b.svc.persistVisibilityChecked(ctx, operator, proposalRequestID, share, nil); err != nil {
		t.Fatal(err)
	}
	acceptance := secret()
	if _, err := migrator.Exec(ctx, `INSERT INTO portal_proposal_acceptances
 (id,request_id,client_id,client_issuer,client_subject,context_key,proposal_version,visibility_event,content_hash)
 VALUES($1,$2,$3,$4,$5,$6,1,1,$7)`, acceptance, proposalRequestID, previewWorkspace,
		b.f.issuer, previewSubject, secret(), strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	if _, err := migrator.Exec(ctx, `INSERT INTO portal_preview_receipts(acceptance_id,request_id,client_id,one_time_minor,monthly_minor)
 VALUES($1,$2,$3,299500,9900)`, acceptance, proposalRequestID, previewWorkspace); err != nil {
		t.Fatal(err)
	}

	rewindServiceContractsFixture(t, migrator)
	const publishedPreviewChecksum = "eaa884a519b7c1ba69223b49d1b186b41c6dc7324138d833a8a8ded252a1d2b0"
	var checksum string
	if err := migrator.QueryRow(ctx, `SELECT checksum FROM portal_schema_version WHERE version=31`).Scan(&checksum); err != nil {
		t.Fatal("read the published preview migration ledger", err)
	}
	if checksum != publishedPreviewChecksum {
		t.Fatal("migration 31 no longer matches the published preview receipts migration")
	}
	for _, name := range []string{"portal_mail_outbox_producer_format_check", "portal_mail_complete_producer"} {
		var definition string
		if err := migrator.QueryRow(ctx, `SELECT c.check_clause
 FROM information_schema.check_constraints c
 JOIN information_schema.table_constraints t USING (constraint_catalog,constraint_schema,constraint_name)
 WHERE t.table_schema='public' AND t.table_name='portal_mail_outbox' AND t.constraint_name=$1`, name).Scan(&definition); err != nil {
			t.Fatal("read the published producer constraint", err)
		}
		if !strings.Contains(definition, "producer_format = 1") {
			t.Errorf("published preview schema permits a later producer format in %s: %s", name, definition)
		}
	}
	if err := Migrate(ctx, migrator); err != nil {
		t.Fatal("upgrade the published preview schema", err)
	}
	var upgraded, retained bool
	if err := migrator.QueryRow(ctx, `SELECT
 EXISTS (SELECT 1 FROM portal_schema_version WHERE version=33),
 EXISTS (SELECT 1 FROM portal_preview_receipts WHERE acceptance_id=$1 AND request_id=$2
  AND client_id='preview-demo' AND one_time_minor=299500 AND monthly_minor=9900)`,
		acceptance, proposalRequestID).Scan(&upgraded, &retained); err != nil || !upgraded || !retained {
		t.Fatalf("service contract migration applied=%t, preview receipt retained=%t: %v", upgraded, retained, err)
	}
}

package identity

import (
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestSuggestionLeaseClaimPreviewKeepsItsAuthority(t *testing.T) {
	r, p := newSuggestion(t)
	suggestionChoice(t, r, p, 0, "enable", "")
	held := buildSuggestion(t, r)
	ctx := t.Context()
	trial(t, r.pool, func(tx pgx.Tx) {
		var result string
		err := tx.QueryRow(ctx, `SELECT public.portal_release_work_checked($1,$2,$3,$4,'paused','Preview',NULL,revision-1)
 FROM portal_work_queue_revision WHERE singleton`, r.actor(t), held.Fence, secret(), held.Event).Scan(&result)
		if err != nil || result != "stale" {
			t.Errorf("preview used an outdated queue revision: %s %v", result, err)
		}
	})
	input := offerSuggestion(t, r, held, "menu")
	// A new repository is eligible for its own turn. An old build stays
	// bound to the repository of the lease that produced it.
	const replacement = "devantler-tech/fictional-second-site"
	r.target(t, proposalRequestID, replacement)
	if err := r.svc.releaseWork(ctx, r.worker, input, admitted); !errors.Is(err, workStopped) {
		t.Fatal("preview followed a different repository", err)
	}
	if panel := suggestionState(t, r, p); len(panel.Items) != 1 || panel.Items[0].State != "build" {
		t.Fatal("the customer received a stale preview")
	}
	r.release(t, held, "paused")
	fresh := claimSuggestion(t, r, "build")
	if fresh.Repository != replacement || fresh.Fence == held.Fence {
		t.Fatal("missing fresh turn for the replacement")
	}
	if err := r.svc.releaseWork(ctx, r.worker, offerSuggestion(t, r, fresh, "menu"), admitted); err != nil {
		t.Fatal("new preview", err)
	}
}

func TestSuggestionLeaseClaimPreviewKeepsItsSponsor(t *testing.T) {
	r, p := newSuggestion(t)
	suggestionChoice(t, r, p, 0, "enable", "")
	held := buildSuggestion(t, r)
	input := offerSuggestion(t, r, held, "menu")
	project := secret()
	sponsor := seedPaceSponsor(t, r.queueFixture, project, held.Client, time.Now())
	fixtureExec(t, r.owner, `INSERT INTO portal_request_closures(request_id,client_id,operator_issuer,operator_subject)
 VALUES($1,$2,$3,$4)`, project, held.Client, r.operator.issuer, r.operator.subject)
	fixtureExec(t, r.owner, `INSERT INTO portal_charge_reversals(order_id,period,reason,reference)
 SELECT order_id,period,'disputed','du_fixture_suggestion' FROM portal_order_charges WHERE order_id=$1 AND period<>'acceptance'`, r.order)
	ctx := t.Context()
	var payer string
	if err := r.pool.QueryRow(ctx, `SELECT payment_order FROM public.portal_pace_funding($1,$2,clock_timestamp())`,
		held.Request, held.Client).Scan(&payer); err != nil || payer != sponsor || !suggestionState(t, r, p).Paid {
		t.Fatal("replacement funding unavailable", err)
	}
	if err := r.svc.releaseWork(ctx, r.worker, input, admitted); !errors.Is(err, workStopped) {
		t.Fatal("a replacement sponsor authorized the old preview", err)
	}
	r.release(t, held, "paused")
	fresh := claimSuggestion(t, r, "build")
	if err := r.svc.releaseWork(ctx, r.worker, offerSuggestion(t, r, fresh, "menu"), admitted); err != nil {
		t.Fatal("freshly funded preview", err)
	}
}

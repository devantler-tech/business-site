package identity

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/websitecheck"
	"github.com/jackc/pgx/v5"
	"github.com/open-feature/go-sdk/openfeature"
)

func (s *Foundation) websiteReady(ctx context.Context) bool {
	if s.flags == nil {
		return false
	}
	on, err := s.flags.BooleanValue(ctx, "portal-hosted-website-check", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && on && s.operatorProjectProgressReady(ctx) && ctx.Err() == nil
}

func (s *Foundation) applicationReachabilityEnabled(ctx context.Context, product string) bool {
	if s.flags == nil || (product != "website" && product != "app" && product != "service") {
		return false
	}
	on, err := s.flags.BooleanValue(ctx, "portal-hosted-application-reachability", false, openfeature.NewEvaluationContext("", nil))
	return err == nil && on && ctx.Err() == nil
}

// Use the same last billed month as the project's Pace queue. An operator
// finishing a request is separate from the end of monthly hosting.
const liveHostedProject = currentlyBilling + `
 AND NOT EXISTS (SELECT 1 FROM portal_workspace_settings s WHERE s.workspace_id=o.client_id AND s.closed_at IS NOT NULL)`

func (b *browser) submitHostedWebsite(w http.ResponseWriter, r *http.Request) {
	if !b.foundation.websiteReady(r.Context()) {
		http.NotFound(w, r)
		return
	}
	runProjectProgressAction(b, w, r, parseWebsite, b.foundation.recordHostedWebsite)
}

func parseWebsite(r *http.Request) (string, bool) {
	if !singleFormFields(r, "csrf_token", "lang", "address") {
		return "", false
	}
	address := strings.TrimSpace(r.PostForm.Get("address"))
	return address, websitecheck.ValidAddress(address)
}

func (s *Foundation) recordHostedWebsite(ctx context.Context, p Principal, id, address string, check workResponseCheck) error {
	if !s.websiteReady(ctx) || !websitecheck.ValidAddress(address) {
		return ErrDenied
	}
	review, err := s.beginProjectProgress(ctx, p, id)
	if err != nil {
		return err
	}
	defer review.close()
	// A repeated submission preserves the current check. A correction starts
	// unchecked, without reusing any earlier incident's mail identifiers.
	tag, err := review.tx.Exec(review.ctx, `INSERT INTO portal_hosted_websites AS w(request_id,client_id,address)
 SELECT o.request_id,o.client_id,$3 FROM portal_orders o
 WHERE (o.request_id,o.client_id)=($1,$2) AND `+liveHostedProject+`
 ON CONFLICT (request_id) DO UPDATE SET address=excluded.address,revision=gen_random_uuid(),
 checked_at=NULL,result='unchecked',failed_since=NULL,down=false
 WHERE w.address<>excluded.address`, id, review.client, address)
	if err != nil {
		return errTriageStorage
	}
	if tag.RowsAffected() == 0 {
		var same bool
		if err := review.tx.QueryRow(review.ctx, `SELECT EXISTS(SELECT 1 FROM portal_hosted_websites w JOIN portal_orders o USING(request_id,client_id)
 WHERE (w.request_id,w.client_id,w.address)=($1,$2,$3) AND `+liveHostedProject+`)`, id, review.client, address).Scan(&same); err != nil {
			return errTriageStorage
		}
		if !same {
			return errProposalConflict
		}
	}
	return s.finishWorkResponse(review.ctx, p, review.tx, s.websiteReady, time.Time{}, review.viewer.Client, check)
}

// hostedWebsite is shared by the private project pages and the operator inbox.
// Only the operator's explicit setup form can have an empty Address.
type hostedWebsite struct {
	Request, Address, Result string
	CheckedAt, FailedSince   *time.Time
	Down                     bool
}

// Two missed intervals must not leave the page claiming an old success.
const websiteFields = `o.request_id,coalesce(w.address,''),
 CASE WHEN w.checked_at>statement_timestamp()-interval '10 minutes' THEN w.result ELSE 'unchecked' END,
 w.checked_at,w.failed_since,coalesce(w.down,false)`

// The project has already been authorized by its request handler. The customer
// must still be a member of this same workspace at the time of the read.
func readHostedWebsite(ctx context.Context, db queryRower, id, client string, p Principal, operator bool) (*hostedWebsite, error) {
	var site hostedWebsite
	err := db.QueryRow(ctx, `SELECT `+websiteFields+` FROM portal_orders o LEFT JOIN portal_hosted_websites w USING(request_id,client_id)
 WHERE (o.request_id,o.client_id)=($1,$2) AND `+liveHostedProject+`
 AND EXISTS (SELECT 1 FROM portal_memberships m WHERE (m.issuer,m.subject,m.incarnation)=($3,$4,$5::uuid) AND NOT m.revoked
 AND (m.role='operator' AND $6 OR m.role='client' AND NOT $6 AND m.client_id=o.client_id))`,
		id, client, p.issuer, p.subject, p.membershipIncarnation, operator).Scan(&site.Request, &site.Address, &site.Result, &site.CheckedAt, &site.FailedSince, &site.Down)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !operator && site.Address == "" {
		return nil, nil
	}
	if err != nil {
		return nil, errTriageStorage
	}
	return &site, nil
}

func (s *Foundation) websiteAlerts(ctx context.Context, p Principal) ([]hostedWebsite, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+websiteFields+` FROM portal_hosted_websites w JOIN portal_orders o USING(request_id,client_id)
 WHERE w.down AND `+liveHostedProject+`
 AND EXISTS(SELECT 1 FROM portal_memberships m WHERE (m.issuer,m.subject,m.incarnation)=($1,$2,$3::uuid)
 AND m.role='operator' AND NOT m.revoked)
 ORDER BY w.failed_since,w.request_id`, p.issuer, p.subject, p.membershipIncarnation)
	if err != nil {
		return nil, errTriageStorage
	}
	sites, err := pgx.CollectRows(rows, pgx.RowToStructByPos[hostedWebsite])
	if err != nil {
		return nil, errTriageStorage
	}
	return sites, nil
}

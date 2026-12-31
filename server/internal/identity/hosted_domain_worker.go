package identity

import (
	"context"
	"errors"
	"net/netip"

	"github.com/devantler-tech/business-site/server/internal/websitecheck"
	"github.com/jackc/pgx/v5"
)

const domainRunLock = 1869820541

// RunHostedDomainChecks keeps the state of each saved domain up to date. Like the
// website checks, it never runs on a customer's page load.
func (s *Foundation) RunHostedDomainChecks(ctx context.Context) {
	runEveryFiveMinutes(ctx, "portal: domain checks did not finish", func(run context.Context) error {
		return s.checkHostedDomains(run, websitecheck.Domain)
	})
}

// The domains that were checked longest ago come first, so a run that ends early
// never leaves the same ones out.
const dueDomains = `SELECT d.request_id,d.domain FROM portal_hosted_domains d JOIN portal_orders o USING(request_id,client_id)
 WHERE (d.checked_at IS NULL OR d.checked_at<` + websiteIntervalStart + `) AND ` + liveHostedProject + `
 ORDER BY d.checked_at NULLS FIRST,d.request_id`

type domainTarget struct {
	Request, Domain string
}

func (s *Foundation) checkHostedDomains(ctx context.Context, check func(context.Context, string, []netip.Addr) websitecheck.DomainState) error {
	addresses := s.hostedAddresses.Load()
	if addresses == nil || len(*addresses) == 0 || !s.hostedDomainReady(ctx) {
		return nil
	}
	return s.withRunLock(ctx, domainRunLock, func(conn *pgx.Conn) error {
		rows, err := conn.Query(ctx, dueDomains)
		if err != nil {
			return errTriageStorage
		}
		targets, err := pgx.CollectRows(rows, pgx.RowToStructByPos[domainTarget])
		if err != nil {
			return errTriageStorage
		}
		for _, target := range targets {
			// The operator may have saved another domain, or the hosting ended, since the list was read.
			var current bool
			err := conn.QueryRow(ctx, `SELECT true FROM portal_hosted_domains d JOIN portal_orders o USING(request_id,client_id)
 WHERE (d.request_id,d.domain)=($1,$2) AND `+liveHostedProject, target.Request, target.Domain).Scan(&current)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return errTriageStorage
			}
			state, www := check(ctx, target.Domain, *addresses), check(ctx, "www."+target.Domain, *addresses)
			if !s.hostedDomainReady(ctx) {
				return ctx.Err()
			}
			// The email and the state commit together, and one saved domain gives one email.
			if _, err := conn.Exec(ctx, `WITH saved AS (
 UPDATE portal_hosted_domains d SET checked_at=statement_timestamp(),state=$3,www_state=$4
 FROM portal_orders o WHERE (d.request_id,d.client_id)=(o.request_id,o.client_id)
 AND (d.request_id,d.domain)=($1,$2) AND `+liveHostedProject+`
 RETURNING d.request_id,d.revision,d.state,d.www_state)
 INSERT INTO portal_progress_mails(request_id,event,kind)
 SELECT request_id,-revision,'`+domainMailKind+`' FROM saved WHERE (state,www_state)=('works','works') AND $5
 ON CONFLICT DO NOTHING`, target.Request, target.Domain, state, www, s.sender() != nil); err != nil {
				return errTriageStorage
			}
		}
		return nil
	})
}

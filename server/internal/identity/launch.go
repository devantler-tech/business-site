package identity

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// launchLock serializes taking launch places: each order reads the count and
// writes its place under it, so two orders never take the same place and no
// more than the published limit are taken.
const launchLock = 1869820522

// errLaunchChanged refuses an order whose launch discount changed after the
// client saw the price: the last place went, or the offer ended, in between.
var errLaunchChanged = errors.New("launch discount changed")

// launchPlace is a launch place: taken by an order, or the one an order
// would take now.
type launchPlace struct {
	Place                    int
	Percent                  int64
	ListMinor, DiscountMinor int64
}

func (l launchPlace) ListDKK() int64     { return l.ListMinor / 100 }
func (l launchPlace) DiscountDKK() int64 { return l.DiscountMinor / 100 }
func (l launchPlace) PriceDKK() int64    { return (l.ListMinor - l.DiscountMinor) / 100 }

// LaunchText is the published sentence that explains the offer.
func (l launchPlace) LaunchText(lang string) string {
	if d := offerings.LaunchDiscount; d != nil {
		if lang == "da" {
			return d.Text["da"]
		}
		return d.Text["en"]
	}
	return ""
}

// launchDiscount is what the launch offer takes off a one-time price, in whole
// kroner, or 0 when the price does not qualify: no offer, no one-time price or
// no hosting.
func launchDiscount(oneTimeMinor, monthlyMinor int64) int64 {
	d := offerings.LaunchDiscount
	if d == nil || oneTimeMinor <= 0 || monthlyMinor <= 0 {
		return 0
	}
	discount := (oneTimeMinor*d.Percent + 5000) / 10000 * 100
	if discount <= 0 || discount >= oneTimeMinor {
		return 0
	}
	return discount
}

// ended reports whether the offer no longer counts at the given moment.
func (o launchOffer) ended(at time.Time) bool { return !at.Before(o.Until) }

// openLaunchPlace returns the place an order of the client at these prices
// would take now, or nil: the prices do not qualify, the client already has
// a place, every place is taken, or the offer has ended. The time is the database's
// at the read, not at the start of tx: an order that waited for launchLock past the
// end gets the normal price. Only an order holding launchLock may act on the answer.
func openLaunchPlace(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, client string, oneTimeMinor, monthlyMinor int64) (*launchPlace, error) {
	discount := launchDiscount(oneTimeMinor, monthlyMinor)
	if discount == 0 {
		return nil, nil
	}
	var taken int
	var held bool
	var now time.Time
	if err := q.QueryRow(ctx, `SELECT count(*),coalesce(bool_or(client_id=$1),false),clock_timestamp() FROM portal_launch_places`, client).Scan(&taken, &held, &now); err != nil {
		return nil, errTriageStorage
	}
	// The places are the portal's. The operator's customer view shows what is left of
	// them, but takes one in its own store only.
	if grant, _ := ctx.Value(previewAuthorityKey{}).(*previewAuthority); grant != nil {
		if err := grant.tx.QueryRow(ctx, `SELECT count(*) FROM portal_launch_places`).Scan(&taken); err != nil {
			return nil, errTriageStorage
		}
	}
	if held || offerings.LaunchDiscount.ended(now) || int64(taken) >= offerings.LaunchDiscount.Limit {
		return nil, nil
	}
	return &launchPlace{Place: taken + 1, Percent: offerings.LaunchDiscount.Percent, ListMinor: oneTimeMinor, DiscountMinor: discount}, nil
}

// lockLaunchPlace takes launchLock for tx and returns the client's open place.
func lockLaunchPlace(ctx context.Context, tx pgx.Tx, client string, oneTimeMinor, monthlyMinor int64) (*launchPlace, error) {
	if launchDiscount(oneTimeMinor, monthlyMinor) == 0 {
		return nil, nil
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, int64(launchLock)); err != nil {
		return nil, errTriageStorage
	}
	return openLaunchPlace(ctx, tx, client, oneTimeMinor, monthlyMinor)
}

// readLaunchOffer returns the launch discount the client's order would get
// now, for the proposal the client can order, or before acceptance the
// shared one. A request with an order has none to offer. The caller evaluates
// the order gate before its private reads; this evaluates no flag.
func (s *Foundation) readLaunchOffer(ctx context.Context, p Principal, order *projectOrder, proposals ...*projectProposal) (*launchPlace, error) {
	if order != nil {
		return nil, nil
	}
	for _, proposal := range proposals {
		if proposal == nil {
			continue
		}
		client, role, err := s.membership(ctx, p)
		if err != nil || role != "client" {
			return nil, ErrDenied
		}
		return openLaunchPlace(ctx, s.pool, client, proposal.OneTimeMinor, proposal.MonthlyMinor)
	}
	return nil, nil
}

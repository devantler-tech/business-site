package booking

import (
	"context"
	"slices"
	"time"

	"golang.org/x/sync/errgroup"
)

// CombineBusy checks every selected source concurrently. If any source cannot
// attest the entire interval, there is no calendar result to use for booking.
func CombineBusy(sources ...BusyProvider) BusyProvider {
	return combinedBusy(slices.Clone(sources))
}

type combinedBusy []BusyProvider

func (sources combinedBusy) Busy(ctx context.Context, coverage Interval) (BusySnapshot, error) {
	if len(sources) == 0 || !validSearch(coverage) {
		return BusySnapshot{}, ErrUnavailable
	}
	for _, source := range sources {
		if source == nil {
			return BusySnapshot{}, ErrUnavailable
		}
	}
	snapshots := make([]BusySnapshot, len(sources))
	group, check := errgroup.WithContext(ctx)
	for i, source := range sources {
		group.Go(func() error {
			result, err := source.Busy(check, coverage)
			if err != nil {
				return ErrUnavailable
			}
			snapshots[i] = result
			return nil
		})
	}
	if group.Wait() != nil || ctx.Err() != nil {
		return BusySnapshot{}, ErrUnavailable
	}

	now := time.Now().UTC()
	result := BusySnapshot{Coverage: coverage, ObservedAt: now, Complete: true}
	for _, snapshot := range snapshots {
		if !snapshot.Complete || !validInterval(snapshot.Coverage) || snapshot.Coverage.Start.After(coverage.Start) || snapshot.Coverage.End.Before(coverage.End) ||
			snapshot.ObservedAt.IsZero() || snapshot.ObservedAt.After(now) || now.Sub(snapshot.ObservedAt) > MaxSnapshotAge || len(snapshot.Busy) > MaxIntervals-len(result.Busy) {
			return BusySnapshot{}, ErrUnavailable
		}
		for _, period := range snapshot.Busy {
			if !validInterval(period) {
				return BusySnapshot{}, ErrUnavailable
			}
		}
		if snapshot.ObservedAt.Before(result.ObservedAt) {
			result.ObservedAt = snapshot.ObservedAt
		}
		result.Busy = append(result.Busy, snapshot.Busy...)
	}
	result.Busy = mergeIntervals(result.Busy)
	return result, nil
}

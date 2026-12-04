package booking

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

type testBusyProvider func(context.Context, Interval) (BusySnapshot, error)

func (f testBusyProvider) Busy(ctx context.Context, coverage Interval) (BusySnapshot, error) {
	return f(ctx, coverage)
}

func TestCombinedBusyRequiresEveryCalendar(t *testing.T) {
	now := time.Now().UTC()
	start := now.Add(time.Hour)
	coverage := Interval{start, start.Add(3 * time.Hour)}
	operators := Interval{start, start.Add(40 * time.Minute)}
	personal := Interval{start.Add(30 * time.Minute), start.Add(time.Hour)}
	shared := Interval{start.Add(2 * time.Hour), start.Add(3 * time.Hour)}
	snapshot := func(at time.Time, periods ...Interval) BusySnapshot {
		return BusySnapshot{ObservedAt: at, Coverage: coverage, Complete: true, Busy: periods}
	}
	stalwart := testBusyProvider(func(_ context.Context, got Interval) (BusySnapshot, error) {
		if got != coverage {
			t.Error("Stalwart queried for a different interval")
		}
		return snapshot(now, operators), nil
	})
	firstPersonal := testBusyProvider(func(_ context.Context, got Interval) (BusySnapshot, error) {
		if got != coverage {
			t.Error("first personal calendar queried for a different interval")
		}
		return snapshot(now.Add(-time.Second), personal), nil
	})

	for _, test := range []struct {
		name      string
		other     BusySnapshot
		sourceErr error
		wantError bool
	}{
		{name: "both personal calendars constrain availability", other: snapshot(now.Add(-2*time.Second), shared)},
		{name: "calendar disconnected", sourceErr: errors.New("private provider failure"), wantError: true},
		{name: "partial coverage", other: BusySnapshot{ObservedAt: now, Coverage: personal, Complete: true}, wantError: true},
		{name: "incomplete", other: BusySnapshot{ObservedAt: now, Coverage: coverage}, wantError: true},
		{name: "stale", other: snapshot(now.Add(-MaxSnapshotAge - time.Second)), wantError: true},
		{name: "future", other: snapshot(now.Add(time.Hour)), wantError: true},
		{name: "malformed interval", other: snapshot(now, Interval{shared.End, shared.Start}), wantError: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			secondPersonal := testBusyProvider(func(_ context.Context, got Interval) (BusySnapshot, error) {
				if got != coverage {
					t.Error("second personal calendar queried for a different interval")
				}
				return test.other, test.sourceErr
			})
			got, err := CombineBusy(stalwart, firstPersonal, secondPersonal).Busy(t.Context(), coverage)
			if test.wantError {
				if !errors.Is(err, ErrUnavailable) || got.Complete || len(got.Busy) != 0 {
					t.Fatalf("private calendar failure returned usable or provider-specific data: %+v, %v", got, err)
				}
				return
			}
			want := []Interval{{operators.Start, personal.End}, shared}
			if err != nil || !got.Complete || got.Coverage != coverage || !got.ObservedAt.Equal(test.other.ObservedAt) || !slices.Equal(got.Busy, want) {
				t.Fatalf("combined availability = %+v, %v, want the union with the oldest observation", got, err)
			}
		})
	}
}

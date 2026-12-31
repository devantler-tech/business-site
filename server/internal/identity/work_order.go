package identity

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"time"
)

// paceHourDKK is the net DKK one agent hour must earn. A pace's monthly allowance
// is its net monthly price divided by it. Zero means the hours are measured and no
// allowance is enforced: the customer's terms must describe it first (#890).
const paceHourDKK = 0

// workWait is how long an item may go without a turn before it precedes every
// pace: 168 elapsed hours, also when the clocks change.
const workWait = 168 * time.Hour

// errWorkFacts means the order is unknown. An item that cannot be placed is never
// left out as though it were known not to be eligible.
var errWorkFacts = errors.New("work order facts are invalid")

// workPaces are the paces in the order they are served.
var workPaces = []string{"fast", "medium", "slow"}

type workClass string

const (
	workProject workClass = "project"
	workFix     workClass = "maintenance"
	workFeature workClass = "pace"
)

// workItem holds what decides one item's place, read at one queue revision. It
// carries no authority: whether the item may be worked on is judged elsewhere.
type workItem struct {
	Suggestion bool
	Class      workClass
	Request    string
	Task       string    // the decision that admitted a fix; empty for the other classes
	Client     string    // the customer's workspace
	Open       bool      // not held, ready, finished, closed or waiting to be read
	Sent       time.Time // when the request was sent, or when a fix was decided
	Approved   time.Time // a project's first approval; approving it again changes nothing
	Resumed    time.Time // when the operator last resumed it; zero if never
	LastTurn   time.Time // when its last turn ended; zero if it never had one
	Pace       workPace  // a feature's funding
}

// workPace is the pace a customer pays for and what its features used this month.
type workPace struct {
	Name     string
	NetMinor int64         // the monthly price without VAT
	Paid     time.Time     // when it was first paid without a break; a later month restarts no wait
	Month    string        // the Copenhagen month Used covers, as YYYY-MM
	Used     time.Duration // the customer's, over all their features and orders
}

type workSettings struct {
	hourDKK uint32 // zero enforces no allowance
}

// within reports whether the pace has any of its month's allowance left. The
// allowance is the net price in øre over the DKK an hour, in whole seconds.
func (s workSettings) within(p workPace) bool {
	if s.hourDKK == 0 {
		return true
	}
	allowance := time.Duration(p.NetMinor*36/int64(s.hourDKK)) * time.Second
	return p.Used < allowance
}

// The ranks, in the order they are served.
const (
	rankFix = iota
	rankWaited
	rankFeature
	rankProject
	rankPastAllowance
	rankSuggestion
	rankOwnApplication
)

// workPlace is an item's position: its rank, then its tier within the rank, then
// the oldest.
type workPlace struct {
	item       workItem
	rank, tier int
	since      time.Time
}

// orderWork is the only place that orders client work (ADR 0032). It is pure and
// gives one order for the same facts, whatever order they arrive in. It leaves out
// items that are not open and all but one feature of each customer.
func orderWork(items []workItem, now time.Time, settings workSettings) ([]workItem, error) {
	candidates, err := workCandidates(items, now)
	if err != nil {
		return nil, err
	}
	places := make([]workPlace, 0, len(candidates))
	for _, item := range candidates {
		places = append(places, placeWork(item, now, settings))
	}
	slices.SortFunc(places, func(a, b workPlace) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), cmp.Compare(a.tier, b.tier), a.since.Compare(b.since),
			strings.Compare(a.item.Request, b.item.Request), strings.Compare(a.item.Task, b.item.Task))
	})
	ordered := make([]workItem, 0, len(places))
	for _, place := range places {
		ordered = append(ordered, place.item)
	}
	return ordered, nil
}

// workCandidates admits the open items, with one feature for each customer: the
// started one, or else the oldest. Projects and fixes have no such limit.
func workCandidates(items []workItem, now time.Time) ([]workItem, error) {
	candidates := make([]workItem, 0, len(items))
	seen := make(map[[2]string]bool, len(items))
	feature := map[string]int{}
	for _, item := range items {
		if !item.Open {
			continue
		}
		key := [2]string{item.Request, item.Task}
		if seen[key] || !item.readable(now) {
			return nil, errWorkFacts
		}
		seen[key] = true
		if item.Class != workFeature {
			candidates = append(candidates, item)
			continue
		}
		chosen, ok := feature[item.Client]
		if !ok {
			feature[item.Client] = len(candidates)
			candidates = append(candidates, item)
		} else if earlierFeature(item, candidates[chosen]) < 0 {
			candidates[chosen] = item
		}
	}
	return candidates, nil
}

// earlierFeature puts a customer's started feature first, then the oldest.
func earlierFeature(a, b workItem) int {
	if a.Suggestion != b.Suggestion {
		if a.Suggestion {
			return 1
		}
		return -1
	}
	return cmp.Or(cmp.Compare(a.notStarted(), b.notStarted()), a.Sent.Compare(b.Sent), strings.Compare(a.Request, b.Request))
}

// readable refuses a missing, unknown or contradictory fact, including worked time
// that was read for another month than the one now is in.
func (i workItem) readable(now time.Time) bool {
	if now.IsZero() || i.Request == "" || i.Client == "" || i.Sent.IsZero() ||
		(i.Class == workFix) == (i.Task == "") || (i.Class == workProject) == i.Approved.IsZero() {
		return false
	}
	switch i.Class {
	case workProject, workFix:
		return i.Pace == workPace{}
	case workFeature:
		return slices.Contains(workPaces, i.Pace.Name) && i.Pace.NetMinor > 0 && !i.Pace.Paid.IsZero() &&
			i.Pace.Month == monthPeriod(now.In(copenhagen)) && i.Pace.Used >= 0
	}
	return false
}

// notStarted is 0 for an item that has had a turn and 1 for one that has not.
func (i workItem) notStarted() int {
	if i.LastTurn.IsZero() {
		return 1
	}
	return 0
}

// waitingSince is the start of the wait clock: the latest thing that had to happen
// before the item could have its next turn.
func (i workItem) waitingSince() time.Time {
	return slices.MaxFunc([]time.Time{i.Sent, i.Approved, i.Pace.Paid, i.Resumed, i.LastTurn}, time.Time.Compare)
}

func placeWork(item workItem, now time.Time, settings workSettings) workPlace {
	waiting := item.waitingSince()
	pace := slices.Index(workPaces, item.Pace.Name)
	switch {
	case item.Suggestion && item.Client == operatorWorkspace:
		return workPlace{item: item, rank: rankOwnApplication, since: waiting}
	case item.Suggestion:
		return workPlace{item: item, rank: rankSuggestion, since: waiting}
	case item.Class == workFix:
		return workPlace{item: item, rank: rankFix, since: item.Sent}
	case item.Class == workFeature && !settings.within(item.Pace):
		return workPlace{item: item, rank: rankPastAllowance, tier: item.notStarted()*len(workPaces) + pace, since: item.Sent}
	case !now.Before(waiting.Add(workWait)):
		return workPlace{item: item, rank: rankWaited, since: waiting}
	case item.Class == workFeature:
		// Each pace has a tier for started features and one for new ones.
		return workPlace{item: item, rank: rankFeature, tier: 2*pace + item.notStarted(), since: item.Sent}
	}
	return workPlace{item: item, rank: rankProject, since: item.Sent}
}

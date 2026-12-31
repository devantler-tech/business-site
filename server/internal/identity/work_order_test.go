package identity

import (
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// measuredHour exercises the allowance boundaries independently of the live setting.
var measuredHour = workSettings{hourDKK: 100}

var paceNetMinor = map[string]int64{"slow": 40000, "medium": 120000, "fast": 240000}

// copenhagenAt reads a Copenhagen wall-clock time.
func copenhagenAt(t *testing.T, value string) time.Time {
	t.Helper()
	at, err := time.ParseInLocation("2006-01-02 15:04:05", value, copenhagen)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func queuedProject(id string, sent time.Time) workItem {
	return workItem{Class: workProject, Request: id, Client: "client-" + id, Open: true, Sent: sent, Approved: sent}
}

func queuedFix(id, task string, decided time.Time) workItem {
	return workItem{Class: workFix, Request: id, Task: task, Client: "client-" + id, Open: true, Sent: decided}
}

// queuedFeature is an unserved feature whose pace was first paid when it was sent.
func queuedFeature(id, pace string, sent, now time.Time, used time.Duration) workItem {
	return workItem{Class: workFeature, Request: id, Client: "client-" + id, Open: true, Sent: sent,
		Pace: workPace{Name: pace, NetMinor: paceNetMinor[pace], Paid: sent, Month: monthPeriod(now.In(copenhagen)), Used: used}}
}

func expectOrder(t *testing.T, want string, now time.Time, settings workSettings, items ...workItem) {
	t.Helper()
	ordered, err := orderWork(items, now, settings)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(ordered))
	for _, item := range ordered {
		names = append(names, item.Request+item.Task)
	}
	if got := strings.Join(names, " "); got != want {
		t.Fatalf("at %s the order is %q, not %q", now, got, want)
	}
}

// The design's own example, followed until the allowances are new again.
func TestWorkEligibilityOrderWorkedExample(t *testing.T) {
	wednesday := copenhagenAt(t, "2027-01-20 10:00:00")
	fix := queuedFix("dan", "", copenhagenAt(t, "2027-01-20 09:00:00"))
	fix.Task = "-fix"
	f1 := queuedFeature("F1", "fast", copenhagenAt(t, "2027-01-11 10:00:00"), wednesday, 8*time.Hour)
	f1.LastTurn = copenhagenAt(t, "2027-01-19 16:00:00")
	f2 := queuedFeature("F2", "fast", copenhagenAt(t, "2027-01-12 10:00:00"), wednesday, 8*time.Hour)
	f2.Client = f1.Client
	s1 := queuedFeature("S1", "slow", copenhagenAt(t, "2027-01-04 10:00:00"), wednesday, 0)
	s1.Pace.Paid = copenhagenAt(t, "2027-01-14 10:00:00")
	clara := queuedProject("clara", copenhagenAt(t, "2027-01-15 10:00:00"))
	clara.Approved = copenhagenAt(t, "2027-01-18 10:00:00")
	m1 := queuedFeature("M1", "medium", copenhagenAt(t, "2027-01-19 10:00:00"), wednesday, 12*time.Hour+30*time.Minute)
	expectOrder(t, "dan-fix F1 S1 clara M1", wednesday, measuredHour, m1, clara, s1, f2, f1, fix)

	// Dan's fix is finished and Bo's seven days end.
	seven := copenhagenAt(t, "2027-01-21 10:00:00")
	expectOrder(t, "F1 S1 clara M1", seven.Add(-time.Second), measuredHour, m1, clara, s1, f2, f1)
	expectOrder(t, "S1 F1 clara M1", seven, measuredHour, m1, clara, s1, f2, f1)

	// A four-hour turn uses Bo's allowance. Started, S1 precedes the new M1.
	s1.LastTurn, s1.Pace.Used = seven.Add(4*time.Hour), 4*time.Hour
	expectOrder(t, "F1 clara S1 M1", s1.LastTurn, measuredHour, m1, clara, s1, f2, f1)

	clara7 := copenhagenAt(t, "2027-01-25 10:00:00")
	expectOrder(t, "F1 clara S1 M1", clara7.Add(-time.Second), measuredHour, m1, clara, s1, f2, f1)
	expectOrder(t, "clara F1 S1 M1", clara7, measuredHour, m1, clara, s1, f2, f1)

	// On the 1st the allowances are new. Paying February restarts no wait, so the
	// four that went seven days without a turn come by how long they waited.
	february := copenhagenAt(t, "2027-02-01 00:00:00")
	for _, feature := range []*workItem{&f1, &f2, &s1, &m1} {
		feature.Pace.Month, feature.Pace.Used = "2027-02", 0
	}
	expectOrder(t, "clara M1 F1 S1", february, measuredHour, m1, clara, s1, f2, f1)
}

// Each start of the wait clock counts, and only the latest one.
func TestWorkEligibilityOrderWaitsSevenDays(t *testing.T) {
	now := copenhagenAt(t, "2027-06-20 10:00:00")
	early := now.Add(-20 * 24 * time.Hour)
	for _, class := range []workClass{workProject, workFeature} {
		for name, move := range map[string]func(*workItem, time.Time){
			"sent":      func(i *workItem, at time.Time) { i.Sent = at },
			"resumed":   func(i *workItem, at time.Time) { i.Resumed = at },
			"last turn": func(i *workItem, at time.Time) { i.LastTurn = at },
			"approved or paid": func(i *workItem, at time.Time) {
				if i.Class == workProject {
					i.Approved = at
				} else {
					i.Pace.Paid = at
				}
			},
		} {
			t.Run(string(class)+" "+name, func(t *testing.T) {
				// The control precedes the item in every rank but the second.
				control := queuedFeature("control", "fast", now.Add(-time.Hour), now, 0)
				for _, wait := range []time.Duration{168*time.Hour - time.Second, 168 * time.Hour, 168*time.Hour + time.Second} {
					item := queuedFeature("item", "slow", early, now, 0)
					if class == workProject {
						item = queuedProject("item", early)
					}
					move(&item, now.Add(-wait))
					want := "item control"
					if wait < 168*time.Hour {
						want = "control item"
					}
					expectOrder(t, want, now, measuredHour, item, control)
				}
			})
		}
	}
}

// Seven days are 168 elapsed hours, so a clock change moves the local time.
func TestWorkEligibilityOrderWaitsElapsedHours(t *testing.T) {
	for _, tc := range []struct{ since, until string }{
		{"2027-03-25 10:00:00", "2027-04-01 11:00:00"},
		{"2027-10-28 10:00:00", "2027-11-04 09:00:00"},
	} {
		until := copenhagenAt(t, tc.until)
		project := queuedProject("project", copenhagenAt(t, tc.since))
		control := queuedFeature("control", "fast", until.Add(-time.Hour), until, 0)
		expectOrder(t, "project control", until, measuredHour, control, project)
		control = queuedFeature("control", "fast", until.Add(-time.Hour), until.Add(-time.Second), 0)
		expectOrder(t, "control project", until.Add(-time.Second), measuredHour, control, project)
	}
}

// A feature with none of its allowance left falls behind the projects.
func TestWorkEligibilityOrderAllowance(t *testing.T) {
	now := copenhagenAt(t, "2027-06-20 10:00:00")
	project := queuedProject("project", now.Add(-time.Hour))
	for pace, allowance := range map[string]time.Duration{"slow": 4 * time.Hour, "medium": 12 * time.Hour, "fast": 24 * time.Hour} {
		for _, used := range []time.Duration{0, allowance - time.Second, allowance, allowance + time.Second, 10 * allowance} {
			within, past := "feature project", "project feature"
			if used < allowance {
				past = within
			}
			feature := queuedFeature("feature", pace, now.Add(-time.Hour), now, used)
			expectOrder(t, past, now, measuredHour, project, feature)
			// The number is zero until the terms describe the allowance.
			expectOrder(t, within, now, workSettings{hourDKK: paceHourDKK}, project, feature)
		}
	}
	// Half the number doubles the allowance, from the same price.
	feature := queuedFeature("feature", "slow", now.Add(-time.Hour), now, 8*time.Hour-time.Second)
	expectOrder(t, "feature project", now, workSettings{hourDKK: 50}, project, feature)
	feature.Pace.Used = 8 * time.Hour
	expectOrder(t, "project feature", now, workSettings{hourDKK: 50}, project, feature)
	// Past the allowance, waiting never moves a feature up.
	feature = queuedFeature("feature", "slow", now.Add(-60*24*time.Hour), now, 4*time.Hour)
	expectOrder(t, "project feature", now, measuredHour, project, feature)
	// A change of pace uses the new pace's allowance at once.
	feature.Pace.Name, feature.Pace.NetMinor = "medium", paceNetMinor["medium"]
	expectOrder(t, "feature project", now, measuredHour, project, feature)
}

// Worked time counts for the Copenhagen month now is in, never the UTC month.
func TestWorkEligibilityOrderCopenhagenMonth(t *testing.T) {
	for _, tc := range []struct{ midnight, utc, before, after string }{
		{"2027-02-01 00:00:00", "2027-01-31T23:00:00Z", "2027-01", "2027-02"},
		{"2027-07-01 00:00:00", "2027-06-30T22:00:00Z", "2027-06", "2027-07"},
		{"2028-01-01 00:00:00", "2027-12-31T23:00:00Z", "2027-12", "2028-01"},
	} {
		midnight := copenhagenAt(t, tc.midnight).UTC()
		if midnight.Format(time.RFC3339) != tc.utc {
			t.Fatal("the boundary is not the Copenhagen midnight")
		}
		for at, month := range map[time.Time]string{midnight.Add(-time.Second): tc.before, midnight: tc.after, midnight.Add(time.Second): tc.after} {
			feature := queuedFeature("feature", "slow", at.Add(-time.Hour), at, 4*time.Hour)
			for _, read := range []string{tc.before, tc.after} {
				feature.Pace.Month = read
				if _, err := orderWork([]workItem{feature}, at, measuredHour); (err == nil) != (read == month) {
					t.Fatalf("at %s worked time for %s: %v", at, read, err)
				}
			}
		}
	}
}

// One customer's features take one place, however many are queued.
func TestWorkEligibilityOrderOneFeaturePerCustomer(t *testing.T) {
	now := copenhagenAt(t, "2027-06-20 10:00:00")
	control := queuedFeature("control", "slow", now.Add(-time.Hour), now, 0)
	ten := make([]workItem, 10, 12)
	for n := range ten { // F9 is the oldest, so age and request order disagree.
		ten[n] = queuedFeature("F"+strconv.Itoa(n), "fast", now.Add(-time.Duration(11+n)*time.Hour), now, 0)
		ten[n].Client = "anna"
	}
	ten = append(ten, control)
	expectOrder(t, "F9 control", now, measuredHour, ten...)
	slices.Reverse(ten)
	expectOrder(t, "F9 control", now, measuredHour, ten...)
	slices.Reverse(ten)
	// A started feature goes before older new ones; the older of two started ones.
	ten[2].LastTurn = now.Add(-2 * time.Hour)
	expectOrder(t, "F2 control", now, measuredHour, ten...)
	ten[5].LastTurn = now.Add(-time.Hour)
	expectOrder(t, "F5 control", now, measuredHour, ten...)
	// A held or ready feature gives its place to the next one.
	ten[5].Open = false
	expectOrder(t, "F2 control", now, measuredHour, ten...)
	ten[2].Open, ten[9].Open = false, false
	expectOrder(t, "F8 control", now, measuredHour, ten...)
	// Features sent together keep their request order.
	ten[8].Sent, ten[7].Sent = ten[6].Sent, ten[6].Sent
	expectOrder(t, "F6 control", now, measuredHour, ten...)
	ten[6], ten[8] = ten[8], ten[6]
	expectOrder(t, "F6 control", now, measuredHour, ten...)
	// The customer's projects and fixes keep their own places.
	project, second := queuedProject("P1", now.Add(-3*time.Hour)), queuedProject("P2", now.Add(-2*time.Hour))
	fix, other := queuedFix("P0", "-a", now.Add(-time.Hour)), queuedFix("P0", "-b", now)
	for _, item := range []*workItem{&project, &second, &fix, &other} {
		item.Client = "anna"
	}
	expectOrder(t, "P0-a P0-b F6 control P1 P2", now, measuredHour, append([]workItem{other, second, project, fix}, ten...)...)
}

// The order within each rank, with every tie.
func TestWorkEligibilityOrderWithinRanks(t *testing.T) {
	now := copenhagenAt(t, "2027-06-20 10:00:00")
	ago := func(hours int) time.Time { return now.Add(-time.Duration(hours) * time.Hour) }
	waited := func(id string, hours int) workItem { return queuedProject(id, ago(hours)) }
	started := func(item workItem) workItem {
		item.LastTurn = ago(1)
		return item
	}
	past := func(id, pace string, hours int) workItem {
		return queuedFeature(id, pace, ago(hours), now, 30*time.Hour)
	}
	for _, tc := range []struct {
		name, want string
		items      []workItem
	}{
		{"fixes by decision, then request, then task", "z-a A-z B-a a-a a-b", []workItem{queuedFix("A", "-z", ago(2)), queuedFix("a", "-b", ago(2)), queuedFix("a", "-a", ago(2)), queuedFix("B", "-a", ago(2)), queuedFix("z", "-a", ago(3))}},
		{"a fix before longer waits", "new-fix old", []workItem{waited("old", 900), queuedFix("new", "-fix", now)}},
		{"waits by length, whatever the class and pace", "longest slow fast equal equal2", []workItem{
			waited("equal2", 170), waited("equal", 170), queuedFeature("fast", "fast", ago(171), now, 0), queuedFeature("slow", "slow", ago(172), now, 0), waited("longest", 173)}},
		{"a wait counts from the last turn, not from the request", "new old", []workItem{
			{Class: workProject, Request: "old", Client: "c", Open: true, Sent: ago(900), Approved: ago(900), LastTurn: ago(169)}, waited("new", 170)}},
		{"features by pace, then the oldest, then request", "fast fast2 medium slow", []workItem{
			queuedFeature("slow", "slow", ago(100), now, 0), queuedFeature("medium", "medium", ago(50), now, 0), queuedFeature("fast2", "fast", ago(1), now, 0), queuedFeature("fast", "fast", ago(1), now, 0)}},
		{"features in one pace by age, not by wait", "older newer", []workItem{queuedFeature("newer", "slow", ago(2), now, 0), started(queuedFeature("older", "slow", ago(3), now, 0))}},
		{"features in one pace keep started work moving", "fast newer older", []workItem{
			started(queuedFeature("newer", "slow", ago(2), now, 0)), queuedFeature("older", "slow", ago(3), now, 0), queuedFeature("fast", "fast", ago(1), now, 0)}},
		{"started work in one pace keeps request age order", "older newer", []workItem{
			started(queuedFeature("newer", "slow", ago(2), now, 0)), started(queuedFeature("older", "slow", ago(3), now, 0))}},
		{"a new feature waiting seven days still precedes a recently served feature", "waited started", []workItem{
			started(queuedFeature("started", "fast", ago(180), now, 0)), queuedFeature("waited", "slow", ago(168), now, 0)}},
		{"a feature before an older project", "slow project", []workItem{queuedProject("project", ago(100)), queuedFeature("slow", "slow", ago(1), now, 0)}},
		{"projects by request, not by approval", "first second", []workItem{
			{Class: workProject, Request: "second", Client: "c", Open: true, Sent: ago(9), Approved: ago(8)},
			{Class: workProject, Request: "first", Client: "c", Open: true, Sent: ago(10), Approved: ago(1)}}},
		{"equal projects by request", "A B a", []workItem{queuedProject("a", ago(1)), queuedProject("B", ago(1)), queuedProject("A", ago(1))}},
		{"past the allowance: started, then pace, then the oldest, then request", "sf ss1 ss2 nf nm1 nm2 nm3 ns", []workItem{
			past("ns", "slow", 900), past("nm3", "medium", 2), past("nm2", "medium", 3), past("nm1", "medium", 3), past("nf", "fast", 1), started(past("ss1", "slow", 5)), started(past("sf", "fast", 4)),
			{Class: workFeature, Request: "ss2", Client: "c", Open: true, Sent: ago(4), LastTurn: ago(3), Pace: past("ss2", "slow", 4).Pace}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			expectOrder(t, tc.want, now, measuredHour, tc.items...)
			slices.Reverse(tc.items)
			expectOrder(t, tc.want, now, measuredHour, tc.items...)
		})
	}
}

// The same facts give one order in whatever order they arrive, and stay unchanged.
func TestWorkEligibilityOrderIsTotal(t *testing.T) {
	now := copenhagenAt(t, "2027-06-20 10:00:00")
	var items []workItem
	for n := range 60 {
		// Few distinct times, so that most places are decided by a tie.
		id, sent := strconv.Itoa(n), now.Add(-time.Duration(n%3)*100*time.Hour)
		switch n % 4 {
		case 0:
			items = append(items, queuedFix(id, "-fix", sent))
		case 1:
			items = append(items, queuedProject(id, sent))
		default:
			feature := queuedFeature(id, workPaces[n%3], sent, now, time.Duration(n%5)*8*time.Hour)
			feature.Client, feature.Open = "client-"+strconv.Itoa(n%20), n%7 != 0
			if n%8 == 2 {
				feature.LastTurn = sent
			}
			items = append(items, feature)
		}
	}
	first, err := orderWork(items, now, measuredHour)
	if err != nil || len(first) < 30 {
		t.Fatalf("the mixed queue was not ordered: %d %v", len(first), err)
	}
	random := rand.New(rand.NewPCG(889, 890))
	for range 100 {
		random.Shuffle(len(items), func(a, b int) { items[a], items[b] = items[b], items[a] })
		given := slices.Clone(items)
		again, err := orderWork(items, now, measuredHour)
		if err != nil || !slices.Equal(again, first) {
			t.Fatal("another arrival order changed the order")
		}
		if !slices.Equal(items, given) {
			t.Fatal("ordering changed its input")
		}
	}
}

// An unreadable fact about open work makes the whole order unknown.
func TestWorkEligibilityOrderRefusesUnreadableFacts(t *testing.T) {
	now := copenhagenAt(t, "2027-06-20 10:00:00")
	sent := now.Add(-time.Hour)
	good := func() []workItem {
		return []workItem{queuedProject("project", sent), queuedFix("fixed", "-fix", sent), queuedFeature("feature", "slow", sent, now, 0)}
	}
	expectOrder(t, "fixed-fix feature project", now, measuredHour, good()...)
	const project, fix, feature = 0, 1, 2
	for _, tc := range []struct {
		name   string
		item   int
		damage func(*workItem)
	}{
		{"no class", project, func(i *workItem) { i.Class = "" }},
		{"unknown class", feature, func(i *workItem) { i.Class = "appointment" }},
		{"no request", project, func(i *workItem) { i.Request = "" }},
		{"no customer", feature, func(i *workItem) { i.Client = "" }},
		{"never sent", project, func(i *workItem) { i.Sent = time.Time{} }},
		{"a fix without its task", fix, func(i *workItem) { i.Task = "" }},
		{"a feature with a task", feature, func(i *workItem) { i.Task = "task" }},
		{"a project without an approval", project, func(i *workItem) { i.Approved = time.Time{} }},
		{"a feature with an approval", feature, func(i *workItem) { i.Approved = sent }},
		{"a project with a pace", project, func(i *workItem) { i.Pace = workPace{Paid: sent} }},
		{"a fix with a pace", fix, func(i *workItem) { i.Pace = workPace{Name: "fast"} }},
		{"a feature without a pace", feature, func(i *workItem) { i.Pace.Name = "" }},
		{"an unknown pace", feature, func(i *workItem) { i.Pace.Name = "Fast" }},
		{"a pace without a price", feature, func(i *workItem) { i.Pace.NetMinor = 0 }},
		{"a pace with a negative price", feature, func(i *workItem) { i.Pace.NetMinor = -40000 }},
		{"a pace that was never paid", feature, func(i *workItem) { i.Pace.Paid = time.Time{} }},
		{"worked time without a month", feature, func(i *workItem) { i.Pace.Month = "" }},
		{"negative worked time", feature, func(i *workItem) { i.Pace.Used = -time.Nanosecond }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items := good()
			tc.damage(&items[tc.item])
			if ordered, err := orderWork(items, now, measuredHour); err == nil || ordered != nil {
				t.Fatal("an unreadable fact was placed or skipped")
			}
			// The reader does not need the facts of work that is not open.
			items[tc.item].Open = false
			if ordered, err := orderWork(items, now, measuredHour); err != nil || len(ordered) != 2 {
				t.Fatal("an item that is not open was read or placed")
			}
		})
	}
	if _, err := orderWork(append(good(), good()[project]), now, measuredHour); err == nil {
		t.Fatal("one item was placed twice")
	}
	if _, err := orderWork(good()[:1], time.Time{}, measuredHour); err == nil {
		t.Fatal("work was ordered without the time")
	}
	expectOrder(t, "", now, measuredHour)
	expectOrder(t, "", now, measuredHour, workItem{})
}

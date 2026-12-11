package runtimeapp

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/booking"
	"github.com/devantler-tech/business-site/server/internal/booking/caldav"
	"github.com/devantler-tech/business-site/server/internal/identity"
)

type stalwartCalendarConnection struct {
	Origin           string    `json:"origin"`
	OwnedCalendar    string    `json:"ownedCalendar"`
	AccountID        string    `json:"accountId"`
	PrincipalID      string    `json:"principalId"`
	Username         string    `json:"username"`
	Password         string    `json:"password"`
	AccessProofStart time.Time `json:"accessProofStart"`
	AccessProofEnd   time.Time `json:"accessProofEnd"`
}

type introductionCalendarProjection struct {
	stalwartCalendarConnection
	Version              int                             `json:"version"`
	Policy               introductionPolicyData          `json:"policy"`
	PersonalAvailability *personalAvailabilityProjection `json:"personalAvailability"`
	GoogleAvailability   *googleAvailabilityProjection   `json:"googleAvailability"`
}

type googleAvailabilityProjection struct {
	CalendarID     string          `json:"calendarId"`
	ServiceAccount json.RawMessage `json:"serviceAccount"`
}

type personalAvailabilityProjection struct {
	Username  string                       `json:"username"`
	Password  string                       `json:"password"`
	Calendars []personalCalendarProjection `json:"calendars"`
}

type personalCalendarProjection struct {
	Origin     string `json:"origin"`
	Collection string `json:"collection"`
}

type introductionPolicyData struct {
	HorizonDays              int      `json:"horizonDays"`
	SlotStepMinutes          int      `json:"slotStepMinutes"`
	WeeklyCapacityMinutes    int      `json:"weeklyCapacityMinutes"`
	LeadMinutes              *int     `json:"leadMinutes"`
	BufferBeforeMinutes      *int     `json:"bufferBeforeMinutes"`
	BufferAfterMinutes       *int     `json:"bufferAfterMinutes"`
	CancellationMinutes      *int     `json:"cancellationMinutes"`
	CancellationTermsVersion string   `json:"cancellationTermsVersion"`
	ClosedDates              []string `json:"closedDates"`
	Openings                 []struct {
		Date        string `json:"date"`
		StartMinute int    `json:"startMinute"`
		EndMinute   int    `json:"endMinute"`
	} `json:"openings"`
}

func configureIntroductionCalendar(ctx context.Context, foundation *identity.Foundation, file string) error {
	if file == "" {
		return nil
	}
	var data introductionCalendarProjection
	if !readPrivateJSONProjection(file, &data) {
		return ErrConfig
	}
	policy, err := data.Policy.policy()
	if err != nil {
		return ErrConfig
	}
	client, err := data.stalwartClient(time.Now())
	if err != nil {
		return ErrConfig
	}
	var availability booking.BusyProvider = client
	switch data.Version {
	case 1:
		if data.PersonalAvailability != nil || data.GoogleAvailability != nil {
			return ErrConfig
		}
	case 2, 3:
		availability, err = data.combinePersonalWith(client)
		if err != nil {
			return ErrConfig
		}
	default:
		return ErrConfig
	}
	if foundation.LinkIntroductionCalendar(ctx, policy, client, availability) != nil {
		return ErrConfig
	}
	return nil
}

func (c stalwartCalendarConnection) accessProof() booking.Interval {
	return booking.Interval{Start: c.AccessProofStart, End: c.AccessProofEnd}
}

func (c stalwartCalendarConnection) stalwartClient(now time.Time) (*caldav.Client, error) {
	if !validCalendarCredential(c.Username, c.Password) || !c.AccessProofEnd.Before(now) {
		return nil, ErrConfig
	}
	return caldav.NewStalwart(caldav.StalwartConfig{
		Origin: c.Origin, OwnedCalendar: c.OwnedCalendar, AccountID: c.AccountID, PrincipalID: c.PrincipalID,
		AccessProof: c.accessProof(),
	}, func(context.Context) (string, string, error) { return c.Username, c.Password, nil })
}

func validCalendarCredential(username, password string) bool {
	return username != "" && password != "" && !strings.ContainsAny(username, ":\t\r\n") && !strings.ContainsAny(password, "\r\n")
}

func (d introductionCalendarProjection) combinePersonalWith(stalwart booking.BusyProvider) (booking.BusyProvider, error) {
	p, googleData := d.PersonalAvailability, d.GoogleAvailability
	mixed := d.Version == 3
	if mixed != (googleData != nil) || p == nil || !validCalendarCredential(p.Username, p.Password) {
		return nil, ErrConfig
	}
	expected := 2
	if mixed {
		expected = 1
	}
	if len(p.Calendars) != expected {
		return nil, ErrConfig
	}
	if !mixed {
		first, second := p.Calendars[0], p.Calendars[1]
		if strings.EqualFold(strings.TrimSuffix(first.Origin, "/"), strings.TrimSuffix(second.Origin, "/")) && first.Collection == second.Collection {
			return nil, ErrConfig
		}
	}
	sources := []booking.BusyProvider{stalwart}
	for _, calendar := range p.Calendars {
		source, err := p.iCloudSource(calendar)
		if err != nil {
			return nil, ErrConfig
		}
		sources = append(sources, source)
	}
	if mixed {
		source, err := googleCalendarSource(*googleData)
		if err != nil {
			return nil, ErrConfig
		}
		sources = append(sources, source)
	}
	return booking.CombineBusy(sources...), nil
}

func (p personalAvailabilityProjection) iCloudSource(calendar personalCalendarProjection) (booking.BusyProvider, error) {
	return caldav.NewICloudBusy(calendar.Origin, calendar.Collection, func(context.Context) (string, string, error) {
		return p.Username, p.Password, nil
	})
}

func (d introductionPolicyData) policy() (booking.Policy, error) {
	if d.SlotStepMinutes < 1 || d.SlotStepMinutes > 1440 || d.WeeklyCapacityMinutes < 1 || d.WeeklyCapacityMinutes > 7*1440 {
		return booking.Policy{}, ErrConfig
	}
	policy := booking.Policy{
		Enabled: true, HorizonDays: d.HorizonDays, SlotStep: time.Duration(d.SlotStepMinutes) * time.Minute,
		WeeklyCapacity: time.Duration(d.WeeklyCapacityMinutes) * time.Minute,
		LeadTime:       bookingMinutes(d.LeadMinutes), BufferBefore: bookingMinutes(d.BufferBeforeMinutes), BufferAfter: bookingMinutes(d.BufferAfterMinutes),
		CancellationNotice: bookingMinutes(d.CancellationMinutes), CancellationTermsVersion: d.CancellationTermsVersion, ClosedDates: d.ClosedDates,
	}
	for _, opening := range d.Openings {
		if opening.StartMinute < 0 || opening.EndMinute > 1440 || opening.StartMinute >= opening.EndMinute {
			return booking.Policy{}, ErrConfig
		}
		policy.Openings = append(policy.Openings, booking.Opening{Date: opening.Date, Start: time.Duration(opening.StartMinute) * time.Minute, End: time.Duration(opening.EndMinute) * time.Minute})
	}
	return policy, policy.Validate()
}

func bookingMinutes(raw *int) *time.Duration {
	if raw == nil || *raw < 0 || *raw > 365*1440 {
		return nil
	}
	minutes := time.Duration(*raw) * time.Minute
	return &minutes
}

func startIntroductionCalendar(ctx context.Context, foundation *identity.Foundation, file string) func() {
	if file == "" {
		return func() {}
	}
	run, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		foundation.RunIntroductionCalendar(run)
	}()
	return func() { cancel(); <-done }
}

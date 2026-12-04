package runtimeapp

import (
	"context"
	"strings"
	"time"

	"github.com/devantler-tech/business-site/server/internal/booking"
	"github.com/devantler-tech/business-site/server/internal/booking/caldav"
	"github.com/devantler-tech/business-site/server/internal/identity"
)

type introductionCalendarProjection struct {
	Version          int                    `json:"version"`
	Origin           string                 `json:"origin"`
	OwnedCalendar    string                 `json:"ownedCalendar"`
	AccountID        string                 `json:"accountId"`
	PrincipalID      string                 `json:"principalId"`
	Username         string                 `json:"username"`
	Password         string                 `json:"password"`
	AccessProofStart time.Time              `json:"accessProofStart"`
	AccessProofEnd   time.Time              `json:"accessProofEnd"`
	Policy           introductionPolicyData `json:"policy"`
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
	if !readPrivateJSONProjection(file, &data) || data.Version != 1 || data.Username == "" || data.Password == "" ||
		strings.ContainsAny(data.Username, ":\t\r\n") || strings.ContainsAny(data.Password, "\r\n") || !data.AccessProofEnd.Before(time.Now()) {
		return ErrConfig
	}
	policy, err := data.Policy.policy()
	if err != nil {
		return ErrConfig
	}
	client, err := caldav.NewStalwart(caldav.StalwartConfig{
		Origin: data.Origin, OwnedCalendar: data.OwnedCalendar, AccountID: data.AccountID, PrincipalID: data.PrincipalID,
		AccessProof: booking.Interval{Start: data.AccessProofStart, End: data.AccessProofEnd},
	}, func(context.Context) (string, string, error) { return data.Username, data.Password, nil })
	if err != nil || foundation.LinkIntroductionCalendar(ctx, policy, client) != nil {
		return ErrConfig
	}
	return nil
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

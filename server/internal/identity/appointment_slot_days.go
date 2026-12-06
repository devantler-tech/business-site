package identity

import (
	"time"

	"github.com/devantler-tech/business-site/server/internal/booking"
)

type appointmentSlotDay struct {
	Date, Weekday, Label string
	DayNumber            int
	Slots                []appointmentSlotOption
}

type appointmentSlotOption struct {
	Start, Label string
}

// groupAppointmentSlots keeps server-calculated UTC instants in the form while
// grouping display times by the actual date in Denmark.
func groupAppointmentSlots(week booking.Interval, slots []booking.Interval, lang string) []appointmentSlotDay {
	byDay := make(map[string][]appointmentSlotOption)
	for _, slot := range slots {
		start := slot.Start.In(copenhagen)
		date := start.Format(time.DateOnly)
		option := appointmentSlotOption{Start: slot.Start.UTC().Format(time.RFC3339), Label: start.Format("15:04")}
		byDay[date] = append(byDay[date], option)
	}
	danish := [...]string{"Søn", "Man", "Tir", "Ons", "Tor", "Fre", "Lør"}
	days := make([]appointmentSlotDay, 0, 7)
	for day := week.Start; day.Before(week.End); day = day.AddDate(0, 0, 1) {
		date := day.Format(time.DateOnly)
		weekday, label := day.Format("Mon"), day.Format("2 Jan")
		if lang == "da" {
			weekday, label = danish[day.Weekday()], day.Format("02.01")
		}
		days = append(days, appointmentSlotDay{
			Date: date, Weekday: weekday, Label: label, DayNumber: day.Day(), Slots: byDay[date],
		})
	}
	return days
}

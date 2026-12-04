package identity

import (
	"time"

	"github.com/devantler-tech/business-site/server/internal/booking"
)

type appointmentSlotDay struct {
	Date, Label string
	Slots       []appointmentSlotOption
}

type appointmentSlotOption struct {
	Start, Label string
}

// groupAppointmentSlots keeps server-calculated UTC instants in the form while
// grouping display times by the actual date in Denmark.
func groupAppointmentSlots(slots []booking.Interval, lang string) []appointmentSlotDay {
	var days []appointmentSlotDay
	for _, slot := range slots {
		start := slot.Start.In(copenhagen)
		date := start.Format(time.DateOnly)
		if len(days) == 0 || days[len(days)-1].Date != date {
			day := appointmentHistoryLabel(start, slot.End.In(copenhagen), false, false, lang)
			days = append(days, appointmentSlotDay{Date: date, Label: day.Date})
		}
		option := appointmentSlotOption{Start: slot.Start.UTC().Format(time.RFC3339), Label: start.Format("15:04")}
		days[len(days)-1].Slots = append(days[len(days)-1].Slots, option)
	}
	return days
}

package tasks

import (
	"time"

	things "github.com/pdurlej/things-cloud-sdk"
)

// Tomorrow is the exclusive end of the user's local day in Things' wire
// calendar. Dates are encoded as UTC midnights, not local instants.
func Tomorrow(now time.Time) time.Time {
	y, m, d := now.Date()
	return time.Date(y, m, d+1, 0, 0, 0, 0, time.UTC)
}

func View(t *things.Task, tomorrow time.Time) string {
	switch t.Schedule {
	case things.TaskScheduleInbox:
		return "inbox"
	case things.TaskScheduleAnytime:
		if t.ScheduledDate != nil && t.ScheduledDate.Before(tomorrow) ||
			t.DeadlineDate != nil && t.DeadlineDate.Before(tomorrow) {
			return "today"
		}
		return "anytime"
	case things.TaskScheduleSomeday:
		if t.ScheduledDate != nil && !t.ScheduledDate.Before(tomorrow) {
			return "upcoming"
		}
		return "someday"
	}
	return "unknown"
}

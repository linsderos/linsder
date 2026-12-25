package power

import (
	"fmt"
	"time"

	"github.com/nanobiolog/linsder-os/server/internal/config"
)

// Plan is one sleep, shutdown or restart that is about to happen.
type Plan struct {
	Action string     `json:"action"` // sleep, shutdown, reboot
	At     time.Time  `json:"at"`
	Wake   *time.Time `json:"wake,omitempty"` // nil: stays off until someone presses the button
	Why    string     `json:"why"`            // user, schedule, battery, test
	Note   string     `json:"note,omitempty"`
}

// Pass is a satellite pass that will be recorded.
type Pass struct {
	Name  string    `json:"name"`
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
}

const (
	leadTime   = 4 * time.Minute  // awake this long before a pass: network and receiver need to settle
	minSleep   = 12 * time.Minute // shorter naps are not worth it
	noticeTime = time.Minute      // warning before the timetable or the battery guard acts
	maxAlarm   = 28 * 24 * time.Hour
)

func clockTime(s string) (h, m int, err error) {
	t, err := time.Parse("15:04", s)
	return t.Hour(), t.Minute(), err
}

// CheckConfig refuses a timetable that could not work.
func CheckConfig(p config.PowerConfig) error {
	if _, _, err := clockTime(p.SleepAt); err != nil {
		return fmt.Errorf("sleep time must look like 23:30")
	}
	if _, _, err := clockTime(p.WakeAt); err != nil {
		return fmt.Errorf("wake time must look like 07:00")
	}
	if p.SleepAt == p.WakeAt {
		return fmt.Errorf("sleep and wake time must differ")
	}
	if len(p.Days) > 7 {
		return fmt.Errorf("too many days")
	}
	for _, d := range p.Days {
		if d < 0 || d > 6 {
			return fmt.Errorf("days are numbered 0 (Sunday) to 6")
		}
	}
	if p.LowPercent < 0 || p.LowPercent > 50 {
		return fmt.Errorf("the battery limit must be 0 (off) to 50 percent")
	}
	if p.LowAction != "shutdown" && p.LowAction != "sleep" {
		return fmt.Errorf("the battery guard can shut down or sleep")
	}
	return nil
}

// window tells whether the timetable wants the computer asleep at `now`, and until when.
// A day counts for the evening (or hour) on which the sleep begins.
func window(p config.PowerConfig, now time.Time, loc *time.Location) (end time.Time, in bool) {
	sh, sm, err1 := clockTime(p.SleepAt)
	wh, wm, err2 := clockTime(p.WakeAt)
	if !p.ScheduleOn || err1 != nil || err2 != nil || p.SleepAt == p.WakeAt {
		return time.Time{}, false
	}
	l := now.In(loc)
	for back := 0; back <= 1; back++ {
		day := time.Date(l.Year(), l.Month(), l.Day()-back, 12, 0, 0, 0, loc)
		wanted := false
		for _, d := range p.Days {
			wanted = wanted || d == int(day.Weekday())
		}
		if !wanted {
			continue
		}
		start := time.Date(day.Year(), day.Month(), day.Day(), sh, sm, 0, 0, loc)
		end := time.Date(day.Year(), day.Month(), day.Day(), wh, wm, 0, 0, loc)
		if !end.After(start) {
			end = time.Date(day.Year(), day.Month(), day.Day()+1, wh, wm, 0, 0, loc)
		}
		if !now.Before(start) && now.Before(end) {
			return end, true
		}
	}
	return time.Time{}, false
}

// nextStart is when the timetable will next send the computer to sleep.
func nextStart(p config.PowerConfig, now time.Time, loc *time.Location) (start time.Time, ok bool) {
	sh, sm, err := clockTime(p.SleepAt)
	if !p.ScheduleOn || err != nil {
		return time.Time{}, false
	}
	l := now.In(loc)
	for ahead := 0; ahead <= 7; ahead++ {
		t := time.Date(l.Year(), l.Month(), l.Day()+ahead, sh, sm, 0, 0, loc)
		if !t.After(now) {
			continue
		}
		for _, d := range p.Days {
			if d == int(t.Weekday()) {
				return t, true
			}
		}
	}
	return time.Time{}, false
}

// wakeFor picks the alarm: the end of the sleep, or earlier for a pass worth recording.
func wakeFor(end, now time.Time, passes []Pass) (wake time.Time, why string) {
	wake = end
	for _, p := range passes {
		t := p.Start.Add(-leadTime)
		if p.End.After(now) && t.Before(wake) {
			wake, why = t, p.Name
		}
	}
	return wake, why
}

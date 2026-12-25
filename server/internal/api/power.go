package api

import (
	"errors"
	"math"
	"net/http"
	"time"

	"github.com/nanobiolog/linsder-os/server/internal/config"
	"github.com/nanobiolog/linsder-os/server/internal/power"
)

func (s *Server) powerRoutes(read, admin func(string, http.HandlerFunc)) {
	if s.x.Power == nil {
		return
	}
	read("GET /api/power", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, http.StatusOK, s.x.Power.Report()) })
	admin("POST /api/power/plan", s.handlePowerPlan)
	admin("POST /api/power/cancel", func(w http.ResponseWriter, r *http.Request) {
		s.x.Power.Cancel()
		writeJSON(w, http.StatusOK, s.x.Power.Report())
	})
}

// handlePowerPlan starts or schedules sleep, shutdown or restart. The start is given as
// in_min or at, the wake-up as wake_in_min (after the start), wake_at, or wake_for_pass.
func (s *Server) handlePowerPlan(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Action      string     `json:"action"`
		InMin       float64    `json:"in_min"`
		At          *time.Time `json:"at"`
		WakeInMin   float64    `json:"wake_in_min"`
		WakeAt      *time.Time `json:"wake_at"`
		WakeForPass bool       `json:"wake_for_pass"`
	}
	if err := decodeJSON(r, &q); err != nil {
		fail(w, http.StatusBadRequest, errors.New("invalid request body"))
		return
	}
	if q.InMin < 0 || q.WakeInMin < 0 || q.InMin > 1e5 || q.WakeInMin > 1e5 || math.IsNaN(q.InMin+q.WakeInMin) {
		fail(w, http.StatusBadRequest, errors.New("the times are out of range"))
		return
	}
	at := time.Now().Add(time.Duration(q.InMin * float64(time.Minute)))
	if q.At != nil {
		at = *q.At
		if at.Before(time.Now().Add(-time.Minute)) {
			fail(w, http.StatusBadRequest, errors.New("that time has passed"))
			return
		}
	}
	var wake time.Time
	switch {
	case q.WakeForPass:
		t, _, ok := s.x.Power.NextWakeForPass(at)
		if !ok {
			fail(w, http.StatusConflict, errors.New("no pass is waiting to be recorded"))
			return
		}
		wake = t
	case q.WakeAt != nil:
		wake = *q.WakeAt
	case q.WakeInMin > 0:
		wake = at.Add(time.Duration(q.WakeInMin * float64(time.Minute)))
	}
	if _, err := s.x.Power.Schedule(q.Action, at, wake, "user"); err != nil {
		fail(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, s.x.Power.Report())
}

type powerPatch struct {
	ScheduleOn    *bool   `json:"schedule_on"`
	SleepAt       *string `json:"sleep_at"`
	WakeAt        *string `json:"wake_at"`
	Days          []int   `json:"days"`
	OnlyOnBattery *bool   `json:"only_on_battery"`
	WakeForPasses *bool   `json:"wake_for_passes"`
	LowPercent    *int    `json:"low_percent"`
	LowAction     *string `json:"low_action"`
	Economy       *bool   `json:"economy"`
}

// apply returns the settings with the changes in place, checked as a whole.
func (p *powerPatch) apply(c config.PowerConfig) (config.PowerConfig, error) {
	set(&c.ScheduleOn, p.ScheduleOn)
	set(&c.SleepAt, p.SleepAt)
	set(&c.WakeAt, p.WakeAt)
	set(&c.OnlyOnBattery, p.OnlyOnBattery)
	set(&c.WakeForPasses, p.WakeForPasses)
	set(&c.LowPercent, p.LowPercent)
	set(&c.LowAction, p.LowAction)
	set(&c.Economy, p.Economy)
	if p.Days != nil {
		c.Days = p.Days
	}
	return c, power.CheckConfig(c)
}

func set[T any](to *T, from *T) {
	if from != nil {
		*to = *from
	}
}

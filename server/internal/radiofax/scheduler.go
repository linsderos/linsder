package radiofax

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/linsderos/linsder/server/internal/spacewx"
)

// ScheduleItem describes an upcoming auto-capture broadcast window.
type ScheduleItem struct {
	ID          string    `json:"id"`
	Kind        string    `json:"kind"` // radiofax, navtex, rtty, cw, timesig
	StationID   string    `json:"station_id,omitempty"`
	Station     string    `json:"station"`
	Label       string    `json:"label"`
	FreqMHz     float64   `json:"freq_mhz"`
	FreqReason  string    `json:"freq_reason"`
	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
	DurationMin int       `json:"duration_min"`
	Enabled     bool      `json:"enabled"`
}

// ScheduleSnapshot is exposed in GET /api/radiofax for transparency.
type ScheduleSnapshot struct {
	ClockSource string         `json:"clock_source"` // ntp, radio_clock, unsynced
	ClockSane   bool           `json:"clock_sane"`
	AutoCapture bool           `json:"auto_capture"`
	Items       []ScheduleItem `json:"items"`
}

// DWD HF RTTY frequencies (MHz) for propagation-aware selection.
var dwdRTTYFreqs = []float64{4.583, 7.646, 10.1008, 11.039, 14.4673}

// Run supervises the unified HF broadcast scheduler (WEFAX, NAVTEX, RTTY, CW, radio clock).
func (s *Service) Run(ctx context.Context) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if !s.demo {
				s.scheduleTick()
			}
		}
	}
}

func (s *Service) isDisabled(id string) bool {
	for _, d := range s.cfg.Get().Radiofax.DisabledStations {
		if d == id {
			return true
		}
	}
	return false
}

// BuildSchedule returns the next 24 hours of scheduled HF broadcasts and chosen frequencies.
func (s *Service) BuildSchedule(now time.Time) ScheduleSnapshot {
	now = now.UTC()
	c := s.cfg.Get()
	var bands []spacewx.Band
	if s.deps.Bands != nil {
		bands = s.deps.Bands()
	}
	sane := true
	if s.deps.ClockSane != nil {
		sane = s.deps.ClockSane(now)
	}
	ntp := false
	if s.deps.NTPSynced != nil {
		ntp = s.deps.NTPSynced()
	}
	src := "unsynced"
	if ntp {
		src = "ntp"
	} else if sane {
		src = "radio_clock"
	}

	var items []ScheduleItem
	day0 := now.Truncate(24 * time.Hour)

	// 1. Radiofax stations: nearest 2 enabled regional broadcasters by default (all listed in UI).
	nearest := NearestStations(c.Station.Lat, c.Station.Lon, 2)
	for _, st := range nearest {
		en := c.Radiofax.AutoCapture && !s.isDisabled(st.ID)
		for d := 0; d <= 1; d++ {
			for _, sl := range st.Slots {
				start := day0.AddDate(0, 0, d).Add(time.Duration(sl.Hour)*time.Hour + time.Duration(sl.Minute)*time.Minute)
				end := start.Add(time.Duration(sl.DurationMin) * time.Minute)
				if !end.After(now) || start.After(now.Add(24*time.Hour)) {
					continue
				}
				f, reason := PickBestFreq(st.FreqsMHz, start, c.Station.Lat, c.Station.Lon, st.Lat, st.Lon, bands)
				items = append(items, ScheduleItem{
					ID: fmt.Sprintf("rfax-%s-%s", st.ID, start.Format("200601021504")),
					Kind: "radiofax", StationID: st.ID, Station: st.Name, Label: sl.Label,
					FreqMHz: f, FreqReason: reason, Start: start, End: end,
					DurationMin: sl.DurationMin, Enabled: en,
				})
			}
		}
	}

	// 2. NAVTEX synoptic windows every 4 hours (international 518 kHz or configured kHz).
	if c.Bulletins.NAVTEXEnabled {
		freq := c.Bulletins.NAVTEXFreqKHz / 1000.0
		if freq <= 0 {
			freq = 0.518
		}
		for d := 0; d <= 1; d++ {
			for h := 0; h < 24; h += 4 {
				start := day0.AddDate(0, 0, d).Add(time.Duration(h)*time.Hour + 5*time.Minute)
				end := start.Add(10 * time.Minute)
				if !end.After(now) || start.After(now.Add(24*time.Hour)) {
					continue
				}
				items = append(items, ScheduleItem{
					ID: fmt.Sprintf("navtex-%s", start.Format("200601021504")),
					Kind: "navtex", Station: "NAVTEX", Label: "Coastal warnings & gale alerts",
					FreqMHz: freq, FreqReason: "fixed marine frequency", Start: start, End: end,
					DurationMin: 10, Enabled: c.Bulletins.AutoCapture && c.Bulletins.NAVTEXEnabled,
				})
			}
		}
	}

	// 3. DWD HF RTTY synoptic weather bulletins (every 6 hours, propagation-selected freq).
	if c.Bulletins.RTTYEnabled {
		for d := 0; d <= 1; d++ {
			for _, h := range []int{0, 6, 12, 18} {
				start := day0.AddDate(0, 0, d).Add(time.Duration(h)*time.Hour + 18*time.Minute)
				end := start.Add(10 * time.Minute)
				if !end.After(now) || start.After(now.Add(24*time.Hour)) {
					continue
				}
				f, reason := PickBestFreq(dwdRTTYFreqs, start, c.Station.Lat, c.Station.Lon, 53.68, 9.76, bands)
				items = append(items, ScheduleItem{
					ID: fmt.Sprintf("rtty-%s", start.Format("200601021504")),
					Kind: "rtty", Station: "DWD RTTY", Label: "Marine weather & synoptic text",
					FreqMHz: f, FreqReason: reason, Start: start, End: end,
					DurationMin: 10, Enabled: c.Bulletins.AutoCapture && c.Bulletins.RTTYEnabled,
				})
			}
		}
	}

	// 4. Radio clock check slot at :11 (RWM 1-PPS window) when NTP isn't synced.
	if c.Radiofax.ClockCheck && !ntp {
		nextHr := now.Truncate(time.Hour)
		start := nextHr.Add(11 * time.Minute)
		if !start.After(now.Add(-4 * time.Minute)) {
			start = start.Add(time.Hour)
		}
		f, reason := PickBestFreq([]float64{4.996, 9.996, 14.996}, start, c.Station.Lat, c.Station.Lon, 55.73, 38.21, bands)
		items = append(items, ScheduleItem{
			ID: fmt.Sprintf("clock-%s", start.Format("200601021504")),
			Kind: "timesig", Station: "RWM Radio Clock", Label: "1-PPS schedule verification",
			FreqMHz: f, FreqReason: reason, Start: start, End: start.Add(4 * time.Minute),
			DurationMin: 4, Enabled: true,
		})
	}

	sort.Slice(items, func(i, j int) bool { return items[i].Start.Before(items[j].Start) })
	if len(items) > 28 {
		items = items[:28]
	}
	return ScheduleSnapshot{
		ClockSource: src, ClockSane: sane, AutoCapture: c.Radiofax.AutoCapture || c.Bulletins.AutoCapture, Items: items,
	}
}

func (s *Service) scheduleTick() {
	c := s.cfg.Get()
	now := time.Now().UTC()
	if c.SDR.Mode != "auto" || s.orch.Busy() {
		return
	}
	if c.Radiofax.YieldToSats && s.deps.SatSoon != nil && s.deps.SatSoon(12*time.Minute) {
		return
	}
	// If clock is unsynced and radio clock verification is enabled, run a short check at most every 3 hours.
	if s.deps.ClockSane != nil && !s.deps.ClockSane(now) {
		if c.Radiofax.ClockCheck && s.deps.RadioClock != nil && time.Since(s.lastClk) > 3*time.Hour {
			s.lastClk = now
			_ = s.deps.RadioClock(c.Time.RadioStation, 4)
		}
		return
	}

	snap := s.BuildSchedule(now)
	for _, it := range snap.Items {
		if !it.Enabled {
			continue
		}
		if now.Before(it.Start.Add(-15*time.Second)) || !now.Before(it.End.Add(-60*time.Second)) {
			continue
		}
		s.mu.Lock()
		done := s.handled[it.ID]
		s.handled[it.ID] = true
		s.mu.Unlock()
		if done {
			return
		}
		switch it.Kind {
		case "radiofax":
			s.orch.Log.Add(fmt.Sprintf("schedule: radiofax %s %.4f MHz (%s)", it.Station, it.FreqMHz, it.FreqReason))
			_ = s.StartCapture(CaptureReq{
				StationID: it.StationID, FreqMHz: it.FreqMHz, Label: it.Label,
				IOC: c.Radiofax.DefaultIOC, LPM: c.Radiofax.DefaultLPM,
				Minutes: it.DurationMin, SaveWAV: c.Radiofax.SaveWAV, Force: false,
			})
		case "navtex", "rtty", "cw":
			if s.deps.Bulletin != nil {
				s.orch.Log.Add(fmt.Sprintf("schedule: %s %.4f MHz (%s)", it.Kind, it.FreqMHz, it.FreqReason))
				_ = s.deps.Bulletin(it.Kind, it.FreqMHz, it.DurationMin, it.Label)
			}
		case "timesig":
			if s.deps.RadioClock != nil && time.Since(s.lastClk) > 6*time.Hour {
				s.lastClk = now
				_ = s.deps.RadioClock(c.Time.RadioStation, it.DurationMin)
			}
		}
		return
	}
}

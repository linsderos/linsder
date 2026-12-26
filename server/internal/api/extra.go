package api

import (
	"encoding/csv"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/linsderos/linsder/server/internal/acars"
	"github.com/linsderos/linsder/server/internal/astro"
	"github.com/linsderos/linsder/server/internal/bulletins"
	"github.com/linsderos/linsder/server/internal/clock"
	"github.com/linsderos/linsder/server/internal/config"
	"github.com/linsderos/linsder/server/internal/decoders"
	"github.com/linsderos/linsder/server/internal/fr24"
	"github.com/linsderos/linsder/server/internal/grib"
	"github.com/linsderos/linsder/server/internal/power"
	"github.com/linsderos/linsder/server/internal/prop"
	"github.com/linsderos/linsder/server/internal/radiofax"
	"github.com/linsderos/linsder/server/internal/sats"
	"github.com/linsderos/linsder/server/internal/spacewx"
	"github.com/linsderos/linsder/server/internal/store"
)

// Extras are the services behind the sky, clock, space weather, HF data, power and Flightradar24 pages.
type Extras struct {
	Clock     *clock.Service
	Weather   *spacewx.Service
	Power     *power.Service
	Radiofax  *radiofax.Service
	Bulletins *bulletins.Service
	Grib      *grib.Service
	Prop      *prop.Service
	FR24      *fr24.Manager
}

func (s *Server) extraRoutes(mux *http.ServeMux) {
	read := func(p string, h http.HandlerFunc) { mux.HandleFunc(p, s.requireRead(h)) }
	admin := func(p string, h http.HandlerFunc) { mux.HandleFunc(p, s.requireCSRF(s.requireAdmin(h))) }

	read("GET /api/time", s.handleTime)
	read("GET /api/clock", s.handleClock)
	admin("POST /api/clock/check", s.handleClockCheck)
	admin("POST /api/clock/listen", s.handleClockListen)
	admin("POST /api/clock/stop", s.handleClockStop)

	read("GET /api/satellites", s.handleSatellites)
	read("GET /api/satellites/live", s.handleSatLive)
	read("GET /api/satellites/{norad}/track", s.handleSatTrack)
	read("GET /api/passes/active", s.handleActivePass)
	admin("POST /api/passes/active/stop", s.handleActivePassStop)
	read("GET /api/passes/{id}/path", s.handlePassPath)
	admin("POST /api/tle/check", s.handleTLECheck)

	read("GET /api/sky", s.handleSky)
	read("GET /api/spaceweather", s.handleWeather)
	admin("POST /api/spaceweather/refresh", s.handleWeatherRefresh)

	read("GET /api/air", s.handleAir)
	read("GET /api/range", s.handleRange)
	read("GET /api/export/signals.csv", s.handleExportSignals)
	read("GET /api/export/aircraft.csv", s.handleExportAircraft)
	s.powerRoutes(read, admin)
	s.hfRoutes(mux, read, admin)
	s.fr24Routes(read, admin)
}

func fail(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

// ---------- clock ----------

// handleTime lets a browser measure how far its own clock is off.
func (s *Server) handleTime(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"ms": float64(time.Now().UnixMicro()) / 1000})
}

func (s *Server) handleClock(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.x.Clock.Status())
}

func (s *Server) handleClockCheck(w http.ResponseWriter, r *http.Request) {
	if err := s.x.Clock.CheckAtomic(); err != nil {
		fail(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, s.x.Clock.Status())
}

type listenError string

func (e listenError) Error() string { return string(e) }

func (s *Server) handleClockListen(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Station string `json:"station"`
		Minutes int    `json:"minutes"`
	}
	if err := decodeJSON(r, &req); err != nil {
		fail(w, http.StatusBadRequest, listenError("invalid request body"))
		return
	}
	known := false
	for _, st := range clock.Stations {
		known = known || st.ID == req.Station
	}
	if !known {
		fail(w, http.StatusBadRequest, listenError("unknown time station"))
		return
	}
	if req.Minutes < 1 || req.Minutes > 30 {
		req.Minutes = 5
	}
	if st := s.orch.Status(); s.orch.Busy() && st.Mode != "timesig" {
		fail(w, http.StatusConflict, listenError("the receiver is busy with a satellite pass until "+endOf(st.NextSwitch)))
		return
	}
	s.orch.Preempt("timesig", time.Now().Add(time.Duration(req.Minutes)*time.Minute), map[string]string{"station": req.Station})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "minutes": req.Minutes})
}

func endOf(t *time.Time) string {
	if t == nil {
		return "it ends"
	}
	return t.UTC().Format("15:04") + " UTC"
}

func (s *Server) handleClockStop(w http.ResponseWriter, r *http.Request) {
	s.orch.Release("timesig")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// ---------- satellites ----------

func (s *Server) handleSatellites(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"satellites": s.sats.Entries(), "tle": s.sats.Status(), "not_tracked": sats.NotTracked}
	if t := s.sats.HeardAt(); !t.IsZero() {
		out["heard_at"] = t
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleSatLive(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"t": time.Now().UnixMilli(), "satellites": s.sats.Positions()})
}

func (s *Server) handleSatTrack(w http.ResponseWriter, r *http.Request) {
	n, err := strconv.Atoi(r.PathValue("norad"))
	if err != nil {
		fail(w, http.StatusBadRequest, listenError("bad satellite number"))
		return
	}
	pts, err := s.sats.GroundTrack(n)
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, pts)
}

func (s *Server) handleActivePass(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.sats.ActiveRX())
}

func (s *Server) handleActivePassStop(w http.ResponseWriter, r *http.Request) {
	s.orch.Release("meteor")
	s.orch.Release("sat_aprs")
	s.sats.ClearActiveRX()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handlePassPath(w http.ResponseWriter, r *http.Request) {
	p, pts, err := s.sats.SkyPath(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"pass": p, "points": pts})
}

func (s *Server) handleTLECheck(w http.ResponseWriter, r *http.Request) {
	st, err := s.sats.CheckNow()
	out := map[string]any{"tle": st}
	code := http.StatusOK
	if err != nil {
		out["error"] = err.Error()
		code = http.StatusConflict
	}
	writeJSON(w, code, out)
}

// ---------- sky ----------

type skyCache struct {
	mu       sync.Mutex
	key      string
	day      map[string]*time.Time
	events   []astro.Event
	computed time.Time
}

func dayMap(d astro.Day) map[string]*time.Time {
	return map[string]*time.Time{
		"sunrise": d.SunRise, "sunset": d.SunSet, "noon": d.SolarNoon, "civil_dawn": d.CivilDawn, "civil_dusk": d.CivilDusk,
		"nautical_dawn": d.NauticalDawn, "nautical_dusk": d.NauticalDusk, "astro_dawn": d.AstroDawn, "astro_dusk": d.AstroDusk,
		"moonrise": d.MoonRise, "moonset": d.MoonSet,
	}
}

func zone(c config.Config) *time.Location {
	if loc, err := time.LoadLocation(c.Time.Zone); err == nil {
		return loc
	}
	return time.UTC
}

func (s *Server) handleSky(w http.ResponseWriter, r *http.Request) {
	now := time.Now().UTC()
	if !sats.ClockSane(now) {
		fail(w, http.StatusServiceUnavailable, listenError("the computer's date is not set yet"))
		return
	}
	c := s.cfg.Get()
	lat, lon, loc := c.Station.Lat, c.Station.Lon, zone(c)
	y, m, d := now.In(loc).Date()
	midnight := time.Date(y, m, d, 0, 0, 0, 0, loc).UTC()

	s.sky.mu.Lock()
	key := midnight.Format(time.RFC3339) + strconv.FormatFloat(lat, 'f', 4, 64) + "/" + strconv.FormatFloat(lon, 'f', 4, 64)
	if s.sky.key != key {
		// A year of events takes a small computer a moment, so it is done once per day.
		s.sky.key = key
		s.sky.day = dayMap(astro.DayOf(midnight, lat, lon))
		s.sky.events = astro.Calendar(midnight, midnight.AddDate(1, 0, 0), lat, lon)
	}
	day, all := s.sky.day, s.sky.events
	s.sky.mu.Unlock()

	events := []astro.Event{}
	for _, e := range all {
		end := e.T.Add(12 * time.Hour)
		if e.End != nil {
			end = *e.End
		}
		if end.After(now) {
			events = append(events, e)
		}
	}
	// Sun and moon height through the day, for the curve on the page.
	type point struct {
		T    int64   `json:"t"`
		Sun  float64 `json:"sun"`
		Moon float64 `json:"moon"`
	}
	curve := make([]point, 0, 73)
	r1 := func(v float64) float64 { return math.Round(v*10) / 10 }
	for i := 0; i <= 72; i++ {
		t := midnight.Add(time.Duration(i) * 20 * time.Minute)
		curve = append(curve, point{t.Unix(), r1(astro.SunAltAz(t, lat, lon).Alt), r1(astro.MoonAltAz(t, lat, lon).Alt)})
	}
	slat, slon := astro.SubSolar(now)
	writeJSON(w, http.StatusOK, map[string]any{
		"t": now, "sun": astro.SunAltAz(now, lat, lon), "moon": astro.MoonAltAz(now, lat, lon), "phase": astro.MoonPhase(now),
		"subsolar": map[string]float64{"lat": slat, "lon": slon}, "day": day, "day_start": midnight, "curve": curve, "events": events,
	})
}

// ---------- space weather ----------

func (s *Server) handleWeather(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.x.Weather.Get())
}

func (s *Server) handleWeatherRefresh(w http.ResponseWriter, r *http.Request) {
	if s.demo {
		fail(w, http.StatusConflict, listenError("demo mode does not download anything"))
		return
	}
	if err := s.x.Weather.Refresh(); err != nil {
		fail(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, s.x.Weather.Get())
}

// ---------- aircraft ----------

func (s *Server) handleAir(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.st.AirDetail())
}

// handleRange tells how far the station hears, for today or the last days.
func (s *Server) handleRange(w http.ResponseWriter, r *http.Request) {
	days, err := strconv.Atoi(r.URL.Query().Get("days"))
	if err != nil || days < 1 || days > store.RangeDays {
		days = 7
	}
	st := s.cfg.Get().Station
	since := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, 1-days)
	writeJSON(w, http.StatusOK, s.st.Range(days, acarsRange(s.acarsMessages(), st.Lat, st.Lon, since)))
}

// acarsRange is the distance of the farthest aircraft that told its position by ACARS.
// One message could be misread, so at least three have to come from more than half as far.
func acarsRange(list []acars.Message, lat, lon float64, since time.Time) float64 {
	var all []float64
	for _, m := range list {
		if m.Lat == nil || m.Lon == nil || (m.Errors != "" && m.Errors != "0") || m.Time.Before(since) {
			continue
		}
		if km, _ := decoders.DistBearing(lat, lon, *m.Lat, *m.Lon); km < 700 { // beyond any horizon
			all = append(all, km)
		}
	}
	sort.Float64s(all)
	if n := len(all); n >= 3 && all[n-3] > all[n-1]/2 {
		return all[n-1]
	}
	return 0
}

// ---------- export ----------

// cell keeps text received by radio from being run as a formula by a spreadsheet.
func cell(v string) string {
	t := strings.TrimLeft(v, " \t\r\n")
	if t != "" && strings.ContainsRune("=+-@|", rune(t[0])) || v != "" && strings.ContainsRune("\t\r\n", rune(v[0])) {
		return "'" + v
	}
	return v
}

func csvHeaders(w http.ResponseWriter, name string) *csv.Writer {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+"-"+time.Now().UTC().Format("20060102-1504")+`.csv"`)
	return csv.NewWriter(w)
}

func (s *Server) handleExportSignals(w http.ResponseWriter, r *http.Request) {
	out := csvHeaders(w, "signals")
	num := func(v *float64, digits int) string {
		if v == nil {
			return ""
		}
		return strconv.FormatFloat(*v, 'f', digits, 64)
	}
	_ = out.Write([]string{"time_utc", "mode", "freq_mhz", "from", "to", "message", "snr", "grid", "lat", "lon", "flight", "tail", "label", "plain", "details"})
	for _, e := range s.st.GetSignals(r.URL.Query().Get("mode"), false, 1500) {
		var meta []string
		for k, v := range e.Meta {
			if k != "decoded" {
				meta = append(meta, k+"="+v)
			}
		}
		sort.Strings(meta)
		_ = out.Write([]string{e.Timestamp.UTC().Format(time.RFC3339), e.Mode, strconv.FormatFloat(e.FreqMHz, 'f', 4, 64), cell(e.Callsign), cell(e.Target),
			cell(e.Message), num(e.SNR, 1), cell(e.Grid), num(e.Lat, 4), num(e.Lon, 4), cell(e.Flight), cell(e.Tail), cell(e.Label), cell(e.Plain), cell(strings.Join(meta, "; "))})
	}
	out.Flush()
}

func (s *Server) handleExportAircraft(w http.ResponseWriter, r *http.Request) {
	out := csvHeaders(w, "aircraft")
	_ = out.Write([]string{"hex", "flight", "first_utc", "last_utc", "max_alt_ft", "nearest_km", "farthest_km"})
	for _, a := range s.st.AirDetail().Seen {
		_ = out.Write([]string{cell(a.Hex), cell(a.Flight), a.First.Format(time.RFC3339), a.Last.Format(time.RFC3339), strconv.Itoa(a.MaxAlt),
			strconv.FormatFloat(a.MinDist, 'f', 1, 64), strconv.FormatFloat(a.MaxDist, 'f', 1, 64)})
	}
	out.Flush()
}

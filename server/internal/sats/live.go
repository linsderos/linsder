package sats

import (
	"context"
	"errors"
	"html"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Live is a satellite's place right now.
type Live struct {
	NORAD    int     `json:"norad"`
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
	AltKm    float64 `json:"alt_km"`
	SpeedKmS float64 `json:"speed_km_s"`
	Az       float64 `json:"az"`
	El       float64 `json:"el"`
	RangeKm  float64 `json:"range_km"`
	Doppler  float64 `json:"doppler_hz"` // on the first downlink
	Sunlit   bool    `json:"sunlit"`
}

func round(v float64, digits int) float64 {
	k := math.Pow10(digits)
	return math.Round(v*k) / k
}

// Positions returns every followed satellite's position, at most one calculation per second.
func (s *Service) Positions() []Live {
	now := time.Now()
	s.mu.Lock()
	if s.live != nil && now.Sub(s.liveAt) < 900*time.Millisecond && now.Sub(s.liveAt) >= 0 {
		out := s.live
		s.mu.Unlock()
		return out
	}
	orbits := make(map[int]*Orbit, len(s.orbits))
	for k, v := range s.orbits {
		orbits[k] = v
	}
	s.mu.Unlock()
	out := []Live{}
	if ClockSane(now) {
		c, obs := s.station()
		for _, t := range Catalog {
			o, ok := orbits[t.NORAD]
			if !ok || has(c.Feeds.Hidden, t.NORAD) {
				continue
			}
			r, v, ok := o.ECEF(now)
			if !ok {
				continue
			}
			ri, vi, _ := o.eci(now)
			lat, lon, alt := SubPoint(r)
			l := obs.Look(r, v)
			dop := 0.0
			if len(t.Links) > 0 {
				dop = -l.RangeRate / lightKmS * t.Links[0].FreqMHz * 1e6
			}
			out = append(out, Live{NORAD: t.NORAD, Lat: round(lat, 3), Lon: round(lon, 3), AltKm: round(alt, 1), SpeedKmS: round(vi.norm(), 2),
				Az: round(l.Az, 1), El: round(l.El, 1), RangeKm: round(l.RangeKm, 0), Doppler: round(dop, 0), Sunlit: sunlit(ri, now)})
		}
	}
	s.mu.Lock()
	s.live, s.liveAt = out, now
	s.mu.Unlock()
	return out
}

// Entry is a catalogue row with everything the list needs.
type Entry struct {
	Sat
	Hidden    bool       `json:"hidden"`
	Capture   bool       `json:"capture"`
	Epoch     *time.Time `json:"epoch,omitempty"`
	AgeHours  float64    `json:"age_hours"`
	Freshness string     `json:"freshness"` // fresh, usable, old, none
	Heard     *Heard     `json:"heard,omitempty"`
}

// Entries returns the whole catalogue with data age and listener reports.
func (s *Service) Entries() []Entry {
	c := s.cfg.Get()
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Entry, 0, len(Catalog))
	for _, t := range Catalog {
		e := Entry{Sat: t, Hidden: has(c.Feeds.Hidden, t.NORAD), Capture: has(c.Feeds.Capture, t.NORAD), Freshness: "none"}
		if t.Links == nil {
			e.Links = []Link{}
		}
		if el, ok := s.elements[t.NORAD]; ok {
			ep := el.Epoch
			e.Epoch = &ep
			e.AgeHours = round(now.Sub(ep).Hours(), 1)
			switch d := math.Abs(e.AgeHours) / 24; {
			case d < 3:
				e.Freshness = "fresh"
			case d < 10:
				e.Freshness = "usable"
			default:
				e.Freshness = "old"
			}
		}
		var sum Heard
		for _, name := range t.Amsat {
			if h, ok := s.heard[name]; ok {
				sum.Heard += h.Heard
				sum.Beacon += h.Beacon
				sum.Missed += h.Missed
				if h.LastHours >= 0 && (sum.LastHours == 0 || h.LastHours < sum.LastHours) {
					sum.LastHours = h.LastHours
				}
			}
		}
		if sum.Heard+sum.Beacon+sum.Missed > 0 {
			e.Heard = &sum
		}
		out = append(out, e)
	}
	return out
}

// HeardAt is the time of the last activity report download.
func (s *Service) HeardAt() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.heardAt
}

// TrackPoint is one step of a ground track or a sky path.
type TrackPoint struct {
	T   int64   `json:"t"` // unix seconds
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
	Az  float64 `json:"az"`
	El  float64 `json:"el"`
	Dop float64 `json:"dop"`
}

var errUnknown = errors.New("no orbital data for this satellite")

func (s *Service) points(norad int, from, to time.Time, step time.Duration) ([]TrackPoint, error) {
	s.mu.Lock()
	o := s.orbits[norad]
	s.mu.Unlock()
	if o == nil || !ClockSane(from) {
		return nil, errUnknown
	}
	freq := 0.0
	if t := find(norad); t != nil && len(t.Links) > 0 {
		freq = t.Links[0].FreqMHz
	}
	_, obs := s.station()
	var out []TrackPoint
	for t := from; !t.After(to) && len(out) < 400; t = t.Add(step) {
		r, v, ok := o.ECEF(t)
		if !ok {
			continue
		}
		lat, lon, _ := SubPoint(r)
		l := obs.Look(r, v)
		out = append(out, TrackPoint{T: t.Unix(), Lat: round(lat, 2), Lon: round(lon, 2), Az: round(l.Az, 1), El: round(l.El, 1),
			Dop: round(-l.RangeRate/lightKmS*freq*1e6, 0)})
	}
	return out, nil
}

// GroundTrack covers the last 20 minutes and the next orbit and a bit.
func (s *Service) GroundTrack(norad int) ([]TrackPoint, error) {
	now := time.Now().UTC().Truncate(30 * time.Second)
	return s.points(norad, now.Add(-20*time.Minute), now.Add(110*time.Minute), 30*time.Second)
}

// SkyPath is the arc of one pass from rise to set.
func (s *Service) SkyPath(id string) (*Pass, []TrackPoint, error) {
	for _, p := range s.Upcoming() {
		if p.ID == id {
			step := p.LOS.Sub(p.AOS) / 60
			if step < 5*time.Second {
				step = 5 * time.Second
			}
			pts, err := s.points(p.NORAD, p.AOS, p.LOS.Add(step), step)
			p := p
			return &p, pts, err
		}
	}
	return nil, nil, errors.New("this pass is over or unknown")
}

// ---------- AMSAT listener reports ----------

// Heard sums what listeners around the world reported during the last six days.
type Heard struct {
	Heard     int `json:"heard"`
	Beacon    int `json:"beacon"`
	Missed    int `json:"missed"`
	LastHours int `json:"last_hours"` // about how long ago it was last heard
}

var (
	rowRe  = regexp.MustCompile(`(?s)<tr>\s*<td align="right"><a [^>]*>([^<]{2,40})</a></td>(.*?)</tr>`)
	cellRe = regexp.MustCompile(`(?s)<td width=9 bgcolor="#?([0-9A-Fa-f]{6})">(.*?)</td>`)
	numRe  = regexp.MustCompile(`>(\d{1,4})</a>`)
)

// parseAmsat reads the status chart: 72 two-hour cells per satellite, newest first.
func parseAmsat(page string) map[string]Heard {
	out := map[string]Heard{}
	for _, m := range rowRe.FindAllStringSubmatch(page, 400) {
		name := strings.TrimSpace(html.UnescapeString(m[1]))
		h := Heard{LastHours: -1}
		for i, c := range cellRe.FindAllStringSubmatch(m[2], 100) {
			n := 1
			if v := numRe.FindStringSubmatch(c[2]); v != nil {
				n, _ = strconv.Atoi(v[1])
			}
			switch strings.ToLower(c[1]) {
			case "648fff": // active
				h.Heard += n
				if h.LastHours < 0 {
					h.LastHours = i*2 + 1
				}
			case "ffb000": // telemetry or beacon only
				h.Beacon += n
				if h.LastHours < 0 {
					h.LastHours = i*2 + 1
				}
			case "dc267f":
				h.Missed += n
			}
		}
		out[name] = h
	}
	return out
}

func (s *Service) heardLoop(ctx context.Context) {
	for ctx.Err() == nil {
		wait := 6 * time.Hour
		s.mu.Lock()
		at := s.heardAt
		s.mu.Unlock()
		switch age := time.Since(at); {
		case !ClockSane(time.Now()):
			wait = 20 * time.Second
		case age >= 0 && age < wait:
			wait -= age
		default:
			page, err := httpGet("https://www.amsat.org/status/", 3<<20)
			rows := map[string]Heard{}
			if err == nil {
				rows = parseAmsat(string(page))
			}
			if len(rows) < 10 {
				s.orch.Log.Add("AMSAT activity reports: not available, trying again later")
				wait = 30 * time.Minute
				break
			}
			s.mu.Lock()
			s.heard, s.heardAt = rows, time.Now().UTC()
			s.mu.Unlock()
			s.save()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

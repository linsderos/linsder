package store

import (
	"math"
	"sort"
	"time"
)

// TrailPoint is one step of an aircraft's path.
type TrailPoint struct {
	T   int64   `json:"t"`
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
	Alt int     `json:"alt"`
}

// Seen is one aircraft heard today, kept after it has left.
type Seen struct {
	Hex     string    `json:"hex"`
	Flight  string    `json:"flight"`
	First   time.Time `json:"first"`
	Last    time.Time `json:"last"`
	MaxAlt  int       `json:"max_alt"`
	MinDist float64   `json:"min_dist"`
	MaxDist float64   `json:"max_dist"`
}

const (
	trailMax  = 180
	trailKeep = 12 * time.Minute
	seenMax   = 400
	// 1090 MHz follows the line of sight; anything farther is a decoding error.
	maxPlausibleKm = 550
)

type tracks struct {
	trails  map[string][]TrailPoint
	seen    map[string]*Seen
	seenDay int
	days    []*rangeDay // oldest first
	dirty   *rangeDay   // not saved yet
	saved   time.Time
}

// follow updates trails, today's list and range from fresh aircraft. s.mu is held.
func (s *Store) follow(list []Aircraft, now time.Time) {
	if now.Year() < 2026 {
		return // the clock is not set yet
	}
	if d := now.YearDay(); d != s.tr.seenDay {
		s.tr.seenDay, s.tr.seen = d, map[string]*Seen{}
	}
	for _, a := range list {
		if now.Sub(a.SeenAt) > 30*time.Second {
			continue
		}
		e := s.tr.seen[a.Hex]
		if e == nil {
			if len(s.tr.seen) >= seenMax {
				s.dropOldest()
			}
			e = &Seen{Hex: a.Hex, First: now}
			s.tr.seen[a.Hex] = e
		}
		e.Last = now
		if a.Flight != "" {
			e.Flight = a.Flight
		}
		if a.AltFt > e.MaxAlt {
			e.MaxAlt = a.AltFt
		}
		if a.Lat == nil || a.Lon == nil {
			continue
		}
		if a.DistKm > 0 && a.DistKm < maxPlausibleKm {
			if e.MinDist == 0 || a.DistKm < e.MinDist {
				e.MinDist = a.DistKm
			}
			e.MaxDist = math.Max(e.MaxDist, a.DistKm)
		}
		t := s.tr.trails[a.Hex]
		p := TrailPoint{T: now.Unix(), Lat: math.Round(*a.Lat*1e4) / 1e4, Lon: math.Round(*a.Lon*1e4) / 1e4, Alt: a.AltFt}
		if n := len(t); n > 0 {
			l := t[n-1]
			moved := math.Hypot((p.Lat-l.Lat)*111, (p.Lon-l.Lon)*111*math.Cos(p.Lat*math.Pi/180))
			if moved < 0.3 && p.T-l.T < 20 || p.T == l.T {
				continue
			}
		}
		if now.Year() >= 2026 { // not before the network has set a clock that started in the past
			day := s.rangeToday(now)
			if s.tr.dirty != nil && s.tr.dirty != day { // midnight: close the day before
				_ = s.saveRange(s.tr.dirty)
			}
			day.add(a, now)
			s.tr.dirty = day
		}
		if t = append(t, p); len(t) > trailMax {
			t = t[len(t)-trailMax:]
		}
		s.tr.trails[a.Hex] = t
	}
	for k, t := range s.tr.trails {
		if now.Unix()-t[len(t)-1].T > int64(trailKeep/time.Second) {
			delete(s.tr.trails, k)
		}
	}
	if s.tr.dirty != nil && now.Sub(s.tr.saved) > 10*time.Minute { // spare the USB stick
		if s.saveRange(s.tr.dirty) == nil {
			s.tr.dirty = nil
		}
		s.tr.saved = now
	}
}

// Flush saves what is only written now and then. Call it when the program ends.
func (s *Store) Flush() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tr.dirty != nil && s.saveRange(s.tr.dirty) == nil {
		s.tr.dirty = nil
	}
}

func (s *Store) dropOldest() {
	var k string
	var t time.Time
	for h, e := range s.tr.seen {
		if k == "" || e.Last.Before(t) {
			k, t = h, e.Last
		}
	}
	delete(s.tr.seen, k)
}

// AirDetail is what the aircraft page loads next to the live list.
type AirDetail struct {
	Trails map[string][]TrailPoint `json:"trails"`
	Seen   []Seen                  `json:"seen"`
}

func (s *Store) AirDetail() AirDetail {
	s.mu.RLock()
	defer s.mu.RUnlock()
	d := AirDetail{Trails: make(map[string][]TrailPoint, len(s.tr.trails)), Seen: make([]Seen, 0, len(s.tr.seen))}
	for k, t := range s.tr.trails {
		d.Trails[k] = append([]TrailPoint(nil), t...)
	}
	for _, e := range s.tr.seen {
		d.Seen = append(d.Seen, *e)
	}
	sort.Slice(d.Seen, func(i, j int) bool { return d.Seen[i].Last.After(d.Seen[j].Last) })
	return d
}

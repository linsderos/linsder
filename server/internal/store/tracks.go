package store

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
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

// Coverage is the farthest position heard in each 10° sector, in km.
type Coverage struct {
	Since   time.Time   `json:"since"`
	Sectors [36]float64 `json:"sectors"`
	Best    float64     `json:"best"`
	BestHex string      `json:"best_flight"`
	BestAt  *time.Time  `json:"best_at,omitempty"`
}

const (
	trailMax  = 180
	trailKeep = 12 * time.Minute
	seenMax   = 400
	// 1090 MHz follows the line of sight; anything farther is a decoding error.
	maxPlausibleKm = 550
)

type tracks struct {
	trails   map[string][]TrailPoint
	seen     map[string]*Seen
	seenDay  int
	coverage Coverage
	dirty    bool
	saved    time.Time
}

func (s *Store) coveragePath() string { return filepath.Join(s.dbDir, "coverage.json") }

func (s *Store) loadCoverage() {
	s.tr = tracks{trails: map[string][]TrailPoint{}, seen: map[string]*Seen{}}
	if raw, err := os.ReadFile(s.coveragePath()); err == nil {
		_ = json.Unmarshal(raw, &s.tr.coverage)
	}
	if s.tr.coverage.Since.Year() < 2026 {
		s.tr.coverage = Coverage{}
	}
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
			c := &s.tr.coverage
			if c.Since.IsZero() {
				c.Since = now
			}
			if i := int(a.Bearing/10) % 36; i >= 0 && a.DistKm > c.Sectors[i] {
				c.Sectors[i] = math.Round(a.DistKm*10) / 10
				s.tr.dirty = true
			}
			if a.DistKm > c.Best {
				t := now
				c.Best, c.BestHex, c.BestAt = math.Round(a.DistKm*10)/10, e.Flight, &t
				if c.BestHex == "" {
					c.BestHex = a.Hex
				}
			}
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
	if s.tr.dirty && now.Sub(s.tr.saved) > 5*time.Minute { // spare the USB stick
		s.tr.dirty, s.tr.saved = false, now
		if raw, err := json.Marshal(s.tr.coverage); err == nil {
			tmp := s.coveragePath() + ".tmp"
			if os.WriteFile(tmp, raw, 0o644) == nil {
				_ = os.Rename(tmp, s.coveragePath())
			}
		}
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
	Trails   map[string][]TrailPoint `json:"trails"`
	Seen     []Seen                  `json:"seen"`
	Coverage Coverage                `json:"coverage"`
}

func (s *Store) AirDetail() AirDetail {
	s.mu.RLock()
	defer s.mu.RUnlock()
	d := AirDetail{Trails: make(map[string][]TrailPoint, len(s.tr.trails)), Seen: make([]Seen, 0, len(s.tr.seen)), Coverage: s.tr.coverage}
	for k, t := range s.tr.trails {
		d.Trails[k] = append([]TrailPoint(nil), t...)
	}
	for _, e := range s.tr.seen {
		d.Seen = append(d.Seen, *e)
	}
	sort.Slice(d.Seen, func(i, j int) bool { return d.Seen[i].Last.After(d.Seen[j].Last) })
	return d
}

// ResetCoverage starts the range record again (after moving the antenna).
func (s *Store) ResetCoverage() {
	s.mu.Lock()
	s.tr.coverage = Coverage{Since: time.Now().UTC()}
	s.tr.dirty = false
	s.mu.Unlock()
	_ = os.Remove(s.coveragePath())
}

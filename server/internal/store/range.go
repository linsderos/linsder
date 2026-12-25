package store

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Reception range. Each UTC day is kept on its own, so a record from before the antenna was moved
// goes away by itself after RangeDays days.

const (
	RangeDays = 30
	sectors   = 36 // of 10° each, the first one starts at north
	noAngle   = 90
)

// rings are the outer edges of the distance steps in km. They get wider with distance.
var rings = [...]float64{5, 10, 15, 20, 25, 30, 40, 50, 60, 80, 100, 125, 150, 200, 250, 300, 400, maxPlausibleKm}

type rangeDay struct {
	Day        string                   `json:"day"`
	Far        [sectors]float64         `json:"far"`   // farthest position, km
	Alt        [sectors]int             `json:"alt"`   // height of that aircraft, ft
	Low        [sectors]float64         `json:"low"`   // lowest angle above the horizon, 90 = none
	Cells      [sectors][len(rings)]int `json:"cells"` // positions, counted about every 20 s
	Level      [len(rings)]float64      `json:"level"` // sum of the signal levels, dB
	LevelN     [len(rings)]int          `json:"level_n"`
	Best       float64                  `json:"best"`
	BestFlight string                   `json:"best_flight"`
	BestAt     *time.Time               `json:"best_at,omitempty"`
}

func newRangeDay(day string) *rangeDay {
	d := &rangeDay{Day: day}
	for i := range d.Low {
		d.Low[i] = noAngle
	}
	return d
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }

// horizonKm is how far away an aircraft at this height comes above the radio horizon.
func horizonKm(altFt int) float64 { return 4.12 * (math.Sqrt(float64(altFt)*0.3048) + math.Sqrt(10)) }

func (d *rangeDay) add(a Aircraft, now time.Time) {
	if a.OnGround || a.DistKm <= 0 || a.DistKm >= maxPlausibleKm {
		return
	}
	i := (int(a.Bearing/10)%sectors + sectors) % sectors
	r := sort.SearchFloat64s(rings[:], a.DistKm)
	d.Cells[i][r]++
	if a.RSSI < 0 {
		d.Level[r] = round1(d.Level[r] + a.RSSI)
		d.LevelN[r]++
	}
	if a.DistKm > d.Far[i] {
		d.Far[i], d.Alt[i] = round1(a.DistKm), a.AltFt
	}
	if a.AltFt > 0 {
		km := float64(a.AltFt)*0.0003048 - a.DistKm*a.DistKm/12742
		d.Low[i] = math.Min(d.Low[i], round1(math.Atan2(km, a.DistKm)*180/math.Pi))
	}
	if a.DistKm > d.Best {
		d.Best, d.BestFlight, d.BestAt = round1(a.DistKm), a.Flight, &now
		if d.BestFlight == "" {
			d.BestFlight = strings.ToUpper(a.Hex)
		}
	}
}

func (d *rangeDay) merge(o *rangeDay) {
	for i := range d.Far {
		if o.Far[i] > d.Far[i] {
			d.Far[i], d.Alt[i] = o.Far[i], o.Alt[i]
		}
		d.Low[i] = math.Min(d.Low[i], o.Low[i])
		for r := range rings {
			d.Cells[i][r] += o.Cells[i][r]
		}
	}
	for r := range rings {
		d.Level[r] += o.Level[r]
		d.LevelN[r] += o.LevelN[r]
	}
	if o.Best > d.Best {
		d.Best, d.BestFlight, d.BestAt = o.Best, o.BestFlight, o.BestAt
	}
}

func (d *rangeDay) count() (n int) {
	for i := range d.Cells {
		for _, c := range d.Cells[i] {
			n += c
		}
	}
	return
}

// within gives the distance that holds this share of the positions, for sectors from up to before to.
func (d *rangeDay) within(share float64, from, to int) float64 {
	var sum [len(rings)]int
	n, top := 0, 0.0
	for i := from; i < to; i++ {
		s := (i + sectors) % sectors
		top = math.Max(top, d.Far[s])
		for r, c := range d.Cells[s] {
			sum[r] += c
			n += c
		}
	}
	want, low := share*float64(n), 0.0
	for r, c := range sum {
		if c > 0 && float64(c) >= want {
			return round1(math.Min(top, low+(rings[r]-low)*want/float64(c)))
		}
		want -= float64(c)
		low = rings[r]
	}
	return 0
}

/* ---------- files: one small one per day ---------- */

func (s *Store) rangeDir() string { return filepath.Join(s.dbDir, "range") }

func (s *Store) loadRange() {
	files, _ := filepath.Glob(filepath.Join(s.rangeDir(), "20??-??-??.json"))
	sort.Strings(files)
	for _, f := range files {
		d := newRangeDay("")
		raw, err := os.ReadFile(f)
		if err != nil || json.Unmarshal(raw, d) != nil || d.Day+".json" != filepath.Base(f) {
			continue
		}
		s.tr.days = append(s.tr.days, d)
	}
	// Up to version 1.0.1 there was one record without counts.
	var old struct {
		Sectors [sectors]float64 `json:"sectors"`
		Best    float64          `json:"best"`
		Flight  string           `json:"best_flight"`
		At      *time.Time       `json:"best_at"`
	}
	path := filepath.Join(s.dbDir, "coverage.json")
	if raw, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(raw, &old) == nil && old.At != nil && old.At.Year() >= 2026 {
			d := newRangeDay(old.At.UTC().Format(time.DateOnly))
			d.Far, d.Best, d.BestFlight, d.BestAt = old.Sectors, old.Best, old.Flight, old.At
			t := s.rangeToday(*old.At)
			t.merge(d)
			if s.saveRange(t) != nil {
				return
			}
		}
		_ = os.Remove(path)
	}
}

// rangeToday gives the record of the day, and drops those that are too old. s.mu is held.
func (s *Store) rangeToday(now time.Time) *rangeDay {
	day := now.UTC().Format(time.DateOnly)
	for _, d := range s.tr.days {
		if d.Day == day {
			return d
		}
	}
	d := newRangeDay(day)
	s.tr.days = append(s.tr.days, d)
	sort.Slice(s.tr.days, func(i, j int) bool { return s.tr.days[i].Day < s.tr.days[j].Day })
	oldest := now.UTC().AddDate(0, 0, 1-RangeDays).Format(time.DateOnly)
	for len(s.tr.days) > 1 && s.tr.days[0].Day < oldest {
		_ = os.Remove(filepath.Join(s.rangeDir(), s.tr.days[0].Day+".json"))
		s.tr.days = s.tr.days[1:]
	}
	return d
}

func (s *Store) saveRange(d *rangeDay) error {
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.rangeDir(), 0o755); err != nil {
		return err
	}
	path := filepath.Join(s.rangeDir(), d.Day+".json")
	if err := os.WriteFile(path+".tmp", raw, 0o644); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// ForgetRange is for a station that moved to another place: old distances are wrong there.
func (s *Store) ForgetRange() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tr.days, s.tr.dirty = nil, nil
	_ = os.RemoveAll(s.rangeDir())
}

/* ---------- report ---------- */

type Finding struct {
	Kind string `json:"kind"` // good, fair, warn, none
	Text string `json:"text"`
}

type RangeDirection struct {
	Name      string   `json:"name"`
	Far       float64  `json:"far"`
	Typical   float64  `json:"typical"`
	Low       *float64 `json:"low,omitempty"`
	Positions int      `json:"positions"`
}

type RangeLevel struct {
	Km float64 `json:"km"`
	DB float64 `json:"db"`
	N  int     `json:"n"`
}

type RangePerDay struct {
	Day       string  `json:"day"`
	Best      float64 `json:"best"`
	Positions int     `json:"positions"`
}

type RangeReport struct {
	Since      string                   `json:"since,omitempty"`
	Best       float64                  `json:"best"`
	BestFlight string                   `json:"best_flight,omitempty"`
	BestAt     *time.Time               `json:"best_at,omitempty"`
	Typical    float64                  `json:"typical"` // 9 of 10 positions are closer
	Low        *float64                 `json:"low,omitempty"`
	Positions  int                      `json:"positions"`
	Far        [sectors]float64         `json:"far"`
	Rings      []float64                `json:"rings"`
	Cells      [sectors][len(rings)]int `json:"cells"`
	Directions []RangeDirection         `json:"directions"`
	Levels     []RangeLevel             `json:"levels"`
	Days       []RangePerDay            `json:"days"`
	Findings   []Finding                `json:"findings"`
}

var directionNames = [8]string{"North", "North-east", "East", "South-east", "South", "South-west", "West", "North-west"}

// Range sums up the last days, today included.
func (s *Store) Range(days int, acarsKm float64) RangeReport {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return rangeReport(s.tr.days, days, time.Now().UTC(), acarsKm)
}

func rangeReport(all []*rangeDay, days int, now time.Time, acarsKm float64) RangeReport {
	from, today := now.AddDate(0, 0, 1-days).Format(time.DateOnly), now.Format(time.DateOnly)
	sum := newRangeDay("")
	rep := RangeReport{Rings: rings[:], Directions: []RangeDirection{}, Levels: []RangeLevel{}, Days: []RangePerDay{}, Findings: []Finding{}}
	for _, d := range all {
		if d.Day < from || d.Day > today {
			continue
		}
		if rep.Since == "" {
			rep.Since = d.Day
		}
		sum.merge(d)
		rep.Days = append(rep.Days, RangePerDay{d.Day, d.Best, d.count()})
	}
	rep.Best, rep.BestFlight, rep.BestAt, rep.Far, rep.Cells = sum.Best, sum.BestFlight, sum.BestAt, sum.Far, sum.Cells
	rep.Positions, rep.Typical = sum.count(), sum.within(0.9, 0, sectors)
	rep.Low = lowest(sum, 0, sectors)
	for k, name := range directionNames {
		// Nine half sectors make 45°; whole 10° sectors are shared out so that each belongs to one direction.
		a, b := (k*9+1)/2-2, ((k+1)*9+1)/2-2
		d := RangeDirection{Name: name, Typical: sum.within(0.9, a, b), Low: lowest(sum, a, b)}
		for i := a; i < b; i++ {
			q := (i + sectors) % sectors
			d.Far = math.Max(d.Far, sum.Far[q])
			for _, c := range sum.Cells[q] {
				d.Positions += c
			}
		}
		rep.Directions = append(rep.Directions, d)
	}
	low := 0.0
	for r, n := range sum.LevelN {
		if n >= 5 {
			rep.Levels = append(rep.Levels, RangeLevel{(low + rings[r]) / 2, round1(sum.Level[r] / float64(n)), n})
		}
		low = rings[r]
	}
	rep.Findings = rep.explain(sum, today, acarsKm)
	return rep
}

func lowest(d *rangeDay, a, b int) *float64 {
	v := float64(noAngle)
	for i := a; i < b; i++ {
		v = math.Min(v, d.Low[(i+sectors)%sectors])
	}
	if v == noAngle {
		return nil
	}
	return &v
}

func km(v float64) string { return fmt.Sprintf("%.0f km", v) }

// explain says what limits the range and what would help.
func (rep RangeReport) explain(sum *rangeDay, today string, acarsKm float64) []Finding {
	out := []Finding{}
	add := func(kind, format string, a ...any) { out = append(out, Finding{kind, fmt.Sprintf(format, a...)}) }
	// ACARS comes over the same antenna on 131 MHz. If it arrives from much farther away,
	// neither the horizon nor the height of the antenna is what limits ADS-B.
	lossy := rep.Best > 0 && acarsKm > 100 && acarsKm > 2.5*rep.Best
	if lossy {
		add("warn", "ADS-B on 1090 MHz reaches only %s, but ACARS messages on 131 MHz came from up to %s away. So the horizon is not the limit: something weakens 1090 MHz. Usual causes are an antenna made for lower frequencies, a long thin cable, or walls and windows in between.", km(rep.Best), km(acarsKm))
	}
	if rep.Positions < 100 {
		if rep.Positions == 0 && rep.Best > 0 {
			add("none", "Positions are counted from now on. An hour of listening on 1090 MHz gives a first picture.")
		} else if rep.Best > 0 {
			add("none", "Only %d positions were counted so far. An hour of listening on 1090 MHz gives a first picture.", rep.Positions)
		}
		return out
	}

	// How much of the way to the horizon is reached? The horizon depends on the aircraft's height.
	share, at := 0.0, 0
	for i, far := range sum.Far {
		if sum.Alt[i] > 0 {
			if v := far / horizonKm(sum.Alt[i]); v > share {
				share, at = v, i
			}
		}
	}
	if share > 0 {
		alt, horizon := sum.Alt[at], horizonKm(sum.Alt[at])
		high := fmt.Sprintf("%d ft", alt/100*100)
		if alt >= 1000 {
			high = fmt.Sprintf("%d,000 ft", (alt+500)/1000)
		}
		h := fmt.Sprintf("An aircraft at %s stays above the horizon up to %s away.", high, km(horizon))
		p := math.Min(100, math.Round(share*100))
		switch {
		case lossy:
			add("none", "%s The station reaches %.0f%% of that.", h, p)
		case share < 0.3:
			add("warn", "%s The station reaches %.0f%% of that. Most often the antenna sees too little of the sky or is not made for 1090 MHz. A place outdoors, high and with a clear view, helps most.", h, p)
		case share < 0.7:
			add("fair", "%s The station reaches %.0f%% of that. A higher or clearer place for the antenna would add range.", h, p)
		default:
			add("good", "%s The station reaches %.0f%% of that. Only a higher antenna would add range.", h, p)
		}
	}

	// Signal of near aircraft: too weak points to the antenna or cable, too strong to the gain.
	near, n := 0.0, 0
	for r, edge := range rings {
		if edge <= 25 {
			near, n = near+sum.Level[r], n+sum.LevelN[r]
		}
	}
	if n >= 30 {
		switch near /= float64(n); {
		case near < -20:
			add("warn", "Even aircraft within 25 km are weak, %.0f dB on average. Check the antenna, its cable and the plugs, or raise the gain.", near)
		case near > -4:
			add("warn", "Aircraft within 25 km are too strong, %.0f dB on average, and drown out the far ones. Lower the gain.", near)
		default:
			add("good", "Aircraft within 25 km arrive with a healthy %.0f dB on average.", near)
		}
	}

	// Directions
	var best, weak *RangeDirection
	var silent []string
	for i := range rep.Directions {
		d := &rep.Directions[i]
		if d.Far == 0 {
			silent = append(silent, strings.ToLower(d.Name))
			continue
		}
		if best == nil || d.Far > best.Far {
			best = d
		}
		if d.Positions >= 20 && (weak == nil || d.Far < weak.Far) {
			weak = d
		}
	}
	if best != nil && weak != nil && weak.Far < 0.6*best.Far {
		text := fmt.Sprintf("The %s is the weakest side: %s, against %s towards the %s.", strings.ToLower(weak.Name), km(weak.Far), km(best.Far), strings.ToLower(best.Name))
		if weak.Low != nil && best.Low != nil && *weak.Low > *best.Low+5 {
			text += fmt.Sprintf(" Aircraft there are heard only from %.0f° above the horizon, so something may stand in the way.", *weak.Low)
		}
		add("fair", "%s", text)
	} else if best != nil && weak != nil && len(silent) == 0 {
		add("good", "The range is similar on all sides.")
	}
	if len(silent) > 0 {
		add("none", "Nothing was heard towards the %s. The view is blocked there, or no aircraft fly there.", strings.Join(silent, ", "))
	}

	// A change against the days before shows what moving the antenna did.
	var sumBest float64
	var before, now int
	var todayBest float64
	for _, d := range rep.Days {
		if d.Day == today {
			now, todayBest = d.Positions, d.Best
		} else if d.Positions >= 100 {
			sumBest, before = sumBest+d.Best, before+1
		}
	}
	if before > 0 && now >= 100 {
		avg := sumBest / float64(before)
		if todayBest > 1.25*avg {
			add("good", "Today reaches %s, more than the %s of the days before.", km(todayBest), km(avg))
		} else if todayBest < 0.75*avg {
			add("warn", "Today reaches only %s, against %s on the days before. Has the antenna been moved, or is a plug loose?", km(todayBest), km(avg))
		}
	}
	return out
}

package sats

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	satellite "github.com/joshuaferrara/go-satellite"
)

const (
	earthA     = 6378.137 // WGS84 equatorial radius, km
	earthF     = 1 / 298.257223563
	earthOmega = 7.2921150e-5 // rad/s
	lightKmS   = 299792.458
	rad        = math.Pi / 180
)

type vec [3]float64

func (a vec) sub(b vec) vec            { return vec{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }
func (a vec) dot(b vec) float64        { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func (a vec) norm() float64            { return math.Sqrt(a.dot(a)) }
func (a vec) add(b vec, k float64) vec { return vec{a[0] + k*b[0], a[1] + k*b[1], a[2] + k*b[2]} }

// Observer is a ground station in Earth-fixed coordinates.
type Observer struct {
	Lat, Lon float64 // degrees
	pos      vec
	east     vec
	north    vec
	up       vec
}

func NewObserver(latDeg, lonDeg, altKm float64) Observer {
	la, lo := latDeg*rad, lonDeg*rad
	sl, cl, so, co := math.Sin(la), math.Cos(la), math.Sin(lo), math.Cos(lo)
	e2 := earthF * (2 - earthF)
	n := earthA / math.Sqrt(1-e2*sl*sl)
	return Observer{Lat: latDeg, Lon: lonDeg,
		pos:   vec{(n + altKm) * cl * co, (n + altKm) * cl * so, (n*(1-e2) + altKm) * sl},
		east:  vec{-so, co, 0},
		north: vec{-sl * co, -sl * so, cl},
		up:    vec{cl * co, cl * so, sl},
	}
}

// Look is where a satellite stands in the observer's sky.
type Look struct {
	Az, El    float64 // degrees
	RangeKm   float64
	RangeRate float64 // km/s, positive = moving away
}

func (o Observer) Look(r, v vec) Look {
	d := r.sub(o.pos)
	rng := d.norm()
	e, n, u := d.dot(o.east), d.dot(o.north), d.dot(o.up)
	az := math.Atan2(e, n) / rad
	if az < 0 {
		az += 360
	}
	return Look{Az: az, El: math.Asin(u/rng) / rad, RangeKm: rng, RangeRate: d.dot(v) / rng}
}

// Orbit wraps SGP4 with validated input, sub-second time and Earth-fixed output.
type Orbit struct {
	sat   satellite.Satellite
	Epoch time.Time
	// The library drops the fraction of the epoch's second (up to ~7 km along track),
	// so queries are shifted by the same amount.
	frac time.Duration
}

func checksum(line string) int {
	sum := 0
	for _, c := range line[:68] {
		switch {
		case c >= '0' && c <= '9':
			sum += int(c - '0')
		case c == '-':
			sum++
		}
	}
	return sum % 10
}

// ChecksumOK reports whether both lines carry the right check digit.
func ChecksumOK(l1, l2 string) bool {
	return len(l1) >= 69 && len(l2) >= 69 &&
		int(l1[68]-'0') == checksum(l1) && int(l2[68]-'0') == checksum(l2)
}

// NewOrbit validates every numeric field first: the SGP4 library ends the whole
// program when a field does not parse.
func NewOrbit(l1, l2 string) (*Orbit, error) {
	if len(l1) < 68 || len(l2) < 68 || l1[:2] != "1 " || l2[:2] != "2 " {
		return nil, errors.New("not a two-line element set")
	}
	for i := 0; i < len(l1); i++ {
		if l1[i] < 32 || l1[i] > 126 {
			return nil, errors.New("line 1 has invalid characters")
		}
	}
	for i := 0; i < len(l2); i++ {
		if l2[i] < 32 || l2[i] > 126 {
			return nil, errors.New("line 2 has invalid characters")
		}
	}
	squash := func(s string) string { return strings.Replace(s, " ", "", 2) }
	if _, err := strconv.ParseInt(strings.TrimSpace(l1[2:7]), 10, 0); err != nil {
		return nil, errors.New("bad catalogue number")
	}
	yy, err := strconv.ParseInt(l1[18:20], 10, 0)
	if err != nil {
		return nil, errors.New("bad epoch year")
	}
	nums := []struct {
		name, text string
		lo, hi     float64
	}{
		{"epoch day", l1[20:32], 1, 367},
		{"ndot", squash(l1[33:43]), -1e3, 1e3},
		{"nddot", squash(l1[44:45] + "." + l1[45:50] + "e" + l1[50:52]), -1e10, 1e10},
		{"bstar", squash(l1[53:54] + "." + l1[54:59] + "e" + l1[59:61]), -1e10, 1e10},
		{"inclination", squash(l2[8:16]), 0, 180},
		{"node", squash(l2[17:25]), 0, 360},
		{"eccentricity", "." + l2[26:33], 0, 1},
		{"perigee", squash(l2[34:42]), 0, 360},
		{"anomaly", squash(l2[43:51]), 0, 360},
		{"mean motion", squash(l2[52:63]), 0.05, 18},
	}
	var day float64
	for i, n := range nums {
		v, err := strconv.ParseFloat(n.text, 64)
		if err != nil || math.IsNaN(v) || v < n.lo || v > n.hi {
			return nil, fmt.Errorf("bad %s", n.name)
		}
		if i == 0 {
			day = v
		}
	}
	year := int(yy) + 2000
	if yy >= 57 {
		year = int(yy) + 1900
	}
	// Same steps as the library's days2mdhms, so the dropped fraction is exactly its own.
	whole := math.Floor(day)
	hr := (day - whole) * 24
	min := (hr - math.Floor(hr)) * 60
	sec := (min - math.Floor(min)) * 60
	frac := time.Duration((sec - math.Floor(sec)) * float64(time.Second))
	epoch := time.Date(year, 1, int(whole), int(hr), int(min), int(sec), 0, time.UTC).Add(frac)
	return &Orbit{sat: satellite.TLEToSat(l1, l2, satellite.GravityWGS72), Epoch: epoch, frac: frac}, nil
}

func julian(t time.Time) float64 { return float64(t.UnixNano())/86400e9 + 2440587.5 }

// gmst is Greenwich mean sidereal time in radians.
func gmst(t time.Time) float64 {
	T := (julian(t) - 2451545.0) / 36525
	s := 67310.54841 + (876600*3600+8640184.812866)*T + 0.093104*T*T - 6.2e-6*T*T*T
	g := math.Mod(s*2*math.Pi/86400, 2*math.Pi)
	if g < 0 {
		g += 2 * math.Pi
	}
	return g
}

// eci returns inertial (TEME) position km and velocity km/s.
func (o *Orbit) eci(t time.Time) (vec, vec, bool) {
	q := t.UTC().Add(-o.frac)
	whole := q.Truncate(time.Second)
	dt := q.Sub(whole).Seconds()
	p, v := satellite.Propagate(o.sat, whole.Year(), int(whole.Month()), whole.Day(), whole.Hour(), whole.Minute(), whole.Second())
	r, w := vec{p.X, p.Y, p.Z}, vec{v.X, v.Y, v.Z}
	n := r.norm()
	if math.IsNaN(n) || n < 6400 || n > 1e6 {
		return r, w, false
	}
	acc := -398600.4418 / (n * n * n)
	r2 := r.add(w, dt).add(r, 0.5*acc*dt*dt)
	return r2, w.add(r, acc*dt), true
}

// ECEF returns Earth-fixed position km and velocity km/s.
func (o *Orbit) ECEF(t time.Time) (vec, vec, bool) {
	r, v, ok := o.eci(t)
	if !ok {
		return r, v, false
	}
	g := gmst(t)
	c, s := math.Cos(g), math.Sin(g)
	rf := vec{c*r[0] + s*r[1], -s*r[0] + c*r[1], r[2]}
	vf := vec{c*v[0] + s*v[1] + earthOmega*rf[1], -s*v[0] + c*v[1] - earthOmega*rf[0], v[2]}
	return rf, vf, true
}

// SubPoint converts an Earth-fixed position to geodetic latitude, longitude and height.
func SubPoint(r vec) (lat, lon, altKm float64) {
	e2 := earthF * (2 - earthF)
	p := math.Hypot(r[0], r[1])
	la := math.Atan2(r[2], p*(1-e2))
	var n float64
	for i := 0; i < 5; i++ {
		s := math.Sin(la)
		n = earthA / math.Sqrt(1-e2*s*s)
		la = math.Atan2(r[2]+n*e2*s, p)
	}
	if math.Abs(la) < 80*rad {
		altKm = p/math.Cos(la) - n
	} else {
		altKm = r[2]/math.Sin(la) - n*(1-e2)
	}
	return la / rad, math.Atan2(r[1], r[0]) / rad, altKm
}

// Look is the satellite's place in the observer's sky at t.
func (o *Orbit) Look(obs Observer, t time.Time) (Look, bool) {
	r, v, ok := o.ECEF(t)
	if !ok {
		return Look{}, false
	}
	return obs.Look(r, v), true
}

func (o *Orbit) el(obs Observer, t time.Time) float64 {
	l, ok := o.Look(obs, t)
	if !ok {
		return -90
	}
	return l.El
}

// cross finds the horizon crossing between a and b (one is up, the other down).
func (o *Orbit) cross(obs Observer, a, b time.Time) time.Time {
	upA := o.el(obs, a) > 0
	for b.Sub(a) > 200*time.Millisecond {
		m := a.Add(b.Sub(a) / 2)
		if (o.el(obs, m) > 0) == upA {
			a = m
		} else {
			b = m
		}
	}
	return a
}

// peak finds the highest elevation between a and b.
func (o *Orbit) peak(obs Observer, a, b time.Time) (time.Time, float64) {
	for b.Sub(a) > time.Second {
		third := b.Sub(a) / 3
		m1, m2 := a.Add(third), b.Add(-third)
		if o.el(obs, m1) < o.el(obs, m2) {
			a = m1
		} else {
			b = m2
		}
	}
	m := a.Add(b.Sub(a) / 2)
	return m, o.el(obs, m)
}

// Passes lists passes over the observer that are in progress at `from` or start
// within `hours`. It steps once a minute and refines the edges, which keeps the
// cost low on small computers.
func (o *Orbit) Passes(obs Observer, from time.Time, hours int) []Pass {
	const step = time.Minute
	start := from
	if o.el(obs, start) > 0 { // back up to the rise of a pass already running
		for i := 0; i < 40 && o.el(obs, start) > 0; i++ {
			start = start.Add(-step)
		}
	}
	end := from.Add(time.Duration(hours) * time.Hour)
	var out []Pass
	add := func(aos, los time.Time) {
		tca, max := o.peak(obs, aos, los)
		if max < 0.5 { // skims the horizon: nothing to see or hear
			return
		}
		a, _ := o.Look(obs, aos)
		l, _ := o.Look(obs, los)
		m, _ := o.Look(obs, tca)
		out = append(out, Pass{AOS: aos, LOS: los, TCA: tca, MaxEl: max, AzAOS: a.Az, AzLOS: l.Az, AzMax: m.Az})
	}
	prev, prev2 := o.el(obs, start), -90.0
	var aos time.Time
	up := false
	if prev > 0 { // never sets in the look-back window (high orbit)
		aos, up = start, true
	}
	for t := start.Add(step); ; t = t.Add(step) {
		e := o.el(obs, t)
		switch {
		case !up && e > 0:
			aos, up = o.cross(obs, t.Add(-step), t), true
		case up && e <= 0:
			add(aos, o.cross(obs, t.Add(-step), t))
			up = false
		case !up && prev > prev2 && prev > e && prev > -3: // brief pass between two steps
			if tp, m := o.peak(obs, t.Add(-2*step), t); m > 0 {
				add(o.cross(obs, t.Add(-2*step), tp), o.cross(obs, tp, t))
			}
		}
		prev2, prev = prev, e
		if t.After(end) && (!up || t.After(end.Add(3*time.Hour))) {
			break
		}
	}
	return out
}

// ShiftTLE moves an element set by whole days while keeping the ground track:
// the epoch moves by `days` and the node turns with the extra sidereal rotation.
// SatDump dates Meteor scan lines with the computer's day at decode time, so a
// pass decoded after Moscow midnight is dated one day late; giving it elements
// shifted by the same day puts every line back over the right ground.
func ShiftTLE(l1, l2 string, days int) (string, string, error) {
	o, err := NewOrbit(l1, l2)
	if err != nil {
		return "", "", err
	}
	if days == 0 {
		return l1, l2, nil
	}
	ep := o.Epoch.AddDate(0, 0, days)
	turn := (gmst(o.Epoch.AddDate(0, 0, days)) - gmst(o.Epoch)) / rad
	node, _ := strconv.ParseFloat(strings.TrimSpace(l2[17:25]), 64)
	node = math.Mod(math.Mod(node+turn, 360)+360, 360)
	n1 := l1[:18] + tleEpoch(ep) + l1[32:68]
	n2 := l2[:17] + fmt.Sprintf("%8.4f", node) + l2[25:68]
	if len(fmt.Sprintf("%8.4f", node)) != 8 {
		n2 = l2[:17] + "  0.0000" + l2[25:68]
	}
	return n1 + strconv.Itoa(checksum(n1+"0")), n2 + strconv.Itoa(checksum(n2+"0")), nil
}

func tleEpoch(t time.Time) string {
	t = t.UTC()
	jan1 := time.Date(t.Year(), 1, 1, 0, 0, 0, 0, time.UTC)
	return fmt.Sprintf("%02d%012.8f", t.Year()%100, t.Sub(jan1).Hours()/24+1)
}

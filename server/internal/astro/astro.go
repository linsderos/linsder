// Package astro computes the sun, the moon and sky events without any download.
// Positions follow J. Meeus, "Astronomical Algorithms": the sun to about 0.003°,
// the moon to about 0.003°.
package astro

import (
	"math"
	"time"
)

const (
	rad     = math.Pi / 180
	au      = 149597870.7
	rEarth  = 6378.137
	rMoon   = 1737.4
	rSun    = 696000.0
	ttMinus = 69.2 * float64(time.Second) // terrestrial time minus UTC, 2017 onwards
)

type vec [3]float64

func (a vec) sub(b vec) vec     { return vec{a[0] - b[0], a[1] - b[1], a[2] - b[2]} }
func (a vec) dot(b vec) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
func (a vec) norm() float64     { return math.Sqrt(a.dot(a)) }
func (a vec) mul(k float64) vec { return vec{a[0] * k, a[1] * k, a[2] * k} }
func (a vec) cross(b vec) vec {
	return vec{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}
func angle(a, b vec) float64        { return math.Atan2(a.cross(b).norm(), a.dot(b)) / rad }
func sin(d float64) float64         { return math.Sin(d * rad) }
func cos(d float64) float64         { return math.Cos(d * rad) }
func mod360(d float64) float64      { return math.Mod(math.Mod(d, 360)+360, 360) }
func wrap180(d float64) float64     { return mod360(d+180) - 180 }
func jd(t time.Time) float64        { return float64(t.UnixNano())/86400e9 + 2440587.5 }
func centuries(t time.Time) float64 { return (jd(t.Add(time.Duration(ttMinus))) - 2451545) / 36525 }

// nutation returns the shift in longitude and the true obliquity, degrees.
func nutation(T float64) (dpsi, eps float64) {
	om := 125.04452 - 1934.136261*T
	l := 280.4665 + 36000.7698*T
	lm := 218.3165 + 481267.8813*T
	dpsi = (-17.20*sin(om) - 1.32*sin(2*l) - 0.23*sin(2*lm) + 0.21*sin(2*om)) / 3600
	deps := (9.20*cos(om) + 0.57*cos(2*l) + 0.10*cos(2*lm) - 0.09*cos(2*om)) / 3600
	return dpsi, 23.439291111 - 0.013004167*T - 1.64e-7*T*T + deps
}

// sun returns apparent ecliptic longitude (degrees) and distance (km).
func sun(T float64) (lon, dist float64) {
	l0 := 280.46646 + 36000.76983*T + 0.0003032*T*T
	m := 357.52911 + 35999.05029*T - 0.0001537*T*T
	e := 0.016708634 - 0.000042037*T
	c := (1.914602-0.004817*T-0.000014*T*T)*sin(m) + (0.019993-0.000101*T)*sin(2*m) + 0.000289*sin(3*m)
	// Pull of Venus, Jupiter, the Moon and a long-period term.
	p := 0.00134*cos(153.23+22518.7541*T) + 0.00154*cos(216.57+45037.5082*T) +
		0.00200*cos(312.69+32964.3577*T) + 0.00179*sin(350.74+445267.1142*T-0.00144*T*T) + 0.00178*sin(231.19+20.20*T)
	dpsi, _ := nutation(T)
	r := 1.000001018 * (1 - e*e) / (1 + e*cos(m+c))
	return mod360(l0 + c + p + dpsi - 0.005692/r), r * au
}

var moonLR = [][6]float64{
	{0, 0, 1, 0, 6288774, -20905355}, {2, 0, -1, 0, 1274027, -3699111}, {2, 0, 0, 0, 658314, -2955968}, {0, 0, 2, 0, 213618, -569925},
	{0, 1, 0, 0, -185116, 48888}, {0, 0, 0, 2, -114332, -3149}, {2, 0, -2, 0, 58793, 246158}, {2, -1, -1, 0, 57066, -152138},
	{2, 0, 1, 0, 53322, -170733}, {2, -1, 0, 0, 45758, -204586}, {0, 1, -1, 0, -40923, -129620}, {1, 0, 0, 0, -34720, 108743},
	{0, 1, 1, 0, -30383, 104755}, {2, 0, 0, -2, 15327, 10321}, {0, 0, 1, 2, -12528, 0}, {0, 0, 1, -2, 10980, 79661},
	{4, 0, -1, 0, 10675, -34782}, {0, 0, 3, 0, 10034, -23210}, {4, 0, -2, 0, 8548, -21636}, {2, 1, -1, 0, -7888, 24208},
	{2, 1, 0, 0, -6766, 30824}, {1, 0, -1, 0, -5163, -8379}, {1, 1, 0, 0, 4987, -16675}, {2, -1, 1, 0, 4036, -12831},
	{2, 0, 2, 0, 3994, -10445}, {4, 0, 0, 0, 3861, -11650}, {2, 0, -3, 0, 3665, 14403}, {0, 1, -2, 0, -2689, -7003},
	{2, 0, -1, 2, -2602, 0}, {2, -1, -2, 0, 2390, 10056}, {1, 0, 1, 0, -2348, 6322}, {2, -2, 0, 0, 2236, -9884},
	{0, 1, 2, 0, -2120, 5751}, {0, 2, 0, 0, -2069, 0}, {2, -2, -1, 0, 2048, -4950}, {2, 0, 1, -2, -1773, 4130},
	{2, 0, 0, 2, -1595, 0}, {4, -1, -1, 0, 1215, -3958}, {0, 0, 2, 2, -1110, 0}, {3, 0, -1, 0, -892, 3258},
	{2, 1, 1, 0, -810, 2616}, {4, -1, -2, 0, 759, -1897}, {0, 2, -1, 0, -713, -2117}, {2, 2, -1, 0, -700, 2354},
	{2, 1, -2, 0, 691, 0}, {2, -1, 0, -2, 596, 0}, {4, 0, 1, 0, 549, -1423}, {0, 0, 4, 0, 537, -1117},
	{4, -1, 0, 0, 520, -1571}, {1, 0, -2, 0, -487, -1739}, {2, 1, 0, -2, -399, 0}, {0, 0, 2, -2, -381, -4421},
	{1, 1, 1, 0, 351, 0}, {3, 0, -2, 0, -340, 0}, {4, 0, -3, 0, 330, 0}, {2, -1, 2, 0, 327, 0},
	{0, 2, 1, 0, -323, 1165}, {1, 1, -1, 0, 299, 0}, {2, 0, 3, 0, 294, 0}, {2, 0, -1, -2, 0, 8752},
}

var moonB = [][5]float64{
	{0, 0, 0, 1, 5128122}, {0, 0, 1, 1, 280602}, {0, 0, 1, -1, 277693}, {2, 0, 0, -1, 173237}, {2, 0, -1, 1, 55413}, {2, 0, -1, -1, 46271},
	{2, 0, 0, 1, 32573}, {0, 0, 2, 1, 17198}, {2, 0, 1, -1, 9266}, {0, 0, 2, -1, 8822}, {2, -1, 0, -1, 8216}, {2, 0, -2, -1, 4324},
	{2, 0, 1, 1, 4200}, {2, 1, 0, -1, -3359}, {2, -1, -1, 1, 2463}, {2, -1, 0, 1, 2211}, {2, -1, -1, -1, 2065}, {0, 1, -1, -1, -1870},
	{4, 0, -1, -1, 1828}, {0, 1, 0, 1, -1794}, {0, 0, 0, 3, -1749}, {0, 1, -1, 1, -1565}, {1, 0, 0, 1, -1491}, {0, 1, 1, 1, -1475},
	{0, 1, 1, -1, -1410}, {0, 1, 0, -1, -1344}, {1, 0, 0, -1, -1335}, {0, 0, 3, 1, 1107}, {4, 0, 0, -1, 1021}, {4, 0, -1, 1, 833},
	{0, 0, 1, -3, 777}, {4, 0, -2, 1, 671}, {2, 0, 0, -3, 607}, {2, 0, 2, -1, 596}, {2, -1, 1, -1, 491}, {2, 0, -2, 1, -451},
	{0, 0, 3, -1, 439}, {2, 0, 2, 1, 422}, {2, 0, -3, -1, 421}, {2, 1, -1, 1, -366}, {2, 1, 0, 1, -351}, {4, 0, 0, 1, 331},
	{2, -1, 1, 1, 315}, {2, -2, 0, -1, 302}, {0, 0, 1, 3, -283}, {2, 1, 1, -1, -229}, {1, 1, 0, -1, 223}, {1, 1, 0, 1, 223},
	{0, 1, -2, -1, -220}, {2, 1, -1, -1, -220}, {1, 0, 1, 1, -185}, {2, -1, -2, -1, 181}, {0, 1, 2, 1, -177}, {4, 0, -2, -1, 176},
	{4, -1, -1, -1, 166}, {1, 0, 1, -1, -164}, {4, 0, 1, -1, 132}, {1, 0, -1, -1, -119}, {4, -1, 0, -1, 115}, {2, -2, 0, 1, 107},
}

// moon returns apparent ecliptic longitude and latitude (degrees) and distance (km).
func moon(T float64) (lon, lat, dist float64) {
	T2, T3 := T*T, T*T*T
	lp := 218.3164477 + 481267.88123421*T - 0.0015786*T2 + T3/538841
	d := 297.8501921 + 445267.1114034*T - 0.0018819*T2 + T3/545868
	m := 357.5291092 + 35999.0502909*T - 0.0001536*T2
	mp := 134.9633964 + 477198.8675055*T + 0.0087414*T2 + T3/69699
	f := 93.2720950 + 483202.0175233*T - 0.0036539*T2 - T3/3526000
	e := 1 - 0.002516*T - 0.0000074*T2
	a1, a2, a3 := 119.75+131.849*T, 53.09+479264.290*T, 313.45+481266.484*T
	ef := func(n float64) float64 { return math.Pow(e, math.Abs(n)) }
	sl := 3958*sin(a1) + 1962*sin(lp-f) + 318*sin(a2)
	sr := 0.0
	for _, k := range moonLR {
		arg := k[0]*d + k[1]*m + k[2]*mp + k[3]*f
		sl += k[4] * ef(k[1]) * sin(arg)
		sr += k[5] * ef(k[1]) * cos(arg)
	}
	sb := -2235*sin(lp) + 382*sin(a3) + 175*sin(a1-f) + 175*sin(a1+f) + 127*sin(lp-mp) - 115*sin(lp+mp)
	for _, k := range moonB {
		sb += k[4] * ef(k[1]) * sin(k[0]*d+k[1]*m+k[2]*mp+k[3]*f)
	}
	dpsi, _ := nutation(T)
	return mod360(lp + sl/1e6 + dpsi), sb / 1e6, 385000.56 + sr/1000
}

// equatorial turns ecliptic coordinates into a true-of-date vector in km.
func equatorial(lon, lat, dist, eps float64) vec {
	x, y, z := cos(lat)*cos(lon), cos(lat)*sin(lon), sin(lat)
	return vec{x * dist, (y*cos(eps) - z*sin(eps)) * dist, (y*sin(eps) + z*cos(eps)) * dist}
}

func bodies(t time.Time) (s, m vec) {
	T := centuries(t)
	_, eps := nutation(T)
	sl, sd := sun(T)
	ml, mb, md := moon(T)
	return equatorial(sl, 0, sd, eps), equatorial(ml, mb, md, eps)
}

// SunVector is the unit vector to the sun in inertial coordinates of date.
func SunVector(t time.Time) (x, y, z float64) {
	T := centuries(t)
	_, eps := nutation(T)
	l, _ := sun(T)
	v := equatorial(l, 0, 1, eps)
	return v[0], v[1], v[2]
}

// place is the observer's position and axes in the same inertial frame.
type place struct{ pos, east, north, up vec }

func observer(t time.Time, lat, lon float64) place {
	T := (jd(t) - 2451545) / 36525
	dpsi, eps := nutation(T)
	gst := 280.46061837 + 360.98564736629*(jd(t)-2451545) + 0.000387933*T*T + dpsi*cos(eps)
	th := gst + lon
	const f = 1 / 298.257223563
	e2 := f * (2 - f)
	n := rEarth / math.Sqrt(1-e2*sin(lat)*sin(lat))
	return place{
		pos:   vec{n * cos(lat) * cos(th), n * cos(lat) * sin(th), n * (1 - e2) * sin(lat)},
		east:  vec{-sin(th), cos(th), 0},
		north: vec{-sin(lat) * cos(th), -sin(lat) * sin(th), cos(lat)},
		up:    vec{cos(lat) * cos(th), cos(lat) * sin(th), sin(lat)},
	}
}

// AltAz is a place in the sky, degrees, without refraction.
type AltAz struct {
	Alt    float64 `json:"alt"`
	Az     float64 `json:"az"`
	DistKm float64 `json:"dist_km"`
}

func (p place) altAz(body vec) AltAz {
	d := body.sub(p.pos)
	r := d.norm()
	return AltAz{Alt: math.Asin(d.dot(p.up)/r) / rad, Az: mod360(math.Atan2(d.dot(p.east), d.dot(p.north)) / rad), DistKm: r}
}

// SubSolar is the place on Earth where the sun stands overhead. The day/night line follows from it.
func SubSolar(t time.Time) (lat, lon float64) {
	s, _ := bodies(t)
	p := observer(t, 0, 0) // up is the direction of longitude 0 on the equator
	return math.Asin(s[2]/s.norm()) / rad, math.Atan2(s.dot(p.east), s.dot(p.up)) / rad
}

func SunAltAz(t time.Time, lat, lon float64) AltAz {
	s, _ := bodies(t)
	return observer(t, lat, lon).altAz(s)
}

func MoonAltAz(t time.Time, lat, lon float64) AltAz {
	_, m := bodies(t)
	return observer(t, lat, lon).altAz(m)
}

// Phase describes the moon's face.
type Phase struct {
	Illuminated float64 `json:"illuminated"` // 0..1
	Angle       float64 `json:"angle"`       // 0 new, 90 first quarter, 180 full, 270 last quarter
	Name        string  `json:"name"`
	DistKm      float64 `json:"dist_km"` // from Earth's centre
}

func elongation(t time.Time) float64 {
	T := centuries(t)
	sl, _ := sun(T)
	ml, _, _ := moon(T)
	return mod360(ml - sl)
}

func MoonPhase(t time.Time) Phase {
	s, m := bodies(t)
	i := angle(m.mul(-1), s.sub(m)) // sun-moon-earth
	a := elongation(t)
	names := []string{"New moon", "Waxing crescent", "First quarter", "Waxing gibbous", "Full moon", "Waning gibbous", "Last quarter", "Waning crescent"}
	idx := 0
	switch {
	case a < 6 || a > 354:
		idx = 0
	case a < 84:
		idx = 1
	case a < 96:
		idx = 2
	case a < 174:
		idx = 3
	case a < 186:
		idx = 4
	case a < 264:
		idx = 5
	case a < 276:
		idx = 6
	default:
		idx = 7
	}
	return Phase{Illuminated: (1 + cos(i)) / 2, Angle: a, Name: names[idx], DistKm: m.norm()}
}

// zero finds where f changes sign between a and b.
func zero(f func(time.Time) float64, a, b time.Time) time.Time {
	neg := f(a) < 0
	for b.Sub(a) > 500*time.Millisecond {
		m := a.Add(b.Sub(a) / 2)
		if (f(m) < 0) == neg {
			a = m
		} else {
			b = m
		}
	}
	return a.Add(b.Sub(a) / 2)
}

// Crossing is a body passing an altitude.
type Crossing struct {
	T  time.Time
	Up bool
}

func crossings(f func(time.Time) float64, from, to time.Time, step time.Duration) []Crossing {
	var out []Crossing
	prev := f(from)
	for t := from.Add(step); !t.After(to); t = t.Add(step) {
		v := f(t)
		if (prev < 0) != (v < 0) {
			out = append(out, Crossing{T: zero(f, t.Add(-step), t), Up: v > prev})
		}
		prev = v
	}
	return out
}

// Day holds one day's rises, sets and twilights. A nil time means it does not happen.
type Day struct {
	SunRise, SunSet, SolarNoon *time.Time
	CivilDawn, CivilDusk       *time.Time
	NauticalDawn, NauticalDusk *time.Time
	AstroDawn, AstroDusk       *time.Time
	MoonRise, MoonSet          *time.Time
}

func DayOf(from time.Time, lat, lon float64) Day {
	to := from.Add(24 * time.Hour)
	var d Day
	set := func(alt float64, body func(time.Time, float64, float64) AltAz, up, down **time.Time) {
		for _, c := range crossings(func(t time.Time) float64 { return body(t, lat, lon).Alt - alt }, from, to, 12*time.Minute) {
			t := c.T.UTC()
			if c.Up && *up == nil {
				*up = &t
			} else if !c.Up && *down == nil {
				*down = &t
			}
		}
	}
	set(-0.833, SunAltAz, &d.SunRise, &d.SunSet)
	set(-6, SunAltAz, &d.CivilDawn, &d.CivilDusk)
	set(-12, SunAltAz, &d.NauticalDawn, &d.NauticalDusk)
	set(-18, SunAltAz, &d.AstroDawn, &d.AstroDusk)
	set(-0.833, MoonAltAz, &d.MoonRise, &d.MoonSet)
	for _, c := range crossings(func(t time.Time) float64 { return sin(SunAltAz(t, lat, lon).Az) }, from, to, 12*time.Minute) {
		if a := SunAltAz(c.T, lat, lon); math.Abs(wrap180(a.Az-180)) < 5 || lat < 0 {
			t := c.T.UTC()
			d.SolarNoon = &t
			break
		}
	}
	return d
}

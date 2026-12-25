package astro

import (
	"fmt"
	"math"
	"sort"
	"time"
)

// Event is one line of the sky calendar.
type Event struct {
	T       time.Time  `json:"t"`
	Kind    string     `json:"kind"` // phase, season, shower, solar, lunar, moon
	Title   string     `json:"title"`
	Detail  string     `json:"detail,omitempty"`
	Seen    string     `json:"seen"` // yes, partly, no or "" when it does not apply
	Start   *time.Time `json:"start,omitempty"`
	End     *time.Time `json:"end,omitempty"`
	Percent float64    `json:"percent,omitempty"`
}

// longitudeEvents finds when an angle passes the given targets.
func angleEvents(f func(time.Time) float64, from, to time.Time, step time.Duration, targets []float64, emit func(int, time.Time)) {
	for i, target := range targets {
		target := target
		g := func(t time.Time) float64 { return wrap180(f(t) - target) }
		prev := g(from)
		for t := from.Add(step); !t.After(to.Add(step)); t = t.Add(step) {
			v := g(t)
			if prev < 0 && v >= 0 && v-prev < 180 {
				if z := zero(g, t.Add(-step), t); !z.After(to) {
					emit(i, z.UTC())
				}
			}
			prev = v
		}
	}
}

func sunLon(t time.Time) float64 { l, _ := sun(centuries(t)); return l }

type shower struct {
	name   string
	lon    float64 // solar longitude of the peak, equinox J2000 (International Meteor Organization)
	rate   int     // meteors per hour under a perfect sky with the radiant overhead
	parent string
}

var showers = []shower{
	{"Quadrantids", 283.15, 80, "short peak of a few hours"}, {"Lyrids", 32.32, 18, "debris of comet Thatcher"},
	{"Eta Aquariids", 45.5, 50, "debris of comet Halley, low from northern latitudes"}, {"Southern Delta Aquariids", 127, 25, "low from northern latitudes"},
	{"Perseids", 140.0, 100, "debris of comet Swift-Tuttle"}, {"Draconids", 195.4, 5, "usually weak, sometimes a surprise"},
	{"Orionids", 208, 20, "debris of comet Halley"}, {"Leonids", 235.27, 10, "very fast meteors"},
	{"Geminids", 262.2, 150, "the strongest shower of the year"}, {"Ursids", 270.7, 10, "just before Christmas"},
}

// Calendar lists sky events between from and to for one place.
func Calendar(from, to time.Time, lat, lon float64) []Event {
	var out []Event
	names := []string{"New moon", "First quarter", "Full moon", "Last quarter"}
	angleEvents(elongation, from, to, 12*time.Hour, []float64{0, 90, 180, 270}, func(i int, t time.Time) {
		e := Event{T: t, Kind: "phase", Title: names[i]}
		_, _, d := moon(centuries(t))
		if i == 2 && d < 360000 {
			e.Detail = fmt.Sprintf("Close to Earth (%.0f km): looks larger and brighter", d)
		}
		out = append(out, e)
		if i == 0 {
			if x, ok := solarEclipse(t, lat, lon); ok {
				out = append(out, x)
			}
		}
		if i == 2 {
			if x, ok := lunarEclipse(t, lat, lon); ok {
				out = append(out, x)
			}
		}
	})
	seasons := []string{"March equinox", "June solstice", "September equinox", "December solstice"}
	angleEvents(sunLon, from, to, 24*time.Hour, []float64{0, 90, 180, 270}, func(i int, t time.Time) {
		det := []string{"Spring starts in the north", "Longest day in the north", "Autumn starts in the north", "Shortest day in the north"}[i]
		out = append(out, Event{T: t, Kind: "season", Title: seasons[i], Detail: det})
	})
	j2000 := func(t time.Time) float64 { return mod360(sunLon(t) - 1.39697*centuries(t)) }
	for _, s := range showers {
		s := s
		angleEvents(j2000, from, to, 24*time.Hour, []float64{s.lon}, func(_ int, t time.Time) {
			ill := MoonPhase(t).Illuminated * 100
			sky := "dark sky"
			if ill > 60 {
				sky = "bright moon hides faint ones"
			} else if ill > 25 {
				sky = "some moonlight"
			}
			out = append(out, Event{T: t, Kind: "shower", Title: s.name + " meteor shower peak",
				Detail: fmt.Sprintf("Up to %d per hour in a perfect sky; %s. Moon %.0f%% lit, %s.", s.rate, s.parent, ill, sky)})
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].T.Before(out[j].T) })
	return out
}

// minimum finds the lowest value of f within ±span of t.
func minimum(f func(time.Time) float64, t time.Time, span time.Duration) time.Time {
	a, b := t.Add(-span), t.Add(span)
	for b.Sub(a) > time.Second {
		third := b.Sub(a) / 3
		if f(a.Add(third)) < f(b.Add(-third)) {
			b = b.Add(-third)
		} else {
			a = a.Add(third)
		}
	}
	return a.Add(b.Sub(a) / 2).UTC()
}

// axis returns how far the moon's shadow axis passes from Earth's centre, and
// the shadow radii (outer, inner) at that point and at the surface below it, in km.
// A negative inner radius means the moon looks smaller than the sun.
func axis(t time.Time) (dist, outer, innerCentre, innerSurface float64) {
	s, m := bodies(t)
	sm := m.sub(s)
	D := sm.norm()
	u := sm.mul(1 / D)
	dist = m.cross(u).norm()
	z := -m.dot(u)
	outer = rMoon + z*(rSun+rMoon)/D
	inner := func(z float64) float64 { return rMoon - z*(rSun-rMoon)/D }
	innerCentre = inner(z)
	h := 0.0
	if dist < rEarth {
		h = math.Sqrt(rEarth*rEarth - dist*dist)
	}
	return dist, outer, innerCentre, inner(z - h)
}

// covered is the share of the sun's disc hidden by the moon.
func covered(sep, rs, rm float64) float64 {
	switch {
	case sep >= rs+rm:
		return 0
	case sep <= math.Abs(rs-rm):
		if rm >= rs {
			return 1
		}
		return rm * rm / (rs * rs)
	}
	a := math.Acos((sep*sep + rs*rs - rm*rm) / (2 * sep * rs))
	b := math.Acos((sep*sep + rm*rm - rs*rs) / (2 * sep * rm))
	area := rs*rs*(a-math.Sin(a)*math.Cos(a)) + rm*rm*(b-math.Sin(b)*math.Cos(b))
	return area / (math.Pi * rs * rs)
}

func solarEclipse(newMoon time.Time, lat, lon float64) (Event, bool) {
	greatest := minimum(func(t time.Time) float64 { d, _, _, _ := axis(t); return d }, newMoon, 3*time.Hour)
	d, outer, ic, is := axis(greatest)
	const polar = rEarth * 0.9972
	if d >= polar+outer {
		return Event{}, false
	}
	kind := "Partial"
	if d < polar {
		switch {
		case ic > 0:
			kind = "Total"
		case is < 0:
			kind = "Annular"
		default:
			kind = "Hybrid"
		}
	} else if d < polar+math.Abs(is) {
		kind = "Total"
		if is < 0 {
			kind = "Annular"
		}
	}
	e := Event{T: greatest, Kind: "solar", Title: kind + " solar eclipse", Seen: "no", Detail: "Not visible from the station"}
	var best float64
	var at, first, last time.Time
	for t := greatest.Add(-4 * time.Hour); t.Before(greatest.Add(4 * time.Hour)); t = t.Add(time.Minute) {
		s, m := bodies(t)
		o := observer(t, lat, lon)
		sv, mv := s.sub(o.pos), m.sub(o.pos)
		c := covered(angle(sv, mv), math.Asin(rSun/sv.norm())/rad, math.Asin(rMoon/mv.norm())/rad)
		if c <= 0 || o.altAz(s).Alt < -0.5 {
			continue
		}
		if first.IsZero() {
			first = t
		}
		last = t
		if c > best {
			best, at = c, t
		}
	}
	if best > 0.0005 {
		a, b := first.UTC(), last.UTC()
		e.T, e.Start, e.End, e.Percent = at.UTC(), &a, &b, math.Round(best*1000)/10
		e.Seen = "partly"
		e.Detail = fmt.Sprintf("%.0f%% of the sun is covered from the station. Never look without an eclipse filter.", best*100)
		if best >= 0.9999 {
			e.Seen, e.Detail = "yes", "Total from the station"
		} else if kind == "Annular" && best > 0.8 {
			e.Detail = fmt.Sprintf("%.0f%% of the sun is covered from the station: a ring or close to it. Never look without an eclipse filter.", best*100)
		}
	}
	return e, true
}

func lunarEclipse(full time.Time, lat, lon float64) (Event, bool) {
	// Distance of the moon from the shadow axis, and the shadow radii there.
	at := func(t time.Time) (d, dark, light float64) {
		s, m := bodies(t)
		ds, back := s.norm(), s.mul(-1/s.norm())
		d = m.cross(back).norm()
		dm := m.dot(back)
		air := rEarth * 1.0087 // the atmosphere widens the shadow
		return d, air - dm*(rSun-rEarth)/ds, air + dm*(rSun+rEarth)/ds
	}
	greatest := minimum(func(t time.Time) float64 { d, _, _ := at(t); return d }, full, 3*time.Hour)
	d, dark, light := at(greatest)
	um := (dark + rMoon - d) / (2 * rMoon)
	pm := (light + rMoon - d) / (2 * rMoon)
	if pm <= 0 {
		return Event{}, false
	}
	e := Event{T: greatest, Kind: "lunar"}
	edge := func(t time.Time) bool { d, dk, _ := at(t); return d < dk+rMoon }
	switch {
	case um >= 1:
		e.Title, e.Percent = "Total lunar eclipse", 100
	case um > 0:
		e.Title, e.Percent = "Partial lunar eclipse", math.Round(um*1000)/10
	default:
		e.Title = "Penumbral lunar eclipse"
		edge = func(t time.Time) bool { d, _, lt := at(t); return d < lt+rMoon }
	}
	var first, last time.Time
	seen, all := 0, 0
	for t := greatest.Add(-4 * time.Hour); t.Before(greatest.Add(4 * time.Hour)); t = t.Add(time.Minute) {
		if !edge(t) {
			continue
		}
		if first.IsZero() {
			first = t
		}
		last = t
		all++
		if MoonAltAz(t, lat, lon).Alt > 0 {
			seen++
		}
	}
	a, b := first.UTC(), last.UTC()
	e.Start, e.End = &a, &b
	switch {
	case seen == 0:
		e.Seen, e.Detail = "no", "The moon is below the horizon at the station"
	case seen == all:
		e.Seen, e.Detail = "yes", "Visible from start to end"
	default:
		e.Seen, e.Detail = "partly", "Visible for part of the time"
	}
	switch {
	case um >= 1:
		e.Detail += ". The moon turns red."
	case um > 0:
		e.Detail += fmt.Sprintf(". The dark shadow covers %.0f%% of the moon's width.", um*100)
	default:
		e.Detail += ". Only a faint shading."
	}
	return e, true
}

package astro

import (
	"math"
	"strings"
	"testing"
	"time"
)

func at(s string) time.Time {
	t, err := time.Parse("2006-01-02 15:04:05", s)
	if err != nil {
		panic(err)
	}
	return t
}

// Reference values come from PyEphem (independent code) for 41.0 N 29.0 E without refraction.
func TestPositions(t *testing.T) {
	for _, c := range []struct {
		when                               string
		sunAz, sunAlt, moonAz, moonAlt, il float64
	}{
		{"2026-12-25 06:00:00", 126.401, 4.330, 295.107, 7.607, 97.79},
		{"2027-03-14 18:30:00", 292.179, -26.836, 266.390, 47.170, 39.89},
		{"2027-08-02 09:00:00", 141.778, 62.299, 142.451, 62.431, 0},
		{"2028-06-30 22:15:00", 1.818, -25.894, 250.416, -2.533, 65.92},
	} {
		tm := at(c.when)
		s, m := SunAltAz(tm, 41, 29), MoonAltAz(tm, 41, 29)
		for _, d := range []struct {
			name      string
			got, want float64
		}{{"sun az", s.Az, c.sunAz}, {"sun alt", s.Alt, c.sunAlt}, {"moon az", m.Az, c.moonAz}, {"moon alt", m.Alt, c.moonAlt}} {
			if math.Abs(wrap180(d.got-d.want)) > 0.02 {
				t.Errorf("%s %s = %.3f, want %.3f", c.when, d.name, d.got, d.want)
			}
		}
		if il := MoonPhase(tm).Illuminated * 100; math.Abs(il-c.il) > 0.3 {
			t.Errorf("%s illuminated %.2f, want %.2f", c.when, il, c.il)
		}
	}
}

func near(t *testing.T, name string, got *time.Time, want string, tol time.Duration) {
	t.Helper()
	if got == nil {
		t.Errorf("%s missing", name)
		return
	}
	if d := got.Sub(at(want)); d > tol || d < -tol {
		t.Errorf("%s = %s, want %s", name, got.Format("2006-01-02 15:04:05"), want)
	}
}

func TestDay(t *testing.T) {
	d := DayOf(at("2026-12-25 00:00:00"), 41, 29)
	near(t, "sunrise", d.SunRise, "2026-12-25 05:27:07", 90*time.Second)
	near(t, "sunset", d.SunSet, "2026-12-25 14:40:57", 90*time.Second)
	near(t, "civil dawn", d.CivilDawn, "2026-12-25 04:55:58", time.Minute)
	near(t, "nautical dusk", d.NauticalDusk, "2026-12-25 15:46:45", time.Minute)
	near(t, "astro dusk", d.AstroDusk, "2026-12-25 16:20:14", time.Minute)
	near(t, "moonrise", d.MoonRise, "2026-12-25 16:19:59", 3*time.Minute)
	near(t, "moonset", d.MoonSet, "2026-12-25 06:52:55", 3*time.Minute)
	if d.SolarNoon == nil {
		t.Error("no solar noon")
	}
}

func TestCalendar(t *testing.T) {
	ev := Calendar(at("2026-12-23 00:00:00"), at("2030-12-31 00:00:00"), 41, 29)
	find := func(title, want string, tol time.Duration) {
		t.Helper()
		for _, e := range ev {
			if strings.HasPrefix(e.Title, title) {
				if d := e.T.Sub(at(want)); d < tol && d > -tol {
					return
				}
			}
		}
		t.Errorf("no %q near %s", title, want)
	}
	find("Full moon", "2026-12-24 01:28:09", 2*time.Minute)
	find("Last quarter", "2026-12-30 18:59:26", 2*time.Minute)
	find("New moon", "2027-01-07 20:24:19", 2*time.Minute)
	find("First quarter", "2027-01-15 20:34:28", 2*time.Minute)
	find("March equinox", "2027-03-20 20:24:32", 8*time.Minute)
	find("June solstice", "2027-06-21 14:10:50", 8*time.Minute)
	find("September equinox", "2027-09-23 06:01:33", 8*time.Minute)
	find("December solstice", "2027-12-22 02:41:53", 8*time.Minute)
	find("Quadrantids", "2027-01-04 03:00:00", 8*time.Hour)
	find("Geminids", "2027-12-14 12:00:00", 18*time.Hour)

	// Published eclipse types for 2027 to 2030. The moon also grazes the outer shadow on
	// 2027-07-18 by about 0.1% of its width; catalogues differ on whether that counts, and
	// nobody can see it, so it is not required here.
	want := map[string]string{
		"2027-02-06": "Annular solar", "2027-02-20": "Penumbral lunar", "2027-08-02": "Total solar", "2027-08-17": "Penumbral lunar",
		"2028-01-12": "Partial lunar", "2028-01-26": "Annular solar", "2028-07-06": "Partial lunar", "2028-07-22": "Total solar", "2028-12-31": "Total lunar",
		"2029-01-14": "Partial solar", "2029-06-12": "Partial solar", "2029-06-26": "Total lunar", "2029-07-11": "Partial solar", "2029-12-05": "Partial solar", "2029-12-20": "Total lunar",
		"2030-06-01": "Annular solar", "2030-06-15": "Partial lunar", "2030-11-25": "Total solar", "2030-12-09": "Penumbral lunar",
	}
	got := map[string]string{}
	for _, e := range ev {
		if e.Kind == "solar" || e.Kind == "lunar" {
			got[e.T.Format("2006-01-02")] = strings.TrimSuffix(e.Title, " eclipse")
			t.Logf("%s %s seen=%s %.1f%% %s", e.T.Format("2006-01-02 15:04"), e.Title, e.Seen, e.Percent, e.Detail)
		}
	}
	for d, k := range want {
		if got[d] != k {
			t.Errorf("%s: got %q, want %q", d, got[d], k)
		}
	}
	delete(got, "2027-07-18")
	if len(got) != len(want) {
		t.Errorf("%d eclipses, want %d", len(got), len(want))
	}
}

func TestSubSolar(t *testing.T) {
	for _, s := range []string{"2026-12-25 12:00:00", "2027-06-21 03:30:00", "2027-03-20 20:00:00"} {
		lat, lon := SubSolar(at(s))
		if a := SunAltAz(at(s), lat, lon); a.Alt < 89.8 {
			t.Errorf("%s: sun is %.2f high at %.2f %.2f", s, a.Alt, lat, lon)
		}
	}
}

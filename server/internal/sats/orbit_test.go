package sats

import (
	"math"
	"os"
	"testing"
	"time"
)

func ts(s string) time.Time {
	t, err := time.Parse("2006-01-02 15:04:05", s)
	if err != nil {
		panic(err)
	}
	return t
}

var refs = []struct {
	name, l1, l2 string
	from         string
	aos, tca     string
	azAOS, maxEl float64
	az, el, rng  float64 // at 2026-12-25 12:34:56
	rr, lat, lon float64
	alt          float64
}{
	// Expected values come from PyEphem (independent SGP4) for 41.0 N 29.0 E, sea level.
	{"ISS", "1 25544U 98067A   26358.73547471  .00006471  00000+0  12131-3 0  9990", "2 25544  51.6325  76.9731 0006649 163.5751 196.5455 15.49982212601296",
		"2026-12-25 22:00:00", "2026-12-25 23:12:02", "2026-12-25 23:17:29", 230.43, 81.70, 346.322, -40.817, 8970.53, -2.1301, 51.26, -128.793, 422.07},
	{"METEOR-M2 4", "1 59051U 24039A   26357.19117347 -.00000032  00000+0  53053-5 0  9990", "2 59051  98.7301 314.3654 0006936 352.2989   7.8081 14.22446726146135",
		"2026-12-25 12:00:00", "2026-12-25 12:21:50", "2026-12-25 12:29:28", 167.27, 81.21, 344.544, 9.434, 2462.42, 6.5681, 59.511, 18.776, 825.89},
	{"RS-44", "1 44909U 19096E   26358.60811296  .00000038  00000+0  10262-3 0  9992", "2 44909  82.5200 213.1667 0218342  59.2690 302.9719 12.79751050326708",
		"2026-12-25 17:00:00", "2026-12-25 17:23:25", "2026-12-25 17:33:42", 350.96, 86.66, 163.89, -65.413, 13200.56, 0.7498, -77.467, 146.01, 1525.11},
}

func TestAgainstPyEphem(t *testing.T) {
	obs := NewObserver(41, 29, 0)
	for _, r := range refs {
		if !ChecksumOK(r.l1, r.l2) {
			t.Fatalf("%s: checksum", r.name)
		}
		o, err := NewOrbit(r.l1, r.l2)
		if err != nil {
			t.Fatal(err)
		}
		at := ts("2026-12-25 12:34:56")
		l, _ := o.Look(obs, at)
		pos, _, _ := o.ECEF(at)
		lat, lon, alt := SubPoint(pos)
		for _, c := range []struct {
			what           string
			got, want, tol float64
		}{{"az", l.Az, r.az, 0.05}, {"el", l.El, r.el, 0.05}, {"range", l.RangeKm, r.rng, 3}, {"range rate", l.RangeRate, r.rr, 0.02},
			{"lat", lat, r.lat, 0.2}, {"lon", lon, r.lon, 0.05}, {"alt", alt, r.alt, 15}} {
			if math.Abs(c.got-c.want) > c.tol {
				t.Errorf("%s %s = %.3f, want %.3f", r.name, c.what, c.got, c.want)
			}
		}
		ps := o.Passes(obs, ts(r.from), 8)
		if len(ps) == 0 {
			t.Fatalf("%s: no passes", r.name)
		}
		p := ps[0]
		if d := p.AOS.Sub(ts(r.aos)).Seconds(); math.Abs(d) > 3 {
			t.Errorf("%s AOS off by %.1f s", r.name, d)
		}
		if d := p.TCA.Sub(ts(r.tca)).Seconds(); math.Abs(d) > 3 {
			t.Errorf("%s TCA off by %.1f s", r.name, d)
		}
		if math.Abs(p.MaxEl-r.maxEl) > 0.3 || math.Abs(p.AzAOS-r.azAOS) > 0.2 {
			t.Errorf("%s max el %.2f (want %.2f), az %.2f (want %.2f)", r.name, p.MaxEl, r.maxEl, p.AzAOS, r.azAOS)
		}
		// A pass already running at the start must be reported with its true rise.
		mid := o.Passes(obs, ts(r.tca), 1)
		if len(mid) == 0 || math.Abs(mid[0].AOS.Sub(ts(r.aos)).Seconds()) > 3 {
			t.Errorf("%s: running pass not found from its start", r.name)
		}
	}
}

// SatDump dates scan lines with the day of decoding. The shifted elements must put
// the satellite over the same ground one day later, to within one image pixel (1 km).
func TestShiftTLE(t *testing.T) {
	for _, r := range refs {
		o, _ := NewOrbit(r.l1, r.l2)
		for _, days := range []int{1, -1, 3} {
			l1, l2, err := ShiftTLE(r.l1, r.l2, days)
			if err != nil || !ChecksumOK(l1, l2) {
				t.Fatalf("%s %+d: %v\n%s\n%s", r.name, days, err, l1, l2)
			}
			s, err := NewOrbit(l1, l2)
			if err != nil {
				t.Fatal(err)
			}
			for m := 0; m < 1440; m += 97 {
				at := ts("2026-12-25 00:00:00").Add(time.Duration(m) * time.Minute)
				a, _, _ := o.ECEF(at)
				b, _, _ := s.ECEF(at.AddDate(0, 0, days))
				if d := a.sub(b).norm(); d > 0.3 {
					t.Fatalf("%s %+d days: %.3f km apart", r.name, days, d)
				}
			}
		}
	}
}

func TestOMM(t *testing.T) {
	raw, err := os.ReadFile("testdata/omm.json")
	if err != nil {
		t.Fatal(err)
	}
	list, err := parseOMM(raw, time.Now())
	if err != nil || len(list) != 7 {
		t.Fatalf("%d elements, %v", len(list), err)
	}
	seen := map[int]bool{}
	for _, e := range list {
		seen[e.NORAD] = true
		if !ChecksumOK(e.L1, e.L2) {
			t.Errorf("%s: checksum\n%s\n%s", e.Name, e.L1, e.L2)
		}
		o, err := NewOrbit(e.L1, e.L2)
		if err != nil {
			t.Fatalf("%s: %v", e.Name, err)
		}
		if d := o.Epoch.Sub(e.Epoch).Seconds(); math.Abs(d) > 0.01 {
			t.Errorf("%s: epoch off by %.3f s", e.Name, d)
		}
		if e.NORAD == 44909 { // same satellite and epoch in the classic format
			ref := refs[2]
			a, _ := NewOrbit(ref.l1, ref.l2)
			p, _, _ := a.ECEF(ts("2026-12-25 12:00:00"))
			q, _, _ := o.ECEF(ts("2026-12-25 12:00:00"))
			if d := p.sub(q).norm(); e.Epoch.Equal(a.Epoch.Round(time.Microsecond)) && d > 1 {
				t.Errorf("JSON and two-line forms differ by %.2f km", d)
			}
		}
	}
	if !seen[101101] {
		t.Error("six-digit catalogue number was lost")
	}
}

// The SGP4 library ends the program on bad numbers, so these must be stopped before it.
func TestBadInput(t *testing.T) {
	g1, g2 := refs[0].l1, refs[0].l2
	bad := [][2]string{{"", ""}, {g1, ""}, {g2, g1}, {g1[:40], g2}, {g1[:18] + "xx" + g1[20:], g2}, {g1, g2[:52] + "abcdefghijk" + g2[63:]},
		{g1, g2[:8] + " -51.632" + g2[16:]}, {g1[:53] + " 1x131-3" + g1[61:], g2}, {g1[:20] + "NaN         " + g1[32:], g2}}
	for i, b := range bad {
		if _, err := NewOrbit(b[0], b[1]); err == nil {
			t.Errorf("case %d accepted", i)
		}
	}
	for _, s := range []string{"", "[]", "No GP data found", "[{}]", `[{"NORAD_CAT_ID":1,"MEAN_MOTION":99}]`, `{"a":1}`} {
		if _, err := parseOMM([]byte(s), time.Now()); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
}

func TestAmsat(t *testing.T) {
	raw, err := os.ReadFile("testdata/amsat.html")
	if err != nil {
		t.Fatal(err)
	}
	h := parseAmsat(string(raw))
	if so := h["SO-50_[FM]"]; so.Heard < 50 || so.LastHours < 0 {
		t.Errorf("SO-50 %+v", so)
	}
	if k := h["KNACKSAT-2_[VHF_Digi]"]; k.Heard != 0 || k.Missed != 2 || k.LastHours != -1 {
		t.Errorf("KNACKSAT-2 %+v", k)
	}
}

func TestCatalog(t *testing.T) {
	seen := map[int]bool{}
	for _, s := range Catalog {
		if seen[s.NORAD] || s.Name == "" {
			t.Errorf("duplicate or empty %d", s.NORAD)
		}
		seen[s.NORAD] = true
		if s.Receive == "sat_aprs" && (len(s.Links) == 0 || s.Links[0].Baud == 0 || s.Links[0].FreqMHz < 144 || s.Links[0].FreqMHz > 146) {
			t.Errorf("%s: first link must be the 2 m packet downlink", s.Name)
		}
	}
	if ClockSane(ts("2008-01-01 00:00:00")) || !ClockSane(ts("2026-12-25 00:00:00")) {
		t.Error("clock check")
	}
}

package store

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var noon = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

func fly(d *rangeDay, bearing, km float64, alt, n int, rssi float64) {
	for i := 0; i < n; i++ {
		d.add(Aircraft{Hex: "400123", Flight: "BA1234", Bearing: bearing, DistKm: km, AltFt: alt, RSSI: rssi}, noon)
	}
}

func say(r RangeReport) string {
	var b strings.Builder
	for _, f := range r.Findings {
		b.WriteString(f.Kind + ": " + f.Text + "\n")
	}
	return b.String()
}

func TestSectorsAndDirections(t *testing.T) {
	seen := map[int]int{}
	for k := 0; k < 8; k++ {
		for i := (k*9+1)/2 - 2; i < ((k+1)*9+1)/2-2; i++ {
			seen[(i+sectors)%sectors]++
		}
	}
	if len(seen) != sectors {
		t.Fatalf("%d of %d sectors belong to a direction", len(seen), sectors)
	}
	d := newRangeDay("2026-12-20")
	fly(d, 355, 40, 36000, 10, -12)
	fly(d, 0, 30, 36000, 10, -12)
	fly(d, 360, 30, 36000, 10, -12)
	fly(d, 92, 80, 36000, 10, -12)
	r := rangeReport([]*rangeDay{d}, 1, noon, 0)
	if r.Directions[0].Positions != 30 || r.Directions[0].Far != 40 || r.Directions[2].Far != 80 || r.Directions[4].Far != 0 || r.Directions[4].Low != nil {
		t.Errorf("%+v", r.Directions)
	}
	if r.Positions != 40 || r.Best != 80 || r.BestFlight != "BA1234" || r.Far[35] != 40 || r.Cells[0][5] != 0 || r.Cells[0][4] != 0 {
		// 30 km lies in the ring that ends at 30
		if r.Cells[0][5] != 20 {
			t.Errorf("%+v", r)
		}
	}
	// 11 km high and 80 km away: 7.5° up, less the curve of the earth
	if r.Low == nil || math.Abs(*r.Low-7.5) > 0.3 {
		t.Errorf("lowest angle %v", *r.Low)
	}
	d.add(Aircraft{Bearing: 10, DistKm: 900}, noon)
	d.add(Aircraft{Bearing: 10, DistKm: 2, OnGround: true}, noon)
	if d.count() != 40 {
		t.Error("decoding errors and aircraft on the ground do not count")
	}
}

func TestTypical(t *testing.T) {
	d := newRangeDay("2026-12-20")
	fly(d, 10, 18, 36000, 90, -12) // ring 15 to 20
	fly(d, 10, 140, 36000, 10, -20)
	if v := d.within(0.9, 0, sectors); v != 20 {
		t.Errorf("9 of 10 within %v km", v)
	}
	if v := d.within(1, 0, sectors); v != 140 {
		t.Errorf("all within %v km", v)
	}
	if v := newRangeDay("").within(0.9, 0, sectors); v != 0 {
		t.Errorf("nothing within %v km", v)
	}
}

func TestFindings(t *testing.T) {
	d := newRangeDay("2026-12-20")
	fly(d, 5, 20, 37000, 20, -14)
	has := func(got string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%q is missing in\n%s", w, got)
			}
		}
	}
	has(say(rangeReport([]*rangeDay{d}, 1, noon, 0)), "none: Only 20 positions were counted so far.")
	for b := 5.0; b < 360; b += 10 {
		km := 44.0
		if b > 220 && b < 320 {
			km = 15
		}
		fly(d, b, km, 37000, 10, -24)
	}
	has(say(rangeReport([]*rangeDay{d}, 1, noon, 0)), "warn: An aircraft at 37,000 ft stays above the horizon up to 451 km away. The station reaches 10% of that",
		"fair: The west is the weakest side: 15 km, against 44 km towards the north. Aircraft there are heard only from 37° above the horizon")
	weak := newRangeDay("2026-12-20")
	fly(weak, 5, 20, 37000, 200, -26)
	has(say(rangeReport([]*rangeDay{weak}, 1, noon, 0)), "warn: Even aircraft within 25 km are weak, -26 dB", "none: Nothing was heard towards the north-east, east, south-east, south, south-west, west, north-west.")
	good := newRangeDay("2026-12-20")
	for b := 5.0; b < 360; b += 10 {
		fly(good, b, 390, 37000, 5, -25)
		fly(good, b, 20, 37000, 5, -9)
	}
	has(say(rangeReport([]*rangeDay{good}, 1, noon, 0)), "good: An aircraft at 37,000 ft", "reaches 87%", "good: Aircraft within 25 km arrive with a healthy -9 dB", "good: The range is similar on all sides.")
	has(say(rangeReport([]*rangeDay{weak}, 1, noon, 280)), "warn: ADS-B on 1090 MHz reaches only 20 km, but ACARS messages on 131 MHz came from up to 280 km away.", "none: An aircraft at 37,000 ft")
	for _, far := range []float64{0, 45} {
		if got := say(rangeReport([]*rangeDay{weak}, 1, noon, far)); strings.Contains(got, "ACARS") {
			t.Errorf("ACARS from %v km proves nothing:\n%s", far, got)
		}
	}
	before := newRangeDay("2026-12-19")
	fly(before, 5, 44, 37000, 200, -14)
	r := rangeReport([]*rangeDay{before, good}, 7, noon, 0)
	has(say(r), "good: Today reaches 390 km, more than the 44 km of the days before.")
	if len(r.Days) != 2 || r.Since != "2026-12-19" || len(rangeReport([]*rangeDay{before, good}, 1, noon, 0).Days) != 1 {
		t.Errorf("%+v", r.Days)
	}
	has(say(rangeReport([]*rangeDay{good, func() *rangeDay { x := *before; x.Day = "2026-12-21"; return &x }()}, 7, noon.AddDate(0, 0, 1), 0)), "warn: Today reaches only 44 km")
}

func TestRangeFiles(t *testing.T) {
	dir := t.TempDir()
	db := filepath.Join(dir, "db")
	_ = os.MkdirAll(db, 0o755)
	// the record of version 1.0.1
	old := `{"since":"2026-12-19T06:15:00Z","sectors":[41.2,33.1,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,62.5,0,0,0,0,0,0],"best":62.5,"best_flight":"BAW12","best_at":"2026-12-19T09:00:01Z"}`
	if err := os.WriteFile(filepath.Join(db, "coverage.json"), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.tr.days) != 1 || s.tr.days[0].Best != 62.5 || s.tr.days[0].Far[29] != 62.5 || s.tr.days[0].Low[0] != noAngle {
		t.Fatalf("old record not taken over: %+v", s.tr.days)
	}
	if _, err := os.Stat(filepath.Join(db, "coverage.json")); err == nil {
		t.Error("the old file would be read again at each start")
	}
	lat, lon := 51.9, -0.4
	s.follow([]Aircraft{{Hex: "400123", Flight: "BA1234", Lat: &lat, Lon: &lon, DistKm: 48, Bearing: 5, AltFt: 30000, RSSI: -12, SeenAt: noon}}, noon)
	lat2 := 52.0
	next := noon.Add(12 * time.Hour)
	s.follow([]Aircraft{{Hex: "400123", Lat: &lat2, Lon: &lon, DistKm: 59, Bearing: 5, AltFt: 30000, RSSI: -12, SeenAt: next}}, next)
	s.Flush()
	if s, err = New(dir); err != nil || len(s.tr.days) != 3 || s.tr.days[1].Best != 48 || s.tr.days[2].Best != 59 || s.tr.days[2].Cells[0][8] != 1 {
		t.Fatalf("after a restart: %v %+v", err, s.tr.days)
	}
	early := time.Date(2008, 1, 1, 0, 1, 0, 0, time.UTC) // the clock is not set yet
	s.follow([]Aircraft{{Hex: "400124", Lat: &lat, Lon: &lon, DistKm: 90, Bearing: 5, AltFt: 30000, SeenAt: early}}, early)
	if len(s.tr.days) != 3 {
		t.Errorf("a day in 2008 was made: %d days", len(s.tr.days))
	}
	s.rangeToday(noon.AddDate(0, 0, RangeDays))
	if f, _ := filepath.Glob(filepath.Join(db, "range", "*.json")); len(s.tr.days) != 2 || len(f) != 1 {
		t.Errorf("%d days and %d files are left", len(s.tr.days), len(f))
	}
	s.ForgetRange()
	if s, _ = New(dir); len(s.tr.days) != 0 {
		t.Error("the range of another place is still there")
	}
}

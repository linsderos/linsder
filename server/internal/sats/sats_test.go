package sats

import (
	"testing"
	"time"
)

func TestPredictPassesISS(t *testing.T) {
	// Representative ISS TLE near epoch 2026-12-24
	l1 := "1 25544U 98067A   26358.50000000  .00016717  00000-0  29812-3 0  9997"
	l2 := "2 25544  51.6416 247.4627 0006703 130.5360 325.0288 15.72125391563537"
	from := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

	passes := PredictPasses(l1, l2, 51.4779, -0.0015, from, 24)
	if len(passes) == 0 {
		t.Fatal("expected at least one ISS pass in 24h over Greenwich")
	}
	for _, p := range passes {
		dur := p.LOS.Sub(p.AOS).Minutes()
		if dur < 1 || dur > 15 {
			t.Fatalf("unexpected pass duration %.1f min: %+v", dur, p)
		}
		if p.MaxEl <= 0 || p.MaxEl > 90 {
			t.Fatalf("unexpected max elevation %.1f deg: %+v", p.MaxEl, p)
		}
	}
}

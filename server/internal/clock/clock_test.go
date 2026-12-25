package clock

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"math/rand"
	"testing"
	"time"

	"github.com/nanobiolog/linsder-os/server/internal/config"
)

func TestTracking(t *testing.T) { // a real answer
	c, err := parseTracking("4DECB680,77.236.182.128,3,1798178580.556394391,0.000480688,-0.000524787,0.004211869,3.731,-0.019,4.461,0.015837573,0.002696555,258.9,Normal\n")
	if err != nil || !c.Synced || c.Stratum != 3 || math.Abs(c.OffsetMs-0.4807) > 0.001 || c.ErrorMs < 10 || c.ErrorMs > 12 {
		t.Fatalf("%+v %v", c, err)
	}
	if c, _ := parseTracking("00000000,,0,0.0,0,0,0,0,0,0,1,1,0,Not synchronised"); c.Synced {
		t.Error("unsynchronised clock reported as good")
	}
	if _, err := parseTracking("506 Cannot talk to daemon"); err == nil {
		t.Error("error text accepted")
	}
}

// synth makes `sec` seconds of receiver audio: carrier or pulses in noise, starting at t0.
func synth(st Station, t0 time.Time, sec int, offHz, amp, noise, lateMs float64, pulses bool) []byte {
	r := rand.New(rand.NewSource(3))
	var b bytes.Buffer
	for i := 0; i < sec*audioRate; i++ {
		at := t0.Add(time.Duration(float64(i) / audioRate * 1e9))
		ms := math.Mod(float64(at.Nanosecond())/1e6-lateMs+1000, 1000)
		ph := 2 * math.Pi * float64(i) / audioRate
		v := 0.0
		switch {
		case !pulses:
			v = amp * math.Sin(ph*(tone+offHz))
		case st.Kind == "pulse" && ms < 100:
			v = amp * math.Sin(ph*(tone+offHz))
		case st.Kind == "tick":
			v = amp * math.Sin(ph*(tone+offHz))
			if ms < 10 {
				v += amp * 0.5 * math.Sin(ph*(2*tone+offHz))
			}
		}
		v += r.NormFloat64() * noise
		_ = binary.Write(&b, binary.LittleEndian, int16(math.Max(-1, math.Min(1, v))*32000))
	}
	return b.Bytes()
}

func run(t *testing.T, st Station, t0 time.Time, audio []byte) RadioResult {
	cfg, err := config.NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := New(cfg, true)
	n := 0
	// Each read of 50 ms is handed over at the moment it would arrive.
	clock := func() time.Time { n++; return t0.Add(time.Duration(n-1) * 50 * time.Millisecond) }
	_ = s.process(context.Background(), bytes.NewReader(audio), nil, st, clock)
	return *s.radio
}

func TestRadioClock(t *testing.T) {
	st := station("rwm-9996")
	t0 := time.Date(2026, 12, 25, 6, 11, 0, 370e6, time.UTC) // one pulse per second
	r := run(t, st, t0, synth(st, t0, 45, 3.2, 0.12, 0.2, 31, true))
	if !r.Ticks || r.TickMs == nil || math.Abs(*r.TickMs-31) > 6 {
		t.Fatalf("pulse at 31 ms: %+v ms=%v", r, r.TickMs)
	}
	if r.OffsetMs == nil || math.Abs(*r.OffsetMs) > uncertainMs {
		t.Errorf("offset %v", r.OffsetMs)
	}
	t0 = time.Date(2026, 12, 25, 6, 1, 0, 0, time.UTC) // steady carrier
	r = run(t, st, t0, synth(st, t0, 30, -7.37, 0.02, 0.2, 0, false))
	if !r.Carrier || math.Abs(r.OffsetHz+7.37) > 0.05 || math.Abs(r.PPM-0.74) > 0.01 || r.Ticks {
		t.Errorf("carrier %+v", r)
	}
	wwv := station("wwv-10")
	r = run(t, wwv, t0, synth(wwv, t0, 60, 1, 0.1, 0.1, 40, true))
	if !r.Ticks || math.Abs(*r.TickMs-40) > 8 || r.OffsetMs != nil {
		t.Errorf("tick %+v ms=%v", r, r.TickMs)
	}
}

// Plain noise must never be reported as a signal.
func TestRadioNoise(t *testing.T) {
	for _, id := range []string{"rwm-9996", "wwv-10"} {
		st := station(id)
		t0 := time.Date(2026, 12, 25, 6, 11, 0, 0, time.UTC)
		if r := run(t, st, t0, synth(st, t0, 60, 0, 0, 0.2, 0, false)); r.Ticks || r.Carrier {
			t.Errorf("%s: heard something in noise: %+v", id, r)
		}
	}
}

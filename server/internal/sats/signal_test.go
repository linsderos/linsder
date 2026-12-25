package sats

import (
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeIQ makes a recording of noise with a 72 ksym/s signal that is present in the middle third.
func writeIQ(t *testing.T, noise, signal float64) string {
	t.Helper()
	const rate, n = 1024000, 1 << 21
	rng, buf := rand.New(rand.NewSource(1)), make([]byte, 0, 2*n)
	put := func(v float64) byte { return byte(math.Max(0, math.Min(255, math.Round(127.4+128*v)))) }
	var i, q float64
	for k := 0; k < n; k++ {
		if k%(rate/72000) == 0 {
			i, q = float64(rng.Intn(2)*2-1), float64(rng.Intn(2)*2-1)
		}
		a := 0.0
		if k > n/3 && k < 2*n/3 {
			a = signal
		}
		buf = append(buf, put(a*i+noise*rng.NormFloat64()), put(a*q+noise*rng.NormFloat64()))
	}
	p := filepath.Join(t.TempDir(), "r.cu8")
	if err := os.WriteFile(p, buf, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestMeasureSignal(t *testing.T) {
	for _, c := range []struct {
		name          string
		noise, signal float64
		want          string
	}{
		{"noise only", 0.05, 0, "No trace"},
		{"weak satellite", 0.05, 0.02, "was heard"},
		{"silence", 0.0005, 0, "almost silent"},
		{"overload", 0.9, 0, "overloaded"},
	} {
		s, err := MeasureSignal(writeIQ(t, c.noise, c.signal), 1024000)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(s.Advice(), c.want) {
			t.Errorf("%s: %+v gives %q", c.name, s, s.Advice())
		}
	}
}

func TestSatdumpLine(t *testing.T) {
	if got := satdumpLine("[07:31:53 - 25/12/2026] \x1b[36m(D)  - cheops_link\x1b[m"); got != "" {
		t.Errorf("debug line kept: %q", got)
	}
	if got := satdumpLine("[07:35:55 - 25/12/2026] \x1b[32m(I) Done! Goodbye\x1b[m"); got != "(I) Done! Goodbye" {
		t.Errorf("got %q", got)
	}
}

package spacewx

import (
	"os"
	"testing"
)

func load(t *testing.T, name string) []byte {
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The files in testdata are real answers saved on 2026-12-25.
func TestParsers(t *testing.T) {
	var d Data
	if err := parseKp(load(t, "kp.json"), &d); err != nil {
		t.Fatal(err)
	}
	fc := 0
	for _, p := range d.Kp {
		if p.Forecast {
			fc++
		}
	}
	if len(d.Kp) < 70 || fc == 0 || d.KpNow <= 0 {
		t.Fatalf("kp points %d, forecast %d, now %v", len(d.Kp), fc, d.KpNow)
	}
	if err := parseScales(load(t, "scales.json"), &d); err != nil || d.Today.R == nil || d.Today.G == nil || len(d.Outlook) != 3 {
		t.Fatalf("scales %+v %v", d.Today, err)
	}
	if err := parseFlare(load(t, "flare.json"), &d); err != nil || d.Flare.Now == "" || d.Flare.MaxTime == nil {
		t.Fatalf("flare %+v %v", d.Flare, err)
	}
	if err := parseAlerts(load(t, "alerts.json"), &d); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "[]", "{}", "[{\"time_tag\":5}]", "<html>"} {
		if parseKp([]byte(bad), &Data{}) == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if b, _ := Estimate(92, 2, nil); len(b) != 8 {
		t.Fatal("no estimate")
	}
}

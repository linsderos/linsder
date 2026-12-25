package sats

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nanobiolog/linsder-os/server/internal/config"
	"github.com/nanobiolog/linsder-os/server/internal/radio"
	"github.com/nanobiolog/linsder-os/server/internal/store"
)

const cfgSample = `{ // SatDump's file has comments
 "viewer": { "instruments": { "msu_mr": { "handler": "x", "rgb_composites": {
   "AVHRR 221 False Color": { "equation": "ch2, ch2, ch1", "geo_correct": true },
   /* old { */ "Day Microphysics": { "equation": "ch1", "project": { "config": [1, {"a": "}"}] } },
   "10.8µm Thermal IR (Uncalibrated)": { "equation": "1 - ch5" } } },
  "other": { "rgb_composites": { "No": {} } } } } }`

func TestSettings(t *testing.T) {
	if n := recipeNames(cfgSample); len(n) != 3 || n[1] != "Day Microphysics" {
		t.Fatalf("recipes %q", n)
	}
	raw, err := satdumpSettings([]byte(cfgSample))
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		Viewer struct {
			Instruments map[string]struct {
				C map[string]map[string]any `json:"rgb_composites"`
			}
		}
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	c := v.Viewer.Instruments["msu_mr"].C
	if c["AVHRR 221 False Color"]["draw_shores_overlay"] != true || c["Day Microphysics"]["autogen"] != false {
		t.Fatalf("%s", raw)
	}
	if p, ok := c["AVHRR 221 False Color"]["project"]; !ok || p != nil {
		t.Error("the world map projection must be removed with null")
	}
	if _, invented := c["AVHRR 3a21 False Color"]; invented {
		t.Error("a recipe SatDump does not know was added")
	}
}

func service(t *testing.T) *Service {
	dir := t.TempDir()
	cfg, err := config.NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	return New(cfg, st, radio.New(cfg, st, true, dir), dir, true)
}

func TestPrepareAndJudge(t *testing.T) {
	s := service(t)
	r := refs[1]
	o, _ := NewOrbit(r.l1, r.l2)
	s.put(Element{NORAD: 59051, Name: r.name, L1: r.l1, L2: r.l2, Epoch: o.Epoch})
	out := t.TempDir()
	args, env, err := s.prepareSatdump(out, 1)
	if err != nil || len(args) != 2 || !strings.HasPrefix(env[0], "HOME=") {
		t.Fatalf("%v %v %v", args, env, err)
	}
	raw, _ := os.ReadFile(args[1])
	if l1, _, ok := splitTLE(string(raw)); !ok || !strings.Contains(l1, "26358.19117") {
		t.Fatalf("elements were not moved by one day:\n%s", raw)
	}
	pass := ts("2026-12-25 12:29:28")
	write := func(at time.Time) {
		d, _ := json.Marshal(dataset{Satellite: "METEOR-M2-4", Timestamp: float64(at.Unix())})
		_ = os.WriteFile(filepath.Join(out, "dataset.json"), d, 0o644)
	}
	check := func(want string, days int) {
		t.Helper()
		if q, note := s.judgeMap(out, pass, days); q != want {
			t.Errorf("got %s (%s), want %s", q, note, want)
		}
	}
	check("unknown", 0)
	write(pass.Add(40 * time.Second))
	check("good", 0)
	check("wrong", 1)
	write(pass.Add(24*time.Hour + time.Minute))
	check("good", 1) // decoded after Moscow midnight with shifted elements
	check("wrong", 0)
	write(pass.Add(3 * time.Hour))
	check("wrong", 0)
	pass = pass.AddDate(0, 0, 6)
	write(pass)
	check("fair", 0)
	pass = ts("2026-12-25 21:02:00") // midnight in Moscow
	write(pass)
	check("poor", 0)
}

func TestPickAndMap(t *testing.T) {
	prods := []string{"MSU-MR/MSU-MR-1.png", "MSU-MR/msu_mr_rgb_AVHRR_221_False_Color.png", "MSU-MR/msu_mr_rgb_AVHRR_221_False_Color_corrected.png",
		"MSU-MR/msu_mr_rgb_AVHRR_221_False_Color_corrected_map.png", "MSU-MR/msu_mr_rgb_AVHRR_221_False_Color_map.png",
		"MSU-MR/msu_mr_10.8um_Thermal_IR_(Uncalibrated)_corrected.png", "MSU-MR/msu_mr_10.8um_Thermal_IR_(Uncalibrated)_corrected_map.png"}
	day := PickMain("", prods, false)
	if day != prods[2] || mapOf(day, prods) != prods[3] {
		t.Errorf("day %s, map %s", day, mapOf(day, prods))
	}
	if n := PickMain("", prods, true); n != prods[5] || mapOf(n, prods) != prods[6] {
		t.Errorf("night %s", n)
	}
}

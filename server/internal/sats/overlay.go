package sats

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Map lines on Meteor images only land on the real coast when SatDump gets three
// things right: fresh orbital elements, the scan time sent by the satellite, and
// the date. The satellite sends the time of day only; SatDump adds the computer's
// date at the moment of decoding. This file supplies the elements, asks for the
// lines, checks the dates afterwards and says honestly how good the match is.

// satdumpHome is a private settings folder, so nothing depends on /root (which is
// lost at every restart of the live USB system).
func (s *Service) satdumpHome() string { return filepath.Join(s.dataDir, "satdump", ".home") }

// recipes are the Meteor pictures worth making. The rest is switched off: every
// extra picture costs minutes on a small computer.
var keepRecipes = []string{"AVHRR 221 False Color", "AVHRR 3a21 False Color", "MSU-MR 124 False Color", "AVHRR 124 False Color", "10.8µm Thermal IR (Uncalibrated)"}

func satdumpSettings(master []byte) ([]byte, error) {
	names := append([]string(nil), keepRecipes...)
	var drop []string
	if all := recipeNames(string(master)); len(all) > 0 {
		names = names[:0]
		for _, n := range all {
			keep := false
			for _, k := range keepRecipes {
				keep = keep || k == n
			}
			if keep {
				names = append(names, n)
			} else {
				drop = append(drop, n)
			}
		}
	}
	comps := map[string]any{}
	for _, n := range names {
		comps[n] = map[string]any{
			"draw_map_overlay": true, "draw_shores_overlay": true, "draw_latlon_overlay": true, "draw_cities_overlay": false,
			"borders_color": []float64{1, 0.85, 0.25}, "shores_color": []float64{0.25, 1, 0.45}, "latlon_color": []float64{0.55, 0.65, 0.8},
			"project": nil, // the extra world map would need minutes and much memory
		}
	}
	for _, n := range drop {
		comps[n] = map[string]any{"autogen": false}
	}
	return json.MarshalIndent(map[string]any{
		"viewer": map[string]any{"instruments": map[string]any{"msu_mr": map[string]any{"rgb_composites": comps}}},
		"satdump_general": map[string]any{
			"log_to_file":         map[string]any{"value": false},
			"tle_update_interval": map[string]any{"value": "Never"},
		},
	}, "", " ")
}

// recipeNames lists the MSU-MR recipes in SatDump's own settings file. That file has
// comments, so it is scanned by nesting depth instead of parsed as JSON.
func recipeNames(cfg string) []string {
	i := strings.Index(cfg, `"msu_mr": {`)
	if i < 0 {
		return nil
	}
	j := strings.Index(cfg[i:], `"rgb_composites": {`)
	if j < 0 {
		return nil
	}
	p := i + j + len(`"rgb_composites": {`)
	depth := 1
	var out []string
	for p < len(cfg) && depth > 0 {
		switch c := cfg[p]; {
		case c == '/' && p+1 < len(cfg) && cfg[p+1] == '/':
			for p < len(cfg) && cfg[p] != '\n' {
				p++
			}
		case c == '/' && p+1 < len(cfg) && cfg[p+1] == '*':
			if k := strings.Index(cfg[p+2:], "*/"); k >= 0 {
				p += k + 3
			} else {
				return out
			}
		case c == '"':
			q := p + 1
			for q < len(cfg) && cfg[q] != '"' {
				if cfg[q] == '\\' {
					q++
				}
				q++
			}
			if q >= len(cfg) {
				return out
			}
			if depth == 1 {
				out = append(out, cfg[p+1:q])
			}
			p = q
		case c == '{' || c == '[':
			depth++
		case c == '}' || c == ']':
			depth--
		}
		p++
	}
	return out
}

// prepareSatdump writes the settings and an element file for one satellite. days
// shifts the elements when SatDump is known to use another date than the pass.
func (s *Service) prepareSatdump(outDir string, days int) (args []string, env []string, err error) {
	home := s.satdumpHome()
	cfgDir := filepath.Join(home, ".config", "satdump")
	if err = os.MkdirAll(cfgDir, 0o755); err != nil {
		return nil, nil, err
	}
	master, _ := os.ReadFile("/usr/local/share/satdump/satdump_cfg.json")
	raw, err := satdumpSettings(master)
	if err != nil {
		return nil, nil, err
	}
	if err = os.WriteFile(filepath.Join(cfgDir, "settings.json"), raw, 0o644); err != nil {
		return nil, nil, err
	}
	var b strings.Builder
	s.mu.Lock()
	for _, n := range []int{57166, 59051} { // SatDump reads from the signal which one it is
		e, ok := s.elements[n]
		if !ok {
			continue
		}
		l1, l2, serr := ShiftTLE(e.L1, e.L2, days)
		if serr != nil || !ChecksumOK(l1, l2) {
			continue
		}
		fmt.Fprintf(&b, "%s\n%s\n%s\n", e.Name, l1, l2)
	}
	s.mu.Unlock()
	if b.Len() == 0 {
		return nil, []string{"HOME=" + home}, nil
	}
	path := filepath.Join(outDir, "orbit.txt")
	if err = os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return nil, nil, err
	}
	return []string{"--tle_override", path}, []string{"HOME=" + home}, nil
}

// dataset is SatDump's summary of a decode.
type dataset struct {
	Satellite string  `json:"satellite"`
	Timestamp float64 `json:"timestamp"` // middle of the picture, unix seconds
}

func readDataset(dir string) (d dataset, ok bool) {
	raw, err := os.ReadFile(filepath.Join(dir, "dataset.json"))
	if err != nil || json.Unmarshal(raw, &d) != nil || d.Timestamp < 1e9 {
		return d, false
	}
	return d, true
}

// dayError compares the picture's own time with the time of the pass. days is the
// whole number of days SatDump is off; rest is what remains and should be minutes.
func dayError(picture float64, pass time.Time) (days int, rest time.Duration) {
	diff := picture - float64(pass.Unix())
	days = int(math.Round(diff / 86400))
	return days, time.Duration((diff - float64(days)*86400) * float64(time.Second))
}

func noradOf(satellite string) int {
	u := strings.ToUpper(strings.ReplaceAll(satellite, " ", "-"))
	switch {
	case strings.Contains(u, "M2-3"):
		return 57166
	case strings.Contains(u, "M2-4"):
		return 59051
	}
	return 0
}

// judgeMap decides what may be said about the map lines.
func (s *Service) judgeMap(dir string, pass time.Time, days int) (quality, note string) {
	d, ok := readDataset(dir)
	if !ok {
		return "unknown", "SatDump left no time record, so the map lines could not be checked"
	}
	left, rest := dayError(d.Timestamp, pass)
	if left != days || rest > 20*time.Minute || rest < -20*time.Minute {
		return "wrong", "The time inside the picture does not fit this pass, so the map lines are off"
	}
	if moscowDay(pass.Add(-8*time.Minute)) != moscowDay(pass.Add(8*time.Minute)) {
		return "poor", "This pass ran across midnight in Moscow, where the satellite's clock starts again, so part of the lines can be off"
	}
	s.mu.Lock()
	e, have := s.elements[noradOf(d.Satellite)]
	s.mu.Unlock()
	if !have {
		return "none", "No orbital data for this satellite, so no map lines"
	}
	switch age := math.Abs(pass.Sub(e.Epoch).Hours()) / 24; {
	case age <= 3:
		return "good", fmt.Sprintf("Orbital data was %.1f days old and the satellite's clock fits the pass", age)
	case age <= 10:
		return "fair", fmt.Sprintf("Orbital data was %.0f days old: lines can be off by a few kilometres", age)
	default:
		return "poor", fmt.Sprintf("Orbital data was %.0f days old: do not trust the lines", age)
	}
}

// Package power reads the battery, puts the computer to sleep or switches it off, now or
// on a timetable, and wakes it again with the alarm of its hardware clock.
package power

import (
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Battery is one reading. Watts is what flows out of the battery while it feeds the
// computer (then it is the whole consumption) or into it while charging.
type Battery struct {
	Present     bool    `json:"present"`
	OnAC        bool    `json:"on_ac"`
	State       string  `json:"state"` // discharging, charging, full, idle
	Percent     float64 `json:"percent"`
	Watts       float64 `json:"watts"`
	Volts       float64 `json:"volts"`
	WhLeft      float64 `json:"wh_left"`
	WhFull      float64 `json:"wh_full"`
	WhNew       float64 `json:"wh_new"` // when the battery was new
	Health      float64 `json:"health"` // percent of new
	MinutesLeft int     `json:"minutes_left"`
}

func readNum(path string) (float64, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64)
	return v, err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
}

func readText(path string) string {
	raw, _ := os.ReadFile(path)
	return strings.ToLower(strings.TrimSpace(string(raw)))
}

// readBattery understands both kinds of battery driver: charge in µAh or energy in µWh.
func readBattery(root string) (b Battery) {
	dirs, _ := filepath.Glob(filepath.Join(root, "sys/class/power_supply/*"))
	sort.Strings(dirs)
	bat := ""
	mains, online := false, false
	for _, d := range dirs {
		switch readText(d + "/type") {
		case "mains", "usb":
			mains = true
			if v, ok := readNum(d + "/online"); ok && v == 1 {
				online = true
			}
		case "battery":
			if v, ok := readNum(d + "/present"); bat == "" && (!ok || v == 1) {
				bat = d
			}
		}
	}
	b.OnAC = online || (!mains && bat == "")
	if bat == "" {
		return b
	}
	b.Present = true
	volts, _ := readNum(bat + "/voltage_now")
	nominal, ok := readNum(bat + "/voltage_min_design")
	if !ok || nominal <= 0 {
		nominal = volts
	}
	b.Volts = volts / 1e6
	now, isCharge := readNum(bat + "/charge_now")
	full, _ := readNum(bat + "/charge_full")
	design, _ := readNum(bat + "/charge_full_design")
	toWh := nominal / 1e6 / 1e6
	if !isCharge {
		now, _ = readNum(bat + "/energy_now")
		full, _ = readNum(bat + "/energy_full")
		design, _ = readNum(bat + "/energy_full_design")
		toWh = 1e-6
	}
	b.WhLeft, b.WhFull, b.WhNew = now*toWh, full*toWh, design*toWh
	if full > 0 {
		b.Percent = math.Max(0, math.Min(100, now/full*100))
	} else {
		b.Percent, _ = readNum(bat + "/capacity")
	}
	if design > 0 {
		b.Health = math.Min(100, full/design*100)
	}
	if v, ok := readNum(bat + "/power_now"); ok {
		b.Watts = math.Abs(v) / 1e6
	} else if v, ok := readNum(bat + "/current_now"); ok {
		b.Watts = math.Abs(v) / 1e6 * b.Volts
	}
	if b.Watts > 200 { // some batteries answer nonsense for a moment after plugging in
		b.Watts = 0
	}
	switch st := readText(bat + "/status"); {
	case st == "discharging" || st == "charging" || st == "full":
		b.State = st
	case !b.OnAC:
		b.State = "discharging"
	default:
		b.State = "idle"
	}
	return b
}

// minutesLeft estimates the time to empty, or to full, from the average power.
func (b Battery) minutesLeft(avgWatts float64) int {
	if avgWatts < 0.3 {
		return 0
	}
	wh := 0.0
	switch b.State {
	case "discharging":
		wh = b.WhLeft
	case "charging":
		wh = b.WhFull - b.WhLeft
	}
	return int(math.Round(math.Max(0, math.Min(wh/avgWatts*60, 6000))))
}

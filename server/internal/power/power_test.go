package power

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nanobiolog/linsder-os/server/internal/config"
)

// fake builds a copy of the system files as a laptop shows them.
type fake struct {
	root  string
	s     *Service
	now   time.Time
	cfg   config.PowerConfig
	busy  string
	pass  []Pass
	held  []string
	cmds  []string
	onRun func(string)
}

func (f *fake) put(path, text string) {
	p := filepath.Join(f.root, path)
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		panic(err)
	}
}
func (f *fake) get(path string) string {
	b, _ := os.ReadFile(filepath.Join(f.root, path))
	return string(b)
}

const bat = "sys/class/power_supply/BAT0/"

func newFake(t *testing.T) *fake {
	f := &fake{root: t.TempDir(), now: time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC), cfg: config.DefaultConfig().Power}
	f.put("sys/class/power_supply/ACAD/type", "Mains\n")
	f.put("sys/class/power_supply/ACAD/online", "0\n")
	for k, v := range map[string]string{"type": "Battery", "present": "1", "status": "Discharging", "charge_full": "3968000", "charge_full_design": "4400000",
		"charge_now": "1184000", "current_now": "1081000", "voltage_now": "10481000", "voltage_min_design": "10800000", "capacity": "30"} {
		f.put(bat+k, v+"\n")
	}
	f.put("sys/power/state", "freeze mem disk\n")
	f.put("sys/class/rtc/rtc0/wakealarm", "")
	f.put("sys/class/rtc/rtc0/since_epoch", strconv.FormatInt(f.now.Unix()-40, 10)) // the hardware clock is 40 s slow
	f.put("proc/uptime", "3600.00 7000.00\n")
	f.s = New(f.root, false, Deps{
		Config: func() config.PowerConfig { return f.cfg }, Zone: func() *time.Location { return time.FixedZone("local", 3*3600) },
		Busy: func() string { return f.busy }, Passes: func() []Pass { return f.pass }, Hold: func(w string) { f.held = append(f.held, w) },
		Mode: func() string { return "ft8" }, Running: func() bool { return false }, Sane: func(time.Time) bool { return true }, Changed: func() {}, Log: func(string) {},
	})
	f.s.root = f.root
	f.s.now = func() time.Time { return f.now }
	f.s.run = func(n string, a ...string) error {
		f.cmds = append(f.cmds, strings.Join(append([]string{n}, a...), " "))
		if f.onRun != nil {
			f.onRun(n)
		}
		return nil
	}
	return f
}

func near(t *testing.T, what string, got, want, tol float64) {
	t.Helper()
	if got < want-tol || got > want+tol {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

func TestBatteryReading(t *testing.T) {
	f := newFake(t)
	b := readBattery(f.root)
	if !b.Present || b.OnAC || b.State != "discharging" {
		t.Fatalf("%+v", b)
	}
	near(t, "percent", b.Percent, 29.8, 0.1)
	near(t, "watts", b.Watts, 11.33, 0.01)
	near(t, "energy left", b.WhLeft, 12.8, 0.1)
	near(t, "health", b.Health, 90.2, 0.1)
	near(t, "minutes", float64(b.minutesLeft(b.Watts)), 68, 1)

	f.put("sys/class/power_supply/ACAD/online", "1")
	f.put(bat+"status", "Charging")
	if b = readBattery(f.root); !b.OnAC || b.State != "charging" || b.minutesLeft(20) != 90 {
		t.Errorf("charging: %+v %d", b, b.minutesLeft(20))
	}
	if b = readBattery(t.TempDir()); b.Present || !b.OnAC {
		t.Errorf("a computer without battery: %+v", b)
	}
}

func TestWindow(t *testing.T) {
	tr := time.FixedZone("local", 3*3600)
	at := func(day, h, m int) time.Time { return time.Date(2026, 12, day, h, m, 0, 0, tr) }
	p := config.PowerConfig{ScheduleOn: true, SleepAt: "23:30", WakeAt: "07:00", Days: []int{5}} // Friday nights; the 25th is a Friday
	for _, c := range []struct {
		t   time.Time
		in  bool
		end time.Time
	}{
		{at(25, 23, 29), false, time.Time{}}, {at(25, 23, 30), true, at(26, 7, 0)}, {at(26, 3, 0), true, at(26, 7, 0)},
		{at(26, 7, 0), false, time.Time{}}, {at(25, 3, 0), false, time.Time{}}, {at(26, 23, 45), false, time.Time{}},
	} {
		if end, in := window(p, c.t, tr); in != c.in || (in && !end.Equal(c.end)) {
			t.Errorf("%v: in=%v end=%v", c.t, in, end)
		}
	}
	p.SleepAt, p.WakeAt = "09:00", "17:00"
	if end, in := window(p, at(25, 12, 0), tr); !in || !end.Equal(at(25, 17, 0)) {
		t.Errorf("day sleep: %v %v", in, end)
	}
	if s, ok := nextStart(p, at(25, 12, 0), tr); !ok || !s.Equal(time.Date(2027, 1, 1, 9, 0, 0, 0, tr)) {
		t.Errorf("next start %v %v", s, ok)
	}
	p.ScheduleOn = false
	if _, in := window(p, at(25, 12, 0), tr); in {
		t.Error("a timetable that is off still acts")
	}
}

func TestSleepAndWakeByAlarm(t *testing.T) {
	f := newFake(t)
	if _, err := f.s.Schedule("sleep", f.now, f.now.Add(2*time.Hour), "user"); err != nil {
		t.Fatal(err)
	}
	alarm := ""
	f.onRun = func(n string) {
		if n == "sync" { // the moment before sleeping
			alarm = f.get("sys/class/rtc/rtc0/wakealarm")
			f.now = f.now.Add(2*time.Hour + 5*time.Second)
		}
	}
	// "sync" moves the clock, so `before` is late here; what counts is who woke it.
	f.s.fire()
	if want := strconv.FormatInt(time.Date(2026, 12, 25, 14, 0, 0, 0, time.UTC).Unix()-40, 10); alarm != want {
		t.Errorf("alarm %q, want %q in the hardware clock's own time", alarm, want)
	}
	if f.get("sys/power/state") != "mem" {
		t.Error("did not sleep")
	}
	r := f.s.Report()
	if len(r.Events) != 1 || r.Events[0].By != "alarm" || !r.Proven["sleep"] || r.Plan != nil {
		t.Errorf("events %+v proven %v", r.Events, r.Proven)
	}
	if len(f.held) != 2 || f.held[0] == "" || f.held[1] != "" {
		t.Errorf("receiver was not stopped and restarted: %q", f.held)
	}
}

// Without a confirmed alarm nothing may go to sleep that was supposed to wake again.
func TestNoAlarmNoSleep(t *testing.T) {
	f := newFake(t)
	_, _ = f.s.Schedule("sleep", f.now, f.now.Add(time.Hour), "user")
	_ = os.Remove(filepath.Join(f.root, "sys/class/rtc/rtc0/since_epoch"))
	f.s.fire()
	if f.get("sys/power/state") == "mem" || len(f.held) != 0 {
		t.Error("slept without an alarm")
	}
	if e := f.s.Report().Events; len(e) != 1 || e[0].Error == "" {
		t.Errorf("the reason is missing: %+v", e)
	}
	if _, err := f.s.Schedule("sleep", f.now, f.now.Add(40*24*time.Hour), "user"); err == nil {
		t.Error("an alarm 40 days ahead was accepted")
	}
	if _, err := f.s.Schedule("format", f.now, time.Time{}, "user"); err == nil {
		t.Error("an unknown action was accepted")
	}
}

func (f *fake) settle(n int) {
	for i := 0; i < n; i++ {
		f.s.measure()
		f.s.decide()
	}
}

func TestBatteryGuard(t *testing.T) {
	f := newFake(t)
	f.settle(5)
	if f.s.Summary().Plan != nil {
		t.Fatal("acted at 30 percent")
	}
	f.put(bat+"charge_now", "150000") // 3.8 %
	f.settle(2)
	if f.s.Summary().Plan != nil {
		t.Fatal("two readings are not enough")
	}
	f.settle(1)
	p := f.s.Summary().Plan
	if p == nil || p.Action != "shutdown" || p.Why != "battery" || p.At.Sub(f.now) != time.Minute {
		t.Fatalf("plan %+v", p)
	}
	f.put("sys/class/power_supply/ACAD/online", "1")
	f.settle(1)
	if f.s.Summary().Plan != nil {
		t.Error("the charger must call it off")
	}
	f.put("sys/class/power_supply/ACAD/online", "0")
	f.settle(3)
	if !f.s.Cancel() {
		t.Fatal("nothing to cancel")
	}
	f.settle(5)
	if f.s.Summary().Plan != nil {
		t.Error("came back after being cancelled")
	}
}

func TestTimetable(t *testing.T) {
	f := newFake(t)
	f.cfg.ScheduleOn = true
	f.now = time.Date(2026, 12, 25, 20, 31, 0, 0, time.UTC) // 23:31 at the station
	f.busy = "recording"
	f.settle(1)
	if r := f.s.Report(); r.Plan != nil || r.Waiting != "recording" {
		t.Fatalf("interrupts a recording: %+v %q", r.Plan, r.Waiting)
	}
	f.busy = ""
	f.pass = []Pass{{Name: "METEOR", Start: f.now.Add(10 * time.Minute), End: f.now.Add(24 * time.Minute)}}
	f.settle(1)
	if r := f.s.Report(); r.Plan != nil || r.Waiting != "Waiting for METEOR" {
		t.Fatalf("sleeps right before a pass: %+v %q", r.Plan, r.Waiting)
	}
	f.pass = []Pass{{Name: "METEOR", Start: f.now.Add(3 * time.Hour), End: f.now.Add(195 * time.Minute)}}
	f.settle(1)
	p := f.s.Summary().Plan
	if p == nil || p.Why != "schedule" || p.Wake == nil || !p.Wake.Equal(f.now.Add(3*time.Hour-leadTime)) {
		t.Fatalf("should wake for the pass: %+v", p)
	}
	f.busy = "a recording started"
	f.now = f.now.Add(2 * time.Minute)
	f.s.fire()
	if f.get("sys/power/state") == "mem" {
		t.Fatal("cut off a recording")
	}
	f.busy, f.cfg.WakeForPasses = "", false
	f.settle(1)
	if p = f.s.Summary().Plan; p == nil || !p.Wake.Equal(time.Date(2026, 12, 26, 4, 0, 0, 0, time.UTC)) {
		t.Fatalf("should sleep until 07:00: %+v", p)
	}
	f.s.Cancel()
	f.settle(1)
	if r := f.s.Report(); r.Plan != nil || !strings.HasPrefix(r.Waiting, "Staying awake until") {
		t.Errorf("cancelled, yet %+v %q", r.Plan, r.Waiting)
	}
	f.now = f.now.Add(2 * time.Hour)
	f.cfg.OnlyOnBattery = true
	f.put("sys/class/power_supply/ACAD/online", "1")
	f.put(bat+"status", "Charging")
	f.settle(1)
	if f.s.Summary().Plan != nil {
		t.Error("sleeps although the charger is in")
	}
}

func TestAlarmAfterShutdownIsNoticed(t *testing.T) {
	f := newFake(t)
	wake := f.now.Add(-time.Hour - time.Minute)
	f.s.saved.Events = []Event{{Action: "shutdown", Off: f.now.Add(-5 * time.Hour), Wake: &wake}}
	f.s.judgeBoot() // up for one hour: it started a minute after the alarm
	if e := f.s.Report().Events[0]; e.By != "alarm" || !f.s.Report().Proven["shutdown"] {
		t.Errorf("%+v", e)
	}
	f.s.saved.Events = []Event{{Action: "sleep", Off: f.now.Add(-time.Minute)}}
	f.s.judgeBoot() // the computer was up all the time: only the program restarted
	if e := f.s.Report().Events[0]; e.Back != nil {
		t.Errorf("mistook a program restart for a boot: %+v", e)
	}
}

func TestCheckConfig(t *testing.T) {
	good := config.DefaultConfig().Power
	if err := CheckConfig(good); err != nil {
		t.Fatal(err)
	}
	for name, bad := range map[string]func(*config.PowerConfig){
		"time": func(c *config.PowerConfig) { c.SleepAt = "25:00" }, "same": func(c *config.PowerConfig) { c.WakeAt = c.SleepAt }, "day": func(c *config.PowerConfig) { c.Days = []int{7} },
		"limit": func(c *config.PowerConfig) { c.LowPercent = 90 }, "action": func(c *config.PowerConfig) { c.LowAction = "rm" },
	} {
		c := good
		bad(&c)
		if CheckConfig(c) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

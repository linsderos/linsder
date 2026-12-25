package power

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/linsderos/linsder/server/internal/config"
)

// Deps is what the service needs from the rest of the program.
type Deps struct {
	Config  func() config.PowerConfig
	Zone    func() *time.Location
	Busy    func() string        // what must not be interrupted (a recording), or ""
	Passes  func() []Pass        // passes that will be recorded, soonest first
	Hold    func(string)         // switches the receiver off with a reason, "" lets it continue
	Mode    func() string        // running receiver mode
	Running func() bool          // the receiver has not stopped yet
	Sane    func(time.Time) bool // the date is believable
	Changed func()               // tells open pages
	Log     func(string)
}

// Sample is one minute of history.
type Sample struct {
	T       int64   `json:"t"`
	Percent float64 `json:"p"`
	Watts   float64 `json:"w"`
	AC      bool    `json:"ac"`
}

// Usage is the average consumption while one receiver mode was running on battery.
type Usage struct {
	Sum float64 `json:"sum"`
	N   int     `json:"n"`
}

// Event is one past sleep, shutdown or restart.
type Event struct {
	Action string     `json:"action"`
	Why    string     `json:"why"`
	Off    time.Time  `json:"off"`
	Wake   *time.Time `json:"wake,omitempty"` // when the alarm was set for
	Back   *time.Time `json:"back,omitempty"`
	By     string     `json:"by,omitempty"`      // alarm, person, restart
	UsedWh float64    `json:"used_wh,omitempty"` // taken from the battery while asleep
	Error  string     `json:"error,omitempty"`
	Light  bool       `json:"light,omitempty"`  // slept in the lighter mode
	Missed bool       `json:"missed,omitempty"` // the alarm was due and did nothing
}

type saved struct {
	Samples []Sample         `json:"samples"`
	Usage   map[string]Usage `json:"usage"`
	Events  []Event          `json:"events"`
	Proven  map[string]bool  `json:"proven"` // action -> the alarm has brought it back before
	Missed  map[string]bool  `json:"missed"` // action -> the last alarm did not bring it back
	Light   bool             `json:"light"`  // deep sleep failed here, so the lighter mode is used
}

// Summary goes to every page with the regular status.
type Summary struct {
	Battery
	Plan *Plan `json:"plan,omitempty"`
}

// Report is everything the power page shows.
type Report struct {
	Battery   Battery            `json:"battery"`
	AvgWatts  float64            `json:"avg_watts"`
	Plan      *Plan              `json:"plan,omitempty"`
	NextSleep *time.Time         `json:"next_sleep,omitempty"`
	Waiting   string             `json:"waiting,omitempty"` // why the timetable is not acting now
	Samples   []Sample           `json:"samples"`
	Usage     map[string]float64 `json:"usage"`
	Events    []Event            `json:"events"`
	Proven    map[string]bool    `json:"proven"`
	Missed    map[string]bool    `json:"missed"`
	Light     bool               `json:"light"`
	CanSleep  bool               `json:"can_sleep"`
	CanWake   bool               `json:"can_wake"`
	MHz       float64            `json:"mhz"`
	Screen    string             `json:"screen"`
	Busy      string             `json:"busy,omitempty"`
	NextPass  *Pass              `json:"next_pass,omitempty"`
}

type Service struct {
	d    Deps
	root string // "/" on the computer, a scratch folder in tests
	dir  string
	demo bool
	run  func(name string, args ...string) error
	now  func() time.Time

	mu      sync.Mutex
	bat     Battery
	recent  []float64 // watts, last five minutes
	plan    *Plan
	quiet   time.Time // the timetable stays away until then
	lowSkip bool      // someone cancelled the battery guard; it rests until the charger was in
	lowSeen int
	waiting string
	busy    bool // an action is being carried out
	lastMin time.Time
	saved   saved
}

const tick = 10 * time.Second // between battery readings

func New(dataDir string, demo bool, d Deps) *Service {
	s := &Service{d: d, root: "/", dir: filepath.Join(dataDir, "power"), demo: demo, now: time.Now,
		run: func(n string, a ...string) error { return exec.Command(n, a...).Run() }}
	s.load()
	if demo && len(s.saved.Samples) == 0 {
		s.invent()
	}
	return s
}

// invent fills the demo with a believable day.
func (s *Service) invent() {
	now := s.now()
	for m := 1440; m > 0; m -= 5 {
		x := Sample{T: now.Add(-time.Duration(m) * time.Minute).Unix(), Watts: 10.6 + 1.6*math.Sin(float64(m)/23)}
		switch {
		case m > 1100:
			x.Percent = 95 - float64(1440-m)*0.22
		case m > 660:
			continue // asleep
		case m > 480:
			x.Percent, x.Watts, x.AC = 20+float64(660-m)*0.4, 24, true
		default:
			x.Percent = 92 - float64(480-m)*0.11
		}
		s.saved.Samples = append(s.saved.Samples, x)
	}
	off, back := now.Add(-1100*time.Minute).UTC(), now.Add(-660*time.Minute).UTC()
	s.saved.Events = []Event{{Action: "sleep", Why: "schedule", Off: off, Wake: &back, Back: &back, By: "alarm", UsedWh: 4.1}}
	s.saved.Usage = map[string]Usage{"ft8": {Sum: 1130, N: 100}, "adsb": {Sum: 1240, N: 100}, "acars": {Sum: 1080, N: 100}, "idle": {Sum: 790, N: 100}, "meteor": {Sum: 1310, N: 100}}
	s.saved.Proven["sleep"] = true
}

func (s *Service) load() {
	if raw, err := os.ReadFile(filepath.Join(s.dir, "history.json")); err == nil {
		_ = json.Unmarshal(raw, &s.saved)
	}
	if s.saved.Usage == nil {
		s.saved.Usage = map[string]Usage{}
	}
	if s.saved.Proven == nil {
		s.saved.Proven = map[string]bool{}
	}
	if s.saved.Missed == nil {
		s.saved.Missed = map[string]bool{}
		for i := range s.saved.Events { // written by a version that did not judge this yet
			s.judgeAlarm(&s.saved.Events[i])
		}
	}
}

const alarmGrace = 4 * time.Minute // a slow computer needs this long to start after its alarm

// judgeAlarm learns from a finished event whether the alarm works here. If it fails to end a deep
// sleep, the next try uses the lighter mode, in which more of the hardware stays awake.
func (s *Service) judgeAlarm(e *Event) {
	if e.Wake == nil || e.Back == nil || e.Error != "" {
		return
	}
	switch {
	case e.By == "alarm":
		s.saved.Proven[e.Action], s.saved.Missed[e.Action] = true, false
	case e.Back.Sub(*e.Wake) >= alarmGrace:
		e.Missed = true
		s.saved.Proven[e.Action], s.saved.Missed[e.Action] = false, true
		if e.Action == "sleep" && s.canLight() {
			s.saved.Light = true
		}
	}
}

func (s *Service) save() {
	s.mu.Lock()
	raw, err := json.Marshal(s.saved)
	s.mu.Unlock()
	if err != nil || os.MkdirAll(s.dir, 0o755) != nil {
		return
	}
	tmp := filepath.Join(s.dir, "history.tmp")
	if os.WriteFile(tmp, raw, 0o644) == nil {
		_ = os.Rename(tmp, filepath.Join(s.dir, "history.json"))
	}
}

func (s *Service) path(p string) string { return filepath.Join(s.root, p) }

// ---------- what this computer can do ----------

func (s *Service) canSleep() bool {
	return s.demo || strings.Contains(" "+readText(s.path("sys/power/state"))+" ", " mem ")
}
func (s *Service) canLight() bool {
	return strings.Contains(readText(s.path("sys/power/mem_sleep")), "s2idle")
}
func (s *Service) canWake() bool {
	_, err := os.Stat(s.path("sys/class/rtc/rtc0/wakealarm"))
	return s.demo || err == nil
}

// setAlarm programs the hardware clock and reads it back, so a sleep that depends on
// the alarm never starts without one.
func (s *Service) setAlarm(at time.Time) error {
	f := s.path("sys/class/rtc/rtc0/wakealarm")
	if err := os.WriteFile(f, []byte("0"), 0o644); err != nil {
		return fmt.Errorf("the wake-up alarm cannot be set: %w", err)
	}
	if at.IsZero() {
		return nil
	}
	left := at.Sub(s.now())
	if left < 30*time.Second || left > maxAlarm {
		return errors.New("the wake-up time must be between 30 seconds and 28 days away")
	}
	// Counted from the hardware clock's own time, which may differ from ours.
	base, ok := readNum(s.path("sys/class/rtc/rtc0/since_epoch"))
	if !ok {
		return errors.New("the hardware clock does not answer")
	}
	want := int64(base) + int64(left/time.Second)
	if err := os.WriteFile(f, []byte(strconv.FormatInt(want, 10)), 0o644); err != nil {
		return fmt.Errorf("the wake-up alarm cannot be set: %w", err)
	}
	if got, ok := readNum(f); !ok || math.Abs(got-float64(want)) > 2 {
		return errors.New("the wake-up alarm did not take the time")
	}
	return nil
}

func (s *Service) maxMHz() (cur float64) {
	v, _ := readNum(s.path("sys/devices/system/cpu/cpu0/cpufreq/scaling_cur_freq"))
	return v / 1000
}

// speed caps the processor at its slowest step in economy mode.
func (s *Service) speed(economy bool) {
	cpus, _ := filepath.Glob(s.path("sys/devices/system/cpu/cpu[0-9]*/cpufreq"))
	for _, c := range cpus {
		from := "cpuinfo_max_freq"
		if economy {
			from = "cpuinfo_min_freq"
		}
		want := readText(c + "/" + from)
		if want != "" && readText(c+"/scaling_max_freq") != want {
			_ = os.WriteFile(c+"/scaling_max_freq", []byte(want), 0o644)
		}
	}
}

func (s *Service) screen() string {
	files, _ := filepath.Glob(s.path("sys/class/drm/card*-LVDS-1/dpms"))
	if len(files) == 0 {
		return ""
	}
	return readText(files[0])
}

// ---------- requests ----------

// Schedule sets the one pending action. Asking again replaces it.
func (s *Service) Schedule(action string, at, wake time.Time, why string) (*Plan, error) {
	now := s.now()
	if action != "sleep" && action != "shutdown" && action != "reboot" {
		return nil, errors.New("unknown action")
	}
	if at.Before(now) {
		at = now
	}
	if at.Sub(now) > 7*24*time.Hour {
		return nil, errors.New("at most seven days ahead")
	}
	if action == "sleep" && !s.canSleep() {
		return nil, errors.New("this computer cannot sleep")
	}
	p := &Plan{Action: action, At: at.UTC(), Why: why}
	if !wake.IsZero() && action != "reboot" {
		if !s.canWake() {
			return nil, errors.New("this computer has no wake-up alarm")
		}
		if left := wake.Sub(at); left < time.Minute || left > maxAlarm {
			return nil, errors.New("the wake-up must be 1 minute to 28 days after the start")
		}
		w := wake.UTC()
		p.Wake = &w
	}
	s.mu.Lock()
	if s.busy {
		s.mu.Unlock()
		return nil, errors.New("already on its way")
	}
	s.plan = p
	s.mu.Unlock()
	s.d.Changed()
	return p, nil
}

// Cancel drops the pending action. A cancelled timetable or battery guard rests a while.
func (s *Service) Cancel() bool {
	s.mu.Lock()
	p := s.plan
	s.plan = nil
	if p != nil && p.Why == "schedule" {
		s.quiet = s.now().Add(time.Hour)
	}
	if p != nil && p.Why == "battery" {
		s.lowSkip = true
	}
	s.mu.Unlock()
	if p != nil {
		s.d.Log("power: " + p.Action + " cancelled")
		s.d.Changed()
	}
	return p != nil
}

// NextWakeForPass is the wake-up time for the next pass worth recording after `from`.
func (s *Service) NextWakeForPass(from time.Time) (time.Time, string, bool) {
	for _, p := range s.d.Passes() {
		if t := p.Start.Add(-leadTime); t.Sub(from) >= time.Minute {
			return t, p.Name, true
		}
	}
	return time.Time{}, "", false
}

// ---------- the loop ----------

func (s *Service) Run(ctx context.Context) {
	started := s.now()
	s.mu.Lock()
	s.quiet = started.Add(10 * time.Minute) // time to sign in after switching on
	s.mu.Unlock()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	defer s.save()
	defer s.speed(false)
	checked := false
	for n := 0; ; n++ {
		if n%int(tick/time.Second) == 0 {
			s.measure()
			if !checked && s.d.Sane(s.now()) {
				checked = true
				s.judgeBoot()
			}
			s.decide()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s.fire()
	}
}

func (s *Service) measure() {
	b := s.read()
	now := s.now()
	s.mu.Lock()
	if b.State != s.bat.State {
		s.recent = nil
	}
	if b.Watts > 0 {
		s.recent = append(s.recent, b.Watts)
		if len(s.recent) > int(5*time.Minute/tick) {
			s.recent = s.recent[1:]
		}
	}
	b.MinutesLeft = b.minutesLeft(mean(s.recent))
	s.bat = b
	if b.OnAC {
		s.lowSkip = false
	}
	if b.State == "discharging" && b.Watts > 0 {
		u := s.saved.Usage[s.d.Mode()]
		if u.N >= 4000 { // forget slowly, so a change of habits shows
			u.Sum, u.N = u.Sum/2, u.N/2
		}
		u.Sum += b.Watts
		u.N++
		s.saved.Usage[s.d.Mode()] = u
	}
	store := false
	if b.Present && s.d.Sane(now) && now.Sub(s.lastMin).Abs() >= time.Minute {
		s.lastMin = now
		s.saved.Samples = append(s.saved.Samples, Sample{T: now.Unix(), Percent: math.Round(b.Percent*10) / 10, Watts: math.Round(mean(s.recent)*10) / 10, AC: b.OnAC})
		old := now.Add(-24 * time.Hour).Unix()
		for len(s.saved.Samples) > 0 && s.saved.Samples[0].T < old {
			s.saved.Samples = s.saved.Samples[1:]
		}
		store = len(s.saved.Samples)%15 == 0
	}
	s.mu.Unlock()
	if store {
		s.save()
	}
}

func (s *Service) read() Battery {
	if s.demo {
		k := float64(s.now().Unix()%7200) / 7200
		return Battery{Present: true, State: "discharging", Percent: 78 - 40*k, Watts: 10.6 + 1.4*math.Sin(k*40), Volts: 11.1, WhLeft: 42.9 * (0.78 - 0.4*k), WhFull: 42.9, WhNew: 47.5, Health: 90}
	}
	return readBattery(s.root)
}

func mean(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	t := 0.0
	for _, x := range v {
		t += x
	}
	return t / float64(len(v))
}

// decide lets the battery guard and the timetable set a plan.
func (s *Service) decide() {
	c := s.d.Config()
	now := s.now()
	busy := s.d.Busy()
	passes := s.d.Passes()
	s.mu.Lock()
	b := s.bat
	onBattery := b.Present && !b.OnAC && b.State == "discharging"
	if !s.demo {
		s.speed(c.Economy && onBattery && busy == "")
	}
	if s.plan != nil && s.plan.Why == "battery" && b.OnAC { // the charger arrived in time
		s.plan = nil
		s.mu.Unlock()
		s.d.Log("power: charger connected, staying on")
		s.d.Changed()
		return
	}
	if s.busy || (s.plan != nil && s.plan.Why != "schedule") {
		s.mu.Unlock()
		return
	}
	// The guard needs three low readings in a row: one wrong value must not switch anything off.
	if c.LowPercent > 0 && onBattery && b.WhFull > 0 && b.Percent <= float64(c.LowPercent) {
		s.lowSeen++
	} else {
		s.lowSeen = 0
	}
	if s.lowSeen >= 3 && !s.lowSkip {
		s.plan = &Plan{Action: c.LowAction, At: now.Add(noticeTime).UTC(), Why: "battery", Note: fmt.Sprintf("Battery at %.0f%%", b.Percent)}
		s.waiting = ""
		s.mu.Unlock()
		s.d.Log(fmt.Sprintf("power: battery at %.0f%%, %s in a minute", b.Percent, c.LowAction))
		s.d.Changed()
		return
	}
	if s.plan != nil {
		s.mu.Unlock()
		return
	}
	s.waiting = ""
	end, in := window(c, now, s.d.Zone())
	if !in || !s.d.Sane(now) || (c.OnlyOnBattery && !onBattery) {
		s.mu.Unlock()
		return
	}
	wake, forPass := end, ""
	if c.WakeForPasses {
		wake, forPass = wakeFor(end, now, passes)
	}
	switch {
	case busy != "":
		s.waiting = busy
	case now.Before(s.quiet):
		s.waiting = "Staying awake until " + s.quiet.In(s.d.Zone()).Format("15:04")
	case wake.Sub(now) < minSleep && forPass != "":
		s.waiting = "Waiting for " + forPass
	case wake.Sub(now) < minSleep:
		s.waiting = "Too little time left to sleep"
	case !s.canSleep() || !s.canWake():
		s.waiting = "This computer cannot sleep and wake by itself"
	case s.saved.Missed["sleep"]: // it would stay off until somebody comes
		s.waiting = "The alarm did not wake this computer last time. Try sleep by hand once, with a wake-up in 2 minutes"
	default:
		w := wake.UTC()
		s.plan = &Plan{Action: "sleep", At: now.Add(noticeTime).UTC(), Wake: &w, Why: "schedule"}
		if forPass != "" {
			s.plan.Note = "Wakes for " + forPass
		}
		s.mu.Unlock()
		s.d.Changed()
		return
	}
	s.mu.Unlock()
}

// fire carries out the plan when its time has come.
func (s *Service) fire() {
	now := s.now()
	s.mu.Lock()
	due := s.plan != nil && !now.Before(s.plan.At) && !s.busy
	s.mu.Unlock()
	if !due {
		return
	}
	busy := s.d.Busy()
	s.mu.Lock()
	p := s.plan
	if p == nil || now.Before(p.At) { // cancelled in this very moment
		s.mu.Unlock()
		return
	}
	if p.Why == "schedule" && busy != "" { // a recording started in the last minute
		s.plan = nil
		s.mu.Unlock()
		s.d.Changed()
		return
	}
	s.plan, s.busy = nil, true
	s.mu.Unlock()
	s.do(*p)
	s.mu.Lock()
	s.busy = false
	s.mu.Unlock()
	s.d.Changed()
}

func (s *Service) note(e Event) {
	s.mu.Lock()
	s.saved.Events = append(s.saved.Events, e)
	if n := len(s.saved.Events); n > 20 {
		s.saved.Events = s.saved.Events[n-20:]
	}
	s.mu.Unlock()
	s.save()
}

func (s *Service) amend(fn func(*Event)) {
	s.mu.Lock()
	if n := len(s.saved.Events); n > 0 {
		fn(&s.saved.Events[n-1])
	}
	s.mu.Unlock()
	s.save()
}

func (s *Service) do(p Plan) {
	ev := Event{Action: p.Action, Why: p.Why, Off: s.now().UTC(), Wake: p.Wake}
	s.d.Log("power: " + p.Action + " (" + p.Why + ")")
	if s.demo {
		back := s.now().UTC()
		ev.Back, ev.By = &back, "demo"
		s.note(ev)
		return
	}
	at := time.Time{}
	if p.Wake != nil {
		at = *p.Wake
	}
	if s.canWake() {
		if err := s.setAlarm(at); err != nil && !at.IsZero() {
			ev.Error = err.Error()
			s.note(ev)
			s.d.Log("power: staying on, " + err.Error())
			s.mu.Lock()
			s.quiet = s.now().Add(time.Hour)
			s.mu.Unlock()
			return
		}
	}
	s.d.Hold("Receiver off: the station is about to " + map[string]string{"sleep": "sleep", "shutdown": "shut down", "reboot": "restart"}[p.Action])
	for i := 0; i < 50 && s.d.Running(); i++ {
		time.Sleep(200 * time.Millisecond)
	}
	s.note(ev)
	_ = s.run("sync")
	if p.Action != "sleep" {
		cmd := map[string]string{"shutdown": "poweroff", "reboot": "reboot"}[p.Action]
		if err := s.run(cmd); err != nil {
			s.failed(cmd + ": " + err.Error())
			return
		}
		time.Sleep(90 * time.Second) // normally the program ends long before this
		s.failed(cmd + " did nothing")
		return
	}
	s.mu.Lock()
	light := s.saved.Light
	s.mu.Unlock()
	if light {
		if err := os.WriteFile(s.path("sys/power/mem_sleep"), []byte("s2idle"), 0o644); err != nil {
			s.d.Log("power: the lighter sleep is not available: " + err.Error())
			light = false
		}
	}
	was, before := s.read(), s.now().Round(0)
	err := os.WriteFile(s.path("sys/power/state"), []byte("mem"), 0o644) // returns after waking
	back := s.now().Round(0)
	if err != nil {
		s.failed("sleep: " + err.Error())
		return
	}
	by := "person"
	if p.Wake != nil && back.Sub(*p.Wake).Abs() < 90*time.Second {
		by = "alarm"
	}
	is, used := s.read(), 0.0
	if !was.OnAC && !is.OnAC {
		used = math.Max(0, was.WhLeft-is.WhLeft)
	}
	s.amend(func(e *Event) {
		u := back.UTC()
		e.Back, e.By, e.UsedWh, e.Light = &u, by, used, light
		s.judgeAlarm(e)
	})
	s.d.Log(fmt.Sprintf("power: awake after %s, woken by %s", back.Sub(before).Round(time.Second), by))
	if s.canWake() {
		_ = s.setAlarm(time.Time{})
	}
	s.mu.Lock()
	if by == "alarm" {
		s.quiet = s.now().Add(2 * time.Minute)
	} else {
		s.quiet = s.now().Add(30 * time.Minute) // someone wants to use it
	}
	s.recent, s.lowSeen = nil, 0
	s.mu.Unlock()
	s.d.Hold("")
	go s.afterSleep()
}

func (s *Service) failed(msg string) {
	s.d.Log("power: " + msg)
	s.amend(func(e *Event) { e.Error = msg })
	if s.canWake() {
		_ = s.setAlarm(time.Time{})
	}
	s.mu.Lock()
	s.quiet = s.now().Add(time.Hour)
	s.mu.Unlock()
	s.d.Hold("")
}

// afterSleep sets the clock right and brings the network back if it did not return by itself.
func (s *Service) afterSleep() {
	_ = s.run("chronyc", "-n", "burst", "4/4")
	for i := 0; i < 12; i++ {
		time.Sleep(5 * time.Second)
		if s.online() {
			_ = s.run("chronyc", "-n", "makestep")
			return
		}
	}
	s.d.Log("power: no network a minute after waking, restarting it")
	_ = s.run("rc-service", "linsder-net", "restart")
}

// online asks the router, not the internet.
func (s *Service) online() bool {
	raw, err := os.ReadFile(s.path("proc/net/route"))
	if err != nil {
		return false
	}
	for _, l := range strings.Split(string(raw), "\n") {
		f := strings.Fields(l)
		if len(f) > 3 && f[1] == "00000000" && len(f[2]) == 8 {
			v, err := strconv.ParseUint(f[2], 16, 32)
			if err == nil && v != 0 {
				ip := fmt.Sprintf("%d.%d.%d.%d", v&255, v>>8&255, v>>16&255, v>>24&255)
				return s.run("ping", "-c", "1", "-W", "2", ip) == nil
			}
		}
	}
	return false
}

// judgeBoot finds out whether the alarm switched the computer on after the last shutdown.
func (s *Service) judgeBoot() {
	up, ok := 0.0, false
	if raw, err := os.ReadFile(s.path("proc/uptime")); err == nil {
		if f := strings.Fields(string(raw)); len(f) > 0 {
			v, err := strconv.ParseFloat(f[0], 64)
			up, ok = v, err == nil
		}
	}
	s.mu.Lock()
	n := len(s.saved.Events)
	if !ok || n == 0 || s.saved.Events[n-1].Back != nil || s.saved.Events[n-1].Error != "" {
		s.mu.Unlock()
		return
	}
	e := &s.saved.Events[n-1]
	boot := s.now().Add(-time.Duration(up * float64(time.Second))).UTC()
	if boot.Before(e.Off.Add(-time.Minute)) { // only this program was restarted
		s.mu.Unlock()
		return
	}
	e.Back, e.By = &boot, "person"
	switch {
	case e.Action == "reboot":
		e.By = "restart"
	case e.Wake != nil && boot.Sub(*e.Wake) > -2*time.Minute && boot.Sub(*e.Wake) < alarmGrace:
		e.By = "alarm"
	}
	s.judgeAlarm(e)
	s.mu.Unlock()
	s.save()
}

// ---------- reports ----------

func (s *Service) Summary() Summary {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Summary{Battery: s.bat, Plan: s.plan}
}

func (s *Service) Report() Report {
	c, now := s.d.Config(), s.now()
	busy, passes := s.d.Busy(), s.d.Passes()
	s.mu.Lock()
	defer s.mu.Unlock()
	r := Report{Battery: s.bat, AvgWatts: mean(s.recent), Plan: s.plan, Waiting: s.waiting, Usage: map[string]float64{}, Proven: map[string]bool{}, Missed: map[string]bool{}, Light: s.saved.Light,
		Samples: append([]Sample{}, s.saved.Samples...), Events: append([]Event{}, s.saved.Events...),
		CanSleep: s.canSleep(), CanWake: s.canWake(), MHz: s.maxMHz(), Screen: s.screen(), Busy: busy}
	for k, u := range s.saved.Usage {
		if u.N >= 6 { // at least a minute
			r.Usage[k] = u.Sum / float64(u.N)
		}
	}
	for k, v := range s.saved.Proven {
		r.Proven[k] = v
	}
	for k, v := range s.saved.Missed {
		r.Missed[k] = v
	}
	if t, ok := nextStart(c, now, s.d.Zone()); ok {
		u := t.UTC()
		r.NextSleep = &u
	}
	for _, p := range passes {
		if p.Start.After(now) {
			q := p
			r.NextPass = &q
			break
		}
	}
	return r
}

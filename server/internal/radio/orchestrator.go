package radio

import (
	"context"
	"fmt"
	"os/exec"
	"sort"
	"sync"
	"time"

	"github.com/nanobiolog/linsder-os/server/internal/config"
	"github.com/nanobiolog/linsder-os/server/internal/store"
)

// Env is what a mode runner gets to work with.
type Env struct {
	Cfg    config.Config
	Params map[string]string // set by the scheduler for preempting modes
	Until  time.Time         // zero = run until cancelled
	Store  *store.Store
	Log    *LogRing
	Demo   bool
	TmpDir string
	Mode   string
	FreqMHz float64
}

// Spectrum publishes one waterfall row.
func (e *Env) Spectrum(bins []float64, centerMHz, spanKHz float64) {
	if len(bins) == 0 {
		return
	}
	sorted := append([]float64(nil), bins...)
	sort.Float64s(sorted)
	e.Store.Broadcast(store.SSEMessage{Type: "spectrum", Data: store.SpectrumFrame{
		CenterMHz: centerMHz,
		SpanKHz:   spanKHz,
		NoiseDB:   sorted[len(sorted)/2],
		PeakDB:    sorted[len(sorted)-1],
		Bins:      bins,
		Mode:      e.Mode,
		Timestamp: time.Now().UTC(),
	}})
}

// ModeDef describes one operating mode.
type ModeDef struct {
	ID       string
	Label    string
	Bins     []string
	InPatrol bool
	Dongle   bool // needs the RTL-SDR
	Freq     func(cfg config.Config, params map[string]string) float64
	Run      func(ctx context.Context, env *Env) error
}

// ModeInfo is what the UI sees.
type ModeInfo struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Available bool   `json:"available"`
	Reason    string `json:"reason,omitempty"`
	InPatrol  bool   `json:"in_patrol"`
}

// Status is the orchestrator state published to the UI.
type Status struct {
	Mode       string     `json:"mode"`        // running mode id or "idle"
	Label      string     `json:"label"`
	Requested  string     `json:"requested"`   // "auto" or fixed
	FreqMHz    float64    `json:"freq_mhz"`
	Since      time.Time  `json:"since"`
	NextSwitch *time.Time `json:"next_switch,omitempty"`
	Patrol     bool       `json:"patrol"`
	Preempted  bool       `json:"preempted"`
	Running    bool       `json:"running"`
	Error      string     `json:"error,omitempty"`
	Modes      []ModeInfo `json:"modes"`
}

type preempt struct {
	mode   string
	until  time.Time
	params map[string]string
}

type Orchestrator struct {
	cfg   *config.Manager
	store *store.Store
	demo  bool
	tmp   string
	Log   *LogRing

	mu     sync.Mutex
	modes  map[string]*ModeDef
	order  []string
	status Status
	pre    *preempt
	wake   chan struct{}
	cancelRun context.CancelFunc
	patrolIdx int
	held      string // why the receiver must stay off, for example before sleep
}

func New(cfg *config.Manager, st *store.Store, demo bool, tmpDir string) *Orchestrator {
	o := &Orchestrator{
		cfg: cfg, store: st, demo: demo, tmp: tmpDir,
		Log:   NewLogRing(300),
		modes: map[string]*ModeDef{},
		wake:  make(chan struct{}, 1),
	}
	o.status = Status{Mode: "idle", Label: "Idle", Since: time.Now().UTC()}
	return o
}

func (o *Orchestrator) Register(def ModeDef) {
	o.mu.Lock()
	defer o.mu.Unlock()
	d := def
	o.modes[d.ID] = &d
	o.order = append(o.order, d.ID)
}

func (o *Orchestrator) available(d *ModeDef) (bool, string) {
	if o.demo {
		return true, ""
	}
	for _, b := range d.Bins {
		if _, err := exec.LookPath(b); err != nil {
			return false, b + " is not installed"
		}
	}
	return true, ""
}

func (o *Orchestrator) modeInfos() []ModeInfo {
	out := make([]ModeInfo, 0, len(o.order))
	for _, id := range o.order {
		d := o.modes[id]
		ok, why := o.available(d)
		out = append(out, ModeInfo{ID: d.ID, Label: d.Label, Available: ok, Reason: why, InPatrol: d.InPatrol})
	}
	return out
}

func (o *Orchestrator) Status() Status {
	o.mu.Lock()
	defer o.mu.Unlock()
	s := o.status
	s.Modes = o.modeInfos()
	s.Requested = o.cfg.Get().SDR.Mode
	return s
}

func (o *Orchestrator) publish() {
	s := o.status
	s.Modes = o.modeInfos()
	s.Requested = o.cfg.Get().SDR.Mode
	o.store.Broadcast(store.SSEMessage{Type: "radio", Data: s})
}

// Wake makes the loop re-evaluate (after a config or mode change).
func (o *Orchestrator) Wake() {
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

// SetMode stores the requested mode ("auto" or a mode id) and applies it.
func (o *Orchestrator) SetMode(id string) error {
	if id != "auto" && id != "idle" {
		o.mu.Lock()
		d, ok := o.modes[id]
		o.mu.Unlock()
		if !ok {
			return fmt.Errorf("unknown mode %q", id)
		}
		if okAvail, why := o.available(d); !okAvail {
			return fmt.Errorf("%s: %s", d.Label, why)
		}
	}
	if err := o.cfg.Update(func(c *config.Config) { c.SDR.Mode = id }); err != nil {
		return err
	}
	o.mu.Lock()
	o.pre = nil
	o.mu.Unlock()
	o.Restart()
	return nil
}

// Restart stops the running mode so the loop picks again (after a settings change).
func (o *Orchestrator) Restart() {
	o.interrupt()
	o.Wake()
}

// Preempt interrupts the current mode until `until`, then patrol or the fixed mode resumes.
func (o *Orchestrator) Preempt(mode string, until time.Time, params map[string]string) {
	o.mu.Lock()
	o.pre = &preempt{mode: mode, until: until, params: params}
	o.mu.Unlock()
	o.Restart()
}

// Release ends a temporary mode early; the patrol or the fixed mode resumes.
func (o *Orchestrator) Release(mode string) {
	o.mu.Lock()
	mine := o.pre != nil && o.pre.mode == mode
	if mine {
		o.pre = nil
	}
	o.mu.Unlock()
	if mine {
		o.Restart()
	}
}

// Hold switches the receiver off for a reason, and Hold("") lets it continue.
func (o *Orchestrator) Hold(why string) {
	o.mu.Lock()
	o.held = why
	o.mu.Unlock()
	o.Restart()
}

// Busy reports whether a scheduler pass is currently holding the dongle.
func (o *Orchestrator) Busy() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.pre != nil && time.Now().Before(o.pre.until)
}

func (o *Orchestrator) pick() (id string, until time.Time, params map[string]string, patrol, pre bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	now := time.Now()
	c := o.cfg.Get()
	if o.held != "" || (c.SDR.Mode == "idle" && o.pre == nil) {
		return "", time.Time{}, nil, false, false
	}
	if o.pre != nil {
		if now.Before(o.pre.until) {
			if _, ok := o.modes[o.pre.mode]; ok {
				return o.pre.mode, o.pre.until, o.pre.params, false, true
			}
		}
		o.pre = nil
	}
	if c.SDR.Mode == "auto" || c.SDR.Mode == "" {
		var list []string
		for _, pm := range c.SDR.PatrolModes {
			if d, ok := o.modes[pm]; ok {
				if okAvail, _ := o.available(d); okAvail {
					list = append(list, pm)
				}
			}
		}
		if len(list) == 0 {
			return "", time.Time{}, nil, true, false
		}
		id = list[o.patrolIdx%len(list)]
		return id, now.Add(time.Duration(c.SDR.PatrolDwellSec) * time.Second), nil, true, false
	}
	if _, ok := o.modes[c.SDR.Mode]; ok {
		return c.SDR.Mode, time.Time{}, nil, false, false
	}
	return "", time.Time{}, nil, false, false
}

// Run is the supervisor loop. It returns when ctx is cancelled.
func (o *Orchestrator) Run(ctx context.Context) {
	backoff := 2 * time.Second
	for ctx.Err() == nil {
		id, until, params, patrol, pre := o.pick()
		if id == "" {
			o.mu.Lock()
			why := o.held
			o.mu.Unlock()
			if why == "" && o.cfg.Get().SDR.Mode != "idle" {
				why = "Nothing to run: no available mode selected"
			}
			o.setIdle(why)
			if !o.sleep(ctx, 10*time.Second) {
				return
			}
			continue
		}
		o.mu.Lock()
		def := o.modes[id]
		o.mu.Unlock()
		c := o.cfg.Get()
		if !o.demo && def.Dongle {
			if found, why := dongleState(); !found {
				o.setIdle(why)
				if !o.sleep(ctx, 10*time.Second) {
					return
				}
				continue
			}
			biasTee(ctx, c.SDR.BiasTee)
		}
		freq := def.Freq(c, params)

		runCtx, cancel := context.WithCancel(ctx)
		if !until.IsZero() {
			runCtx, cancel = context.WithDeadline(ctx, until)
		}
		o.mu.Lock()
		o.cancelRun = cancel
		o.status = Status{Mode: id, Label: def.Label, FreqMHz: freq, Since: time.Now().UTC(),
			Patrol: patrol, Preempted: pre, Running: true}
		if !until.IsZero() {
			t := until.UTC()
			o.status.NextSwitch = &t
		}
		o.publish()
		o.mu.Unlock()

		env := &Env{Cfg: c, Params: params, Until: until, Store: o.store, Log: o.Log,
			Demo: o.demo, TmpDir: o.tmp, Mode: id, FreqMHz: freq}
		o.Log.Add("start " + id)
		started := time.Now()
		var err error
		if o.demo {
			<-runCtx.Done()
		} else {
			err = def.Run(runCtx, env)
		}
		cancel()
		o.mu.Lock()
		o.cancelRun = nil
		o.mu.Unlock()

		if ctx.Err() != nil {
			return
		}
		switch {
		case !until.IsZero() && !time.Now().Before(until):
			// planned end of a dwell: move to the next patrol mode
			if patrol {
				o.mu.Lock()
				o.patrolIdx++
				o.mu.Unlock()
			}
			backoff = 2 * time.Second
		case runCtx.Err() != nil && err == nil:
			backoff = 2 * time.Second // woken by SetMode / Preempt
		default:
			msg := "stopped"
			if err != nil {
				msg = err.Error()
			}
			o.Log.Add(id + " ended: " + msg)
			o.mu.Lock()
			o.status.Running = false
			o.status.Error = msg
			o.publish()
			o.mu.Unlock()
			if time.Since(started) > 60*time.Second {
				backoff = 2 * time.Second
			}
			if patrol { // do not get stuck on a broken mode
				o.mu.Lock()
				o.patrolIdx++
				o.mu.Unlock()
			}
			if !o.sleep(ctx, backoff) {
				return
			}
			if backoff < 60*time.Second {
				backoff *= 2
			}
		}
	}
}

func (o *Orchestrator) setIdle(why string) {
	o.mu.Lock()
	since := time.Now().UTC()
	if o.status.Mode == "idle" && o.status.Error == why {
		since = o.status.Since
	}
	o.status = Status{Mode: "idle", Label: "Idle", Since: since, Error: why,
		Patrol: o.cfg.Get().SDR.Mode == "auto"}
	o.publish()
	o.mu.Unlock()
}

// sleep waits for d, an early wake, or ctx end; it returns false if ctx ended.
func (o *Orchestrator) sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
	case <-o.wake:
	}
	return true
}

// interrupt stops the running mode so the loop re-picks.
func (o *Orchestrator) interrupt() {
	o.mu.Lock()
	if o.cancelRun != nil {
		o.cancelRun()
	}
	o.mu.Unlock()
}

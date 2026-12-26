package sats

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/linsderos/linsder/server/internal/astro"
	"github.com/linsderos/linsder/server/internal/config"
	"github.com/linsderos/linsder/server/internal/radio"
	"github.com/linsderos/linsder/server/internal/store"
)

// Pass is one predicted pass over the station.
type Pass struct {
	ID      string    `json:"id"`
	Sat     string    `json:"satellite"`
	NORAD   int       `json:"norad"`
	Kind    string    `json:"kind"`
	AOS     time.Time `json:"aos"`
	LOS     time.Time `json:"los"`
	TCA     time.Time `json:"tca"` // highest point
	MaxEl   float64   `json:"max_elevation"`
	AzAOS   float64   `json:"az_aos"`
	AzMax   float64   `json:"az_max"`
	AzLOS   float64   `json:"az_los"`
	FreqMHz float64   `json:"freq_mhz,omitempty"`
	Receive string    `json:"receive,omitempty"`
	Visible bool      `json:"visible"`      // a space station, sunlit against a dark sky at the highest point
	Capture bool      `json:"will_capture"` // selected and high enough
}

const (
	passHours = 36
	// CelesTrak refreshes its data every two hours and blocks clients that ask more often.
	minFetchGap = 2 * time.Hour
)

// TLEStatus tells the UI how fresh the orbital data is.
type TLEStatus struct {
	State       string     `json:"state"` // ok, checking, error, waiting, never
	Message     string     `json:"message"`
	LastCheck   *time.Time `json:"last_check,omitempty"`
	LastSuccess *time.Time `json:"last_success,omitempty"`
	NextCheck   *time.Time `json:"next_check,omitempty"`
	Changed     int        `json:"changed"` // satellites with newer data in the last check
	Total       int        `json:"total"`
	Missing     []string   `json:"missing"`
}

type Service struct {
	cfg     *config.Manager
	st      *store.Store
	orch    *radio.Orchestrator
	dataDir string
	demo    bool

	mu       sync.Mutex
	elements map[int]Element
	orbits   map[int]*Orbit
	upcoming []Pass
	handled  map[string]bool
	status   TLEStatus
	heard    map[string]Heard
	heardAt  time.Time
	fetching bool

	live     []Live
	liveAt   time.Time
	activeRX LiveRX

	kick     chan struct{}
	decodeMu sync.Mutex // one SatDump job at a time, it needs a lot of memory
	bg       context.Context
}

func New(cfg *config.Manager, st *store.Store, orch *radio.Orchestrator, dataDir string, demo bool) *Service {
	return &Service{cfg: cfg, st: st, orch: orch, dataDir: dataDir, demo: demo,
		elements: map[int]Element{}, orbits: map[int]*Orbit{}, handled: map[string]bool{}, heard: map[string]Heard{},
		status: TLEStatus{State: "never", Message: "Not checked yet"},
		kick:   make(chan struct{}, 1), bg: context.Background()}
}

// ClockSane reports whether the computer has a believable date. Many small computers have
// no working clock battery and starts in 2008 until NTP answers.
func ClockSane(t time.Time) bool { return t.Year() >= 2026 }

func (s *Service) Upcoming() []Pass {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Pass, 0, len(s.upcoming))
	for _, p := range s.upcoming {
		if p.LOS.After(now) {
			out = append(out, p)
		}
	}
	return out
}

// ---------- orbital data ----------

func (s *Service) tleDir() string       { return filepath.Join(s.dataDir, "tle") }
func (s *Service) elementsPath() string { return filepath.Join(s.tleDir(), "elements.json") }

type elementsFile struct {
	Checked  *time.Time       `json:"checked"`
	Success  *time.Time       `json:"success"`
	Elements []Element        `json:"elements"`
	Heard    map[string]Heard `json:"heard"`
	HeardAt  time.Time        `json:"heard_at"`
}

func (s *Service) put(e Element) bool {
	o, err := NewOrbit(e.L1, e.L2)
	if err != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.elements[e.NORAD]; ok && !e.Epoch.After(old.Epoch) {
		old.Fetched = e.Fetched
		s.elements[e.NORAD] = old
		return false
	}
	s.elements[e.NORAD] = e
	s.orbits[e.NORAD] = o
	return true
}

func (s *Service) loadCached() {
	if raw, err := os.ReadFile(s.elementsPath()); err == nil {
		var f elementsFile
		if json.Unmarshal(raw, &f) == nil {
			for _, e := range f.Elements {
				s.put(e)
			}
			s.mu.Lock()
			s.status.LastCheck, s.status.LastSuccess = f.Checked, f.Success
			if f.Heard != nil {
				s.heard, s.heardAt = f.Heard, f.HeardAt
			}
			s.mu.Unlock()
		}
	}
	// Older per-satellite files, and the seeds inside the USB image for a first
	// start without internet.
	for _, dir := range []string{s.tleDir(), "/etc/linsder/tle"} {
		for _, c := range Catalog {
			raw, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("%d.txt", c.NORAD)))
			if err != nil {
				continue
			}
			if l1, l2, ok := splitTLE(string(raw)); ok {
				if o, err := NewOrbit(l1, l2); err == nil {
					s.put(Element{NORAD: c.NORAD, Name: c.Name, L1: l1, L2: l2, Epoch: o.Epoch, Source: "saved file"})
				}
			}
		}
	}
	s.mu.Lock()
	if n := len(s.elements); n > 0 {
		s.status.State, s.status.Message = "ok", "Using saved orbital data"
		s.status.Total = n
	}
	s.mu.Unlock()
}

func (s *Service) save() {
	s.mu.Lock()
	f := elementsFile{Checked: s.status.LastCheck, Success: s.status.LastSuccess, Heard: s.heard, HeardAt: s.heardAt}
	for _, e := range s.elements {
		f.Elements = append(f.Elements, e)
	}
	raw, err := json.Marshal(f)
	s.mu.Unlock()
	if err != nil {
		return
	}
	_ = os.MkdirAll(s.tleDir(), 0o755)
	tmp := s.elementsPath() + ".tmp"
	if os.WriteFile(tmp, raw, 0o644) == nil {
		_ = os.Rename(tmp, s.elementsPath())
	}
}

func splitTLE(text string) (string, string, bool) {
	var l1, l2 string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, " \r\t")
		if strings.HasPrefix(line, "1 ") && len(line) >= 68 {
			l1 = line
		} else if strings.HasPrefix(line, "2 ") && len(line) >= 68 {
			l2 = line
		}
	}
	return l1, l2, l1 != "" && l2 != ""
}

// Status returns the state of the orbital data.
func (s *Service) Status() TLEStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.status
	st.Total = 0
	st.Missing = []string{}
	for _, c := range Catalog {
		if _, ok := s.elements[c.NORAD]; ok {
			st.Total++
		} else {
			st.Missing = append(st.Missing, c.Name)
		}
	}
	return st
}

// CheckNow is the manual "check for new orbits" button.
func (s *Service) CheckNow() (TLEStatus, error) {
	s.mu.Lock()
	last, busy := s.status.LastSuccess, s.fetching
	s.mu.Unlock()
	now := time.Now()
	switch {
	case s.demo:
		return s.Status(), errors.New("demo mode does not download anything")
	case busy:
		return s.Status(), errors.New("a check is already running")
	case !ClockSane(now):
		return s.Status(), errors.New("the computer's date is not set yet, so new data cannot be judged")
	case last != nil && now.Sub(*last) >= 0 && now.Sub(*last) < minFetchGap:
		return s.Status(), fmt.Errorf("already up to date: checked %d min ago, and the source only changes every 2 hours", int(now.Sub(*last).Minutes()))
	}
	s.fetchAll()
	st := s.Status()
	if st.State == "error" {
		return st, errors.New(st.Message)
	}
	return st, nil
}

// fetchAll downloads the element groups, then any followed satellite the groups lack.
func (s *Service) fetchAll() {
	s.mu.Lock()
	if s.fetching {
		s.mu.Unlock()
		return
	}
	s.fetching = true
	s.status.State, s.status.Message = "checking", "Asking CelesTrak for new orbital data"
	s.mu.Unlock()
	s.broadcastStatus()

	now := time.Now().UTC()
	wanted := map[int]bool{}
	for _, c := range Catalog {
		wanted[c.NORAD] = true
	}
	got, changed := map[int]bool{}, 0
	var firstErr error
	take := func(query string) error {
		body, err := httpGet("https://celestrak.org/NORAD/elements/gp.php?"+query+"&FORMAT=json", 4<<20)
		if err != nil {
			return err
		}
		list, err := parseOMM(body, now)
		if err != nil {
			return err
		}
		for _, e := range list {
			if !wanted[e.NORAD] {
				continue
			}
			got[e.NORAD] = true
			if c := find(e.NORAD); c != nil {
				e.Name = c.Name
			}
			if s.put(e) {
				changed++
			}
		}
		return nil
	}
	for _, g := range []string{"amateur", "weather", "stations"} {
		if err := take("GROUP=" + g); err != nil {
			s.orch.Log.Add("orbits " + g + ": " + err.Error())
			if firstErr == nil {
				firstErr = err
			}
			if errors.Is(err, errBlocked) {
				break
			}
		}
	}
	if firstErr == nil {
		for _, c := range Catalog {
			if got[c.NORAD] {
				continue
			}
			err := take("CATNR=" + strconv.Itoa(c.NORAD))
			if errors.Is(err, errBlocked) {
				firstErr = err
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
	}

	done := time.Now().UTC()
	s.mu.Lock()
	s.fetching = false
	s.status.LastCheck = &done
	s.status.Changed = changed
	switch {
	case firstErr != nil && len(got) == 0:
		s.status.State, s.status.Message = "error", firstErr.Error()
	case firstErr != nil:
		s.status.State, s.status.Message = "error", fmt.Sprintf("Only %d satellites updated: %v", len(got), firstErr)
	default:
		s.status.State = "ok"
		s.status.LastSuccess = &done
		if changed == 0 {
			s.status.Message = "Checked: nothing newer was published"
		} else {
			s.status.Message = fmt.Sprintf("New orbital data for %d satellites", changed)
		}
	}
	msg := s.status.Message
	s.mu.Unlock()
	s.orch.Log.Add("orbits: " + msg)
	s.save()
	s.recompute()
	s.broadcastStatus()
}

func (s *Service) broadcastStatus() {
	s.st.Broadcast(store.SSEMessage{Type: "tle", Data: s.Status()})
}

// ---------- pass prediction ----------

// PredictPasses returns the passes of one element set above the horizon.
func PredictPasses(l1, l2 string, latDeg, lonDeg float64, from time.Time, hours int) []Pass {
	o, err := NewOrbit(l1, l2)
	if err != nil {
		return nil
	}
	return o.Passes(NewObserver(latDeg, lonDeg, 0), from, hours)
}

func (s *Service) station() (config.Config, Observer) {
	c := s.cfg.Get()
	return c, NewObserver(c.Station.Lat, c.Station.Lon, 0.05)
}

func has(list []int, n int) bool {
	for _, v := range list {
		if v == n {
			return true
		}
	}
	return false
}

func (s *Service) recompute() {
	now := time.Now().UTC()
	if !ClockSane(now) || !s.cfg.Get().Station.Located() {
		s.mu.Lock()
		s.upcoming = nil
		s.mu.Unlock()
		return
	}
	c, obs := s.station()
	s.mu.Lock()
	orbits := map[int]*Orbit{}
	for k, v := range s.orbits {
		orbits[k] = v
	}
	s.mu.Unlock()
	var all []Pass
	for _, t := range Catalog {
		o, ok := orbits[t.NORAD]
		if !ok || has(c.Feeds.Hidden, t.NORAD) {
			continue
		}
		for _, p := range o.Passes(obs, now, passHours) {
			if !p.LOS.After(now) {
				continue
			}
			p.Sat, p.NORAD, p.Kind, p.Receive = t.Name, t.NORAD, t.Kind, t.Receive
			// Rounded to the minute so small orbit updates keep the same id.
			p.ID = fmt.Sprintf("%d-%d", t.NORAD, p.TCA.Round(time.Minute).Unix())
			if len(t.Links) > 0 {
				p.FreqMHz = t.Links[0].FreqMHz
			}
			min := c.SDR.ISSMinElevation
			if t.Receive == "meteor" {
				min = c.SDR.SatMinElevation
			}
			p.Capture = t.Receive != "" && has(c.Feeds.Capture, t.NORAD) && p.MaxEl >= min
			// Only the space stations are bright enough for the naked eye; the rest are far too small.
			if r, _, ok := o.eci(p.TCA); ok && p.MaxEl >= 10 && (t.NORAD == 25544 || t.NORAD == 48274) {
				p.Visible = sunlit(r, p.TCA) && astro.SunAltAz(p.TCA, c.Station.Lat, c.Station.Lon).Alt < -6
			}
			all = append(all, p)
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].AOS.Before(all[j].AOS) })
	s.mu.Lock()
	s.upcoming = all
	s.mu.Unlock()
}

// sunlit tells whether a satellite (inertial position, km) is outside Earth's shadow.
func sunlit(r vec, t time.Time) bool {
	sx, sy, sz := astro.SunVector(t)
	sun := vec{sx, sy, sz}
	along := r.dot(sun)
	if along > 0 {
		return true
	}
	return r.sub(vec{sun[0] * along, sun[1] * along, sun[2] * along}).norm() > 6371
}

// Run keeps orbital data fresh, predicts passes and preempts the patrol when a good pass starts.
func (s *Service) Run(ctx context.Context) {
	s.mu.Lock()
	s.bg = ctx
	s.mu.Unlock()
	s.loadCached()
	s.recompute()
	if s.demo {
		<-ctx.Done()
		return
	}
	go s.fetchLoop(ctx)
	go s.heardLoop(ctx)

	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	lastRecompute := time.Now()
	prev := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		now := time.Now()
		// Sub uses the monotonic clock, Round(0) the wall clock. When they disagree the
		// date was corrected (this computer starts in 2008), and every prediction is void.
		jump := now.Round(0).Sub(prev.Round(0)) - now.Sub(prev)
		prev = now
		if jump > 20*time.Second || jump < -20*time.Second {
			s.orch.Log.Add(fmt.Sprintf("clock corrected to %s: predicting passes again", now.UTC().Format("2006-01-02 15:04")))
			s.recompute()
			lastRecompute = now
			select {
			case s.kick <- struct{}{}:
			default:
			}
		} else if now.Sub(lastRecompute) > 20*time.Minute {
			s.recompute()
			lastRecompute = now
		}
		s.schedule()
	}
}

// Recompute predicts again after the station position or the satellite choice changed.
func (s *Service) Recompute() { go s.recompute() }

func (s *Service) fetchLoop(ctx context.Context) {
	fails := 0
	for ctx.Err() == nil {
		now := time.Now()
		every := time.Duration(s.cfg.Get().Feeds.TLEHours) * time.Hour
		if every < minFetchGap {
			every = minFetchGap
		}
		s.mu.Lock()
		last := s.status.LastSuccess
		s.mu.Unlock()
		wait := time.Duration(0)
		switch {
		case !ClockSane(now):
			wait = 10 * time.Second
			s.mu.Lock()
			s.status.State, s.status.Message = "waiting", "Waiting for the correct date from the internet"
			s.mu.Unlock()
		case last != nil && now.Sub(*last) >= 0 && now.Sub(*last) < every:
			wait = every - now.Sub(*last)
			fails = 0
		default:
			s.fetchAll()
			if st := s.Status(); st.State == "error" {
				fails++
				wait = time.Duration(math.Min(120, math.Pow(2, float64(fails)))) * time.Minute
				if strings.Contains(st.Message, "refused") {
					wait = minFetchGap
				}
			} else {
				continue
			}
		}
		next := time.Now().UTC().Add(wait)
		s.mu.Lock()
		if ClockSane(now) {
			s.status.NextCheck = &next
		}
		s.mu.Unlock()
		if fails == 0 && wait > 5*time.Minute {
			wait = 5 * time.Minute // look again so a changed interval or a manual check counts
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
		case <-s.kick:
		case <-t.C:
		}
		t.Stop()
	}
}

// SetDemo fills in sample orbits (id, line 1, line 2, repeated), moved to today so the
// demo always has fresh-looking passes.
func (s *Service) SetDemo(text string, heard map[string]Heard) {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	now := time.Now().UTC()
	for i := 0; i+2 < len(lines); i += 3 {
		id, _ := strconv.Atoi(strings.TrimSpace(lines[i]))
		l1, l2 := lines[i+1], lines[i+2]
		o, err := NewOrbit(l1, l2)
		if err != nil {
			continue
		}
		if days := int(now.Sub(o.Epoch).Hours() / 24); days > 1 {
			if a, b, err := ShiftTLE(l1, l2, days); err == nil {
				if o2, err := NewOrbit(a, b); err == nil {
					l1, l2, o = a, b, o2
				}
			}
		}
		s.put(Element{NORAD: id, L1: l1, L2: l2, Epoch: o.Epoch, Fetched: now, Source: "demo"})
	}
	last, next := now.Add(-70*time.Minute), now.Add(290*time.Minute)
	s.mu.Lock()
	s.heard, s.heardAt = heard, last
	s.status = TLEStatus{State: "ok", Message: "Demo orbits", LastCheck: &last, LastSuccess: &last, NextCheck: &next, Changed: 12}
	s.mu.Unlock()
	s.recompute()
}

// ---------- scheduler ----------

func (s *Service) schedule() {
	c := s.cfg.Get()
	now := time.Now().UTC()
	if !c.SDR.SatSchedulerEnabled || c.SDR.Mode != "auto" || !ClockSane(now) {
		return
	}
	var best *Pass
	ups := s.Upcoming()
	rank := func(p *Pass) float64 { // pictures first, then the higher pass
		if p.Receive == "meteor" {
			return 100 + p.MaxEl
		}
		return p.MaxEl
	}
	for i := range ups {
		p := &ups[i]
		if !p.Capture || now.Before(p.AOS.Add(-15*time.Second)) || !now.Before(p.LOS.Add(-30*time.Second)) {
			continue
		}
		if best == nil || rank(p) > rank(best) {
			best = p
		}
	}
	if best == nil {
		return
	}
	s.mu.Lock()
	already := s.handled[best.ID]
	s.handled[best.ID] = true
	s.mu.Unlock()
	if already {
		return
	}
	s.orch.Log.Add(fmt.Sprintf("pass: %s max %.0f° until %s", best.Sat, best.MaxEl, best.LOS.Format("15:04")))
	s.orch.Preempt(best.Receive, best.LOS, s.params(*best))
}

func (s *Service) params(p Pass) map[string]string {
	m := map[string]string{
		"pass_id": p.ID, "sat": p.Sat, "norad": strconv.Itoa(p.NORAD), "max_el": fmt.Sprintf("%.0f", p.MaxEl),
		"tca": strconv.FormatInt(p.TCA.Unix(), 10),
	}
	if t := find(p.NORAD); t != nil && len(t.Links) > 0 && p.Receive == "sat_aprs" {
		m["freq"] = strconv.FormatFloat(t.Links[0].FreqMHz, 'f', 4, 64)
		m["baud"] = strconv.Itoa(t.Links[0].Baud)
	}
	return m
}

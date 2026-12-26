package radiofax

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/linsderos/linsder/server/internal/config"
	"github.com/linsderos/linsder/server/internal/dsp"
	"github.com/linsderos/linsder/server/internal/radio"
	"github.com/linsderos/linsder/server/internal/spacewx"
	"github.com/linsderos/linsder/server/internal/store"
)

const (
	subcarrierHz = 1900.0
	rawRate      = 6000
	maxCharts    = 200
)

// Chart represents one captured or demo WEFAX facsimile chart.
type Chart struct {
	ID         string       `json:"id"`
	StationID  string       `json:"station_id,omitempty"`
	Station    string       `json:"station"`
	Label      string       `json:"label,omitempty"`
	FreqMHz    float64      `json:"freq_mhz"`
	StartedAt  time.Time    `json:"started_at"`
	FinishedAt *time.Time   `json:"finished_at,omitempty"`
	Status     string       `json:"status"` // waiting, recording, decoded, failed
	Width      int          `json:"width"`
	Height     int          `json:"height"`
	RawRate    int          `json:"raw_rate"`
	SNRDB      float64      `json:"snr_db"`
	SizeBytes  int64        `json:"size_bytes"`
	Params     RenderParams `json:"params"`
	ImageURL   string       `json:"image_url,omitempty"`
	ThumbURL   string       `json:"thumb_url,omitempty"`
	AudioURL   string       `json:"audio_url,omitempty"`
	HasRaw     bool         `json:"has_raw"`
	Notes      string       `json:"notes,omitempty"`
	FreqReason string       `json:"freq_reason,omitempty"`
}

// Progress reports live capture state.
type Progress struct {
	Active    bool       `json:"active"`
	ChartID   string     `json:"chart_id,omitempty"`
	Station   string     `json:"station,omitempty"`
	FreqMHz   float64    `json:"freq_mhz,omitempty"`
	State     string     `json:"state,omitempty"` // waiting, recording
	Lines     int        `json:"lines"`
	IOC       int        `json:"ioc"`
	LPM       int        `json:"lpm"`
	ShiftPct  float64    `json:"shift_pct"`
	SNRDB     float64    `json:"snr_db"`
	StartedAt *time.Time `json:"started_at,omitempty"`
}

// CaptureReq starts a manual WEFAX capture.
type CaptureReq struct {
	StationID string  `json:"station_id"`
	FreqMHz   float64 `json:"freq_mhz"`
	Label     string  `json:"label"`
	IOC       int     `json:"ioc"`
	LPM       int     `json:"lpm"`
	Minutes   int     `json:"minutes"`
	SaveWAV   bool    `json:"save_wav"`
	Force     bool    `json:"force"`
}

// SchedulerDeps lets the unified HF broadcast scheduler check clock, space weather,
// satellites, and launch NAVTEX/RTTY/CW/radio-clock listens cleanly.
type SchedulerDeps struct {
	Bands      func() []spacewx.Band
	ClockSane  func(time.Time) bool
	NTPSynced  func() bool
	RadioClock func(stationID string, minutes int) error
	Bulletin   func(mode string, freqMHz float64, minutes int, label string) error
	SatSoon    func(within time.Duration) bool
}

type Service struct {
	cfg     *config.Manager
	st      *store.Store
	orch    *radio.Orchestrator
	dataDir string
	demo    bool
	deps    SchedulerDeps

	mu       sync.Mutex
	charts   []Chart
	progress Progress
	handled  map[string]bool
	lastClk  time.Time
}

func New(cfg *config.Manager, st *store.Store, orch *radio.Orchestrator, dataDir string, demo bool, deps SchedulerDeps) *Service {
	s := &Service{
		cfg: cfg, st: st, orch: orch, dataDir: dataDir, demo: demo, deps: deps,
		handled: map[string]bool{},
	}
	s.load()
	return s
}

func (s *Service) indexPath() string { return filepath.Join(s.dataDir, "db", "radiofax.json") }
func (s *Service) mediaDir() string  { return filepath.Join(s.dataDir, "radiofax") }

func (s *Service) load() {
	raw, err := os.ReadFile(s.indexPath())
	if err != nil {
		return
	}
	_ = json.Unmarshal(raw, &s.charts)
}

func (s *Service) saveLocked() {
	_ = os.MkdirAll(filepath.Dir(s.indexPath()), 0o755)
	raw, err := json.MarshalIndent(s.charts, "", "  ")
	if err != nil {
		return
	}
	tmp := s.indexPath() + ".tmp"
	if os.WriteFile(tmp, raw, 0o644) == nil {
		_ = os.Rename(tmp, s.indexPath())
	}
}

func (s *Service) upsert(c Chart) {
	s.mu.Lock()
	found := false
	for i := range s.charts {
		if s.charts[i].ID == c.ID {
			s.charts[i] = c
			found = true
			break
		}
	}
	if !found {
		s.charts = append([]Chart{c}, s.charts...)
		if len(s.charts) > maxCharts {
			s.charts = s.charts[:maxCharts]
		}
	}
	s.saveLocked()
	s.mu.Unlock()
	s.st.Broadcast(store.SSEMessage{Type: "radiofax", Data: map[string]any{"chart": c, "progress": s.Progress()}})
}

func (s *Service) List() []Chart {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Chart(nil), s.charts...)
}

func (s *Service) Progress() Progress {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.progress
}

func (s *Service) StorageBytes() int64 {
	var total int64
	_ = filepath.Walk(s.mediaDir(), func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return total
}

func (s *Service) StartCapture(req CaptureReq) error {
	c := s.cfg.Get()
	stName := "Custom HF"
	freq := req.FreqMHz
	ioc, lpm := req.IOC, req.LPM
	reason := "manual"
	if st, ok := FindStation(req.StationID); ok {
		stName = st.Name
		if freq <= 0 {
			var bands []spacewx.Band
			if s.deps.Bands != nil {
				bands = s.deps.Bands()
			}
			freq, reason = PickBestFreq(st.FreqsMHz, time.Now().UTC(), c.Station.Lat, c.Station.Lon, st.Lat, st.Lon, bands)
		}
		if ioc == 0 {
			ioc = st.IOC
		}
		if lpm == 0 {
			lpm = st.LPM
		}
	}
	if freq < 0.1 || freq > 30 {
		return errors.New("frequency must be between 0.1 and 30 MHz")
	}
	if ioc != 288 && ioc != 576 {
		ioc = c.Radiofax.DefaultIOC
	}
	if lpm != 60 && lpm != 90 && lpm != 120 && lpm != 240 {
		lpm = c.Radiofax.DefaultLPM
	}
	mins := req.Minutes
	if mins < 1 || mins > 30 {
		mins = 15
	}
	if st := s.orch.Status(); s.orch.Busy() && st.Mode != "radiofax" {
		return fmt.Errorf("receiver is busy with %s", st.Label)
	}
	params := map[string]string{
		"station_id": req.StationID,
		"station":    stName,
		"label":      req.Label,
		"freq":       strconv.FormatFloat(freq, 'f', 4, 64),
		"ioc":        strconv.Itoa(ioc),
		"lpm":        strconv.Itoa(lpm),
		"save_wav":   strconv.FormatBool(req.SaveWAV),
		"force":      strconv.FormatBool(req.Force),
		"reason":     reason,
	}
	s.orch.Preempt("radiofax", time.Now().Add(time.Duration(mins)*time.Minute), params)
	return nil
}

func (s *Service) Stop() {
	s.orch.Release("radiofax")
}

// Reprocess re-renders chart.png and thumb.jpg from raw.u8 using C11 wefaxdecode render.
func (s *Service) Reprocess(ctx context.Context, id string, p RenderParams) (Chart, error) {
	if !safeID(id) {
		return Chart{}, errors.New("invalid chart id")
	}
	s.mu.Lock()
	idx := -1
	for i := range s.charts {
		if s.charts[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.mu.Unlock()
		return Chart{}, errors.New("chart not found")
	}
	ch := s.charts[idx]
	s.mu.Unlock()

	dir := filepath.Join(s.mediaDir(), id)
	rawPath := filepath.Join(dir, "raw.u8")
	if _, err := os.Stat(rawPath); err != nil {
		return Chart{}, errors.New("raw demodulated file not available for this chart")
	}
	w, h, err := RenderChart(ctx, rawPath, dir, ch.RawRate, p)
	if err != nil {
		return Chart{}, err
	}
	ch.Width, ch.Height, ch.Params = w, h, p
	ch.SizeBytes = dirSize(dir)
	ch.ImageURL = "/media/radiofax/" + id + "/chart.png"
	ch.ThumbURL = "/media/radiofax/" + id + "/thumb.jpg"
	s.upsert(ch)
	return ch, nil
}

func (s *Service) Delete(id string) error {
	if !safeID(id) {
		return errors.New("invalid chart id")
	}
	s.mu.Lock()
	if s.progress.Active && s.progress.ChartID == id {
		s.mu.Unlock()
		return errors.New("cannot delete an active capture")
	}
	next := make([]Chart, 0, len(s.charts))
	found := false
	for _, c := range s.charts {
		if c.ID == id {
			found = true
			continue
		}
		next = append(next, c)
	}
	if !found {
		s.mu.Unlock()
		return errors.New("chart not found")
	}
	s.charts = next
	s.saveLocked()
	s.mu.Unlock()
	_ = os.RemoveAll(filepath.Join(s.mediaDir(), id))
	s.st.Broadcast(store.SSEMessage{Type: "radiofax", Data: map[string]any{"deleted": id}})
	return nil
}

// AddDemo inserts a pre-generated chart (used by demo mode and tests).
func (s *Service) AddDemo(ch Chart) { s.upsert(ch) }

// Prune enforces MaxStorageMB oldest-first while sparing active captures.
func (s *Service) Prune(maxMB int) {
	if maxMB <= 0 {
		return
	}
	limit := int64(maxMB) * 1024 * 1024
	for {
		s.mu.Lock()
		total := s.StorageBytes()
		if total <= limit || len(s.charts) == 0 {
			s.mu.Unlock()
			return
		}
		// Remove oldest non-active chart.
		rmIdx := -1
		for i := len(s.charts) - 1; i >= 0; i-- {
			if s.progress.Active && s.charts[i].ID == s.progress.ChartID {
				continue
			}
			rmIdx = i
			break
		}
		if rmIdx < 0 {
			s.mu.Unlock()
			return
		}
		id := s.charts[rmIdx].ID
		s.charts = append(s.charts[:rmIdx], s.charts[rmIdx+1:]...)
		s.saveLocked()
		s.mu.Unlock()
		_ = os.RemoveAll(filepath.Join(s.mediaDir(), id))
	}
}

// Register adds the "radiofax" mode to the radio orchestrator (never in patrol).
func Register(o *radio.Orchestrator, s *Service) {
	o.Register(radio.ModeDef{
		ID: "radiofax", Label: "Radiofax (HF WEFAX)", Bins: []string{"rtl_fm", "wefaxdecode"},
		InPatrol: false, Dongle: true,
		Freq: func(c config.Config, p map[string]string) float64 {
			if f, err := strconv.ParseFloat(p["freq"], 64); err == nil && f > 0 {
				return f
			}
			return 7.880
		},
		Run: s.runCapture,
	})
}

func (s *Service) runCapture(ctx context.Context, e *radio.Env) error {
	freq := e.FreqMHz
	ioc, _ := strconv.Atoi(e.Params["ioc"])
	if ioc != 288 && ioc != 576 {
		ioc = e.Cfg.Radiofax.DefaultIOC
	}
	lpm, _ := strconv.Atoi(e.Params["lpm"])
	if lpm != 60 && lpm != 90 && lpm != 120 && lpm != 240 {
		lpm = e.Cfg.Radiofax.DefaultLPM
	}
	saveWAV := e.Params["save_wav"] == "true"
	force := e.Params["force"] == "true"
	stationName := e.Params["station"]
	if stationName == "" {
		stationName = "HF WEFAX"
	}
	id := fmt.Sprintf("fax-%s", time.Now().UTC().Format("20060102-150405"))
	dir := filepath.Join(s.mediaDir(), id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	rawPath := filepath.Join(dir, "raw.u8")
	previewPath := filepath.Join(dir, "live.pgm")
	wavPath := ""
	if saveWAV && freeMB(s.dataDir) >= 2500 {
		wavPath = filepath.Join(dir, "audio.wav")
	}

	now := time.Now().UTC()
	ch := Chart{
		ID: id, StationID: e.Params["station_id"], Station: stationName, Label: e.Params["label"],
		FreqMHz: freq, StartedAt: now, Status: "waiting", RawRate: rawRate, HasRaw: true,
		Params: RenderParams{IOC: ioc, LPM: lpm, Contrast: 1.0}, FreqReason: e.Params["reason"],
	}
	if force {
		ch.Status = "recording"
	}
	s.mu.Lock()
	s.progress = Progress{Active: true, ChartID: id, Station: stationName, FreqMHz: freq, State: ch.Status, IOC: ioc, LPM: lpm, StartedAt: &now}
	s.mu.Unlock()
	s.upsert(ch)

	defer func() {
		s.mu.Lock()
		s.progress = Progress{}
		s.mu.Unlock()
		_ = os.Remove(previewPath)
	}()

	maxSec := 900
	if !e.Until.IsZero() {
		if rem := int(time.Until(e.Until).Seconds()); rem > 30 && rem < 1800 {
			maxSec = rem
		}
	}
	dialHz := strconv.FormatInt(int64(math.Round(freq*1e6-subcarrierHz)), 10)
	rtlArgs := []string{"-M", "usb", "-f", dialHz, "-s", "12000", "-E", "dc"}
	if g := strings.TrimSpace(e.Cfg.SDR.Gain); g != "" && g != "auto" {
		rtlArgs = append(rtlArgs, "-g", g)
	}
	if e.Cfg.SDR.PPM != 0 {
		rtlArgs = append(rtlArgs, "-p", strconv.Itoa(e.Cfg.SDR.PPM))
	}
	rtlArgs = append(rtlArgs, "-")

	decArgs := []string{"decode", "--in", "-", "--out-raw", rawPath, "--preview", previewPath,
		"--rate", "12000", "--center", strconv.Itoa(int(subcarrierHz)), "--ioc", strconv.Itoa(ioc),
		"--lpm", strconv.Itoa(lpm), "--max-sec", strconv.Itoa(maxSec), "--raw-rate", strconv.Itoa(rawRate)}
	if wavPath != "" {
		decArgs = append(decArgs, "--out-wav", wavPath)
	}
	if force {
		decArgs = append(decArgs, "--force")
	}

	rtl := radio.Command(ctx, "rtl_fm", rtlArgs...)
	rout, err := rtl.StdoutPipe()
	if err != nil {
		return err
	}
	_ = radio.StderrTo(rtl, e.Log, "rtl_fm")

	dec := radio.Command(ctx, "wefaxdecode", decArgs...)
	din, err := dec.StdinPipe()
	if err != nil {
		return err
	}
	dout, err := dec.StdoutPipe()
	if err != nil {
		return err
	}
	_ = radio.StderrTo(dec, e.Log, "wefaxdecode")

	if err := dec.Start(); err != nil {
		return err
	}
	if err := rtl.Start(); err != nil {
		_ = dec.Process.Kill()
		return err
	}
	e.Log.Add(fmt.Sprintf("radiofax: %s on %.4f MHz (IOC %d, LPM %d)", stationName, freq, ioc, lpm))

	go radio.PumpLines(dout, func(line string) {
		var ev struct {
			Event    string  `json:"event"`
			State    string  `json:"state"`
			Lines    int     `json:"lines"`
			IOC      int     `json:"ioc"`
			LPM      int     `json:"lpm"`
			ShiftPct float64 `json:"shift_pct"`
			SNRDB    float64 `json:"snr_db"`
		}
		if json.Unmarshal([]byte(line), &ev) != nil {
			return
		}
		s.mu.Lock()
		if ev.State != "" {
			s.progress.State = ev.State
		}
		if ev.IOC > 0 {
			s.progress.IOC = ev.IOC
			ch.Params.IOC = ev.IOC
		}
		if ev.LPM > 0 {
			s.progress.LPM = ev.LPM
			ch.Params.LPM = ev.LPM
		}
		if ev.Lines > 0 {
			s.progress.Lines = ev.Lines
		}
		if ev.Event == "phase" || ev.Event == "done" {
			s.progress.ShiftPct = ev.ShiftPct
			ch.Params.ShiftPct = ev.ShiftPct
		}
		if ev.SNRDB > 0 {
			s.progress.SNRDB = ev.SNRDB
			ch.SNRDB = ev.SNRDB
		}
		p := s.progress
		s.mu.Unlock()
		if ev.Event == "start" {
			ch.Status = "recording"
			s.upsert(ch)
		} else {
			s.st.Broadcast(store.SSEMessage{Type: "radiofax", Data: map[string]any{"progress": p}})
		}
	})

	spec := func(b []float64) { e.Spectrum(b, freq, 6) }
	_ = dsp.Tap(ctx, rout, din, spec)
	_ = din.Close()
	_ = rtl.Wait()
	_ = dec.Wait()

	fin := time.Now().UTC()
	ch.FinishedAt = &fin
	if wavPath != "" {
		if fi, err := os.Stat(wavPath); err == nil && fi.Size() > 44 {
			ch.AudioURL = "/media/radiofax/" + id + "/audio.wav"
		}
	}
	fi, statErr := os.Stat(rawPath)
	if statErr != nil || fi.Size() < int64(rawRate*2) {
		ch.Status = "failed"
		ch.Notes = "No start tone or signal captured"
		ch.HasRaw = false
		_ = os.Remove(rawPath)
		s.upsert(ch)
		return nil
	}
	w, h, rerr := RenderChart(context.Background(), rawPath, dir, rawRate, ch.Params)
	if rerr != nil {
		ch.Status = "failed"
		ch.Notes = rerr.Error()
		s.upsert(ch)
		return nil
	}
	ch.Status = "decoded"
	ch.Width, ch.Height = w, h
	ch.ImageURL = "/media/radiofax/" + id + "/chart.png"
	ch.ThumbURL = "/media/radiofax/" + id + "/thumb.jpg"
	ch.SizeBytes = dirSize(dir)
	s.upsert(ch)
	s.st.AddSignal(store.SignalEvent{
		Mode: "radiofax", FreqMHz: freq, Callsign: stationName,
		Message: fmt.Sprintf("WEFAX chart saved (%dx%d, IOC %d, LPM %d)", w, h, ch.Params.IOC, ch.Params.LPM),
		SNR:     &ch.SNRDB, Interesting: true, Reason: "Weather facsimile chart",
	})
	s.Prune(e.Cfg.Radiofax.MaxStorageMB)
	return nil
}

func safeID(id string) bool {
	if id == "" || len(id) > 80 {
		return false
	}
	for _, r := range id {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func dirSize(dir string) int64 {
	var total int64
	_ = filepath.Walk(dir, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return total
}

func freeMB(path string) uint64 {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0
	}
	return st.Bavail * uint64(st.Bsize) / (1024 * 1024)
}

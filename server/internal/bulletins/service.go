package bulletins

import (
	"bufio"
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
	"sync/atomic"
	"time"

	"github.com/linsderos/linsder/server/internal/config"
	"github.com/linsderos/linsder/server/internal/dsp"
	"github.com/linsderos/linsder/server/internal/radio"
	"github.com/linsderos/linsder/server/internal/store"
)

// Bulletin is one saved NAVTEX, RTTY, CW, or imported Winlink text forecast.
type Bulletin struct {
	ID        string    `json:"id"`
	Mode      string    `json:"mode"` // navtex, rtty, cw, winlink
	Timestamp time.Time `json:"timestamp"`
	FreqMHz   float64   `json:"freq_mhz"`
	Header    string    `json:"header,omitempty"`
	Category  string    `json:"category,omitempty"`
	Alert     bool      `json:"alert,omitempty"`
	Text      string    `json:"text"`
	Label     string    `json:"label,omitempty"`
	WPM       float64   `json:"wpm,omitempty"`
}

// LivePartial holds in-progress decoded text before NNNN/idle flush.
type LivePartial struct {
	Active  bool      `json:"active"`
	Mode    string    `json:"mode,omitempty"`
	FreqMHz float64   `json:"freq_mhz,omitempty"`
	Header  string    `json:"header,omitempty"`
	Text    string    `json:"text,omitempty"`
	WPM     float64   `json:"wpm,omitempty"`
	Updated time.Time `json:"updated,omitempty"`
}

// ListenReq starts a manual NAVTEX, RTTY, or CW monitor session.
type ListenReq struct {
	Mode     string  `json:"mode"`
	FreqMHz  float64 `json:"freq_mhz"`
	Baud     float64 `json:"baud"`
	ShiftHz  float64 `json:"shift_hz"`
	CenterHz float64 `json:"center_hz"`
	Reverse  bool    `json:"reverse"`
	WPM      float64 `json:"wpm"`
	Minutes  int     `json:"minutes"`
	Label    string  `json:"label"`
}

type Service struct {
	cfg  *config.Manager
	st   *store.Store
	orch *radio.Orchestrator
	path string

	mu      sync.RWMutex
	items   []Bulletin
	partial LivePartial
	seq     atomic.Uint64
}

func New(cfg *config.Manager, st *store.Store, orch *radio.Orchestrator, dataDir string) *Service {
	dbDir := filepath.Join(dataDir, "db")
	_ = os.MkdirAll(dbDir, 0o755)
	s := &Service{
		cfg:  cfg,
		st:   st,
		orch: orch,
		path: filepath.Join(dbDir, "bulletins.jsonl"),
	}
	s.load()
	return s
}

func (s *Service) load() {
	f, err := os.Open(s.path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 512*1024)
	for sc.Scan() {
		var b Bulletin
		if json.Unmarshal(sc.Bytes(), &b) == nil {
			s.items = append(s.items, b)
		}
	}
	maxN := s.cfg.Get().Bulletins.MaxCount
	if maxN > 0 && len(s.items) > maxN {
		s.items = s.items[len(s.items)-maxN:]
	}
}

func (s *Service) rewriteLocked() {
	tmp := s.path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return
	}
	w := bufio.NewWriter(f)
	for _, b := range s.items {
		if raw, err := json.Marshal(b); err == nil {
			_, _ = w.Write(raw)
			_ = w.WriteByte('\n')
		}
	}
	_ = w.Flush()
	_ = f.Close()
	_ = os.Rename(tmp, s.path)
}

func (s *Service) Add(b Bulletin) Bulletin {
	if b.ID == "" {
		b.ID = fmt.Sprintf("%s-%d-%d", b.Mode, time.Now().UnixMilli(), s.seq.Add(1))
	}
	if b.Timestamp.IsZero() {
		b.Timestamp = time.Now().UTC()
	}
	if b.Mode == "navtex" && b.Category == "" {
		b.Category, b.Alert = NAVTEXCategory(b.Header)
	}
	up := strings.ToUpper(b.Text)
	if !b.Alert && (strings.Contains(up, "GALE") || strings.Contains(up, "STORM") || strings.Contains(up, "MAYDAY") || strings.Contains(up, "WARNING")) {
		b.Alert = true
	}

	maxN := s.cfg.Get().Bulletins.MaxCount
	if maxN < 50 {
		maxN = 1000
	}
	s.mu.Lock()
	s.items = append(s.items, b)
	trimmed := false
	if len(s.items) > maxN {
		s.items = s.items[len(s.items)-maxN:]
		trimmed = true
	}
	if trimmed {
		s.rewriteLocked()
	} else if raw, err := json.Marshal(b); err == nil {
		if f, err := os.OpenFile(s.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
			_, _ = f.Write(append(raw, '\n'))
			_ = f.Close()
		}
	}
	s.partial = LivePartial{Active: s.partial.Active, Mode: s.partial.Mode, FreqMHz: s.partial.FreqMHz}
	s.mu.Unlock()

	s.st.Broadcast(store.SSEMessage{Type: "bulletin", Data: map[string]any{"bulletin": b}})
	snippet := strings.ReplaceAll(strings.TrimSpace(b.Text), "\n", " ")
	if len(snippet) > 120 {
		snippet = snippet[:120] + "…"
	}
	s.st.AddSignal(store.SignalEvent{
		Mode: b.Mode, FreqMHz: b.FreqMHz, Callsign: firstNonEmpty(b.Header, b.Label, strings.ToUpper(b.Mode)),
		Message: snippet, Interesting: b.Alert, Reason: firstNonEmpty(b.Category, "Text bulletin"),
	})
	return b
}

func (s *Service) List(mode, q string, limit int) []Bulletin {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	ql := strings.ToLower(strings.TrimSpace(q))
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Bulletin, 0, min(limit, len(s.items)))
	for i := len(s.items) - 1; i >= 0 && len(out) < limit; i-- {
		b := s.items[i]
		if mode != "" && mode != "all" && b.Mode != mode {
			continue
		}
		if ql != "" && !strings.Contains(strings.ToLower(b.Header+" "+b.Category+" "+b.Label+" "+b.Text), ql) {
			continue
		}
		out = append(out, b)
	}
	return out
}

func (s *Service) Partial() LivePartial {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.partial
}

func (s *Service) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	found := false
	next := make([]Bulletin, 0, len(s.items))
	for _, b := range s.items {
		if b.ID == id {
			found = true
			continue
		}
		next = append(next, b)
	}
	if !found {
		return errors.New("bulletin not found")
	}
	s.items = next
	s.rewriteLocked()
	return nil
}

func (s *Service) Listen(req ListenReq) error {
	switch req.Mode {
	case "navtex", "rtty", "cw":
	default:
		return errors.New("mode must be navtex, rtty, or cw")
	}
	if req.FreqMHz < 0.05 || req.FreqMHz > 30 {
		return errors.New("frequency must be between 0.05 and 30 MHz")
	}
	if req.Minutes < 1 || req.Minutes > 60 {
		req.Minutes = 10
	}
	if st := s.orch.Status(); s.orch.Busy() && st.Mode != req.Mode {
		return fmt.Errorf("receiver is busy with %s", st.Label)
	}
	center := req.CenterHz
	if center <= 0 {
		switch req.Mode {
		case "navtex":
			center = 1000
		case "rtty":
			center = 1500
		case "cw":
			center = 700
		}
	}
	baud := req.Baud
	if baud <= 0 {
		if req.Mode == "navtex" {
			baud = 100
		} else {
			baud = 50
		}
	}
	shift := req.ShiftHz
	if shift <= 0 {
		if req.Mode == "navtex" {
			shift = 170
		} else {
			shift = 450
		}
	}
	s.orch.Preempt(req.Mode, time.Now().Add(time.Duration(req.Minutes)*time.Minute), map[string]string{
		"freq":    strconv.FormatFloat(req.FreqMHz, 'f', 4, 64),
		"baud":    strconv.FormatFloat(baud, 'f', 2, 64),
		"shift":   strconv.FormatFloat(shift, 'f', 1, 64),
		"center":  strconv.FormatFloat(center, 'f', 1, 64),
		"reverse": strconv.FormatBool(req.Reverse),
		"wpm":     strconv.FormatFloat(req.WPM, 'f', 1, 64),
		"label":   req.Label,
	})
	return nil
}

func (s *Service) Stop() {
	for _, m := range []string{"navtex", "rtty", "cw"} {
		s.orch.Release(m)
	}
}

// Register adds navtex, rtty, and cw modes to the orchestrator (never in patrol).
func Register(o *radio.Orchestrator, s *Service) {
	reg := func(id, label, bin string, defFreq float64) {
		o.Register(radio.ModeDef{
			ID: id, Label: label, Bins: []string{"rtl_fm", bin}, InPatrol: false, Dongle: true,
			Freq: func(c config.Config, p map[string]string) float64 {
				if f, err := strconv.ParseFloat(p["freq"], 64); err == nil && f > 0 {
					return f
				}
				return defFreq
			},
			Run: func(ctx context.Context, e *radio.Env) error { return s.run(ctx, e, id, bin) },
		})
	}
	reg("navtex", "NAVTEX (SITOR-B)", "navtexdecode", 0.518)
	reg("rtty", "RTTY (HF bulletins)", "rttydecode", 7.646)
	reg("cw", "CW (Morse)", "cwdecode", 7.030)
}

func (s *Service) run(ctx context.Context, e *radio.Env, mode, bin string) error {
	center, _ := strconv.ParseFloat(e.Params["center"], 64)
	if center <= 0 {
		switch mode {
		case "navtex":
			center = 1000
		case "rtty":
			center = 1500
		default:
			center = 700
		}
	}
	dialHz := strconv.FormatInt(int64(math.Round(e.FreqMHz*1e6-center)), 10)
	rtlArgs := []string{"-M", "usb", "-f", dialHz, "-s", "12000", "-E", "dc"}
	if g := strings.TrimSpace(e.Cfg.SDR.Gain); g != "" && g != "auto" {
		rtlArgs = append(rtlArgs, "-g", g)
	}
	if e.Cfg.SDR.PPM != 0 {
		rtlArgs = append(rtlArgs, "-p", strconv.Itoa(e.Cfg.SDR.PPM))
	}
	rtlArgs = append(rtlArgs, "-")

	decArgs := []string{"--rate", "12000", "--center", strconv.FormatFloat(center, 'f', 1, 64)}
	switch mode {
	case "navtex":
		if sh := e.Params["shift"]; sh != "" {
			decArgs = append(decArgs, "--shift", sh)
		}
		if e.Params["reverse"] == "true" {
			decArgs = append(decArgs, "--reverse", "1")
		}
	case "rtty":
		if b := e.Params["baud"]; b != "" {
			decArgs = append(decArgs, "--baud", b)
		}
		if sh := e.Params["shift"]; sh != "" {
			decArgs = append(decArgs, "--shift", sh)
		}
		if e.Params["reverse"] == "true" {
			decArgs = append(decArgs, "--reverse", "1")
		}
	case "cw":
		if w := e.Params["wpm"]; w != "" {
			decArgs = append(decArgs, "--wpm", w)
		}
	}

	rtl := radio.Command(ctx, "rtl_fm", rtlArgs...)
	rout, err := rtl.StdoutPipe()
	if err != nil {
		return err
	}
	_ = radio.StderrTo(rtl, e.Log, "rtl_fm")

	dec := radio.Command(ctx, bin, decArgs...)
	din, err := dec.StdinPipe()
	if err != nil {
		return err
	}
	dout, err := dec.StdoutPipe()
	if err != nil {
		return err
	}
	_ = radio.StderrTo(dec, e.Log, bin)

	if err := dec.Start(); err != nil {
		return err
	}
	if err := rtl.Start(); err != nil {
		_ = dec.Process.Kill()
		return err
	}

	s.mu.Lock()
	s.partial = LivePartial{Active: true, Mode: mode, FreqMHz: e.FreqMHz, Updated: time.Now().UTC()}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.partial = LivePartial{}
		s.mu.Unlock()
		s.st.Broadcast(store.SSEMessage{Type: "bulletin", Data: map[string]any{"partial": LivePartial{}}})
	}()

	label := e.Params["label"]
	e.Log.Add(fmt.Sprintf("%s on %.4f MHz (center %.0f Hz)", mode, e.FreqMHz, center))

	go radio.PumpLines(dout, func(line string) {
		var ev struct {
			Event  string  `json:"event"`
			Header string  `json:"header"`
			Text   string  `json:"text"`
			WPM    float64 `json:"wpm"`
		}
		if json.Unmarshal([]byte(line), &ev) != nil {
			return
		}
		switch ev.Event {
		case "partial":
			p := LivePartial{Active: true, Mode: mode, FreqMHz: e.FreqMHz, Header: ev.Header, Text: ev.Text, WPM: ev.WPM, Updated: time.Now().UTC()}
			s.mu.Lock()
			s.partial = p
			s.mu.Unlock()
			s.st.Broadcast(store.SSEMessage{Type: "bulletin", Data: map[string]any{"partial": p}})
		case "bulletin":
			if strings.TrimSpace(ev.Text) == "" {
				return
			}
			s.Add(Bulletin{Mode: mode, FreqMHz: e.FreqMHz, Header: ev.Header, Text: ev.Text, Label: label, WPM: ev.WPM})
		}
	})

	spec := func(b []float64) { e.Spectrum(b, e.FreqMHz, 6) }
	_ = dsp.Tap(ctx, rout, din, spec)
	_ = din.Close()
	_ = rtl.Wait()
	_ = dec.Wait()
	return nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

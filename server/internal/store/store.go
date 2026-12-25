package store

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const MaxSignals = 1500

// SignalEvent represents any decoded RF message (FT8, JS8Call, APRS, Sat-APRS, ACARS).
type SignalEvent struct {
	ID          string            `json:"id"`
	Timestamp   time.Time         `json:"timestamp"`
	Mode        string            `json:"mode"` // ft8, js8, aprs, sat_aprs, acars
	FreqMHz     float64           `json:"freq_mhz"`
	Callsign    string            `json:"callsign"`
	Target      string            `json:"target,omitempty"`
	Message     string            `json:"message"`
	Plain       string            `json:"plain,omitempty"` // the message in plain words, for coded ones
	SNR         *float64          `json:"snr,omitempty"`
	Grid        string            `json:"grid,omitempty"`
	Lat         *float64          `json:"lat,omitempty"`
	Lon         *float64          `json:"lon,omitempty"`
	Path        string            `json:"path,omitempty"`
	Flight      string            `json:"flight,omitempty"`
	Tail        string            `json:"tail,omitempty"`
	Label       string            `json:"label,omitempty"`
	Interesting bool              `json:"interesting"`
	Reason      string            `json:"reason,omitempty"`
	Meta        map[string]string `json:"meta,omitempty"`
}

// Aircraft represents a live ADS-B 1090 MHz track.
type Aircraft struct {
	Hex       string    `json:"hex"`
	Flight    string    `json:"flight"`
	AltFt     int       `json:"alt_ft"`
	SpeedKt   float64   `json:"speed_kt"`
	TrackDeg  float64   `json:"track_deg"`
	Lat       *float64  `json:"lat,omitempty"`
	Lon       *float64  `json:"lon,omitempty"`
	Squawk    string    `json:"squawk,omitempty"`
	RSSI      float64   `json:"rssi"`
	Messages  int       `json:"messages"`
	DistKm    float64   `json:"dist_km,omitempty"`
	Bearing   float64   `json:"bearing_deg,omitempty"`
	SeenAt    time.Time `json:"seen_at"`
	Emergency bool      `json:"emergency,omitempty"`
	OnGround  bool      `json:"on_ground,omitempty"`
	ClimbFpm  int       `json:"climb_fpm,omitempty"`
	Category  string    `json:"category,omitempty"` // A1 light ... A5 heavy, A7 rotorcraft
	NavAltFt  int       `json:"nav_alt_ft,omitempty"`
	Mach      float64   `json:"mach,omitempty"`
	WindKt    float64   `json:"wind_kt,omitempty"`
	WindDir   float64   `json:"wind_dir,omitempty"`
	OATC      *float64  `json:"oat_c,omitempty"`
	Via       string    `json:"via,omitempty"` // adsb, mlat, mode_s ...
}

// SatPass represents a decoded SatDump satellite pass & image products.
type SatPass struct {
	ID           string    `json:"id"`
	Satellite    string    `json:"satellite"`
	Pipeline     string    `json:"pipeline"`
	FreqMHz      float64   `json:"freq_mhz"`
	Timestamp    time.Time `json:"timestamp"`
	MaxElevation float64   `json:"max_elevation"`
	Status       string    `json:"status"` // decoded, live, scheduled
	ImageURL     string    `json:"image_url"`
	ThumbURL     string    `json:"thumb_url"`
	Products     []string  `json:"products"`
	Notes        string    `json:"notes,omitempty"`
	MapURL       string    `json:"map_url,omitempty"`     // same picture with borders and coastlines
	MapQuality   string    `json:"map_quality,omitempty"` // good, fair, poor, wrong, none, unknown
	MapNote      string    `json:"map_note,omitempty"`
}

// SpectrumFrame represents a lightweight live RF waterfall row for the UI canvas.
type SpectrumFrame struct {
	CenterMHz float64   `json:"center_mhz"`
	SpanKHz   float64   `json:"span_khz"`
	NoiseDB   float64   `json:"noise_db"`
	PeakDB    float64   `json:"peak_db"`
	Bins      []float64 `json:"bins"` // 64 normalized dB bins
	Mode      string    `json:"mode"`
	Timestamp time.Time `json:"timestamp"`
}

type SSEMessage struct {
	Type string `json:"type"` // signal, aircraft, satpass, spectrum, status
	Data any    `json:"data"`
}

type Stats struct {
	TotalSignals int            `json:"total_signals"`
	Interesting  int            `json:"interesting"`
	ByMode       map[string]int `json:"by_mode"`
	ActiveFlight int            `json:"active_flights"`
	SatPasses    int            `json:"sat_passes"`
}

type Store struct {
	mu          sync.RWMutex
	dbDir       string
	signalsPath string
	passesPath  string

	signals  []SignalEvent
	aircraft map[string]Aircraft
	passes   []SatPass
	tr       tracks
	seq      atomic.Uint64

	subMu sync.Mutex
	subs  map[chan SSEMessage]struct{}
}

func New(dataDir string) (*Store, error) {
	dbDir := filepath.Join(dataDir, "db")
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		return nil, err
	}
	s := &Store{
		dbDir:       dbDir,
		signalsPath: filepath.Join(dbDir, "signals.jsonl"),
		passesPath:  filepath.Join(dbDir, "passes.json"),
		signals:     make([]SignalEvent, 0, 256),
		aircraft:    make(map[string]Aircraft),
		passes:      make([]SatPass, 0, 32),
		subs:        make(map[chan SSEMessage]struct{}),
	}
	s.loadFromDisk()
	s.tr = tracks{trails: map[string][]TrailPoint{}, seen: map[string]*Seen{}}
	s.loadRange()
	return s, nil
}

func (s *Store) loadFromDisk() {
	if f, err := os.Open(s.signalsPath); err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64*1024), 512*1024)
		for sc.Scan() {
			var ev SignalEvent
			if json.Unmarshal(sc.Bytes(), &ev) == nil {
				s.signals = append(s.signals, ev)
			}
		}
		if len(s.signals) > MaxSignals {
			s.signals = s.signals[len(s.signals)-MaxSignals:]
		}
	}
	if raw, err := os.ReadFile(s.passesPath); err == nil {
		_ = json.Unmarshal(raw, &s.passes)
	}
}

func (s *Store) nextID(prefix string) string {
	n := s.seq.Add(1)
	return fmt.Sprintf("%s-%d-%d", prefix, time.Now().UnixMilli(), n)
}

func (s *Store) Subscribe() chan SSEMessage {
	ch := make(chan SSEMessage, 64)
	s.subMu.Lock()
	s.subs[ch] = struct{}{}
	s.subMu.Unlock()
	return ch
}

func (s *Store) Unsubscribe(ch chan SSEMessage) {
	s.subMu.Lock()
	delete(s.subs, ch)
	s.subMu.Unlock()
	close(ch)
}

func (s *Store) Broadcast(msg SSEMessage) {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	for ch := range s.subs {
		select {
		case ch <- msg:
		default:
			// Drop frame for slow client instead of blocking DSP ingest
		}
	}
}

// ClassifyInteresting automatically highlights compelling HF/Sat/APRS/ACARS signals.
func ClassifyInteresting(ev *SignalEvent) {
	if ev.Interesting {
		return
	}
	upper := strings.ToUpper(ev.Message + " " + ev.Path + " " + ev.Callsign)
	switch ev.Mode {
	case "sat_aprs":
		ev.Interesting = true
		if ev.Reason == "" {
			ev.Reason = "Satellite APRS relay"
		}
	case "js8":
		if strings.Contains(upper, "MSG") || strings.Contains(upper, "@ALLCALL") ||
			strings.Contains(upper, "CQ") || strings.Contains(upper, "WEATHER") ||
			strings.Contains(upper, "WX") || strings.Contains(upper, "SOS") ||
			strings.Contains(upper, "EMERG") || len(strings.TrimSpace(ev.Message)) > 16 {
			ev.Interesting = true
			ev.Reason = "JS8 free-text / directed message"
		}
	case "ft8":
		if strings.Contains(upper, "CQ DX") || strings.Contains(upper, "POTA") ||
			strings.Contains(upper, "SOTA") || strings.Contains(upper, "ANTARC") ||
			(ev.SNR != nil && *ev.SNR <= -18) {
			ev.Interesting = true
			ev.Reason = "Weak-signal DX / special CQ"
		}
	case "aprs":
		if strings.Contains(upper, "ARISS") || strings.Contains(upper, "RS0ISS") ||
			strings.Contains(upper, "PSAT") || strings.Contains(upper, "BALLOON") ||
			strings.Contains(upper, "EMERGENCY") || strings.Contains(upper, "WX") {
			ev.Interesting = true
			ev.Reason = "Special APRS beacon"
		}
	case "acars":
		if strings.Contains(upper, "MAYDAY") || strings.Contains(upper, "PAN") ||
			strings.Contains(upper, "METAR") || strings.Contains(upper, "TURB") ||
			strings.Contains(upper, "ETA") || strings.Contains(upper, "POS") ||
			len(strings.TrimSpace(ev.Message)) > 24 {
			ev.Interesting = true
			ev.Reason = "Flight operational message"
		}
	}
}

func (s *Store) AddSignal(ev SignalEvent) SignalEvent {
	if ev.ID == "" {
		ev.ID = s.nextID(ev.Mode)
	}
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	ClassifyInteresting(&ev)

	s.mu.Lock()
	s.signals = append(s.signals, ev)
	trimmed := false
	if len(s.signals) > MaxSignals {
		s.signals = s.signals[len(s.signals)-MaxSignals:]
		trimmed = true
	}
	s.mu.Unlock()

	if trimmed {
		s.rewriteSignalsFile()
	} else {
		if line, err := json.Marshal(ev); err == nil {
			if f, err := os.OpenFile(s.signalsPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
				_, _ = f.Write(append(line, '\n'))
				_ = f.Close()
			}
		}
	}

	s.Broadcast(SSEMessage{Type: "signal", Data: ev})
	return ev
}

func (s *Store) rewriteSignalsFile() {
	s.mu.RLock()
	snapshot := append([]SignalEvent(nil), s.signals...)
	s.mu.RUnlock()

	tmp := s.signalsPath + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return
	}
	w := bufio.NewWriter(f)
	for _, ev := range snapshot {
		if line, err := json.Marshal(ev); err == nil {
			_, _ = w.Write(line)
			_ = w.WriteByte('\n')
		}
	}
	_ = w.Flush()
	_ = f.Close()
	_ = os.Rename(tmp, s.signalsPath)
}

func (s *Store) GetSignals(mode string, interestingOnly bool, limit int) []SignalEvent {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if limit <= 0 || limit > 500 {
		limit = 150
	}
	out := make([]SignalEvent, 0, limit)
	for i := len(s.signals) - 1; i >= 0 && len(out) < limit; i-- {
		ev := s.signals[i]
		if mode != "" && mode != "all" && ev.Mode != mode {
			continue
		}
		if interestingOnly && !ev.Interesting {
			continue
		}
		out = append(out, ev)
	}
	return out
}

func (s *Store) SetAircraft(list []Aircraft) {
	now := time.Now().UTC()
	s.mu.Lock()
	for _, ac := range list {
		if ac.SeenAt.IsZero() {
			ac.SeenAt = now
		}
		s.aircraft[ac.Hex] = ac
	}
	s.follow(list, now)
	// Prune stale aircraft older than 90s
	for k, ac := range s.aircraft {
		if now.Sub(ac.SeenAt) > 90*time.Second {
			delete(s.aircraft, k)
		}
	}
	snapshot := s.aircraftSliceLocked()
	s.mu.Unlock()

	s.Broadcast(SSEMessage{Type: "aircraft", Data: snapshot})
}

func (s *Store) aircraftSliceLocked() []Aircraft {
	out := make([]Aircraft, 0, len(s.aircraft))
	for _, ac := range s.aircraft {
		out = append(out, ac)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].DistKm == out[j].DistKm {
			return out[i].Hex < out[j].Hex
		}
		return out[i].DistKm < out[j].DistKm
	})
	return out
}

func (s *Store) GetAircraft() []Aircraft {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.aircraftSliceLocked()
}

func (s *Store) UpsertSatPass(pass SatPass) SatPass {
	if pass.ID == "" {
		pass.ID = s.nextID("sat")
	}
	if pass.Timestamp.IsZero() {
		pass.Timestamp = time.Now().UTC()
	}

	s.mu.Lock()
	found := false
	for i := range s.passes {
		if s.passes[i].ID == pass.ID {
			s.passes[i] = pass
			found = true
			break
		}
	}
	if !found {
		s.passes = append([]SatPass{pass}, s.passes...)
		if len(s.passes) > 100 {
			s.passes = s.passes[:100]
		}
	}
	snapshot := append([]SatPass(nil), s.passes...)
	s.mu.Unlock()

	if data, err := json.MarshalIndent(snapshot, "", "  "); err == nil {
		tmp := s.passesPath + ".tmp"
		if os.WriteFile(tmp, data, 0o644) == nil {
			_ = os.Rename(tmp, s.passesPath)
		}
	}

	s.Broadcast(SSEMessage{Type: "satpass", Data: pass})
	return pass
}

func (s *Store) GetSatPasses() []SatPass {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]SatPass(nil), s.passes...)
}

func (s *Store) GetStats() Stats {
	s.mu.RLock()
	defer s.mu.RUnlock()

	st := Stats{
		TotalSignals: len(s.signals),
		ByMode:       make(map[string]int),
		ActiveFlight: len(s.aircraft),
		SatPasses:    len(s.passes),
	}
	for _, ev := range s.signals {
		st.ByMode[ev.Mode]++
		if ev.Interesting {
			st.Interesting++
		}
	}
	return st
}

package prop

import (
	"sort"
	"strings"
	"time"

	"github.com/linsderos/linsder/server/internal/config"
	"github.com/linsderos/linsder/server/internal/store"
)

// Spot is one HF or digital reception report decoded locally by this station's receiver.
type Spot struct {
	Source   string    `json:"source"` // always "local_rf"
	Time     time.Time `json:"time"`
	Band     string    `json:"band"`
	FreqMHz  float64   `json:"freq_mhz"`
	Mode     string    `json:"mode"`
	Sender   string    `json:"sender"`
	Receiver string    `json:"receiver"`
	SNR      *float64  `json:"snr,omitempty"`
	Grid     string    `json:"grid,omitempty"`
	Message  string    `json:"message,omitempty"`
}

// BandStat summarizes real HF band activity heard directly over the air.
type BandStat struct {
	Band    string   `json:"band"`
	Count   int      `json:"count"`
	BestSNR *float64 `json:"best_snr,omitempty"`
	Modes   []string `json:"modes"`
}

// Data holds strictly offline local RF reception reports (zero internet requests).
type Data struct {
	Updated       *time.Time `json:"updated,omitempty"`
	Offline       bool       `json:"offline"`
	Enabled       bool       `json:"enabled"`
	UploadEnabled bool       `json:"upload_enabled"`
	UploadNote    string     `json:"upload_note"`
	Target        string     `json:"target"`
	Bands         []BandStat `json:"bands"`
	Spots         []Spot     `json:"spots"`
}

// Service builds reception reports solely from locally decoded RF signals.
// It makes zero outbound network requests so it works when the grid/internet is down.
type Service struct {
	cfg *config.Manager
	st  *store.Store
}

func New(cfg *config.Manager, st *store.Store) *Service {
	return &Service{cfg: cfg, st: st}
}

func (s *Service) Get() Data {
	c := s.cfg.Get()
	rxLabel := strings.ToUpper(strings.TrimSpace(c.Station.Grid))
	if len(rxLabel) > 4 {
		rxLabel = rxLabel[:4]
	}
	if rxLabel == "" {
		rxLabel = strings.ToUpper(strings.TrimSpace(c.Station.Callsign))
	}
	if rxLabel == "" {
		rxLabel = "LOCAL"
	}
	var sigs []store.SignalEvent
	if s.st != nil {
		sigs = s.st.GetSignals("all", false, 500)
	}
	return BuildLocal(sigs, rxLabel)
}

func isHFOrDigi(mode string) bool {
	switch mode {
	case "ft8", "js8", "cw", "rtty", "navtex", "radiofax", "hf_packet":
		return true
	default:
		return false
	}
}

// BuildLocal converts locally decoded HF/digital SignalEvents into reception reports and band summaries.
func BuildLocal(signals []store.SignalEvent, receiver string) Data {
	now := time.Now().UTC()
	spots := make([]Spot, 0, min(60, len(signals)))
	type acc struct {
		count   int
		best    *float64
		modeSet map[string]bool
	}
	bandMap := map[string]*acc{}
	var latest *time.Time

	for _, ev := range signals {
		if !isHFOrDigi(ev.Mode) {
			continue
		}
		if latest == nil || ev.Timestamp.After(*latest) {
			t := ev.Timestamp.UTC()
			latest = &t
		}
		band := freqToBand(ev.FreqMHz)
		if band == "" {
			band = strings.ToUpper(ev.Mode)
		}
		a := bandMap[band]
		if a == nil {
			a = &acc{modeSet: map[string]bool{}}
			bandMap[band] = a
		}
		a.count++
		a.modeSet[strings.ToUpper(ev.Mode)] = true
		if ev.SNR != nil && (a.best == nil || *ev.SNR > *a.best) {
			v := *ev.SNR
			a.best = &v
		}
		if len(spots) < 60 {
			msg := strings.TrimSpace(ev.Message)
			if len(msg) > 80 {
				msg = msg[:80] + "…"
			}
			spots = append(spots, Spot{
				Source:   "local_rf",
				Time:     ev.Timestamp.UTC(),
				Band:     band,
				FreqMHz:  ev.FreqMHz,
				Mode:     strings.ToUpper(ev.Mode),
				Sender:   ev.Callsign,
				Receiver: receiver,
				SNR:      ev.SNR,
				Grid:     ev.Grid,
				Message:  msg,
			})
		}
	}

	bands := make([]BandStat, 0, len(bandMap))
	for name, a := range bandMap {
		modes := make([]string, 0, len(a.modeSet))
		for m := range a.modeSet {
			modes = append(modes, m)
		}
		sort.Strings(modes)
		bands = append(bands, BandStat{Band: name, Count: a.count, BestSNR: a.best, Modes: modes})
	}
	sort.Slice(bands, func(i, j int) bool {
		if bands[i].Count == bands[j].Count {
			return bands[i].Band < bands[j].Band
		}
		return bands[i].Count > bands[j].Count
	})

	if latest == nil {
		latest = &now
	}
	return Data{
		Updated:       latest,
		Offline:       true,
		Enabled:       true,
		UploadEnabled: false,
		UploadNote:    "100% offline local RF reports decoded by this station's receiver. No internet used.",
		Target:        receiver,
		Bands:         bands,
		Spots:         spots,
	}
}

func freqToBand(mhz float64) string {
	switch {
	case mhz >= 0.45 && mhz < 0.55:
		return "MF/518k"
	case mhz >= 1.8 && mhz < 2.1:
		return "160m"
	case mhz >= 2.5 && mhz < 4.4:
		return "80m/HF"
	case mhz >= 4.4 && mhz < 6.8:
		return "60m/HF"
	case mhz >= 7.0 && mhz < 8.7:
		return "40m/HF"
	case mhz >= 9.0 && mhz < 12.2:
		return "30m/HF"
	case mhz >= 12.3 && mhz < 15.8:
		return "20m/HF"
	case mhz >= 16.0 && mhz < 18.2:
		return "17m/HF"
	case mhz >= 21.0 && mhz < 21.5:
		return "15m"
	case mhz >= 24.8 && mhz < 25.0:
		return "12m"
	case mhz >= 28.0 && mhz < 29.8:
		return "10m"
	default:
		return ""
	}
}

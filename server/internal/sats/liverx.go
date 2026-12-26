package sats

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/linsderos/linsder/server/internal/dsp"
	"github.com/linsderos/linsder/server/internal/store"
)

// SNRPoint is one timestamped signal-to-noise reading during an active pass.
type SNRPoint struct {
	T   int64   `json:"t"`
	SNR float64 `json:"snr_db"`
}

// LiveRX describes real-time reception quality and decoded content for an active satellite pass.
type LiveRX struct {
	Active        bool       `json:"active"`
	PassID        string     `json:"pass_id,omitempty"`
	Satellite     string     `json:"satellite,omitempty"`
	NORAD         int        `json:"norad,omitempty"`
	Mode          string     `json:"mode,omitempty"`   // meteor | sat_aprs
	Method        string     `json:"method,omitempty"` // offline | live | packet
	FreqMHz       float64    `json:"freq_mhz,omitempty"`
	StartedAt     *time.Time `json:"started_at,omitempty"`
	EndsAt        *time.Time `json:"ends_at,omitempty"`
	Receiving     bool       `json:"receiving"`
	Quality       string     `json:"quality"` // strong, fair, weak, overloaded, silent, waiting
	Message       string     `json:"message"`
	SignalDB      float64    `json:"signal_db"`
	NoiseDB       float64    `json:"noise_db"`
	Level         float64    `json:"level"`
	ClippedPct    float64    `json:"clipped_pct"`
	BytesRecorded int64      `json:"bytes_recorded"`
	FramesDecoded int        `json:"frames_decoded"`
	LastFrame     string     `json:"last_frame,omitempty"`
	Recent        []string   `json:"recent"`
	History       []SNRPoint `json:"history"`
	AzDeg         float64    `json:"az_deg"`
	ElDeg         float64    `json:"el_deg"`
	RangeKm       float64    `json:"range_km"`
	DopplerHz     float64    `json:"doppler_hz"`
	Gain          string     `json:"gain"`
	PPM           int        `json:"ppm"`
	BiasTee       bool       `json:"bias_tee"`
	SatDumpMethod string     `json:"satdump_method"`
	SatMinEl      float64    `json:"sat_min_el"`
	ISSMinEl      float64    `json:"iss_min_el"`
}

// ActiveRX returns the current live satellite reception snapshot (with up-to-date settings).
func (s *Service) ActiveRX() LiveRX {
	c := s.cfg.Get()
	s.mu.Lock()
	rx := s.activeRX
	if rx.Recent == nil {
		rx.Recent = []string{}
	}
	if rx.History == nil {
		rx.History = []SNRPoint{}
	}
	s.mu.Unlock()
	rx.Gain = c.SDR.Gain
	rx.PPM = c.SDR.PPM
	rx.BiasTee = c.SDR.BiasTee
	rx.SatDumpMethod = c.SDR.SatDumpMethod
	rx.SatMinEl = c.SDR.SatMinElevation
	rx.ISSMinEl = c.SDR.ISSMinElevation
	return rx
}

// SetActiveRX updates live telemetry and broadcasts a satlive SSE frame (used by demo and runners).
func (s *Service) SetActiveRX(rx LiveRX) {
	c := s.cfg.Get()
	rx.Gain = c.SDR.Gain
	rx.PPM = c.SDR.PPM
	rx.BiasTee = c.SDR.BiasTee
	rx.SatDumpMethod = c.SDR.SatDumpMethod
	rx.SatMinEl = c.SDR.SatMinElevation
	rx.ISSMinEl = c.SDR.ISSMinElevation
	if rx.Recent == nil {
		rx.Recent = []string{}
	}
	if rx.History == nil {
		rx.History = []SNRPoint{}
	}
	s.mu.Lock()
	s.activeRX = rx
	s.mu.Unlock()
	s.st.Broadcast(store.SSEMessage{Type: "satlive", Data: rx})
}

func (s *Service) ClearActiveRX() {
	s.SetActiveRX(LiveRX{Active: false})
}

func (s *Service) fillLook(rx *LiveRX) {
	if rx.NORAD <= 0 {
		return
	}
	for _, p := range s.Positions() {
		if p.NORAD == rx.NORAD {
			rx.AzDeg, rx.ElDeg, rx.RangeKm, rx.DopplerHz = p.Az, p.El, p.RangeKm, p.Doppler
			return
		}
	}
}

func (s *Service) appendHist(rx *LiveRX, snr float64) {
	pt := SNRPoint{T: time.Now().Unix(), SNR: round(snr, 1)}
	if len(rx.History) > 0 && pt.T == rx.History[len(rx.History)-1].T {
		rx.History[len(rx.History)-1] = pt
	} else {
		rx.History = append(rx.History, pt)
		if len(rx.History) > 90 {
			rx.History = rx.History[len(rx.History)-90:]
		}
	}
}

func appendRecent(list []string, line string) []string {
	line = strings.TrimSpace(line)
	if line == "" {
		return list
	}
	if len(line) > 220 {
		line = line[:220] + "…"
	}
	list = append([]string{time.Now().UTC().Format("15:04:05 ") + line}, list...)
	if len(list) > 16 {
		list = list[:16]
	}
	return list
}

func classifyMeteor(snrDB, level, clippedPct float64) (receiving bool, quality, msg string) {
	switch {
	case level < 0.007:
		return false, "silent", "Almost silent — check antenna cable and gain"
	case clippedPct > 5.0:
		return true, "overloaded", "Overloaded — lower gain or add a 137 MHz filter"
	case snrDB >= 6.0:
		return true, "strong", fmt.Sprintf("Receiving strong signal (+%.1f dB)", snrDB)
	case snrDB >= 1.5:
		return true, "fair", fmt.Sprintf("Signal present (+%.1f dB) — recording", snrDB)
	default:
		return false, "waiting", "No clear carrier yet — listening to noise floor"
	}
}

// SampleTailSignal measures SNR, RMS level, clipping, and size on the tail of an active .cu8 capture.
func SampleTailSignal(path string, rate float64) (sigDB, level, clippedPct float64, size int64, ok bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, 0, 0, false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return 0, 0, 0, 0, false
	}
	size = fi.Size()
	const fftN = 4096
	const avg = 8
	const block = fftN * avg * 2
	if size < block {
		return 0, 0, 0, size, false
	}
	buf := make([]byte, block)
	at := (size - block) &^ 1
	if _, err := f.ReadAt(buf, at); err != nil && err != io.EOF {
		return 0, 0, 0, size, false
	}
	win := make([]float64, fftN)
	for i := range win {
		win[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/fftN)
	}
	x := make([]complex128, fftN)
	var in, out, clipped, tot, lvl float64
	var nIn, nOut int
	for a := 0; a < avg; a++ {
		part := buf[a*fftN*2:]
		for i := range x {
			re, im := part[2*i], part[2*i+1]
			if re == 0 || re == 255 || im == 0 || im == 255 {
				clipped++
			}
			r, q := (float64(re)-127.4)/128, (float64(im)-127.4)/128
			lvl += math.Hypot(r, q)
			tot++
			x[i] = complex(r*win[i], q*win[i])
		}
		dsp.FFT(x)
		for k, v := range x {
			hz := float64(k) * rate / fftN
			if k >= fftN/2 {
				hz -= rate
			}
			p := real(v)*real(v) + imag(v)*imag(v)
			switch hz = math.Abs(hz); {
			case hz < 2e3:
			case hz < channelHalf:
				in, nIn = in+p, nIn+1
			case hz > besideFrom && hz < besideTo:
				out, nOut = out+p, nOut+1
			}
		}
	}
	if out > 0 && in > 0 {
		sigDB = round(10*math.Log10(in/float64(nIn)/(out/float64(nOut))), 1)
	}
	return sigDB, round(lvl/tot, 3), round(clipped/tot*100, 1), size, true
}

var (
	satSNRRe    = regexp.MustCompile(`SNR\s*[:=]?\s*([+-]?\d+(?:\.\d+)?)\s*dB`)
	satFramesRe = regexp.MustCompile(`(?i)(?:frames?|cadu|lines?)\s*[:=]?\s*(\d+)`)
)

func parseSatdumpTelemetry(line string, rx *LiveRX) {
	clean := satdumpLine(line)
	if clean == "" {
		return
	}
	rx.Recent = appendRecent(rx.Recent, clean)
	rx.LastFrame = clean
	if m := satSNRRe.FindStringSubmatch(clean); m != nil {
		if v, err := strconv.ParseFloat(m[1], 64); err == nil {
			rx.SignalDB = round(v, 1)
		}
	}
	if m := satFramesRe.FindStringSubmatch(clean); m != nil {
		if v, err := strconv.Atoi(m[1]); err == nil && v > rx.FramesDecoded {
			rx.FramesDecoded = v
		}
	}
	up := strings.ToUpper(clean)
	if strings.Contains(up, "SYNCED") || rx.SignalDB >= 2.0 {
		rx.Receiving = true
		rx.Quality = "strong"
		if rx.SignalDB < 5.0 {
			rx.Quality = "fair"
		}
		rx.Message = fmt.Sprintf("SatDump synced (SNR %.1f dB, %d frames)", rx.SignalDB, rx.FramesDecoded)
	} else if strings.Contains(up, "NOSYNC") || strings.Contains(up, "SEARCH") {
		rx.Receiving = false
		rx.Quality = "waiting"
		rx.Message = "SatDump searching for carrier sync"
	}
}

// TrackSatAPRS watches SSE spectrum and signal events while a sat_aprs pass runs,
// keeping ActiveRX updated without coupling package radio back to package sats.
func (s *Service) TrackSatAPRS(ctx context.Context) {
	if s.demo {
		return
	}
	ch := s.st.Subscribe()
	defer s.st.Unsubscribe(ch)

	var lastPub time.Time
	var rx LiveRX
	for {
		select {
		case <-ctx.Done():
			return
		case msg, open := <-ch:
			if !open {
				return
			}
			st := s.orch.Status()
			if st.Mode != "sat_aprs" {
				if rx.Active {
					rx = LiveRX{}
					s.ClearActiveRX()
				}
				continue
			}
			if !rx.Active {
				now := time.Now().UTC()
				rx = LiveRX{
					Active: true, Satellite: "Satellite packet", Mode: "sat_aprs", Method: "packet",
					FreqMHz: st.FreqMHz, StartedAt: &now, EndsAt: st.NextSwitch,
					Quality: "waiting", Message: "Listening for packet bursts",
				}
				// Match current active pass if predicted.
				for _, p := range s.Upcoming() {
					if p.Receive == "sat_aprs" && !now.Before(p.AOS.Add(-60*time.Second)) && now.Before(p.LOS) {
						rx.PassID, rx.Satellite, rx.NORAD = p.ID, p.Sat, p.NORAD
						break
					}
				}
			}
			switch msg.Type {
			case "spectrum":
				if f, ok := msg.Data.(store.SpectrumFrame); ok {
					snr := round(f.PeakDB-f.NoiseDB, 1)
					if snr < 0 {
						snr = 0
					}
					rx.SignalDB, rx.NoiseDB = snr, round(f.NoiseDB, 1)
					rx.FreqMHz = f.CenterMHz
					if rx.FramesDecoded > 0 {
						rx.Receiving = true
						rx.Quality = "strong"
						rx.Message = fmt.Sprintf("%d packet(s) decoded", rx.FramesDecoded)
					} else if snr >= 10 {
						rx.Receiving = true
						rx.Quality = "fair"
						rx.Message = fmt.Sprintf("Carrier burst (+%.1f dB over noise)", snr)
					} else {
						rx.Receiving = false
						rx.Quality = "waiting"
						rx.Message = "Listening for satellite packets"
					}
					if time.Since(lastPub) >= time.Second {
						lastPub = time.Now()
						s.fillLook(&rx)
						s.appendHist(&rx, snr)
						s.SetActiveRX(rx)
					}
				}
			case "signal":
				if ev, ok := msg.Data.(store.SignalEvent); ok && ev.Mode == "sat_aprs" {
					rx.FramesDecoded++
					line := ev.Callsign + ": " + ev.Message
					rx.LastFrame = line
					rx.Recent = appendRecent(rx.Recent, line)
					rx.Receiving = true
					rx.Quality = "strong"
					rx.Message = fmt.Sprintf("%d packet(s) decoded", rx.FramesDecoded)
					s.fillLook(&rx)
					s.SetActiveRX(rx)
				}
			}
		}
	}
}

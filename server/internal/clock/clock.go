// Package clock compares this computer's clock with atomic clocks over the
// internet (NTP) and with time signal stations over shortwave radio.
package clock

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nanobiolog/linsder-os/server/internal/config"
)

// Chrony is the state of the time service that steers the system clock.
type Chrony struct {
	Available  bool    `json:"available"`
	Synced     bool    `json:"synced"`
	Reference  string  `json:"reference"`
	Stratum    int     `json:"stratum"`
	OffsetMs   float64 `json:"offset_ms"`    // NTP time minus system clock
	RMSMs      float64 `json:"rms_ms"`       // typical recent offset
	FreqPPM    float64 `json:"freq_ppm"`     // how fast the crystal would drift uncorrected
	ErrorMs    float64 `json:"max_error_ms"` // worst case: half the delay plus dispersion
	UpdateSecs float64 `json:"update_secs"`
	Sources    int     `json:"sources"`
	Usable     int     `json:"usable"`
	Leap       string  `json:"leap"`
}

// Reading is one comparison with an atomic reference.
type Reading struct {
	Host     string    `json:"host"`
	Lab      string    `json:"lab"`
	Stratum  int       `json:"stratum"`
	RefID    string    `json:"ref_id"`
	OffsetMs float64   `json:"offset_ms"` // reference minus this computer
	DelayMs  float64   `json:"delay_ms"`  // the offset can be wrong by at most half of this
	At       time.Time `json:"at"`
	Error    string    `json:"error,omitempty"`
}

var labs = map[string]string{
	"ptbtime1.ptb.de": "PTB, Germany", "ptbtime2.ptb.de": "PTB, Germany",
	"ntp1.inrim.it": "INRIM, Italy", "ntp.metas.ch": "METAS, Switzerland", "time.nist.gov": "NIST, United States",
	"ntp1.npl.co.uk": "NPL, United Kingdom",
}

// Status is everything the clock page shows.
type Status struct {
	Chrony    Chrony       `json:"chrony"`
	Readings  []Reading    `json:"readings"`
	CheckedAt *time.Time   `json:"checked_at,omitempty"`
	MedianMs  *float64     `json:"median_ms,omitempty"`
	Zone      string       `json:"zone"`
	OffsetMin int          `json:"zone_offset_min"`
	Station   string       `json:"radio_station"`
	Stations  []Station    `json:"stations"`
	Radio     *RadioResult `json:"radio,omitempty"`
	Listening bool         `json:"listening"`
	Sane      bool         `json:"sane"`
}

type Service struct {
	cfg  *config.Manager
	demo bool

	mu       sync.Mutex
	chrony   Chrony
	readings []Reading
	checked  time.Time
	busy     bool
	radio    *RadioResult
	hearing  bool
}

func New(cfg *config.Manager, demo bool) *Service { return &Service{cfg: cfg, demo: demo} }

func (s *Service) Status() Status {
	c := s.cfg.Get()
	s.mu.Lock()
	defer s.mu.Unlock()
	st := Status{Chrony: s.chrony, Readings: append([]Reading{}, s.readings...), Zone: c.Time.Zone, Station: c.Time.RadioStation,
		Stations: Stations, Listening: s.hearing, Sane: time.Now().Year() >= 2026}
	if s.radio != nil {
		r := *s.radio
		st.Radio = &r
	}
	if loc, err := time.LoadLocation(c.Time.Zone); err == nil {
		_, off := time.Now().In(loc).Zone()
		st.OffsetMin = off / 60
	}
	if !s.checked.IsZero() {
		t := s.checked
		st.CheckedAt = &t
		var ok []float64
		for _, r := range s.readings {
			if r.Error == "" {
				ok = append(ok, r.OffsetMs)
			}
		}
		if len(ok) > 0 {
			sort.Float64s(ok)
			m := ok[len(ok)/2]
			if len(ok)%2 == 0 {
				m = (ok[len(ok)/2-1] + ok[len(ok)/2]) / 2
			}
			st.MedianMs = &m
		}
	}
	return st
}

// parseTracking reads `chronyc -c tracking`.
func parseTracking(line string) (Chrony, error) {
	f := strings.Split(strings.TrimSpace(line), ",")
	if len(f) < 14 {
		return Chrony{}, errors.New("unexpected chronyc answer")
	}
	num := func(i int) float64 { v, _ := strconv.ParseFloat(f[i], 64); return v }
	c := Chrony{Available: true, Reference: f[1], Leap: f[13]}
	c.Stratum, _ = strconv.Atoi(f[2])
	c.OffsetMs = num(4) * 1000 // positive: this computer is behind
	c.RMSMs = num(6) * 1000
	c.FreqPPM = num(7)
	c.ErrorMs = (math.Abs(num(4)) + num(10)/2 + num(11)) * 1000
	c.UpdateSecs = num(12)
	c.Synced = f[13] != "Not synchronised" && c.Stratum > 0 && c.Stratum < 16
	return c, nil
}

func (s *Service) pollChrony(ctx context.Context) {
	c, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	out, err := exec.CommandContext(c, "chronyc", "-c", "tracking").Output()
	var st Chrony
	if err == nil {
		st, _ = parseTracking(string(out))
	}
	if src, err := exec.CommandContext(c, "chronyc", "-c", "sources").Output(); err == nil && st.Available {
		for _, l := range strings.Split(strings.TrimSpace(string(src)), "\n") {
			f := strings.Split(l, ",")
			if len(f) > 2 {
				st.Sources++
				if f[1] == "*" || f[1] == "+" {
					st.Usable++
				}
			}
		}
	}
	s.mu.Lock()
	s.chrony = st
	s.mu.Unlock()
}

// Run keeps the time service state fresh.
func (s *Service) Run(ctx context.Context) {
	if s.demo {
		s.mu.Lock()
		s.chrony = Chrony{Available: true, Synced: true, Reference: "demo", Stratum: 2, OffsetMs: 0.21, RMSMs: 0.4, FreqPPM: 3.7, ErrorMs: 9.8, UpdateSecs: 64, Sources: 4, Usable: 3, Leap: "Normal"}
		s.mu.Unlock()
		return
	}
	for {
		s.pollChrony(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(30 * time.Second):
		}
	}
}

// SetRadio stores a result (demo mode).
func (s *Service) SetRadio(r RadioResult, listening bool) {
	s.mu.Lock()
	s.radio, s.hearing = &r, listening
	s.mu.Unlock()
}

const ntpEpoch = 2208988800

func ntpTime(b []byte) time.Time {
	sec, frac := binary.BigEndian.Uint32(b), binary.BigEndian.Uint32(b[4:])
	return time.Unix(int64(sec)-ntpEpoch, int64(float64(frac)/(1<<32)*1e9))
}

// query does one SNTP exchange.
func query(host string) Reading {
	r := Reading{Host: host, Lab: labs[host], At: time.Now().UTC()}
	fail := func(m string) Reading { r.Error = m; return r }
	conn, err := net.DialTimeout("udp", net.JoinHostPort(host, "123"), 4*time.Second)
	if err != nil {
		return fail("address not found")
	}
	defer conn.Close()
	best := false
	for i := 0; i < 3; i++ { // the quickest of three exchanges is the most exact
		req := make([]byte, 48)
		req[0] = 0x23
		sent := time.Now()
		binary.BigEndian.PutUint32(req[40:], uint32(sent.Unix()+ntpEpoch))
		binary.BigEndian.PutUint32(req[44:], uint32(float64(sent.Nanosecond())/1e9*(1<<32)))
		_ = conn.SetDeadline(sent.Add(2 * time.Second))
		if _, err := conn.Write(req); err != nil {
			continue
		}
		resp := make([]byte, 128)
		n, err := conn.Read(resp)
		got := time.Now()
		if err != nil || n < 48 || resp[0]&7 != 4 || resp[1] == 0 || resp[1] > 15 || resp[0]>>6 == 3 || string(resp[24:32]) != string(req[40:48]) {
			continue
		}
		t2, t3 := ntpTime(resp[32:]), ntpTime(resp[40:])
		delay := got.Sub(sent) - t3.Sub(t2)
		off := (t2.Sub(sent.Round(0)) + t3.Sub(got.Round(0))) / 2
		if d := delay.Seconds() * 1000; !best || d < r.DelayMs {
			best = true
			r.DelayMs, r.OffsetMs, r.Stratum = d, off.Seconds()*1000, int(resp[1])
			r.RefID = strings.Trim(string(resp[12:16]), "\x00 ")
			if r.Stratum > 1 {
				r.RefID = ""
			}
		}
	}
	if !best {
		return fail("no answer")
	}
	for _, c := range r.RefID {
		if c < 33 || c > 126 {
			r.RefID = ""
			break
		}
	}
	return r
}

// CheckAtomic asks every configured reference once.
func (s *Service) CheckAtomic() error {
	s.mu.Lock()
	if s.busy {
		s.mu.Unlock()
		return errors.New("a check is already running")
	}
	if d := time.Since(s.checked); !s.checked.IsZero() && d >= 0 && d < 15*time.Second {
		s.mu.Unlock()
		return fmt.Errorf("checked %.0f seconds ago; please wait a moment", d.Seconds())
	}
	s.busy = true
	s.mu.Unlock()
	hosts := s.cfg.Get().Time.NTPServers
	if len(hosts) > 8 {
		hosts = hosts[:8]
	}
	out := make([]Reading, len(hosts))
	var wg sync.WaitGroup
	for i, h := range hosts {
		wg.Add(1)
		go func(i int, h string) { defer wg.Done(); out[i] = query(h) }(i, h)
	}
	wg.Wait()
	good := 0
	for _, r := range out {
		if r.Error == "" {
			good++
		}
	}
	s.mu.Lock()
	s.busy, s.readings, s.checked = false, out, time.Now().UTC()
	s.mu.Unlock()
	if good == 0 {
		return errors.New("none of the atomic clocks answered")
	}
	return nil
}

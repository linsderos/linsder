package clock

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nanobiolog/linsder-os/server/internal/config"
	"github.com/nanobiolog/linsder-os/server/internal/dsp"
	"github.com/nanobiolog/linsder-os/server/internal/radio"
)

// Station is a shortwave time signal. All are steered by atomic clocks.
type Station struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Place    string  `json:"place"`
	FreqMHz  float64 `json:"freq_mhz"`
	Kind     string  `json:"kind"` // pulse: the carrier itself is switched; tick: a 1000 Hz tone on a steady carrier
	Lat, Lon float64 `json:"-"`
	Known    bool    `json:"-"` // exactly one transmitter, so the path delay is known
	Hint     string  `json:"hint"`
}

const rwm = "Minutes 10 to 20 and 40 to 50 carry one pulse per second; minutes 0 to 8 and 30 to 38 a steady carrier for frequency checks"
const shared = "WWV (United States) and BPM (China) share this frequency; weak here, best around sunrise and sunset"

// The Canadian station CHU closed on 22 June 2026. DCF77 (77.5 kHz) is below this receiver's range.
var Stations = []Station{
	{"rwm-4996", "RWM", "Moscow", 4.996, "pulse", 55.7269, 38.2082, true, rwm + ". Best at night."},
	{"rwm-9996", "RWM", "Moscow", 9.996, "pulse", 55.7269, 38.2082, true, rwm + ". Good by day and in the evening."},
	{"rwm-14996", "RWM", "Moscow", 14.996, "pulse", 55.7269, 38.2082, true, rwm + ". By day only, often too close."},
	{"wwv-5", "WWV / BPM", "Colorado / Xi'an", 5, "tick", 0, 0, false, shared},
	{"wwv-10", "WWV / BPM", "Colorado / Xi'an", 10, "tick", 0, 0, false, shared},
	{"wwv-15", "WWV / BPM", "Colorado / Xi'an", 15, "tick", 0, 0, false, shared},
}

func station(id string) Station {
	for _, s := range Stations {
		if s.ID == id {
			return s
		}
	}
	return Stations[1]
}

// RadioResult is what the last listening session found.
type RadioResult struct {
	Station   string    `json:"station"`
	Name      string    `json:"name"`
	FreqMHz   float64   `json:"freq_mhz"`
	Started   time.Time `json:"started"`
	Updated   time.Time `json:"updated"`
	Seconds   int       `json:"seconds"` // signal examined
	Carrier   bool      `json:"carrier"`
	CarrierDB float64   `json:"carrier_db"`          // above the noise beside it
	OffsetHz  float64   `json:"offset_hz"`           // measured minus nominal frequency
	PPM       float64   `json:"ppm"`                 // correction to add in the receiver settings
	Ticks     bool      `json:"ticks"`               // a pulse repeats every second
	TickSNR   float64   `json:"tick_snr"`            // strength of the repeating pulse
	TickMs    *float64  `json:"tick_ms,omitempty"`   // arrival after the computer's full second
	OffsetMs  *float64  `json:"offset_ms,omitempty"` // tick minus path and receiver delay
	Error     float64   `json:"uncertainty_ms"`      // honest limit of this method
	PathMs    float64   `json:"path_ms"`
	Profile   []float64 `json:"profile"` // one averaged second, 100 steps, 0..1
	Expect    string    `json:"expect"`  // what the station sends right now
	Message   string    `json:"message"`
}

const (
	audioRate = 12000
	tone      = 1000.0 // the receiver is tuned 1 kHz low, so the carrier is heard at 1 kHz
	block     = 60     // 5 ms
	blockRate = audioRate / block
	// rtl_fm and USB hold back a few tens of milliseconds; this is the assumed middle.
	receiverMs  = 25.0
	uncertainMs = 40.0
)

// expect says what a station sends at t.
func expect(st Station, t time.Time) string {
	if st.Kind != "pulse" {
		return "a tick every second"
	}
	switch m := t.UTC().Minute() % 30; {
	case m < 8:
		return "steady carrier (frequency check)"
	case m == 8:
		return "transmitter pause"
	case m == 9:
		return "call sign in Morse code"
	case m < 20:
		return "one pulse per second"
	default:
		return "ten pulses per second"
	}
}

// detector folds the received signal into one averaged second.
type detector struct {
	st     Station
	n      int64 // samples since start
	phase  float64
	phase2 float64
	re, im float64
	r2, i2 float64
	k      int
	base   []complex128 // carrier at 200 samples per second
	fold   [blockRate]float64
	count  [blockRate]float64
	level  float64
	origin time.Time // wall time of sample 0, best estimate
	set    bool
}

func (d *detector) reset() {
	d.fold, d.count = [blockRate]float64{}, [blockRate]float64{}
	d.base = d.base[:0]
}

// feed takes samples whose last one arrived at `now`.
func (d *detector) feed(x []int16, now time.Time) {
	for _, v := range x {
		f := float64(v) / 32768
		d.re += f * math.Cos(d.phase)
		d.im -= f * math.Sin(d.phase)
		d.r2 += f * math.Cos(d.phase2)
		d.i2 -= f * math.Sin(d.phase2)
		d.phase += 2 * math.Pi * tone / audioRate
		d.phase2 += 2 * math.Pi * (2 * tone) / audioRate
		if d.phase > 2*math.Pi {
			d.phase -= 2 * math.Pi
		}
		if d.phase2 > 2*math.Pi {
			d.phase2 -= 2 * math.Pi
		}
		d.n++
		d.k++
		if d.k < block {
			continue
		}
		c := complex(d.re/block, d.im/block)
		mag := math.Hypot(d.re, d.im) / block
		if d.st.Kind == "tick" {
			mag = math.Hypot(d.r2, d.i2) / block
		}
		d.base = append(d.base, c)
		// Slow level tracking takes fading out before averaging.
		if d.level == 0 {
			d.level = mag
		}
		d.level += (mag - d.level) / (3 * blockRate)
		if d.set && d.level > 0 {
			at := d.origin.Add(time.Duration(float64(d.n-block/2) / audioRate * 1e9))
			i := int(float64(at.Nanosecond())/1e9*blockRate) % blockRate
			d.fold[i] += math.Min(mag/d.level, 6)
			d.count[i]++
		}
		d.re, d.im, d.r2, d.i2, d.k = 0, 0, 0, 0, 0
	}
	// The earliest possible start over all chunks removes scheduling jitter.
	if o := now.Add(-time.Duration(float64(d.n) / audioRate * 1e9)); !d.set || o.Before(d.origin) {
		moved := d.origin.Sub(o)
		d.origin = o
		if !d.set || moved > 3*time.Millisecond {
			d.fold, d.count = [blockRate]float64{}, [blockRate]float64{}
		}
		d.set = true
	}
}

// carrier finds the strongest steady tone near the carrier. It returns its offset
// from nominal in Hz and its strength over the median of the neighbourhood in dB.
func (d *detector) carrier() (hz, db float64) {
	const n = 4096 // about 20 s, 0.05 Hz steps
	if len(d.base) < n {
		return 0, 0
	}
	x := append([]complex128(nil), d.base[len(d.base)-n:]...)
	for i := range x {
		w := 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/(n-1))
		x[i] *= complex(w, 0)
	}
	dsp.FFT(x)
	p := make([]float64, n)
	best := 0
	for i, c := range x {
		p[i] = real(c)*real(c) + imag(c)*imag(c)
		if p[i] > p[best] {
			best = i
		}
	}
	peak := p[best]
	l, r := math.Sqrt(p[(best+n-1)%n]), math.Sqrt(p[(best+1)%n])
	frac := 0.0
	if s := l + r; s > 0 {
		frac = 2 * (r - l) / (l + r + 2*math.Sqrt(peak)) // Hann window interpolation
	}
	sort.Float64s(p)
	k := float64(best) + frac
	if k > n/2 {
		k -= n
	}
	return k * blockRate / n, 10 * math.Log10(peak/(p[n/2]+1e-20))
}

// tick looks for a pulse that repeats every second. It returns the start of the
// pulse in ms after the full second and how clearly it stands out.
func (d *detector) tick() (ms, snr float64, profile []float64) {
	var v [blockRate]float64
	for i := range v {
		if d.count[i] == 0 {
			return 0, 0, nil
		}
		v[i] = d.fold[i] / d.count[i]
	}
	width := 20 // RWM pulses last 100 ms
	if d.st.Kind == "tick" {
		width = 2 // 5 to 10 ms
	}
	sorted := append([]float64(nil), v[:]...)
	sort.Float64s(sorted)
	med := sorted[blockRate/2]
	dev := make([]float64, blockRate)
	for i, x := range v {
		dev[i] = math.Abs(x - med)
	}
	sort.Float64s(dev)
	noise := dev[blockRate/2]*1.4826 + 1e-9
	best, at := -1.0, 0
	for i := range v {
		sum := 0.0
		for j := 0; j < width; j++ {
			sum += v[(i+j)%blockRate] - med
		}
		if sum > best {
			best, at = sum, i
		}
	}
	snr = best / (noise * math.Sqrt(float64(width)))
	// The start is where the pulse passes half of its height.
	half := med + best/float64(width)/2
	start := float64(at)
	for j := -3; j <= 3; j++ {
		a, b := v[(at+j-1+blockRate)%blockRate], v[(at+j+blockRate)%blockRate]
		if a < half && b >= half {
			start = float64(at+j) - 0.5 + (half-a)/(b-a) - 0.5
			break
		}
	}
	ms = math.Mod(start*1000/blockRate+1000, 1000)
	lo, hi := sorted[0], sorted[blockRate-1]
	profile = make([]float64, 100)
	for i := range profile {
		x := (v[i*2] + v[i*2+1]) / 2
		profile[i] = math.Round((x-lo)/(hi-lo+1e-9)*1000) / 1000
	}
	return ms, snr, profile
}

// path is the travel time of the signal: ground distance plus one or two bounces.
func path(st Station, lat, lon float64) float64 {
	if !st.Known {
		return 0
	}
	r := math.Pi / 180
	a := math.Pow(math.Sin((st.Lat-lat)*r/2), 2) + math.Cos(lat*r)*math.Cos(st.Lat*r)*math.Pow(math.Sin((st.Lon-lon)*r/2), 2)
	km := 2 * 6371 * math.Asin(math.Sqrt(a))
	return 2 * math.Hypot(km/2, 300) / 299.792458
}

func (s *Service) evaluate(d *detector, cfg config.Config, started time.Time) RadioResult {
	now := time.Now().UTC()
	res := RadioResult{Station: d.st.ID, Name: d.st.Name, FreqMHz: d.st.FreqMHz, Started: started, Updated: now, Seconds: len(d.base) / blockRate,
		Error: uncertainMs, PathMs: path(d.st, cfg.Station.Lat, cfg.Station.Lon), Expect: expect(d.st, now), Profile: []float64{}}
	hz, db := d.carrier()
	res.CarrierDB = math.Round(db*10) / 10
	if db > 25 {
		res.Carrier = true
		res.OffsetHz = math.Round(hz*100) / 100
		res.PPM = math.Round(-hz/d.st.FreqMHz*100) / 100
	}
	ms, snr, prof := d.tick()
	res.TickSNR = math.Round(snr*10) / 10
	if prof != nil {
		res.Profile = prof
	}
	folded := d.count[0]
	if folded >= 15 && snr > 8 {
		res.Ticks = true
		m := math.Round(ms*10) / 10
		res.TickMs = &m
		if d.st.Known {
			o := ms - res.PathMs - receiverMs
			if o > 500 {
				o -= 1000
			}
			o = math.Round(o)
			res.OffsetMs = &o
		}
	}
	switch {
	case res.Ticks && res.OffsetMs != nil && math.Abs(*res.OffsetMs) <= uncertainMs:
		res.Message = "The radio seconds agree with this computer"
	case res.Ticks && res.OffsetMs != nil:
		res.Message = fmt.Sprintf("The radio seconds differ by about %.0f ms", *res.OffsetMs)
	case res.Ticks:
		res.Message = "A tick repeats every second"
	case res.Carrier:
		res.Message = "Carrier heard, no clear one-second pulse yet"
	case res.Seconds < 21:
		res.Message = "Listening"
	default:
		res.Message = "Nothing heard: the band may be closed or the antenna too small for shortwave"
	}
	return res
}

// Register adds the radio clock as a mode. It is never part of the patrol.
func Register(o *radio.Orchestrator, s *Service) {
	pick := func(c config.Config, p map[string]string) Station {
		if id := p["station"]; id != "" {
			return station(id)
		}
		return station(c.Time.RadioStation)
	}
	o.Register(radio.ModeDef{
		ID: "timesig", Label: "Radio clock (time signal)", Bins: []string{"rtl_fm"}, Dongle: true,
		Freq: func(c config.Config, p map[string]string) float64 { return pick(c, p).FreqMHz },
		Run:  func(ctx context.Context, e *radio.Env) error { return s.listen(ctx, e, pick(e.Cfg, e.Params)) },
	})
}

func (s *Service) listen(ctx context.Context, e *radio.Env, st Station) error {
	args := []string{"-M", "usb", "-f", strconv.FormatInt(int64(math.Round(st.FreqMHz*1e6-tone)), 10), "-s", strconv.Itoa(audioRate), "-E", "dc"}
	if g := strings.TrimSpace(e.Cfg.SDR.Gain); g != "" && g != "auto" {
		args = append(args, "-g", g)
	}
	if e.Cfg.SDR.PPM != 0 {
		args = append(args, "-p", strconv.Itoa(e.Cfg.SDR.PPM))
	}
	cmd := radio.Command(ctx, "rtl_fm", append(args, "-")...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := radio.StderrTo(cmd, e.Log, "rtl_fm"); err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	e.Log.Add(fmt.Sprintf("radio clock: %s on %.3f MHz", st.Name, st.FreqMHz))
	s.mu.Lock()
	s.hearing = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.hearing = false
		s.mu.Unlock()
	}()
	err = s.process(ctx, out, e, st, time.Now)
	_ = cmd.Wait()
	if ctx.Err() != nil {
		return nil
	}
	return fmt.Errorf("rtl_fm stopped: %v", err)
}

// process runs the detector over a stream of 16-bit audio.
func (s *Service) process(ctx context.Context, r io.Reader, e *radio.Env, st Station, clock func() time.Time) error {
	d := &detector{st: st}
	started := clock().UTC()
	buf := make([]byte, audioRate/20*2) // 50 ms
	x := make([]int16, len(buf)/2)
	last, lastSpec := started, started
	what := expect(st, started)
	skip := audioRate // the first second is receiver settling
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n, err := io.ReadFull(r, buf)
		now := clock()
		for i := 0; i < n/2; i++ {
			x[i] = int16(binary.LittleEndian.Uint16(buf[i*2:]))
		}
		if skip > 0 {
			skip -= n / 2
		} else if n > 1 {
			d.feed(x[:n/2], now)
			if e != nil && now.Sub(lastSpec) > 300*time.Millisecond {
				lastSpec = now
				e.Spectrum(dsp.Spectrum(x[:n/2], 128), st.FreqMHz, 6)
			}
			if w := expect(st, now); w != what { // the station changed its programme
				what = w
				d.reset()
			}
			if len(d.base) > blockRate*120 {
				d.base = append(d.base[:0], d.base[blockRate*60:]...)
			}
		}
		if now.Sub(last) >= 2*time.Second {
			last = now
			res := s.evaluate(d, s.cfg.Get(), started)
			s.keep(res)
		}
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				s.keep(s.evaluate(d, s.cfg.Get(), started))
			}
			return err
		}
	}
}

// keep stores a result, but a weaker late result does not wipe out a good one of the
// same session (the station sends pulses only part of the time).
func (s *Service) keep(r RadioResult) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if o := s.radio; o != nil && o.Station == r.Station && o.Started.Equal(r.Started) {
		if o.Ticks && !r.Ticks {
			r.Ticks, r.TickMs, r.OffsetMs, r.TickSNR, r.Profile = true, o.TickMs, o.OffsetMs, o.TickSNR, o.Profile
			r.Message = o.Message
		}
		if o.Carrier && !r.Carrier {
			r.Carrier, r.CarrierDB, r.OffsetHz, r.PPM = true, o.CarrierDB, o.OffsetHz, o.PPM
		}
	}
	s.radio = &r
}

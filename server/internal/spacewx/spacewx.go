// Package spacewx keeps a small copy of NOAA's space weather data for HF conditions.
package spacewx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const base = "https://services.swpc.noaa.gov/"

type KpPoint struct {
	T        time.Time `json:"t"` // start of the three-hour period
	Kp       float64   `json:"kp"`
	Forecast bool      `json:"forecast"`
}

type Scale struct {
	Level int    `json:"level"`
	Text  string `json:"text"`
}

type ScaleDay struct {
	Date      string `json:"date"`
	R         *Scale `json:"r,omitempty"`
	S         *Scale `json:"s,omitempty"`
	G         *Scale `json:"g,omitempty"`
	MinorProb string `json:"r_minor_prob,omitempty"`
	MajorProb string `json:"r_major_prob,omitempty"`
	SProb     string `json:"s_prob,omitempty"`
}

type Alert struct {
	T     time.Time `json:"t"`
	Title string    `json:"title"`
	Kind  string    `json:"kind"` // alert, warning, watch, summary
	Text  string    `json:"text"`
}

type Flare struct {
	Now      string     `json:"now"`
	MaxClass string     `json:"max_class"`
	MaxTime  *time.Time `json:"max_time,omitempty"`
}

// Band is an estimate, not a measurement.
type Band struct {
	Name  string `json:"name"`
	Day   string `json:"day"` // good, fair, poor, closed
	Night string `json:"night"`
}

type Data struct {
	Updated  *time.Time `json:"updated,omitempty"`
	Attempt  *time.Time `json:"attempt,omitempty"`
	Error    string     `json:"error,omitempty"`
	Failed   []string   `json:"failed"`
	Kp       []KpPoint  `json:"kp"`
	KpNow    float64    `json:"kp_now"`
	AIndex   float64    `json:"a_index"`
	SFI      float64    `json:"sfi"`
	Wind     float64    `json:"wind_km_s"`
	Bz       float64    `json:"bz_nt"`
	Bt       float64    `json:"bt_nt"`
	Flare    Flare      `json:"flare"`
	Today    ScaleDay   `json:"today"`
	Outlook  []ScaleDay `json:"outlook"`
	Alerts   []Alert    `json:"alerts"`
	Bands    []Band     `json:"bands"`
	Summary  string     `json:"summary"`
	Bulletin string     `json:"bulletin"`
}

type Service struct {
	path string
	log  func(string)

	mu   sync.Mutex
	data Data
	busy bool
}

func New(dataDir string, log func(string)) *Service {
	s := &Service{path: filepath.Join(dataDir, "feeds", "spacewx.json"), log: log}
	if raw, err := os.ReadFile(s.path); err == nil {
		_ = json.Unmarshal(raw, &s.data)
	}
	return s
}

func (s *Service) Get() Data {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.data
	if d.Failed == nil {
		d.Failed = []string{}
	}
	if d.Kp == nil {
		d.Kp = []KpPoint{}
	}
	if d.Alerts == nil {
		d.Alerts = []Alert{}
	}
	if d.Outlook == nil {
		d.Outlook = []ScaleDay{}
	}
	if d.Bands == nil {
		d.Bands = []Band{}
	}
	return d
}

// Set replaces the data (demo mode).
func (s *Service) Set(d Data) {
	s.mu.Lock()
	s.data = d
	s.mu.Unlock()
}

func get(path string) ([]byte, error) {
	c := &http.Client{Timeout: 25 * time.Second}
	req, _ := http.NewRequest(http.MethodGet, base+path, nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; ground-station)")
	resp, err := c.Do(req)
	if err != nil {
		return nil, errors.New("no answer from NOAA")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("NOAA answered %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 2<<20))
}

func stamp(s string) (time.Time, bool) {
	s = strings.TrimSuffix(strings.TrimSpace(s), "Z")
	for _, l := range []string{"2006-01-02T15:04:05", "2006-01-02 15:04:05.000", "2006-01-02 15:04:05"} {
		if t, err := time.Parse(l, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

// Refresh downloads everything once. Parts that fail keep their previous values.
func (s *Service) Refresh() error {
	s.mu.Lock()
	if s.busy {
		s.mu.Unlock()
		return errors.New("a check is already running")
	}
	if a := s.data.Attempt; a != nil && time.Since(*a) >= 0 && time.Since(*a) < time.Minute {
		s.mu.Unlock()
		return errors.New("checked less than a minute ago")
	}
	s.busy = true
	d := s.data
	s.mu.Unlock()

	failed := []string{}
	try := func(name, path string, parse func([]byte, *Data) error) {
		raw, err := get(path)
		if err == nil {
			err = parse(raw, &d)
		}
		if err != nil {
			failed = append(failed, name)
		}
	}
	try("Kp", "products/noaa-planetary-k-index-forecast.json", parseKp)
	try("A index", "products/noaa-planetary-k-index.json", parseA)
	try("solar flux", "products/summary/10cm-flux.json", parseFlux)
	try("solar wind", "products/summary/solar-wind-speed.json", parseWind)
	try("magnetic field", "products/summary/solar-wind-mag-field.json", parseMag)
	try("scales", "products/noaa-scales.json", parseScales)
	try("flares", "json/goes/primary/xray-flares-latest.json", parseFlare)
	try("alerts", "products/alerts.json", parseAlerts)
	try("bulletin", "text/wwv.txt", func(b []byte, d *Data) error { d.Bulletin = bulletin(string(b)); return nil })

	now := time.Now().UTC()
	d.Attempt, d.Failed, d.Error = &now, failed, ""
	if len(failed) >= 9 {
		d.Error = "NOAA could not be reached"
	} else {
		d.Updated = &now
		d.Bands, d.Summary = Estimate(d.SFI, d.KpNow, d.Today.R)
	}
	s.mu.Lock()
	s.busy = false
	s.data = d
	raw, _ := json.Marshal(d)
	s.mu.Unlock()
	_ = os.MkdirAll(filepath.Dir(s.path), 0o755)
	if os.WriteFile(s.path+".tmp", raw, 0o644) == nil {
		_ = os.Rename(s.path+".tmp", s.path)
	}
	if d.Error != "" {
		s.log("space weather: " + d.Error)
		return errors.New(d.Error)
	}
	if len(failed) > 0 {
		s.log("space weather: no data for " + strings.Join(failed, ", "))
	}
	return nil
}

func parseKp(b []byte, d *Data) error {
	var rows []struct {
		T   string  `json:"time_tag"`
		Kp  float64 `json:"kp"`
		Obs string  `json:"observed"`
	}
	if err := json.Unmarshal(b, &rows); err != nil || len(rows) == 0 {
		return errors.New("bad Kp data")
	}
	var out []KpPoint
	for _, r := range rows {
		t, ok := stamp(r.T)
		if !ok || r.Kp < 0 || r.Kp > 9 {
			continue
		}
		p := KpPoint{T: t, Kp: r.Kp, Forecast: r.Obs == "predicted"}
		if !p.Forecast {
			d.KpNow = r.Kp
		}
		out = append(out, p)
	}
	d.Kp = out
	return nil
}

func parseA(b []byte, d *Data) error {
	var rows []struct {
		A float64 `json:"a_running"`
	}
	if err := json.Unmarshal(b, &rows); err != nil || len(rows) == 0 {
		return errors.New("bad A data")
	}
	d.AIndex = rows[len(rows)-1].A
	return nil
}

func one(b []byte, key string) (float64, error) {
	var rows []map[string]any
	if err := json.Unmarshal(b, &rows); err != nil || len(rows) == 0 {
		return 0, errors.New("bad data")
	}
	v, ok := rows[len(rows)-1][key].(float64)
	if !ok {
		return 0, errors.New("missing value")
	}
	return v, nil
}

func parseFlux(b []byte, d *Data) (err error) {
	v, err := one(b, "flux")
	if err == nil {
		d.SFI = v
	}
	return err
}

func parseWind(b []byte, d *Data) error {
	v, err := one(b, "proton_speed")
	if err == nil {
		d.Wind = v
	}
	return err
}

func parseMag(b []byte, d *Data) error {
	bz, err := one(b, "bz_gsm")
	if err != nil {
		return err
	}
	bt, err := one(b, "bt")
	if err == nil {
		d.Bz, d.Bt = bz, bt
	}
	return err
}

func parseScales(b []byte, d *Data) error {
	type sc struct {
		Scale, Text, MinorProb, MajorProb, Prob *string
	}
	var m map[string]struct {
		DateStamp string
		R, S, G   sc
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	conv := func(x sc) *Scale {
		if x.Scale == nil || len(*x.Scale) != 1 || (*x.Scale)[0] < '0' || (*x.Scale)[0] > '5' {
			return nil
		}
		s := &Scale{Level: int((*x.Scale)[0] - '0')}
		if x.Text != nil {
			s.Text = *x.Text
		}
		return s
	}
	str := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	day := func(k string) ScaleDay {
		v := m[k]
		return ScaleDay{Date: v.DateStamp, R: conv(v.R), S: conv(v.S), G: conv(v.G), MinorProb: str(v.R.MinorProb), MajorProb: str(v.R.MajorProb), SProb: str(v.S.Prob)}
	}
	if _, ok := m["0"]; !ok {
		return errors.New("no current scales")
	}
	d.Today = day("0")
	d.Outlook = nil
	for _, k := range []string{"1", "2", "3"} {
		if _, ok := m[k]; ok {
			d.Outlook = append(d.Outlook, day(k))
		}
	}
	return nil
}

func parseFlare(b []byte, d *Data) error {
	var rows []struct {
		Now  string `json:"current_class"`
		Max  string `json:"max_class"`
		Time string `json:"max_time"`
	}
	if err := json.Unmarshal(b, &rows); err != nil || len(rows) == 0 {
		return errors.New("bad flare data")
	}
	f := Flare{Now: rows[0].Now, MaxClass: rows[0].Max}
	if t, ok := stamp(rows[0].Time); ok {
		f.MaxTime = &t
	}
	d.Flare = f
	return nil
}

var headRe = regexp.MustCompile(`(?m)^(?:EXTENDED |CONTINUED |CANCEL )?(ALERT|WARNING|WATCH|SUMMARY)\s*:\s*(.+?)\s*$`)

func parseAlerts(b []byte, d *Data) error {
	var rows []struct {
		At  string `json:"issue_datetime"`
		Msg string `json:"message"`
	}
	if err := json.Unmarshal(b, &rows); err != nil {
		return err
	}
	out := []Alert{}
	limit := time.Now().Add(-7 * 24 * time.Hour)
	for _, r := range rows {
		t, ok := stamp(r.At)
		if !ok || t.Before(limit) || len(out) >= 20 {
			continue
		}
		msg := strings.ReplaceAll(r.Msg, "\r", "")
		m := headRe.FindStringSubmatch(msg)
		if m == nil {
			continue
		}
		if len(msg) > 1500 {
			msg = msg[:1500]
		}
		out = append(out, Alert{T: t, Title: m[2], Kind: strings.ToLower(m[1]), Text: msg})
	}
	d.Alerts = out
	return nil
}

func bulletin(s string) string {
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(s, "\r", ""), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || l[0] == '#' || l[0] == ':' {
			continue
		}
		out = append(out, l)
	}
	t := strings.Join(out, " ")
	if len(t) > 900 {
		t = t[:900]
	}
	return t
}

// Estimate turns solar flux and Kp into a rough band table. It is a rule of
// thumb: flux lifts the high bands by day, storms hurt every band.
func Estimate(sfi, kp float64, radio *Scale) ([]Band, string) {
	if sfi <= 0 {
		return []Band{}, "Not enough data for an estimate"
	}
	storm := math.Max(0, kp-3) * 0.55
	blackout := 0.0
	if radio != nil {
		blackout = float64(radio.Level) * 0.8
	}
	grade := func(score float64) string {
		switch {
		case score >= 2.3:
			return "good"
		case score >= 1.3:
			return "fair"
		case score >= 0.5:
			return "poor"
		}
		return "closed"
	}
	f := (sfi - 70) / 40 // 0 quiet sun, 1 at 110, 2 at 150
	rows := []struct {
		name       string
		day, night float64
	}{
		{"80 m", 1.0, 2.8}, {"40 m", 1.8, 2.9}, {"30 m", 2.3, 2.6 + 0.1*f}, {"20 m", 2.4 + 0.3*f, 1.2 + 0.6*f},
		{"17 m", 1.7 + 0.7*f, 0.3 + 0.7*f}, {"15 m", 1.0 + 0.9*f, 0.6 * f}, {"12 m", 0.4 + 0.95*f, 0.35 * f}, {"10 m", 0.1 + 0.95*f, 0.2 * f},
	}
	out := make([]Band, 0, len(rows))
	for _, r := range rows {
		out = append(out, Band{Name: r.name, Day: grade(r.day - storm - blackout), Night: grade(r.night - storm)})
	}
	sum := "Quiet: normal HF conditions"
	switch {
	case blackout >= 1.6:
		sum = "Solar flare: HF is fading on the day side"
	case kp >= 7:
		sum = "Strong storm: HF is badly disturbed, aurora possible"
	case kp >= 5:
		sum = "Geomagnetic storm: weak and fluttery signals, worst over the pole"
	case kp >= 4:
		sum = "Unsettled: northern paths are weaker"
	case sfi >= 150:
		sum = "High solar flux: 15 to 10 m are worth a try by day"
	}
	return out, sum
}

// Run refreshes on the configured interval; interval() returning 0 turns it off.
func (s *Service) Run(ctx context.Context, interval func() time.Duration, sane func() bool, done func()) {
	for ctx.Err() == nil {
		wait := 30 * time.Second
		if every := interval(); every > 0 && sane() {
			d := s.Get()
			age := every
			if d.Attempt != nil {
				age = time.Since(*d.Attempt)
			}
			if age >= every || age < 0 {
				if s.Refresh() == nil {
					done()
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

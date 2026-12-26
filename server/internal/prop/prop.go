package prop

import (
	"bufio"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/linsderos/linsder/server/internal/config"
)

// Spot is one real-time amateur HF propagation reception report.
type Spot struct {
	Source   string    `json:"source"` // pskreporter, wsprnet, rbn
	Time     time.Time `json:"time"`
	Band     string    `json:"band"`
	FreqMHz  float64   `json:"freq_mhz"`
	Mode     string    `json:"mode"`
	Sender   string    `json:"sender"`
	Receiver string    `json:"receiver"`
	SNR      *float64  `json:"snr,omitempty"`
	Grid     string    `json:"grid,omitempty"`
}

// Data holds cached read-only propagation snapshots.
type Data struct {
	Updated       *time.Time        `json:"updated,omitempty"`
	Enabled       bool              `json:"enabled"`
	UploadEnabled bool              `json:"upload_enabled"`
	UploadNote    string            `json:"upload_note"`
	Target        string            `json:"target"`
	Spots         []Spot            `json:"spots"`
	Errors        map[string]string `json:"errors,omitempty"`
}

type Service struct {
	cfg   *config.Manager
	path  string
	demo  bool
	log   func(string)
	onUpd func()

	mu   sync.Mutex
	data Data
	busy bool
}

func New(cfg *config.Manager, dataDir string, demo bool, log func(string), onUpd func()) *Service {
	s := &Service{
		cfg: cfg, path: filepath.Join(dataDir, "feeds", "prop.json"),
		demo: demo, log: log, onUpd: onUpd,
		data: Data{Spots: []Spot{}, Errors: map[string]string{}},
	}
	if raw, err := os.ReadFile(s.path); err == nil {
		_ = json.Unmarshal(raw, &s.data)
		if s.data.Spots == nil {
			s.data.Spots = []Spot{}
		}
	}
	return s
}

func (s *Service) Get() Data {
	c := s.cfg.Get()
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.data
	d.Enabled = c.Prop.Enabled
	d.UploadEnabled = c.Prop.UploadEnabled
	d.Target = targetLabel(c)
	d.UploadNote = "Read-only by default. Spot uploading stays off until enabled with a valid station callsign."
	if d.Spots == nil {
		d.Spots = []Spot{}
	}
	return d
}

// Set seeds synthetic propagation reports in demo mode.
func (s *Service) Set(d Data) {
	s.mu.Lock()
	s.data = d
	s.mu.Unlock()
}

func targetLabel(c config.Config) string {
	if cs := strings.ToUpper(strings.TrimSpace(c.Prop.Callsign)); cs != "" {
		return cs
	}
	if cs := strings.ToUpper(strings.TrimSpace(c.Station.Callsign)); cs != "" && !strings.HasPrefix(cs, "SWL") {
		return cs
	}
	if g := strings.ToUpper(strings.TrimSpace(c.Station.Grid)); len(g) >= 4 {
		return g[:4]
	}
	return ""
}

func hasSource(list []string, name string) bool {
	for _, s := range list {
		if strings.EqualFold(s, name) {
			return true
		}
	}
	return false
}

func (s *Service) Refresh() error {
	if s.demo {
		return errors.New("demo mode does not contact propagation networks")
	}
	c := s.cfg.Get()
	if !c.Prop.Enabled {
		return errors.New("propagation reports are disabled in Settings")
	}
	target := targetLabel(c)
	s.mu.Lock()
	if s.busy {
		s.mu.Unlock()
		return errors.New("refresh already in progress")
	}
	s.busy = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.busy = false
		s.mu.Unlock()
	}()

	var spots []Spot
	errs := map[string]string{}
	client := &http.Client{Timeout: 12 * time.Second}

	if hasSource(c.Prop.Sources, "wsprnet") {
		sp, err := fetchWSPRLive(client, "https://db1.wspr.live/", target)
		if err != nil {
			errs["wsprnet"] = err.Error()
		} else {
			spots = append(spots, sp...)
		}
	}
	if hasSource(c.Prop.Sources, "pskreporter") && target != "" {
		sp, err := fetchPSKReporter(client, "https://retrieve.pskreporter.info/query", target)
		if err != nil {
			errs["pskreporter"] = err.Error()
		} else {
			spots = append(spots, sp...)
		}
	}
	if hasSource(c.Prop.Sources, "rbn") {
		loginCall := target
		if loginCall == "" || len(loginCall) == 4 {
			loginCall = "LINSDER-SWL"
		}
		sp, err := fetchRBN("telnet.reversebeacon.net:7000", loginCall, 6*time.Second)
		if err != nil {
			errs["rbn"] = err.Error()
		} else {
			spots = append(spots, sp...)
		}
	}

	now := time.Now().UTC()
	s.mu.Lock()
	s.data = Data{Updated: &now, Enabled: true, UploadEnabled: c.Prop.UploadEnabled, Target: target, Spots: spots, Errors: errs}
	_ = os.MkdirAll(filepath.Dir(s.path), 0o755)
	if raw, err := json.Marshal(s.data); err == nil {
		tmp := s.path + ".tmp"
		if os.WriteFile(tmp, raw, 0o644) == nil {
			_ = os.Rename(tmp, s.path)
		}
	}
	s.mu.Unlock()
	if s.onUpd != nil {
		s.onUpd()
	}
	return nil
}

func (s *Service) Run(ctx context.Context, sane func(time.Time) bool) {
	if s.demo {
		return
	}
	for {
		c := s.cfg.Get()
		if c.Prop.Enabled && (sane == nil || sane(time.Now().UTC())) {
			_ = s.Refresh()
		}
		mins := c.Prop.PollMin
		if mins < 5 {
			mins = 15
		}
		t := time.NewTimer(time.Duration(mins) * time.Minute)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

func freqToBand(mhz float64) string {
	switch {
	case mhz >= 1.8 && mhz < 2.1:
		return "160m"
	case mhz >= 3.5 && mhz < 4.0:
		return "80m"
	case mhz >= 7.0 && mhz < 7.4:
		return "40m"
	case mhz >= 10.1 && mhz < 10.2:
		return "30m"
	case mhz >= 14.0 && mhz < 14.4:
		return "20m"
	case mhz >= 18.0 && mhz < 18.2:
		return "17m"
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

func safeFilter(s string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(s) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '/' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func fetchWSPRLive(client *http.Client, baseURL, target string) ([]Spot, error) {
	where := "time > subtractMinutes(now(), 30)"
	t := safeFilter(target)
	if len(t) == 4 && regexp.MustCompile(`^[A-R]{2}[0-9]{2}$`).MatchString(t) {
		where += fmt.Sprintf(" AND (startsWith(rx_loc, '%s') OR startsWith(tx_loc, '%s'))", t, t)
	} else if t != "" {
		where += fmt.Sprintf(" AND (rx_sign = '%s' OR tx_sign = '%s')", t, t)
	}
	q := "SELECT time, frequency, snr, tx_sign, rx_sign, tx_loc FROM wspr.rx WHERE " + where + " ORDER BY time DESC LIMIT 25 FORMAT JSON"
	reqURL := baseURL + "?query=" + url.QueryEscape(q)
	resp, err := client.Get(reqURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return parseWSPRLive(resp.Body)
}

func parseWSPRLive(r io.Reader) ([]Spot, error) {
	var payload struct {
		Data []struct {
			Time      string  `json:"time"`
			Frequency float64 `json:"frequency"`
			SNR       float64 `json:"snr"`
			TxSign    string  `json:"tx_sign"`
			RxSign    string  `json:"rx_sign"`
			TxLoc     string  `json:"tx_loc"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(r, 1<<20)).Decode(&payload); err != nil {
		return nil, err
	}
	out := make([]Spot, 0, len(payload.Data))
	for _, d := range payload.Data {
		tm, _ := time.Parse("2006-01-02 15:04:05", d.Time)
		mhz := d.Frequency / 1e6
		snr := d.SNR
		out = append(out, Spot{
			Source: "wsprnet", Time: tm.UTC(), Band: freqToBand(mhz), FreqMHz: mhz,
			Mode: "WSPR", Sender: d.TxSign, Receiver: d.RxSign, SNR: &snr, Grid: d.TxLoc,
		})
	}
	return out, nil
}

func fetchPSKReporter(client *http.Client, baseURL, target string) ([]Spot, error) {
	t := safeFilter(target)
	if t == "" {
		return nil, nil
	}
	param := "receiverCallsign=" + url.QueryEscape(t)
	if len(t) == 4 && regexp.MustCompile(`^[A-R]{2}[0-9]{2}$`).MatchString(t) {
		param = "senderGrid=" + url.QueryEscape(t)
	}
	resp, err := client.Get(baseURL + "?" + param + "&flowStartSeconds=-1800&rronly=1")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return parsePSKReporterXML(resp.Body)
}

func parsePSKReporterXML(r io.Reader) ([]Spot, error) {
	var doc struct {
		Reports []struct {
			Sender   string `xml:"senderCallsign,attr"`
			Receiver string `xml:"receiverCallsign,attr"`
			Freq     string `xml:"frequency,attr"`
			Mode     string `xml:"mode,attr"`
			SNR      string `xml:"sNR,attr"`
			Grid     string `xml:"senderLocator,attr"`
			StartSec string `xml:"flowStartSeconds,attr"`
		} `xml:"receptionReport"`
	}
	if err := xml.NewDecoder(io.LimitReader(r, 2<<20)).Decode(&doc); err != nil {
		return nil, err
	}
	out := make([]Spot, 0, min(25, len(doc.Reports)))
	for i, rep := range doc.Reports {
		if i >= 25 {
			break
		}
		f, _ := strconv.ParseFloat(rep.Freq, 64)
		mhz := f / 1e6
		sec, _ := strconv.ParseInt(rep.StartSec, 10, 64)
		var snr *float64
		if v, err := strconv.ParseFloat(rep.SNR, 64); err == nil {
			snr = &v
		}
		out = append(out, Spot{
			Source: "pskreporter", Time: time.Unix(sec, 0).UTC(), Band: freqToBand(mhz),
			FreqMHz: mhz, Mode: rep.Mode, Sender: rep.Sender, Receiver: rep.Receiver,
			SNR: snr, Grid: rep.Grid,
		})
	}
	return out, nil
}

var rbnLineRe = regexp.MustCompile(`^DX de\s+([A-Z0-9/-]+)-#?:\s+([0-9.]+)\s+([A-Z0-9/-]+)\s+(\S+)\s+([0-9-]+)\s*dB`)

func parseRBNLine(line string, now time.Time) (Spot, bool) {
	m := rbnLineRe.FindStringSubmatch(strings.TrimSpace(line))
	if m == nil {
		return Spot{}, false
	}
	khz, err := strconv.ParseFloat(m[2], 64)
	if err != nil {
		return Spot{}, false
	}
	mhz := khz / 1000.0
	snr, _ := strconv.ParseFloat(m[5], 64)
	return Spot{
		Source: "rbn", Time: now.UTC(), Band: freqToBand(mhz), FreqMHz: mhz,
		Mode: m[4], Sender: m[3], Receiver: m[1], SNR: &snr,
	}, true
}

func fetchRBN(addr, call string, dur time.Duration) ([]Spot, error) {
	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(dur))
	_, _ = fmt.Fprintf(conn, "%s\r\n", safeFilter(call))

	sc := bufio.NewScanner(conn)
	var out []Spot
	for sc.Scan() && len(out) < 15 {
		if sp, ok := parseRBNLine(sc.Text(), time.Now()); ok {
			out = append(out, sp)
		}
	}
	return out, nil
}

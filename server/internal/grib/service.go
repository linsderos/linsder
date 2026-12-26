package grib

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
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/linsderos/linsder/server/internal/config"
	"github.com/linsderos/linsder/server/internal/decoders"
	"github.com/linsderos/linsder/server/internal/dsp"
	"github.com/linsderos/linsder/server/internal/radio"
	"github.com/linsderos/linsder/server/internal/store"
)

const MaxUploadBytes = 25 * 1024 * 1024

// Entry represents one vaulted GRIB or Winlink text forecast file.
type Entry struct {
	ID         string    `json:"id"`
	Filename   string    `json:"filename"`
	StoredName string    `json:"stored_name"`
	Source     string    `json:"source"` // upload, gfs_online, demo
	SizeBytes  int64     `json:"size_bytes"`
	UploadedAt time.Time `json:"uploaded_at"`
	Meta       Meta      `json:"meta"`
}

// Gateway is an offline reference entry for HF Winlink / packet gateways.
type Gateway struct {
	Region  string `json:"region"`
	Mode    string `json:"mode"`
	DialMHz string `json:"dial_mhz"`
	Note    string `json:"note"`
}

// Gateways lists representative HF data gateway bands for receive-only monitoring / external planning.
var Gateways = []Gateway{
	{Region: "North Atlantic / Europe", Mode: "VARA HF / PACTOR / Packet", DialMHz: "3.588 – 3.595, 7.048 – 7.055, 10.141 – 10.149, 14.103 – 14.110", Note: "Two-way TX requires a ham/marine transceiver & modem; RTL-SDR is receive-only"},
	{Region: "US East / Caribbean", Mode: "VARA HF / PACTOR", DialMHz: "3.590, 7.101, 10.145, 14.098", Note: "Use Winlink Express / Pat externally to pull GRIB/text emails, then archive here"},
	{Region: "Pacific / Oceania", Mode: "VARA HF / PACTOR", DialMHz: "3.598, 7.089, 10.147, 14.106", Note: "Dial frequencies vary by license class and band plan"},
	{Region: "Worldwide (HF Packet)", Mode: "300-baud AX.25 (AFSK 1600/1800 Hz)", DialMHz: "14.103 – 14.105 (USB), 10.147 (USB)", Note: "Passive receive supported locally via Dire Wolf (-B 300)"},
}

type Service struct {
	cfg     *config.Manager
	st      *store.Store
	dataDir string
	demo    bool
	log     func(string)

	mu      sync.Mutex
	entries []Entry
	busy    bool
	lastErr string
}

func New(cfg *config.Manager, st *store.Store, dataDir string, demo bool, log func(string)) *Service {
	s := &Service{cfg: cfg, st: st, dataDir: dataDir, demo: demo, log: log}
	s.load()
	return s
}

func (s *Service) dir() string       { return filepath.Join(s.dataDir, "grib") }
func (s *Service) indexPath() string { return filepath.Join(s.dataDir, "db", "grib.json") }

func (s *Service) load() {
	raw, err := os.ReadFile(s.indexPath())
	if err == nil {
		_ = json.Unmarshal(raw, &s.entries)
	}
}

func (s *Service) saveLocked() {
	_ = os.MkdirAll(filepath.Dir(s.indexPath()), 0o755)
	raw, err := json.MarshalIndent(s.entries, "", "  ")
	if err != nil {
		return
	}
	tmp := s.indexPath() + ".tmp"
	if os.WriteFile(tmp, raw, 0o644) == nil {
		_ = os.Rename(tmp, s.indexPath())
	}
}

func (s *Service) List() ([]Entry, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Entry(nil), s.entries...), s.lastErr
}

func (s *Service) Save(filename, source string, data []byte) (Entry, error) {
	base := filepath.Base(strings.TrimSpace(filename))
	if !AllowedExt(base) {
		return Entry{}, errors.New("allowed extensions: .grb, .grb2, .grib, .grib2, .txt, .eml")
	}
	if len(data) == 0 {
		return Entry{}, errors.New("file is empty")
	}
	if len(data) > MaxUploadBytes {
		return Entry{}, errors.New("file exceeds 25 MB limit")
	}
	if err := os.MkdirAll(s.dir(), 0o755); err != nil {
		return Entry{}, err
	}
	ext := strings.ToLower(filepath.Ext(base))
	id := fmt.Sprintf("grib-%d", time.Now().UnixNano())
	stored := id + ext
	if err := os.WriteFile(filepath.Join(s.dir(), stored), data, 0o644); err != nil {
		return Entry{}, err
	}
	e := Entry{
		ID: id, Filename: base, StoredName: stored, Source: source,
		SizeBytes: int64(len(data)), UploadedAt: time.Now().UTC(),
		Meta: Inspect(base, data),
	}
	s.mu.Lock()
	s.entries = append([]Entry{e}, s.entries...)
	s.saveLocked()
	s.mu.Unlock()
	s.Prune(s.cfg.Get().Grib.MaxStorageMB)
	return e, nil
}

func (s *Service) FilePath(id string) (Entry, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.entries {
		if e.ID == id {
			baseDir, _ := filepath.Abs(s.dir())
			target := filepath.Clean(filepath.Join(baseDir, filepath.Base(e.StoredName)))
			if !strings.HasPrefix(target, baseDir+string(filepath.Separator)) {
				return Entry{}, "", errors.New("invalid path")
			}
			return e, target, nil
		}
	}
	return Entry{}, "", errors.New("file not found")
}

func (s *Service) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	found := false
	next := make([]Entry, 0, len(s.entries))
	var rm string
	for _, e := range s.entries {
		if e.ID == id {
			found = true
			rm = e.StoredName
			continue
		}
		next = append(next, e)
	}
	if !found {
		return errors.New("file not found")
	}
	s.entries = next
	s.saveLocked()
	if rm != "" {
		_ = os.Remove(filepath.Join(s.dir(), filepath.Base(rm)))
	}
	return nil
}

func (s *Service) Prune(maxMB int) {
	if maxMB <= 0 {
		return
	}
	limit := int64(maxMB) * 1024 * 1024
	s.mu.Lock()
	defer s.mu.Unlock()
	var total int64
	for _, e := range s.entries {
		total += e.SizeBytes
	}
	for total > limit && len(s.entries) > 0 {
		last := s.entries[len(s.entries)-1]
		s.entries = s.entries[:len(s.entries)-1]
		total -= last.SizeBytes
		_ = os.Remove(filepath.Join(s.dir(), filepath.Base(last.StoredName)))
	}
	s.saveLocked()
}

// FetchGFS downloads a small regional 1.0° NOAA GFS surface wind + MSL pressure GRIB2 subset.
func (s *Service) FetchGFS() (Entry, error) {
	if s.demo {
		return Entry{}, errors.New("demo mode does not download from NOAA")
	}
	st := s.cfg.Get().Station
	if !st.Located() {
		return Entry{}, errors.New("set station position before fetching regional GRIB")
	}
	s.mu.Lock()
	if s.busy {
		s.mu.Unlock()
		return Entry{}, errors.New("GRIB download already running")
	}
	s.busy = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.busy = false
		s.mu.Unlock()
	}()

	// Pick latest completed 6-hourly GFS cycle (4 h lag for publication).
	cyc := time.Now().UTC().Add(-5 * time.Hour)
	hr := (cyc.Hour() / 6) * 6
	dayStr := cyc.Format("20060102")
	hrStr := fmt.Sprintf("%02d", hr)
	left := math.Max(-180, math.Floor(st.Lon-10))
	right := math.Min(180, math.Ceil(st.Lon+10))
	top := math.Min(90, math.Ceil(st.Lat+10))
	bot := math.Max(-90, math.Floor(st.Lat-10))

	url := fmt.Sprintf(
		"https://nomads.ncep.noaa.gov/cgi-bin/filter_gfs_1p00.pl?dir=%%2Fgfs.%s%%2F%s%%2Fatmos&file=gfs.t%sz.pgrb2.1p00.f000&var_PRMSL=on&var_UGRD=on&var_VGRD=on&lev_10_m_above_ground=on&lev_mean_sea_level=on&subregion=&toplat=%.0f&leftlon=%.0f&rightlon=%.0f&bottomlat=%.0f",
		dayStr, hrStr, hrStr, top, left, right, bot,
	)
	client := &http.Client{Timeout: 25 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		s.setErr(err.Error())
		return Entry{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg := fmt.Sprintf("NOAA NOMADS returned HTTP %d", resp.StatusCode)
		s.setErr(msg)
		return Entry{}, errors.New(msg)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxUploadBytes))
	if err != nil {
		s.setErr(err.Error())
		return Entry{}, err
	}
	name := fmt.Sprintf("gfs-%s-%sz-1p00.grb2", dayStr, hrStr)
	e, err := s.Save(name, "gfs_online", data)
	if err != nil {
		s.setErr(err.Error())
		return Entry{}, err
	}
	s.setErr("")
	if s.log != nil {
		s.log("grib: fetched " + name)
	}
	return e, nil
}

func (s *Service) setErr(msg string) {
	s.mu.Lock()
	s.lastErr = msg
	s.mu.Unlock()
}

// Run periodically pulls regional NOAA GFS GRIB2 when AutoFetchGFS is enabled.
func (s *Service) Run(ctx context.Context, sane func(time.Time) bool) {
	if s.demo {
		return
	}
	for {
		hrs := s.cfg.Get().Grib.FetchHours
		if hrs < 3 {
			hrs = 6
		}
		if s.cfg.Get().Grib.AutoFetchGFS && s.cfg.Get().Station.Located() && (sane == nil || sane(time.Now().UTC())) {
			_, _ = s.FetchGFS()
		}
		t := time.NewTimer(time.Duration(hrs) * time.Hour)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// RegisterPacket adds passive 300-baud HF AX.25 packet monitoring via Dire Wolf.
func RegisterPacket(o *radio.Orchestrator) {
	o.Register(radio.ModeDef{
		ID: "hf_packet", Label: "HF Packet (300 baud)", Bins: []string{"rtl_fm", "direwolf"},
		InPatrol: false, Dongle: true,
		Freq: func(c config.Config, p map[string]string) float64 {
			if f, err := strconv.ParseFloat(p["freq"], 64); err == nil && f > 0 {
				return f
			}
			return 14.103
		},
		Run: func(ctx context.Context, e *radio.Env) error {
			// Center audio tones around 1700 Hz (1600/1800 AFSK).
			dialHz := strconv.FormatInt(int64(math.Round(e.FreqMHz*1e6-1700)), 10)
			rtlArgs := []string{"-M", "usb", "-f", dialHz, "-s", "12000", "-E", "dc"}
			if g := strings.TrimSpace(e.Cfg.SDR.Gain); g != "" && g != "auto" {
				rtlArgs = append(rtlArgs, "-g", g)
			}
			if e.Cfg.SDR.PPM != 0 {
				rtlArgs = append(rtlArgs, "-p", strconv.Itoa(e.Cfg.SDR.PPM))
			}
			rtl := radio.Command(ctx, "rtl_fm", append(rtlArgs, "-")...)
			rout, err := rtl.StdoutPipe()
			if err != nil {
				return err
			}
			_ = radio.StderrTo(rtl, e.Log, "rtl_fm")
			dw := radio.Command(ctx, "direwolf", "-c", "/etc/linsder/direwolf.conf", "-B", "300", "-r", "12000", "-t", "0", "-q", "hd", "-")
			din, err := dw.StdinPipe()
			if err != nil {
				return err
			}
			dout, err := dw.StdoutPipe()
			if err != nil {
				return err
			}
			_ = radio.StderrTo(dw, e.Log, "direwolf")
			if err := dw.Start(); err != nil {
				return err
			}
			if err := rtl.Start(); err != nil {
				_ = dw.Process.Kill()
				return err
			}
			e.Log.Add(fmt.Sprintf("hf_packet 300 baud on %.3f MHz", e.FreqMHz))
			go radio.PumpLines(dout, func(line string) {
				if ev, ok := decoders.ParseAPRS(line, "hf_packet", e.FreqMHz, time.Now().UTC()); ok {
					e.Store.AddSignal(ev)
				}
			})
			_ = dsp.Tap(ctx, rout, din, func(b []float64) { e.Spectrum(b, e.FreqMHz, 6) })
			_ = din.Close()
			_ = rtl.Wait()
			_ = dw.Wait()
			return nil
		},
	})
}

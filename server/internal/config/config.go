package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/crypto/bcrypt"
)

type SDRConfig struct {
	Mode              string   `json:"mode"`                // auto, ft8, js8, aprs, sat_aprs, acars, adsb, satdump, idle
	HFBand            string   `json:"hf_band"`             // 40m, 30m, 20m, 15m, 10m
	APRSFreqMHz       float64  `json:"aprs_freq_mhz"`       // 144.800 in Europe, 144.390 in North America, set per region
	SatAPRSFreqMHz    float64  `json:"sat_aprs_freq_mhz"`   // 145.825 (ISS / NO-44 / PSAT)
	ACARSFreqsMHz     []string `json:"acars_freqs_mhz"`     // e.g. ["131.525","131.725","131.825","131.450"]
	SatDumpPipeline   string   `json:"satdump_pipeline"`    // noaa_apt, meteor_m2-x_lrpt
	SatDumpFreqMHz    float64  `json:"satdump_freq_mhz"`    // 137.100, 137.620, 137.9125, 137.900
	Gain              string   `json:"gain"`                // "auto" or dB string e.g. "38.6"
	PPM               int      `json:"ppm"`                 // crystal correction
	BiasTee           bool     `json:"bias_tee"`            // RTL-SDR V4 4.5V bias tee for LNA
	PatrolModes       []string `json:"patrol_modes"`        // order for auto patrol
	PatrolDwellSec    int      `json:"patrol_dwell_sec"`    // seconds per mode in auto patrol

	SatDumpMethod       string  `json:"satdump_method"`        // offline | live
	SatMinElevation     float64 `json:"sat_min_elevation"`     // Meteor minimum max-elevation
	ISSMinElevation     float64 `json:"iss_min_elevation"`     // ISS minimum max-elevation
	SatSchedulerEnabled bool    `json:"sat_scheduler_enabled"` // interrupt patrol for passes
}

type StationConfig struct {
	Name     string  `json:"name"`
	Callsign string  `json:"callsign"`
	Grid     string  `json:"grid"`
	Lat      float64 `json:"lat"`
	Lon      float64 `json:"lon"`
}

// Located reports whether the owner has set a position. Nobody lives at 0, 0.
func (s StationConfig) Located() bool { return s.Lat != 0 || s.Lon != 0 }

type TunnelConfig struct {
	Mode         string `json:"mode"`          // quick, token, disabled
	Token        string `json:"token,omitempty"`         // Cloudflare named tunnel token
	CustomDomain string `json:"custom_domain"`           // optional display URL for named tunnel
}

type SecurityConfig struct {
	PasswordHash   string `json:"password_hash,omitempty"`
	SessionSecret  string `json:"session_secret,omitempty"`
	PublicShowcase bool   `json:"public_showcase"` // true = public read-only site + admin login; false = whole site password-locked
}

type WifiConfig struct {
	SSID  string `json:"ssid"`
	BSSID string `json:"bssid"`
}

// TimeConfig controls the clocks: display zone, reference servers, radio time station.
type TimeConfig struct {
	Zone         string   `json:"zone"`          // IANA name, e.g. Europe/Rome
	NTPServers   []string `json:"ntp_servers"`   // atomic (stratum 1) references for on-demand checks
	RadioStation string   `json:"radio_station"` // id from clock.Stations
}

// FeedsConfig controls what is downloaded and which satellites are followed.
type FeedsConfig struct {
	TLEHours        int   `json:"tle_hours"`          // orbital data refresh interval
	SpaceWeatherMin int   `json:"space_weather_min"`  // 0 = off
	Hidden          []int `json:"hidden_satellites"`  // catalogue entries the user does not want to see
	Capture         []int `json:"capture_satellites"` // passes that may interrupt the patrol
}

// PowerConfig controls sleep, the battery guard and the processor speed on battery.
type PowerConfig struct {
	ScheduleOn    bool   `json:"schedule_on"`
	SleepAt       string `json:"sleep_at"` // station time, 15:04
	WakeAt        string `json:"wake_at"`
	Days          []int  `json:"days"` // 0 = Sunday; the day on which the sleep begins
	OnlyOnBattery bool   `json:"only_on_battery"`
	WakeForPasses bool   `json:"wake_for_passes"`
	LowPercent    int    `json:"low_percent"` // 0 = off
	LowAction     string `json:"low_action"`  // shutdown | sleep
	Economy       bool   `json:"economy"`     // slower processor while on battery
}

// RadiofaxConfig controls HF WEFAX / Radiofax capture, storage and scheduling.
type RadiofaxConfig struct {
	AutoCapture      bool     `json:"auto_capture"`
	DisabledStations []string `json:"disabled_stations"` // station IDs explicitly disabled by user
	DefaultIOC       int      `json:"default_ioc"`       // 576 or 288
	DefaultLPM       int      `json:"default_lpm"`       // 60, 90, 120, 240
	SaveWAV          bool     `json:"save_wav"`          // optional 12 kHz WAV for fldigi
	MaxStorageMB     int      `json:"max_storage_mb"`
	YieldToSats      bool     `json:"yield_to_sats"`
	ClockCheck       bool     `json:"clock_check"` // periodically verify schedule via radio clock when NTP is absent
}

// BulletinsConfig controls NAVTEX, RTTY, CW and passive HF packet decoding.
type BulletinsConfig struct {
	AutoCapture     bool    `json:"auto_capture"`
	NAVTEXEnabled   bool    `json:"navtex_enabled"`
	NAVTEXFreqKHz   float64 `json:"navtex_freq_khz"`
	RTTYEnabled     bool    `json:"rtty_enabled"`
	CWEnabled       bool    `json:"cw_enabled"`
	HFPacketEnabled bool    `json:"hf_packet_enabled"`
	MaxCount        int     `json:"max_count"`
}

// GribConfig controls the offline local GRIB / Winlink forecast vault.
type GribConfig struct {
	AutoFetchGFS bool `json:"auto_fetch_gfs"` // kept for config compatibility; always off (HF/offline only)
	FetchHours   int  `json:"fetch_hours"`
	MaxStorageMB int  `json:"max_storage_mb"`
}

// PropConfig controls local HF digital reception reports (100% offline, RF only).
type PropConfig struct {
	Enabled       bool     `json:"enabled"`        // kept for config compatibility; internet fetching removed
	Sources       []string `json:"sources"`        // unused (local RF only)
	Callsign      string   `json:"callsign"`
	PollMin       int      `json:"poll_min"`
	UploadEnabled bool     `json:"upload_enabled"` // always off (no external uploads)
}

// FR24Config controls optional, opt-in ADS-B data sharing with Flightradar24.
// Off by default; nothing leaves the station until installed and enabled.
type FR24Config struct {
	Enabled    bool   `json:"enabled"`      // run official fr24feed locally
	Key        string `json:"key,omitempty"` // Flightradar24 sharing key (masked in PublicCopy)
	MLAT       bool   `json:"mlat"`         // participate in FR24 MLAT (disable if feeding MLAT elsewhere)
	BeastPort  int    `json:"beast_port"`   // readsb Beast TCP output port (default 30005)
	BeastLAN   bool   `json:"beast_lan"`    // expose Beast & AVR TCP on LAN for external feeders
	AVRPort    int    `json:"avr_port"`     // readsb AVR raw output port when BeastLAN is on (default 30002)
	AllowWebUI bool   `json:"allow_web_ui"` // bind fr24feed's own :8754 page to 0.0.0.0 instead of 127.0.0.1
}

type Config struct {
	Station   StationConfig   `json:"station"`
	SDR       SDRConfig       `json:"sdr"`
	Tunnel    TunnelConfig    `json:"tunnel"`
	Security  SecurityConfig  `json:"security"`
	Wifi      WifiConfig      `json:"wifi"`
	Time      TimeConfig      `json:"time"`
	Feeds     FeedsConfig     `json:"feeds"`
	Power     PowerConfig     `json:"power"`
	Radiofax  RadiofaxConfig  `json:"radiofax"`
	Bulletins BulletinsConfig `json:"bulletins"`
	Grib      GribConfig      `json:"grib"`
	Prop      PropConfig      `json:"prop"`
	FR24      FR24Config      `json:"fr24"`
}

type Manager struct {
	mu      sync.RWMutex
	path    string
	dataDir string
	cfg     Config

	// bcrypt is slow on small computers, so the answer is remembered per hash.
	defPwMu   sync.Mutex
	defPwHash string
	defPwIs   bool
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func DefaultConfig() Config {
	return Config{
		Station: StationConfig{
			Name: "Linsder ground station", // the position stays empty until the owner sets it
		},
		SDR: SDRConfig{
			Mode:            "auto",
			HFBand:          "20m",
			APRSFreqMHz:     144.800,
			SatAPRSFreqMHz:  145.825,
			ACARSFreqsMHz:   []string{"131.525", "131.725", "131.825", "131.450"},
			SatDumpPipeline: "meteor_m2-x_lrpt",
			SatDumpFreqMHz:  137.900,
			SatDumpMethod:       "offline",
			SatMinElevation:     25,
			ISSMinElevation:     15,
			SatSchedulerEnabled: true,
			Gain:            "auto",
			PPM:             0,
			BiasTee:         false,
			PatrolModes:     []string{"ft8", "js8", "sat_aprs", "aprs", "acars", "adsb"},
			PatrolDwellSec:  90,
		},
		Tunnel: TunnelConfig{
			Mode: "disabled",
		},
		Security: SecurityConfig{
			SessionSecret: randomHex(32),
		},
		Time: TimeConfig{
			Zone:         "UTC",
			NTPServers:   DefaultNTPServers(),
			RadioStation: "rwm-9996",
		},
		Feeds: FeedsConfig{
			TLEHours:        6,
			SpaceWeatherMin: 15,
			Hidden:          []int{},
			Capture:         []int{57166, 59051, 25544, 59112},
		},
		Power: PowerConfig{
			SleepAt: "23:30", WakeAt: "07:00", Days: []int{0, 1, 2, 3, 4, 5, 6},
			WakeForPasses: true, LowPercent: 5, LowAction: "shutdown",
		},
		Radiofax: RadiofaxConfig{
			AutoCapture: true, DisabledStations: []string{},
			DefaultIOC: 576, DefaultLPM: 120, SaveWAV: true, MaxStorageMB: 500,
			YieldToSats: true, ClockCheck: true,
		},
		Bulletins: BulletinsConfig{
			AutoCapture: true, NAVTEXEnabled: true, NAVTEXFreqKHz: 518,
			RTTYEnabled: true, CWEnabled: true, HFPacketEnabled: true, MaxCount: 1000,
		},
		Grib: GribConfig{
			AutoFetchGFS: false, FetchHours: 6, MaxStorageMB: 250,
		},
		Prop: PropConfig{
			Enabled: false, Sources: []string{},
			PollMin: 15, UploadEnabled: false,
		},
		FR24: FR24Config{
			Enabled:   false,
			MLAT:      true,
			BeastPort: 30005,
			BeastLAN:  false,
			AVRPort:   30002,
		},
	}
}

// DefaultNTPServers are national time laboratories that run atomic clocks (all stratum 1).
func DefaultNTPServers() []string {
	return []string{"ptbtime1.ptb.de", "ntp1.inrim.it", "ntp.metas.ch", "time.nist.gov"}
}

func NewManager(dataDir string) (*Manager, error) {
	cfgDir := filepath.Join(dataDir, "config")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		return nil, err
	}
	m := &Manager{
		path:    filepath.Join(cfgDir, "linsder.json"),
		dataDir: dataDir,
		cfg:     DefaultConfig(),
	}

	raw, err := os.ReadFile(m.path)
	if err == nil {
		_ = json.Unmarshal(raw, &m.cfg)
	} else if initial := strings.TrimSpace(os.Getenv("LINSDER_INITIAL_PASSWORD")); initial != "" {
		if hash, err := bcrypt.GenerateFromPassword([]byte(initial), bcrypt.DefaultCost); err == nil {
			m.cfg.Security.PasswordHash = string(hash)
		}
	}

	// The network service hands over ADMIN_PASSWORD from linsder.conf at every start. It counts
	// once: applying it again would undo a password that was changed in the web page since.
	passFile := filepath.Join(dataDir, "linsder-admin.pass")
	if passBytes, err := os.ReadFile(passFile); err == nil {
		pass := strings.TrimSpace(string(passBytes))
		used := filepath.Join(cfgDir, "admin-password-applied")
		last, _ := os.ReadFile(used)
		if len(pass) >= 4 && bcrypt.CompareHashAndPassword(last, []byte(pass)) != nil {
			if hash, err := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.DefaultCost); err == nil {
				m.cfg.Security.PasswordHash = string(hash)
				_ = os.WriteFile(used, hash, 0o600)
				_ = os.Remove(m.firstPath())
			}
		}
		_ = os.Remove(passFile)
	}

	// Allow Cloudflare tunnel token override from /data/linsder-tunnel.token
	if tokBytes, err := os.ReadFile(filepath.Join(dataDir, "linsder-tunnel.token")); err == nil {
		tok := strings.TrimSpace(string(tokBytes))
		if tok != "" {
			m.cfg.Tunnel.Mode = "token"
			m.cfg.Tunnel.Token = tok
		}
	}

	if m.cfg.Security.SessionSecret == "" {
		m.cfg.Security.SessionSecret = randomHex(32)
	}
	if m.cfg.Security.PasswordHash == "" {
		// No password is built in. Each station invents its own, and the start-up script
		// shows it on the attached screen until the owner chooses another one.
		pass := inventPassword()
		if err := os.WriteFile(m.firstPath(), []byte(pass+"\n"), 0o600); err != nil {
			return nil, err
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.DefaultCost)
		if err != nil {
			return nil, err
		}
		m.cfg.Security.PasswordHash = string(hash)
	}
	if len(m.cfg.SDR.PatrolModes) == 0 {
		m.cfg.SDR.PatrolModes = []string{"ft8", "js8", "sat_aprs", "aprs", "acars", "adsb"}
	}
	if m.cfg.SDR.PatrolDwellSec < 30 {
		m.cfg.SDR.PatrolDwellSec = 90
	}
	if m.cfg.SDR.SatDumpMethod == "" {
		m.cfg.SDR.SatDumpMethod = "offline"
	}
	if m.cfg.SDR.SatMinElevation == 0 {
		m.cfg.SDR.SatMinElevation = 25
	}
	if m.cfg.SDR.ISSMinElevation == 0 {
		m.cfg.SDR.ISSMinElevation = 15
	}

	if m.cfg.Time.Zone == "" {
		m.cfg.Time.Zone = "UTC"
	}
	if len(m.cfg.Time.NTPServers) == 0 {
		m.cfg.Time.NTPServers = DefaultNTPServers()
	}
	if m.cfg.Feeds.TLEHours < 2 {
		m.cfg.Feeds.TLEHours = 6
	}
	if m.cfg.Radiofax.DefaultIOC != 288 && m.cfg.Radiofax.DefaultIOC != 576 {
		m.cfg.Radiofax.DefaultIOC = 576
	}
	if m.cfg.Radiofax.DefaultLPM != 60 && m.cfg.Radiofax.DefaultLPM != 90 && m.cfg.Radiofax.DefaultLPM != 120 && m.cfg.Radiofax.DefaultLPM != 240 {
		m.cfg.Radiofax.DefaultLPM = 120
	}
	if m.cfg.Radiofax.MaxStorageMB < 50 {
		m.cfg.Radiofax.MaxStorageMB = 500
	}
	if m.cfg.Bulletins.NAVTEXFreqKHz <= 0 {
		m.cfg.Bulletins.NAVTEXFreqKHz = 518
	}
	if m.cfg.Bulletins.MaxCount < 50 {
		m.cfg.Bulletins.MaxCount = 1000
	}
	if m.cfg.Grib.FetchHours < 3 {
		m.cfg.Grib.FetchHours = 6
	}
	if m.cfg.Grib.MaxStorageMB < 20 {
		m.cfg.Grib.MaxStorageMB = 250
	}
	if m.cfg.Prop.PollMin < 5 {
		m.cfg.Prop.PollMin = 15
	}
	if m.cfg.Prop.Sources == nil {
		m.cfg.Prop.Sources = []string{}
	}
	if m.cfg.Radiofax.DisabledStations == nil {
		m.cfg.Radiofax.DisabledStations = []string{}
	}
	if m.cfg.FR24.BeastPort < 1024 || m.cfg.FR24.BeastPort > 65535 {
		m.cfg.FR24.BeastPort = 30005
	}
	if m.cfg.FR24.AVRPort < 1024 || m.cfg.FR24.AVRPort > 65535 {
		m.cfg.FR24.AVRPort = 30002
	}

	if err := m.saveLocked(); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Manager) Get() Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c := m.cfg
	c.SDR.ACARSFreqsMHz = append([]string(nil), m.cfg.SDR.ACARSFreqsMHz...)
	c.SDR.PatrolModes = append([]string(nil), m.cfg.SDR.PatrolModes...)
	c.Time.NTPServers = append([]string{}, m.cfg.Time.NTPServers...)
	c.Feeds.Hidden = append([]int{}, m.cfg.Feeds.Hidden...)
	c.Feeds.Capture = append([]int{}, m.cfg.Feeds.Capture...)
	c.Power.Days = append([]int{}, m.cfg.Power.Days...)
	c.Radiofax.DisabledStations = append([]string{}, m.cfg.Radiofax.DisabledStations...)
	c.Prop.Sources = append([]string{}, m.cfg.Prop.Sources...)
	return c
}

// PublicCopy strips sensitive fields (password hash, session secret, tunnel token, FR24 sharing key).
func (m *Manager) PublicCopy() Config {
	c := m.Get()
	c.Security.PasswordHash = ""
	c.Security.SessionSecret = ""
	if c.Tunnel.Token != "" {
		c.Tunnel.Token = "configured"
	}
	if c.FR24.Key != "" {
		c.FR24.Key = "configured"
	}
	return c
}

func (m *Manager) Update(fn func(*Config)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	fn(&m.cfg)
	return m.saveLocked()
}

func (m *Manager) firstPath() string { return filepath.Join(m.dataDir, "config", "first-password") }

// inventPassword returns something like k7mq-w29x-dp4t, without characters that look alike.
func inventPassword() string {
	const set = "abcdefghjkmnpqrstuvwxyz23456789"
	var b strings.Builder
	for i := 0; i < 12; i++ {
		if i > 0 && i%4 == 0 {
			b.WriteByte('-')
		}
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(set))))
		if err != nil {
			panic(err) // no randomness means no safe password
		}
		b.WriteByte(set[n.Int64()])
	}
	return b.String()
}

// FirstPassword reports whether the invented password was never replaced.
func (m *Manager) FirstPassword() bool {
	_, err := os.Stat(m.firstPath())
	return err == nil
}

// UsingDefaultPassword reports whether the admin password is "linsder", which early
// images had built in and which is therefore public.
func (m *Manager) UsingDefaultPassword() bool {
	hash := m.Get().Security.PasswordHash
	m.defPwMu.Lock()
	defer m.defPwMu.Unlock()
	if hash != m.defPwHash {
		m.defPwIs = bcrypt.CompareHashAndPassword([]byte(hash), []byte("linsder")) == nil
		m.defPwHash = hash
	}
	return m.defPwIs
}

func (m *Manager) SetPassword(plain string) error {
	hash, err := bcrypt.GenerateFromPassword([]byte(plain), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	err = m.Update(func(c *Config) {
		c.Security.PasswordHash = string(hash)
		// Rotate session secret to invalidate old sessions
		c.Security.SessionSecret = randomHex(32)
	})
	if err == nil {
		_ = os.Remove(m.firstPath())
	}
	return err
}

func (m *Manager) saveLocked() error {
	data, err := json.MarshalIndent(m.cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.path)
}

func (m *Manager) DataDir() string {
	return m.dataDir
}

// HFBandFreqMHz returns dial frequency in MHz for FT8 or JS8Call.
func HFBandFreqMHz(band, mode string) float64 {
	if mode == "js8" {
		switch band {
		case "80m":
			return 3.578
		case "40m":
			return 7.078
		case "30m":
			return 10.130
		case "20m":
			return 14.078
		case "15m":
			return 21.078
		case "10m":
			return 28.078
		default:
			return 14.078
		}
	}
	// FT8 dial frequencies
	switch band {
	case "80m":
		return 3.573
	case "40m":
		return 7.074
	case "30m":
		return 10.136
	case "20m":
		return 14.074
	case "15m":
		return 21.074
	case "10m":
		return 28.074
	default:
		return 14.074
	}
}

package fr24

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/linsderos/linsder/server/internal/config"
	"github.com/linsderos/linsder/server/internal/radio"
)

const (
	RepoBase     = "https://repo-feed.flightradar24.com"
	ShareURL     = "https://www.flightradar24.com/share-your-data"
	ForgotKeyURL = "https://feed.flightradar24.com/forgotten_key.php"
	MonitorURL   = "http://127.0.0.1:8754/monitor.json"
	DecoderFile  = "/dev/shm/decoder.txt"

	maxPackagesBytes = 1 << 20
	maxDebBytes      = 32 << 20
	maxBinBytes      = 64 << 20
	maxLicenseBytes  = 1 << 20
)

var (
	keyPattern = regexp.MustCompile(`^[A-Za-z0-9]{10,32}$`)
	iniKeyRE   = regexp.MustCompile(`(?m)^\s*fr24key\s*=\s*"?([A-Za-z0-9]{10,32})"?\s*$`)
)

// RepoTarget maps Go's GOARCH to Flightradar24's official APT suite and arch.
func RepoTarget(goarch string) (suite, arch string, err error) {
	switch goarch {
	case "amd64":
		return "linux-stable", "amd64", nil
	case "386":
		return "linux-stable", "i386", nil
	case "arm64":
		return "raspberrypi-stable", "arm64", nil
	default:
		return "", "", fmt.Errorf("official fr24feed binary is not available for %s", goarch)
	}
}

// CleanKey trims and validates a Flightradar24 sharing key.
func CleanKey(raw string) (string, error) {
	k := strings.TrimSpace(raw)
	if k == "" {
		return "", nil
	}
	if !keyPattern.MatchString(k) {
		return "", errors.New("sharing key must be 10 to 32 letters or digits (no spaces or quotes)")
	}
	return k, nil
}

// InstallInfo records metadata of the downloaded official fr24feed binary.
type InstallInfo struct {
	Version     string    `json:"version"`
	Arch        string    `json:"arch"`
	Suite       string    `json:"suite"`
	SHA256      string    `json:"sha256"`
	SourceURL   string    `json:"source_url"`
	InstalledAt time.Time `json:"installed_at"`
}

// Status is the public status returned by GET /api/fr24 and SSE "fr24" events.
// It NEVER includes the secret fr24key.
type Status struct {
	Supported      bool       `json:"supported"`
	UnsupportedWhy string     `json:"unsupported_why,omitempty"`
	Arch           string     `json:"arch"`
	Installed      bool       `json:"installed"`
	Installing     bool       `json:"installing"`
	InstallError   string     `json:"install_error,omitempty"`
	Version        string     `json:"version,omitempty"`
	InstalledAt    *time.Time `json:"installed_at,omitempty"`
	BinaryPath     string     `json:"binary_path"`
	ConfigPath     string     `json:"config_path"`

	Enabled    bool `json:"enabled"`
	Configured bool `json:"configured"` // true when a sharing key is stored
	MLAT       bool `json:"mlat"`
	BeastLAN   bool `json:"beast_lan"`
	BeastPort  int  `json:"beast_port"`
	AVRPort    int  `json:"avr_port"`
	AllowWebUI bool `json:"allow_web_ui"`

	Running      bool       `json:"running"`
	Connected    bool       `json:"connected"`
	FeedStatus   string     `json:"feed_status"`
	FeedMessage  string     `json:"feed_message,omitempty"`
	RadarCode    string     `json:"radar_code,omitempty"`
	RxConnected  bool       `json:"rx_connected"`
	RxStatus     string     `json:"rx_status,omitempty"`
	TrackedAC    int        `json:"tracked_ac"`
	TrackedADSB  int        `json:"tracked_adsb"`
	TrackedOther int        `json:"tracked_other"`
	MLATOk       bool       `json:"mlat_ok"`
	MLATMode     string     `json:"mlat_mode,omitempty"`
	MLATSeen     int        `json:"mlat_seen"`
	TimingSource string     `json:"timing_source,omitempty"`
	TimingValid  bool       `json:"timing_valid"`
	LastUpdate   *time.Time `json:"last_update,omitempty"`
	Error        string     `json:"error,omitempty"`

	RadioMode      string `json:"radio_mode"`
	ADSBActive     bool   `json:"adsb_active"`
	LocalIP        string `json:"local_ip"`
	DataPersistent bool   `json:"data_persistent"`
	ShareURL       string `json:"share_url"`
	ForgotKeyURL   string `json:"forgot_key_url"`
	WebUIURL       string `json:"web_ui_url,omitempty"`
	DemoMode       bool   `json:"demo_mode"`
}

// FeedStats holds sanitized live telemetry parsed from monitor.json or decoder.txt.
// fr24key is intentionally omitted so it can never leak.
type FeedStats struct {
	BuildVersion string
	FeedStatus   string
	FeedMessage  string
	RadarCode    string
	RxConnected  bool
	RxStatus     string
	TrackedAC    int
	TrackedADSB  int
	TrackedOther int
	MLATOk       bool
	MLATMode     string
	MLATSeen     int
	TimingSource string
	TimingValid  bool
}

type pkgMeta struct {
	Version  string
	Arch     string
	Filename string
	Size     int64
	SHA256   string
}

type Manager struct {
	cfg     *config.Manager
	log     *radio.LogRing
	dataDir string
	tmpDir  string
	demo    bool

	radioMode func() string
	hostInfo  func() (localIP string, persistent bool)
	onChange  func(Status)

	mu           sync.Mutex
	installing   bool
	installError string
	running      bool
	runErr       string
	stats        FeedStats
	lastUpdate   *time.Time
	cancel       context.CancelFunc
	wake         chan struct{}
	installMu    sync.Mutex
	demoInstall  bool
}

// New constructs a Flightradar24 feeder manager.
func New(cfg *config.Manager, log *radio.LogRing, dataDir, tmpDir string, demo bool, radioMode func() string, hostInfo func() (string, bool), onChange func(Status)) *Manager {
	if radioMode == nil {
		radioMode = func() string { return "idle" }
	}
	if hostInfo == nil {
		hostInfo = func() (string, bool) { return "", true }
	}
	return &Manager{
		cfg:       cfg,
		log:       log,
		dataDir:   dataDir,
		tmpDir:    tmpDir,
		demo:      demo,
		radioMode: radioMode,
		hostInfo:  hostInfo,
		onChange:  onChange,
		wake:      make(chan struct{}, 1),
	}
}

func (m *Manager) Dir() string         { return filepath.Join(m.dataDir, "fr24") }
func (m *Manager) BinaryPath() string  { return filepath.Join(m.Dir(), "bin", "fr24feed") }
func (m *Manager) ConfigPath() string  { return filepath.Join(m.Dir(), "fr24feed.ini") }
func (m *Manager) InfoPath() string    { return filepath.Join(m.Dir(), "install.json") }
func (m *Manager) LicensePath() string { return filepath.Join(m.Dir(), "LICENSE.fr24feed.txt") }

func (m *Manager) readInstallInfo() (InstallInfo, bool) {
	if m.demo {
		m.mu.Lock()
		ok := m.demoInstall
		m.mu.Unlock()
		if ok {
			now := time.Now().UTC()
			return InstallInfo{
				Version:     "1.0.57-1 (demo)",
				Arch:        runtime.GOARCH,
				Suite:       "demo",
				InstalledAt: now,
			}, true
		}
		return InstallInfo{}, false
	}
	if _, err := os.Stat(m.BinaryPath()); err != nil {
		return InstallInfo{}, false
	}
	raw, err := os.ReadFile(m.InfoPath())
	if err != nil {
		return InstallInfo{Arch: runtime.GOARCH}, true
	}
	var info InstallInfo
	if json.Unmarshal(raw, &info) != nil {
		return InstallInfo{Arch: runtime.GOARCH}, true
	}
	return info, true
}

// Status returns a sanitized snapshot safe for public showcase reads.
func (m *Manager) Status() Status {
	c := m.cfg.Get().FR24
	localIP, persistent := m.hostInfo()
	suite, repoArch, supErr := RepoTarget(runtime.GOARCH)
	_ = suite
	if repoArch == "" {
		repoArch = runtime.GOARCH
	}
	info, installed := m.readInstallInfo()
	mode := m.radioMode()

	m.mu.Lock()
	s := Status{
		Supported:      supErr == nil || m.demo,
		Arch:           repoArch,
		Installed:      installed,
		Installing:     m.installing,
		InstallError:   m.installError,
		Version:        info.Version,
		BinaryPath:     m.BinaryPath(),
		ConfigPath:     m.ConfigPath(),
		Enabled:        c.Enabled,
		Configured:     c.Key != "",
		MLAT:           c.MLAT,
		BeastLAN:       c.BeastLAN,
		BeastPort:      c.BeastPort,
		AVRPort:        c.AVRPort,
		AllowWebUI:     c.AllowWebUI,
		Running:        m.running,
		FeedStatus:     m.stats.FeedStatus,
		FeedMessage:    m.stats.FeedMessage,
		RadarCode:      m.stats.RadarCode,
		RxConnected:    m.stats.RxConnected,
		RxStatus:       m.stats.RxStatus,
		TrackedAC:      m.stats.TrackedAC,
		TrackedADSB:    m.stats.TrackedADSB,
		TrackedOther:   m.stats.TrackedOther,
		MLATOk:         m.stats.MLATOk,
		MLATMode:       m.stats.MLATMode,
		MLATSeen:       m.stats.MLATSeen,
		TimingSource:   m.stats.TimingSource,
		TimingValid:    m.stats.TimingValid,
		LastUpdate:     m.lastUpdate,
		Error:          m.runErr,
		RadioMode:      mode,
		ADSBActive:     mode == "adsb",
		LocalIP:        localIP,
		DataPersistent: persistent,
		ShareURL:       ShareURL,
		ForgotKeyURL:   ForgotKeyURL,
		DemoMode:       m.demo,
	}
	m.mu.Unlock()
	if supErr != nil && !m.demo {
		s.UnsupportedWhy = supErr.Error()
	}
	if installed && !info.InstalledAt.IsZero() {
		t := info.InstalledAt
		s.InstalledAt = &t
	}
	if s.FeedStatus == "" {
		if s.Running {
			s.FeedStatus = "connecting"
		} else {
			s.FeedStatus = "stopped"
		}
	}
	s.Connected = s.Running && s.FeedStatus == "connected"
	if s.AllowWebUI && s.Running && s.LocalIP != "" {
		s.WebUIURL = "http://" + s.LocalIP + ":8754"
	}
	return s
}

func (m *Manager) notify() {
	if m.onChange != nil {
		m.onChange(m.Status())
	}
}

// Wake interrupts any sleep or restarts the running feeder with updated config.
func (m *Manager) Wake() {
	m.mu.Lock()
	if m.cancel != nil {
		m.cancel()
	}
	m.mu.Unlock()
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// StartInstall kicks off an asynchronous download and verification of official fr24feed.
func (m *Manager) StartInstall(ctx context.Context) error {
	m.mu.Lock()
	if m.installing {
		m.mu.Unlock()
		return errors.New("installation is already in progress")
	}
	if _, _, err := RepoTarget(runtime.GOARCH); err != nil && !m.demo {
		m.mu.Unlock()
		return err
	}
	m.installing = true
	m.installError = ""
	m.mu.Unlock()
	m.notify()

	go func() {
		_, err := m.Install(ctx)
		m.mu.Lock()
		m.installing = false
		if err != nil {
			m.installError = err.Error()
			m.log.Add("fr24 install failed: " + err.Error())
		} else {
			m.installError = ""
		}
		m.mu.Unlock()
		m.notify()
		m.Wake()
	}()
	return nil
}

// Install downloads the official unmodified fr24feed .deb from repo-feed.flightradar24.com,
// verifies its size and SHA-256 against the official APT Packages index, and extracts
// the statically linked binary into /data/fr24/bin/fr24feed.
func (m *Manager) Install(ctx context.Context) (InstallInfo, error) {
	m.installMu.Lock()
	defer m.installMu.Unlock()

	if m.demo {
		m.mu.Lock()
		m.demoInstall = true
		m.mu.Unlock()
		now := time.Now().UTC()
		m.log.Add("fr24: demo install completed (no network request made)")
		return InstallInfo{Version: "1.0.57-1 (demo)", Arch: runtime.GOARCH, Suite: "demo", InstalledAt: now}, nil
	}

	suite, arch, err := RepoTarget(runtime.GOARCH)
	if err != nil {
		return InstallInfo{}, err
	}
	hc := &http.Client{Timeout: 120 * time.Second}
	idxURL := fmt.Sprintf("%s/dists/flightradar24/%s/binary-%s/Packages", RepoBase, suite, arch)
	m.log.Add("fr24: fetching package index from " + RepoBase)
	idxBody, err := fetchBounded(ctx, hc, idxURL, maxPackagesBytes)
	if err != nil {
		return InstallInfo{}, fmt.Errorf("download package index: %w", err)
	}
	meta, err := parsePackages(string(idxBody))
	if err != nil {
		return InstallInfo{}, fmt.Errorf("parse package index: %w", err)
	}
	debURL := RepoBase + "/" + meta.Filename
	m.log.Add(fmt.Sprintf("fr24: downloading official fr24feed %s (%s)", meta.Version, meta.Arch))
	debBytes, err := fetchBounded(ctx, hc, debURL, maxDebBytes)
	if err != nil {
		return InstallInfo{}, fmt.Errorf("download fr24feed package: %w", err)
	}
	if meta.Size > 0 && int64(len(debBytes)) != meta.Size {
		return InstallInfo{}, fmt.Errorf("downloaded package size mismatch: got %d, want %d", len(debBytes), meta.Size)
	}
	sum := sha256.Sum256(debBytes)
	gotSHA := hex.EncodeToString(sum[:])
	if !strings.EqualFold(gotSHA, meta.SHA256) {
		return InstallInfo{}, fmt.Errorf("SHA-256 verification failed for %s", meta.Filename)
	}

	bin, lic, err := extractDeb(debBytes)
	if err != nil {
		return InstallInfo{}, fmt.Errorf("extract fr24feed package: %w", err)
	}

	binDir := filepath.Dir(m.BinaryPath())
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		return InstallInfo{}, err
	}
	if err := writeAtomic(m.BinaryPath(), bin, 0o755); err != nil {
		return InstallInfo{}, err
	}
	if len(lic) > 0 {
		_ = writeAtomic(m.LicensePath(), lic, 0o644)
	}
	info := InstallInfo{
		Version:     meta.Version,
		Arch:        meta.Arch,
		Suite:       suite,
		SHA256:      gotSHA,
		SourceURL:   debURL,
		InstalledAt: time.Now().UTC(),
	}
	if b, err := json.MarshalIndent(info, "", "  "); err == nil {
		_ = writeAtomic(m.InfoPath(), b, 0o644)
	}
	m.log.Add(fmt.Sprintf("fr24: installed official fr24feed %s (SHA-256 verified)", info.Version))
	return info, nil
}

// Uninstall stops fr24feed, disables sharing, and deletes downloaded FR24 files.
func (m *Manager) Uninstall() error {
	m.installMu.Lock()
	defer m.installMu.Unlock()
	_ = m.cfg.Update(func(c *config.Config) {
		c.FR24.Enabled = false
	})
	m.Wake()
	m.mu.Lock()
	m.demoInstall = false
	m.running = false
	m.runErr = ""
	m.stats = FeedStats{}
	m.lastUpdate = nil
	m.installError = ""
	m.mu.Unlock()
	if !m.demo {
		for _, p := range []string{m.BinaryPath(), m.ConfigPath(), m.InfoPath(), m.LicensePath()} {
			if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
		_ = os.Remove(filepath.Dir(m.BinaryPath()))
	}
	m.log.Add("fr24: uninstalled official fr24feed")
	m.notify()
	return nil
}

// renderINI generates fr24feed.ini configured to read Beast TCP from local readsb.
func renderINI(c config.FR24Config, logDir string) (string, error) {
	key, err := CleanKey(c.Key)
	if err != nil {
		return "", err
	}
	if key == "" {
		return "", errors.New("sharing key is empty")
	}
	port := c.BeastPort
	if port < 1024 || port > 65535 {
		port = 30005
	}
	mlat := "no"
	if c.MLAT {
		mlat = "yes"
	}
	bind := "127.0.0.1"
	if c.AllowWebUI {
		bind = "0.0.0.0"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "receiver=\"beast-tcp\"\n")
	fmt.Fprintf(&b, "fr24key=\"%s\"\n", key)
	fmt.Fprintf(&b, "host=\"127.0.0.1:%d\"\n", port)
	fmt.Fprintf(&b, "bs=\"no\"\n")
	fmt.Fprintf(&b, "raw=\"no\"\n")
	fmt.Fprintf(&b, "logmode=\"1\"\n")
	fmt.Fprintf(&b, "logpath=\"%s\"\n", logDir)
	fmt.Fprintf(&b, "mpx=\"no\"\n")
	fmt.Fprintf(&b, "mlat=\"%s\"\n", mlat)
	fmt.Fprintf(&b, "mlat-without-gps=\"%s\"\n", mlat)
	fmt.Fprintf(&b, "bind-interface=\"%s\"\n", bind)
	return b.String(), nil
}

func (m *Manager) writeConfig(c config.FR24Config) (string, error) {
	logDir := filepath.Join(m.tmpDir, "fr24feed")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return "", err
	}
	if err := os.MkdirAll(m.Dir(), 0o700); err != nil {
		return "", err
	}
	content, err := renderINI(c, logDir)
	if err != nil {
		return "", err
	}
	path := m.ConfigPath()
	if err := writeAtomic(path, []byte(content), 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// ImportKeyFromINI reads a sharing key saved by `fr24feed --signup` and validates it.
func ImportKeyFromINI(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	match := iniKeyRE.FindSubmatch(raw)
	if match == nil {
		return "", errors.New("no fr24key found in " + path)
	}
	return CleanKey(string(match[1]))
}

// Run supervises the official fr24feed daemon according to config until ctx ends.
// When FR24.Enabled is false (the default), Run makes zero network connections.
func (m *Manager) Run(ctx context.Context) {
	backoff := 5 * time.Second
	for ctx.Err() == nil {
		c := m.cfg.Get().FR24
		if !c.Enabled {
			m.setState(false, "", FeedStats{}, false)
			if !m.wait(ctx, time.Hour) {
				return
			}
			continue
		}
		if _, installed := m.readInstallInfo(); !installed {
			m.setState(false, "Official fr24feed is not installed yet", FeedStats{}, false)
			if !m.wait(ctx, 30*time.Second) {
				return
			}
			continue
		}
		if c.Key == "" {
			m.setState(false, "Enter your Flightradar24 sharing key to start sharing", FeedStats{}, false)
			if !m.wait(ctx, 30*time.Second) {
				return
			}
			continue
		}
		if m.demo {
			m.runDemo(ctx, c)
			continue
		}
		if _, err := os.Stat("/bin/bash"); err != nil {
			m.setState(false, "fr24feed requires /bin/bash (run 'apk add --no-cache bash' over SSH, or upgrade to Linsder 1.3.2+)", FeedStats{}, false)
			if !m.wait(ctx, 30*time.Second) {
				return
			}
			continue
		}

		iniPath, err := m.writeConfig(c)
		if err != nil {
			m.setState(false, err.Error(), FeedStats{}, false)
			if !m.wait(ctx, 30*time.Second) {
				return
			}
			continue
		}

		runCtx, cancel := context.WithCancel(ctx)
		m.mu.Lock()
		m.cancel = cancel
		m.mu.Unlock()

		// Validate config cleanly before starting long-running daemon.
		vctx, vcancel := context.WithTimeout(runCtx, 15*time.Second)
		vcmd := exec.CommandContext(vctx, m.BinaryPath(), "--validate-config", "--config-file="+iniPath)
		vout, verr := vcmd.CombinedOutput()
		vcancel()
		if verr != nil && runCtx.Err() == nil {
			msg := strings.TrimSpace(redactKey(string(vout), c.Key))
			if msg == "" {
				msg = verr.Error()
			}
			if len(msg) > 220 {
				msg = msg[:220] + "…"
			}
			cancel()
			m.setState(false, "Config check failed: "+msg, FeedStats{}, false)
			if !m.wait(ctx, 30*time.Second) {
				return
			}
			continue
		}

		cmd := radio.Command(runCtx, m.BinaryPath(), "--config-file="+iniPath)
		stdout, _ := cmd.StdoutPipe()
		stderr, _ := cmd.StderrPipe()
		started := time.Now()
		if err := cmd.Start(); err != nil {
			cancel()
			m.setState(false, "Could not start fr24feed: "+err.Error(), FeedStats{}, false)
			if !m.wait(ctx, backoff) {
				return
			}
			continue
		}
		m.log.Add(fmt.Sprintf("fr24: started official fr24feed (beast-tcp 127.0.0.1:%d)", c.BeastPort))
		m.setState(true, "", FeedStats{FeedStatus: "connecting"}, true)

		logPipe := func(r io.Reader) {
			if r == nil {
				return
			}
			radio.PumpLines(r, func(line string) {
				clean := redactKey(line, c.Key)
				if strings.Contains(clean, "[e]") || strings.Contains(clean, "ERROR") || strings.Contains(clean, "invalid") || strings.Contains(clean, "connected") {
					m.log.Add("fr24: " + clean)
				}
			})
		}
		go logPipe(stdout)
		go logPipe(stderr)

		pollDone := make(chan struct{})
		go func() {
			defer close(pollDone)
			t := time.NewTicker(5 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-runCtx.Done():
					return
				case <-t.C:
					if st, ok := readMonitor(); ok {
						m.setState(true, "", st, true)
					}
				}
			}
		}()

		err = cmd.Wait()
		cancel()
		<-pollDone
		if ctx.Err() != nil {
			return
		}
		msg := "fr24feed stopped"
		if err != nil {
			msg = "fr24feed exited: " + err.Error()
		}
		m.setState(false, msg, FeedStats{}, false)
		if time.Since(started) > 2*time.Minute {
			backoff = 5 * time.Second
		}
		if !m.wait(ctx, backoff) {
			return
		}
		if backoff < 2*time.Minute {
			backoff *= 2
		}
	}
}

func (m *Manager) runDemo(ctx context.Context, c config.FR24Config) {
	runCtx, cancel := context.WithCancel(ctx)
	m.mu.Lock()
	m.cancel = cancel
	m.mu.Unlock()
	defer cancel()

	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		adsb := m.radioMode() == "adsb"
		rxMsg := "OK"
		tracked := 9
		if !adsb {
			rxMsg = "waiting for ADS-B mode (receiver on another band)"
			tracked = 0
		}
		m.setState(true, "", FeedStats{
			BuildVersion: "1.0.57-1 (demo)",
			FeedStatus:   "connected",
			FeedMessage:  "Demo mode — no data leaves this station",
			RadarCode:    "T-DEMO1",
			RxConnected:  adsb,
			RxStatus:     rxMsg,
			TrackedAC:    tracked,
			TrackedADSB:  tracked,
			MLATOk:       c.MLAT && adsb,
			MLATMode:     "UDP",
			MLATSeen:     map[bool]int{true: 4, false: 0}[c.MLAT && adsb],
			TimingSource: "NTP",
			TimingValid:  true,
		}, true)
		select {
		case <-runCtx.Done():
			return
		case <-t.C:
		}
	}
}

func (m *Manager) setState(running bool, errMsg string, stats FeedStats, updateTime bool) {
	m.mu.Lock()
	m.running = running
	m.runErr = errMsg
	m.stats = stats
	if updateTime {
		now := time.Now().UTC()
		m.lastUpdate = &now
	}
	m.mu.Unlock()
	m.notify()
}

func (m *Manager) wait(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
	case <-m.wake:
	}
	return true
}

func redactKey(s, key string) string {
	if key == "" {
		return s
	}
	return strings.ReplaceAll(s, key, "[redacted]")
}

func fetchBounded(ctx context.Context, hc *http.Client, url string, maxBytes int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("server answered HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > maxBytes {
		return nil, fmt.Errorf("response exceeds %d bytes limit", maxBytes)
	}
	return b, nil
}

func parsePackages(text string) (pkgMeta, error) {
	var cur pkgMeta
	var pkgName string
	flush := func() bool {
		return pkgName == "fr24feed" && cur.Filename != "" && cur.SHA256 != "" && cur.Version != ""
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			if flush() {
				if err := validatePkgFilename(cur.Filename); err != nil {
					return pkgMeta{}, err
				}
				return cur, nil
			}
			cur = pkgMeta{}
			pkgName = ""
			continue
		}
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch k {
		case "Package":
			pkgName = v
		case "Version":
			cur.Version = v
		case "Architecture":
			cur.Arch = v
		case "Filename":
			cur.Filename = v
		case "Size":
			cur.Size, _ = strconv.ParseInt(v, 10, 64)
		case "SHA256":
			cur.SHA256 = strings.ToLower(v)
		}
	}
	if flush() {
		if err := validatePkgFilename(cur.Filename); err != nil {
			return pkgMeta{}, err
		}
		return cur, nil
	}
	return pkgMeta{}, errors.New("fr24feed package entry not found in repository index")
}

func validatePkgFilename(name string) error {
	if !strings.HasPrefix(name, "pool/") || strings.Contains(name, "..") || strings.ContainsAny(name, "\\\r\n") || !strings.HasSuffix(name, ".deb") {
		return fmt.Errorf("unexpected package path %q", name)
	}
	return nil
}

func extractDeb(deb []byte) (bin []byte, license []byte, err error) {
	if len(deb) < 8 || string(deb[:8]) != "!<arch>\n" {
		return nil, nil, errors.New("not a valid .deb archive")
	}
	off := 8
	var dataTarGz []byte
	for off+60 <= len(deb) {
		hdr := deb[off : off+60]
		off += 60
		if hdr[58] != '`' || hdr[59] != '\n' {
			return nil, nil, errors.New("corrupt .deb member header")
		}
		name := strings.TrimRight(strings.TrimSpace(string(hdr[:16])), "/")
		sizeStr := strings.TrimSpace(string(hdr[48:58]))
		sz, err := strconv.ParseInt(sizeStr, 10, 64)
		if err != nil || sz < 0 || int64(off)+sz > int64(len(deb)) {
			return nil, nil, errors.New("corrupt .deb member size")
		}
		member := deb[off : off+int(sz)]
		off += int(sz)
		if sz%2 == 1 {
			off++
		}
		if name == "data.tar.gz" {
			dataTarGz = member
			break
		}
	}
	if dataTarGz == nil {
		return nil, nil, errors.New("data.tar.gz not found inside .deb archive")
	}
	gz, err := gzip.NewReader(bytes.NewReader(dataTarGz))
	if err != nil {
		return nil, nil, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, err
		}
		clean := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(hdr.Name)), "./")
		switch clean {
		case "usr/bin/fr24feed":
			if hdr.Size > maxBinBytes {
				return nil, nil, errors.New("fr24feed binary exceeds safety size limit")
			}
			bin, err = io.ReadAll(io.LimitReader(tr, maxBinBytes+1))
			if err != nil || int64(len(bin)) > maxBinBytes {
				return nil, nil, errors.New("could not read fr24feed binary")
			}
		case "usr/share/fr24/licences/LICENSE.fr24feed.txt":
			license, _ = io.ReadAll(io.LimitReader(tr, maxLicenseBytes))
		}
	}
	if len(bin) < 4 || string(bin[:4]) != "\x7fELF" {
		return nil, nil, errors.New("extracted fr24feed is missing or not an ELF binary")
	}
	return bin, license, nil
}

func readMonitor() (FeedStats, bool) {
	hc := &http.Client{Timeout: 2 * time.Second}
	resp, err := hc.Get(MonitorURL)
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			raw, rerr := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
			if rerr == nil {
				if st, ok := parseMonitorJSON(raw); ok {
					return st, true
				}
			}
		}
	}
	if raw, err := os.ReadFile(DecoderFile); err == nil {
		return parseDecoderTxt(string(raw)), true
	}
	return FeedStats{}, false
}

func parseMonitorJSON(raw []byte) (FeedStats, bool) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return FeedStats{}, false
	}
	str := func(k string) string {
		v, ok := m[k]
		if !ok || v == nil {
			return ""
		}
		switch t := v.(type) {
		case string:
			return strings.TrimSpace(t)
		case float64:
			return strconv.FormatInt(int64(t), 10)
		case bool:
			if t {
				return "1"
			}
			return "0"
		default:
			return fmt.Sprint(t)
		}
	}
	num := func(k string) int {
		n, _ := strconv.Atoi(str(k))
		return n
	}
	st := FeedStats{
		BuildVersion: str("build_version"),
		FeedStatus:   strings.ToLower(str("feed_status")),
		FeedMessage:  str("feed_status_message"),
		RadarCode:    str("feed_alias"),
		RxConnected:  str("rx_connected") == "1" || strings.EqualFold(str("rx_connected"), "true"),
		RxStatus:     str("last_rx_connect_status"),
		TrackedAC:    num("feed_num_ac_tracked"),
		TrackedADSB:  num("feed_num_ac_adsb_tracked"),
		TrackedOther: num("feed_num_ac_non_adsb_tracked"),
		MLATOk:       strings.EqualFold(str("mlat-ok"), "YES") || str("mlat-ok") == "1",
		MLATMode:     str("mlat-mode"),
		MLATSeen:     num("mlat-number-seen"),
		TimingSource: str("timing_source"),
		TimingValid:  str("timing_is_valid") == "1",
	}
	return st, true
}

func parseDecoderTxt(text string) FeedStats {
	vals := map[string]string{}
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if ok {
			vals[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	num := func(k string) int {
		n, _ := strconv.Atoi(vals[k])
		return n
	}
	return FeedStats{
		BuildVersion: vals["build_version"],
		FeedStatus:   strings.ToLower(vals["feed_status"]),
		FeedMessage:  vals["feed_status_message"],
		RadarCode:    vals["feed_alias"],
		RxConnected:  vals["rx_connected"] == "1",
		RxStatus:     vals["last_rx_connect_status"],
		TrackedAC:    num("feed_num_ac_tracked"),
		TrackedADSB:  num("feed_num_ac_adsb_tracked"),
		TrackedOther: num("feed_num_ac_non_adsb_tracked"),
		MLATOk:       strings.EqualFold(vals["mlat-ok"], "YES"),
		MLATMode:     vals["mlat-mode"],
		MLATSeen:     num("mlat-number-seen"),
		TimingSource: vals["timing_source"],
		TimingValid:  vals["timing_is_valid"] == "1",
	}
}

func writeAtomic(path string, data []byte, perm os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, perm); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

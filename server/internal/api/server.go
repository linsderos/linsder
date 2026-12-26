package api

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/linsderos/linsder/server/internal/acars"
	"github.com/linsderos/linsder/server/internal/auth"
	"github.com/linsderos/linsder/server/internal/clock"
	"github.com/linsderos/linsder/server/internal/config"
	"github.com/linsderos/linsder/server/internal/fr24"
	"github.com/linsderos/linsder/server/internal/power"
	"github.com/linsderos/linsder/server/internal/radio"
	"github.com/linsderos/linsder/server/internal/sats"
	"github.com/linsderos/linsder/server/internal/store"
	"github.com/linsderos/linsder/server/internal/sysinfo"
	"github.com/linsderos/linsder/server/internal/tunnel"
	"github.com/linsderos/linsder/server/web"
)

var hostName = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

type Server struct {
	cfg     *config.Manager
	st      *store.Store
	auth    *auth.Service
	orch    *radio.Orchestrator
	sats    *sats.Service
	tun     *tunnel.Manager
	dataDir string
	webDir  string
	demo    bool
	x       Extras
	sky     skyCache

	acarsMu   sync.Mutex
	acarsKey  string
	acarsRead []acars.Message

	sysMu   sync.RWMutex
	sysData sysinfo.Status
}

type StatusPayload struct {
	Station         config.StationConfig `json:"station"`
	Radio           radio.Status         `json:"radio"`
	Sys             sysinfo.Status       `json:"sys"`
	Tunnel          tunnel.Status        `json:"tunnel"`
	Stats           store.Stats          `json:"stats"`
	DefaultPassword bool                 `json:"default_password"`
	Version         string               `json:"version"`
	Showcase        bool                 `json:"showcase"`
	Authenticated   bool                 `json:"authenticated"`
	Power           *power.Summary       `json:"power,omitempty"`
}

func NewServer(
	cfg *config.Manager,
	st *store.Store,
	authSvc *auth.Service,
	orch *radio.Orchestrator,
	satSvc *sats.Service,
	tun *tunnel.Manager,
	x Extras,
	dataDir, webDir string,
	demo bool,
) *Server {
	s := &Server{
		cfg:     cfg,
		st:      st,
		auth:    authSvc,
		orch:    orch,
		sats:    satSvc,
		tun:     tun,
		dataDir: dataDir,
		webDir:  webDir,
		demo:    demo,
		x:       x,
	}
	s.sysData = sysinfo.Collect(dataDir, demo)
	return s
}

func (s *Server) RefreshSysInfo() sysinfo.Status {
	st := sysinfo.Collect(s.dataDir, s.demo)
	s.sysMu.Lock()
	s.sysData = st
	s.sysMu.Unlock()
	return st
}

// HostInfo returns the cached LAN IP and persistence flag without perturbing sysinfo rate counters.
func (s *Server) HostInfo() (string, bool) {
	s.sysMu.RLock()
	defer s.sysMu.RUnlock()
	return s.sysData.LocalIP, s.sysData.DataPersistent
}

func (s *Server) BuildStatus(authenticated bool) StatusPayload {
	pub := s.cfg.PublicCopy()
	s.sysMu.RLock()
	sys := s.sysData
	s.sysMu.RUnlock()
	return StatusPayload{
		Station:         pub.Station,
		Radio:           s.orch.Status(),
		Sys:             sys,
		Tunnel:          s.tun.Status(),
		Stats:           s.st.GetStats(),
		DefaultPassword: authenticated && s.weakPassword(),
		Version:         Version,
		Showcase:        pub.Security.PublicShowcase,
		Authenticated:   authenticated,
		Power:           s.powerSummary(),
	}
}

func (s *Server) powerSummary() *power.Summary {
	if s.x.Power == nil {
		return nil
	}
	p := s.x.Power.Summary()
	return &p
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Auth endpoints
	mux.HandleFunc("GET /api/session", s.handleSession)
	mux.HandleFunc("POST /api/login", s.requireCSRF(s.handleLogin))
	mux.HandleFunc("POST /api/logout", s.requireCSRF(s.handleLogout))

	// Read endpoints (open when public showcase is enabled; otherwise auth required)
	mux.HandleFunc("GET /api/status", s.requireRead(s.handleStatus))
	mux.HandleFunc("GET /api/signals", s.requireRead(s.handleSignals))
	mux.HandleFunc("GET /api/acars", s.requireRead(s.handleACARS))
	mux.HandleFunc("GET /api/aircraft", s.requireRead(s.handleAircraft))
	mux.HandleFunc("GET /api/passes", s.requireRead(s.handlePasses))
	mux.HandleFunc("GET /api/stats", s.requireRead(s.handleStats))
	mux.HandleFunc("GET /api/events", s.requireRead(s.handleEvents))
	mux.HandleFunc("GET /media/sat/{path...}", s.requireRead(s.handleMedia))

	// Admin endpoints (always auth required; mutating ones require CSRF header)
	mux.HandleFunc("GET /api/config", s.requireAdmin(s.handleGetConfig))
	mux.HandleFunc("PUT /api/config", s.requireCSRF(s.requireAdmin(s.handlePutConfig)))
	mux.HandleFunc("POST /api/mode", s.requireCSRF(s.requireAdmin(s.handleSetMode)))
	mux.HandleFunc("POST /api/password", s.requireCSRF(s.requireAdmin(s.handlePassword)))
	mux.HandleFunc("POST /api/tunnel/restart", s.requireCSRF(s.requireAdmin(s.handleTunnelRestart)))
	mux.HandleFunc("GET /api/logs", s.requireAdmin(s.handleLogs))
	mux.HandleFunc("POST /api/system/reboot", s.requireCSRF(s.requireAdmin(s.handleReboot)))
	mux.HandleFunc("POST /api/system/shutdown", s.requireCSRF(s.requireAdmin(s.handleShutdown)))

	s.extraRoutes(mux)

	// Static UI
	mux.Handle("/", s.staticHandler())

	return s.securityHeaders(s.gzipMiddleware(mux))
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

type gzipResponseWriter struct {
	io.Writer
	http.ResponseWriter
}

func (g *gzipResponseWriter) Write(b []byte) (int, error) {
	return g.Writer.Write(b)
}

func (g *gzipResponseWriter) Flush() {
	if f, ok := g.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *Server) gzipMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") ||
			r.URL.Path == "/api/events" ||
			strings.HasPrefix(r.URL.Path, "/media/") {
			next.ServeHTTP(w, r)
			return
		}
		ext := strings.ToLower(path.Ext(r.URL.Path))
		if ext != "" && ext != ".js" && ext != ".css" && ext != ".html" && ext != ".json" && ext != ".svg" && ext != ".bin" && ext != ".csv" {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Add("Vary", "Accept-Encoding")
		gz := gzip.NewWriter(w)
		defer gz.Close()
		next.ServeHTTP(&gzipResponseWriter{Writer: gz, ResponseWriter: w}, r)
	})
}

func (s *Server) requireCSRF(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Linsder") != "1" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "missing X-Linsder header"})
			return
		}
		next(w, r)
	}
}

func (s *Server) requireRead(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.cfg.Get().Security.PublicShowcase && !s.auth.IsAuthenticated(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
			return
		}
		next(w, r)
	}
}

func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.auth.IsAuthenticated(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
			return
		}
		next(w, r)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func decodeJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	return dec.Decode(v)
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	authed := s.auth.IsAuthenticated(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated":    authed,
		"showcase":         s.cfg.Get().Security.PublicShowcase,
		"default_password": authed && s.weakPassword(),
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.auth.CheckRateLimit(r) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many failed attempts, try again in 5 minutes"})
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if auth.ThroughTunnel(r) && s.cfg.UsingDefaultPassword() {
		// The password of the early images is public knowledge, so it must not open the station from the internet.
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "Remote sign-in is off until you change the old built-in password. Do that once from your home network."})
		return
	}
	if !s.auth.VerifyPassword(req.Password) {
		s.auth.RecordFailure(r)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "incorrect password"})
		return
	}
	s.auth.ClearFailures(r)
	tok := s.auth.IssueToken(7 * 24 * time.Hour)
	s.auth.SetSessionCookie(w, r, tok)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"default_password": s.weakPassword(),
	})
}

// Version is set when an image is built.
var Version = "development"

func (s *Server) weakPassword() bool { return s.cfg.FirstPassword() || s.cfg.UsingDefaultPassword() }

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.auth.ClearSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.BuildStatus(s.auth.IsAuthenticated(r)))
}

func (s *Server) handleSignals(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	mode := q.Get("mode")
	intVal := q.Get("interesting")
	interesting := intVal == "1" || strings.EqualFold(intVal, "true")
	limit := 150
	if l := q.Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > 500 {
		limit = 500
	}
	list := s.st.GetSignals(mode, interesting, limit)
	for i := range list { // messages stored by an older version have no plain text yet
		if list[i].Mode == "acars" && list[i].Plain == "" {
			list[i].Plain = acars.Plain(list[i])
		}
	}
	writeJSON(w, http.StatusOK, list)
}

// handleACARS gives the airliner messages put together from their parts and explained.
func (s *Server) handleACARS(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.acarsMessages())
}

func (s *Server) acarsMessages() []acars.Message {
	list := s.st.GetSignals("acars", false, 500)
	key := "none"
	if len(list) > 0 {
		key = list[0].ID + list[len(list)-1].ID
	}
	s.acarsMu.Lock()
	defer s.acarsMu.Unlock()
	if key != s.acarsKey { // reading them all takes a tenth of a second on a slow computer
		s.acarsKey, s.acarsRead = key, acars.Read(list)
	}
	return s.acarsRead
}

func (s *Server) handleAircraft(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.st.GetAircraft())
}

func (s *Server) handlePasses(w http.ResponseWriter, r *http.Request) {
	decoded := s.st.GetSatPasses()
	if decoded == nil {
		decoded = []store.SatPass{}
	}
	upcoming := s.sats.Upcoming()
	if upcoming == nil {
		upcoming = []sats.Pass{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"decoded":  decoded,
		"upcoming": upcoming,
	})
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.st.GetStats())
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "streaming unsupported"})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	ch := s.st.Subscribe()
	defer s.st.Unsubscribe(ch)

	send := func(event string, data any) error {
		b, err := json.Marshal(data)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
		if err == nil {
			flusher.Flush()
		}
		return err
	}

	_ = send("status", s.BuildStatus(s.auth.IsAuthenticated(r)))

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case msg, open := <-ch:
			if !open {
				return
			}
			if err := send(msg.Type, msg.Data); err != nil {
				return
			}
		}
	}
}

func (s *Server) handleMedia(w http.ResponseWriter, r *http.Request) {
	rawPath := r.PathValue("path")
	if rawPath == "" || strings.HasPrefix(rawPath, "/") || strings.Contains(rawPath, "\\") {
		http.NotFound(w, r)
		return
	}
	for _, seg := range strings.Split(rawPath, "/") {
		if seg == ".." || seg == "." || seg == "" {
			http.Error(w, "invalid path", http.StatusBadRequest)
			return
		}
	}
	ext := strings.ToLower(filepath.Ext(rawPath))
	if ext != ".png" && ext != ".jpg" && ext != ".jpeg" {
		http.NotFound(w, r)
		return
	}
	baseDir, err := filepath.Abs(filepath.Join(s.dataDir, "satdump"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	target := filepath.Clean(filepath.Join(baseDir, filepath.FromSlash(rawPath)))
	if !strings.HasPrefix(target, baseDir+string(filepath.Separator)) {
		http.Error(w, "invalid path", http.StatusBadRequest)
		return
	}
	info, err := os.Stat(target)
	if err != nil || info.IsDir() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeFile(w, r, target)
}

func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.cfg.PublicCopy())
}

func (s *Server) handlePutConfig(w http.ResponseWriter, r *http.Request) {
	var patch struct {
		Station *struct {
			Name     *string  `json:"name"`
			Callsign *string  `json:"callsign"`
			Grid     *string  `json:"grid"`
			Lat      *float64 `json:"lat"`
			Lon      *float64 `json:"lon"`
		} `json:"station"`
		SDR *struct {
			Mode                *string  `json:"mode"`
			HFBand              *string  `json:"hf_band"`
			APRSFreqMHz         *float64 `json:"aprs_freq_mhz"`
			SatAPRSFreqMHz      *float64 `json:"sat_aprs_freq_mhz"`
			ACARSFreqsMHz       []string `json:"acars_freqs_mhz"`
			SatDumpPipeline     *string  `json:"satdump_pipeline"`
			SatDumpFreqMHz      *float64 `json:"satdump_freq_mhz"`
			SatDumpMethod       *string  `json:"satdump_method"`
			SatMinElevation     *float64 `json:"sat_min_elevation"`
			ISSMinElevation     *float64 `json:"iss_min_elevation"`
			SatSchedulerEnabled *bool    `json:"sat_scheduler_enabled"`
			Gain                *string  `json:"gain"`
			PPM                 *int     `json:"ppm"`
			BiasTee             *bool    `json:"bias_tee"`
			PatrolModes         []string `json:"patrol_modes"`
			PatrolDwellSec      *int     `json:"patrol_dwell_sec"`
		} `json:"sdr"`
		Tunnel *struct {
			Mode         *string `json:"mode"`
			Token        *string `json:"token"`
			CustomDomain *string `json:"custom_domain"`
		} `json:"tunnel"`
		Security *struct {
			PublicShowcase *bool `json:"public_showcase"`
		} `json:"security"`
		Time *struct {
			Zone         *string  `json:"zone"`
			NTPServers   []string `json:"ntp_servers"`
			RadioStation *string  `json:"radio_station"`
		} `json:"time"`
		Feeds *struct {
			TLEHours        *int  `json:"tle_hours"`
			SpaceWeatherMin *int  `json:"space_weather_min"`
			Hidden          []int `json:"hidden_satellites"`
			Capture         []int `json:"capture_satellites"`
		} `json:"feeds"`
		Power *powerPatch `json:"power"`
		Radiofax *struct {
			AutoCapture      *bool    `json:"auto_capture"`
			DisabledStations []string `json:"disabled_stations"`
			DefaultIOC       *int     `json:"default_ioc"`
			DefaultLPM       *int     `json:"default_lpm"`
			SaveWAV          *bool    `json:"save_wav"`
			MaxStorageMB     *int     `json:"max_storage_mb"`
			YieldToSats      *bool    `json:"yield_to_sats"`
			ClockCheck       *bool    `json:"clock_check"`
		} `json:"radiofax"`
		Bulletins *struct {
			AutoCapture     *bool    `json:"auto_capture"`
			NAVTEXEnabled   *bool    `json:"navtex_enabled"`
			NAVTEXFreqKHz   *float64 `json:"navtex_freq_khz"`
			RTTYEnabled     *bool    `json:"rtty_enabled"`
			CWEnabled       *bool    `json:"cw_enabled"`
			HFPacketEnabled *bool    `json:"hf_packet_enabled"`
			MaxCount        *int     `json:"max_count"`
		} `json:"bulletins"`
		Grib *struct {
			AutoFetchGFS *bool `json:"auto_fetch_gfs"`
			FetchHours   *int  `json:"fetch_hours"`
			MaxStorageMB *int  `json:"max_storage_mb"`
		} `json:"grib"`
		Prop *struct {
			Enabled       *bool    `json:"enabled"`
			Sources       []string `json:"sources"`
			Callsign      *string  `json:"callsign"`
			PollMin       *int     `json:"poll_min"`
			UploadEnabled *bool    `json:"upload_enabled"`
		} `json:"prop"`
		FR24 *struct {
			Enabled    *bool   `json:"enabled"`
			Key        *string `json:"key"`
			MLAT       *bool   `json:"mlat"`
			BeastPort  *int    `json:"beast_port"`
			BeastLAN   *bool   `json:"beast_lan"`
			AVRPort    *int    `json:"avr_port"`
			AllowWebUI *bool   `json:"allow_web_ui"`
		} `json:"fr24"`
	}
	if err := decodeJSON(r, &patch); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
		return
	}

	// Validate inputs before applying
	if patch.Station != nil {
		if patch.Station.Lat != nil && (*patch.Station.Lat < -90 || *patch.Station.Lat > 90) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "latitude must be between -90 and 90"})
			return
		}
		if patch.Station.Lon != nil && (*patch.Station.Lon < -180 || *patch.Station.Lon > 180) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "longitude must be between -180 and 180"})
			return
		}
	}
	if patch.SDR != nil {
		if patch.SDR.Gain != nil {
			g := strings.TrimSpace(*patch.SDR.Gain)
			if g != "" && g != "auto" {
				v, err := strconv.ParseFloat(g, 64)
				if err != nil || v < 0 || v > 49.6 {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": "gain must be \"auto\" or between 0 and 49.6 dB"})
					return
				}
			}
		}
		if patch.SDR.PPM != nil && (*patch.SDR.PPM < -200 || *patch.SDR.PPM > 200) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "PPM must be between -200 and 200"})
			return
		}
		if patch.SDR.PatrolDwellSec != nil && (*patch.SDR.PatrolDwellSec < 30 || *patch.SDR.PatrolDwellSec > 3600) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "patrol dwell must be between 30 and 3600 seconds"})
			return
		}
		if patch.SDR.SatMinElevation != nil && (*patch.SDR.SatMinElevation < 0 || *patch.SDR.SatMinElevation > 89) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "satellite min elevation must be between 0 and 89"})
			return
		}
		if patch.SDR.ISSMinElevation != nil && (*patch.SDR.ISSMinElevation < 0 || *patch.SDR.ISSMinElevation > 89) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ISS min elevation must be between 0 and 89"})
			return
		}
		if patch.SDR.SatDumpMethod != nil {
			m := *patch.SDR.SatDumpMethod
			if m != "offline" && m != "live" {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "satdump_method must be offline or live"})
				return
			}
		}
	}
	if patch.Tunnel != nil && patch.Tunnel.Mode != nil {
		m := *patch.Tunnel.Mode
		if m != "quick" && m != "token" && m != "disabled" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "tunnel mode must be quick, token, or disabled"})
			return
		}
	}

	bad := func(msg string) { writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg}) }
	if patch.Tunnel != nil {
		cur := s.cfg.Get().Tunnel
		tok := cur.Token
		if t := patch.Tunnel.Token; t != nil && strings.TrimSpace(*t) != "" && *t != "configured" {
			clean, err := tunnel.CleanToken(*t)
			if err != nil {
				bad(err.Error())
				return
			}
			patch.Tunnel.Token, tok = &clean, clean
		} else if t != nil && strings.TrimSpace(*t) == "" {
			tok = "" // the token is being removed
		}
		if patch.Tunnel.Mode != nil && *patch.Tunnel.Mode == "token" && tok == "" {
			bad("a permanent address needs a tunnel token")
			return
		}
	}
	if t := patch.Time; t != nil {
		if t.Zone != nil {
			if _, err := time.LoadLocation(*t.Zone); err != nil || *t.Zone == "" || *t.Zone == "Local" {
				bad("unknown time zone")
				return
			}
		}
		if len(t.NTPServers) > 8 {
			bad("use at most 8 time servers")
			return
		}
		for _, h := range t.NTPServers {
			if !hostName.MatchString(h) {
				bad("not a valid server name: " + h)
				return
			}
		}
		if t.RadioStation != nil {
			ok := false
			for _, st := range clock.Stations {
				ok = ok || st.ID == *t.RadioStation
			}
			if !ok {
				bad("unknown time station")
				return
			}
		}
	}
	if f := patch.Feeds; f != nil {
		if f.TLEHours != nil && (*f.TLEHours < 2 || *f.TLEHours > 168) {
			bad("orbit updates must be 2 to 168 hours apart")
			return
		}
		if f.SpaceWeatherMin != nil && *f.SpaceWeatherMin != 0 && (*f.SpaceWeatherMin < 5 || *f.SpaceWeatherMin > 1440) {
			bad("space weather updates must be 5 to 1440 minutes apart, or 0 for off")
			return
		}
		if len(f.Hidden) > 200 || len(f.Capture) > 200 {
			bad("too many satellites")
			return
		}
	}

	if patch.Power != nil {
		if _, err := patch.Power.apply(s.cfg.Get().Power); err != nil {
			bad(err.Error())
			return
		}
	}
	if rf := patch.Radiofax; rf != nil {
		if rf.DefaultIOC != nil && *rf.DefaultIOC != 288 && *rf.DefaultIOC != 576 {
			bad("radiofax IOC must be 288 or 576")
			return
		}
		if rf.DefaultLPM != nil && *rf.DefaultLPM != 60 && *rf.DefaultLPM != 90 && *rf.DefaultLPM != 120 && *rf.DefaultLPM != 240 {
			bad("radiofax LPM must be 60, 90, 120, or 240")
			return
		}
		if rf.MaxStorageMB != nil && (*rf.MaxStorageMB < 50 || *rf.MaxStorageMB > 20000) {
			bad("radiofax storage limit must be 50 to 20000 MB")
			return
		}
	}
	if b := patch.Bulletins; b != nil {
		if b.NAVTEXFreqKHz != nil && (*b.NAVTEXFreqKHz < 50 || *b.NAVTEXFreqKHz > 30000) {
			bad("NAVTEX frequency must be 50 to 30000 kHz")
			return
		}
		if b.MaxCount != nil && (*b.MaxCount < 50 || *b.MaxCount > 10000) {
			bad("bulletin retention must be 50 to 10000")
			return
		}
	}
	if g := patch.Grib; g != nil {
		if g.FetchHours != nil && (*g.FetchHours < 3 || *g.FetchHours > 168) {
			bad("GRIB fetch interval must be 3 to 168 hours")
			return
		}
		if g.MaxStorageMB != nil && (*g.MaxStorageMB < 20 || *g.MaxStorageMB > 20000) {
			bad("GRIB storage limit must be 20 to 20000 MB")
			return
		}
	}
	if p := patch.Prop; p != nil {
		if p.PollMin != nil && (*p.PollMin < 5 || *p.PollMin > 1440) {
			bad("propagation poll interval must be 5 to 1440 minutes")
			return
		}
	}
	if f := patch.FR24; f != nil {
		cur := s.cfg.Get().FR24
		bp := cur.BeastPort
		ap := cur.AVRPort
		if f.BeastPort != nil {
			if *f.BeastPort < 1024 || *f.BeastPort > 65535 {
				bad("Beast TCP port must be between 1024 and 65535")
				return
			}
			bp = *f.BeastPort
		}
		if f.AVRPort != nil {
			if *f.AVRPort < 1024 || *f.AVRPort > 65535 {
				bad("AVR TCP port must be between 1024 and 65535")
				return
			}
			ap = *f.AVRPort
		}
		if bp == ap {
			bad("Beast TCP port and AVR TCP port must be different")
			return
		}
		if f.Key != nil && *f.Key != "configured" {
			clean, err := fr24.CleanKey(*f.Key)
			if err != nil {
				bad(err.Error())
				return
			}
			f.Key = &clean
		}
	}

	sdrChanged := patch.SDR != nil
	tunnelChanged := patch.Tunnel != nil
	fr24Changed := patch.FR24 != nil
	fr24Prev := s.cfg.Get().FR24
	was := s.cfg.Get().Station

	err := s.cfg.Update(func(c *config.Config) {
		if patch.Station != nil {
			if patch.Station.Name != nil {
				c.Station.Name = strings.TrimSpace(*patch.Station.Name)
			}
			if patch.Station.Callsign != nil {
				c.Station.Callsign = strings.TrimSpace(*patch.Station.Callsign)
			}
			if patch.Station.Grid != nil {
				c.Station.Grid = strings.TrimSpace(*patch.Station.Grid)
			}
			if patch.Station.Lat != nil {
				c.Station.Lat = *patch.Station.Lat
			}
			if patch.Station.Lon != nil {
				c.Station.Lon = *patch.Station.Lon
			}
		}
		if patch.SDR != nil {
			if patch.SDR.Mode != nil {
				c.SDR.Mode = strings.TrimSpace(*patch.SDR.Mode)
			}
			if patch.SDR.HFBand != nil {
				c.SDR.HFBand = strings.TrimSpace(*patch.SDR.HFBand)
			}
			if patch.SDR.APRSFreqMHz != nil && *patch.SDR.APRSFreqMHz > 0 {
				c.SDR.APRSFreqMHz = *patch.SDR.APRSFreqMHz
			}
			if patch.SDR.SatAPRSFreqMHz != nil && *patch.SDR.SatAPRSFreqMHz > 0 {
				c.SDR.SatAPRSFreqMHz = *patch.SDR.SatAPRSFreqMHz
			}
			if patch.SDR.ACARSFreqsMHz != nil {
				var clean []string
				for _, f := range patch.SDR.ACARSFreqsMHz {
					if v := strings.TrimSpace(f); v != "" {
						clean = append(clean, v)
					}
				}
				if len(clean) > 0 {
					c.SDR.ACARSFreqsMHz = clean
				}
			}
			if patch.SDR.SatDumpPipeline != nil && *patch.SDR.SatDumpPipeline != "" {
				c.SDR.SatDumpPipeline = strings.TrimSpace(*patch.SDR.SatDumpPipeline)
			}
			if patch.SDR.SatDumpFreqMHz != nil && *patch.SDR.SatDumpFreqMHz > 0 {
				c.SDR.SatDumpFreqMHz = *patch.SDR.SatDumpFreqMHz
			}
			if patch.SDR.SatDumpMethod != nil {
				c.SDR.SatDumpMethod = *patch.SDR.SatDumpMethod
			}
			if patch.SDR.SatMinElevation != nil {
				c.SDR.SatMinElevation = *patch.SDR.SatMinElevation
			}
			if patch.SDR.ISSMinElevation != nil {
				c.SDR.ISSMinElevation = *patch.SDR.ISSMinElevation
			}
			if patch.SDR.SatSchedulerEnabled != nil {
				c.SDR.SatSchedulerEnabled = *patch.SDR.SatSchedulerEnabled
			}
			if patch.SDR.Gain != nil {
				g := strings.TrimSpace(*patch.SDR.Gain)
				if g == "" {
					g = "auto"
				}
				c.SDR.Gain = g
			}
			if patch.SDR.PPM != nil {
				c.SDR.PPM = *patch.SDR.PPM
			}
			if patch.SDR.BiasTee != nil {
				c.SDR.BiasTee = *patch.SDR.BiasTee
			}
			if patch.SDR.PatrolModes != nil {
				c.SDR.PatrolModes = append([]string(nil), patch.SDR.PatrolModes...)
			}
			if patch.SDR.PatrolDwellSec != nil {
				c.SDR.PatrolDwellSec = *patch.SDR.PatrolDwellSec
			}
		}
		if patch.Tunnel != nil {
			if patch.Tunnel.Mode != nil {
				c.Tunnel.Mode = *patch.Tunnel.Mode
			}
			if patch.Tunnel.Token != nil {
				tok := strings.TrimSpace(*patch.Tunnel.Token)
				if tok != "configured" {
					c.Tunnel.Token = tok
				}
			}
			if patch.Tunnel.CustomDomain != nil {
				c.Tunnel.CustomDomain = strings.TrimSpace(*patch.Tunnel.CustomDomain)
			}
		}
		if patch.Security != nil && patch.Security.PublicShowcase != nil {
			c.Security.PublicShowcase = *patch.Security.PublicShowcase
		}
		if t := patch.Time; t != nil {
			if t.Zone != nil {
				c.Time.Zone = *t.Zone
			}
			if len(t.NTPServers) > 0 {
				c.Time.NTPServers = t.NTPServers
			}
			if t.RadioStation != nil {
				c.Time.RadioStation = *t.RadioStation
			}
		}
		if patch.Power != nil {
			if p, err := patch.Power.apply(c.Power); err == nil {
				c.Power = p
			}
		}
		if f := patch.Feeds; f != nil {
			if f.TLEHours != nil {
				c.Feeds.TLEHours = *f.TLEHours
			}
			if f.SpaceWeatherMin != nil {
				c.Feeds.SpaceWeatherMin = *f.SpaceWeatherMin
			}
			if f.Hidden != nil {
				c.Feeds.Hidden = f.Hidden
			}
			if f.Capture != nil {
				c.Feeds.Capture = f.Capture
			}
		}
		if rf := patch.Radiofax; rf != nil {
			set(&c.Radiofax.AutoCapture, rf.AutoCapture)
			set(&c.Radiofax.DefaultIOC, rf.DefaultIOC)
			set(&c.Radiofax.DefaultLPM, rf.DefaultLPM)
			set(&c.Radiofax.SaveWAV, rf.SaveWAV)
			set(&c.Radiofax.MaxStorageMB, rf.MaxStorageMB)
			set(&c.Radiofax.YieldToSats, rf.YieldToSats)
			set(&c.Radiofax.ClockCheck, rf.ClockCheck)
			if rf.DisabledStations != nil {
				c.Radiofax.DisabledStations = append([]string{}, rf.DisabledStations...)
			}
		}
		if b := patch.Bulletins; b != nil {
			set(&c.Bulletins.AutoCapture, b.AutoCapture)
			set(&c.Bulletins.NAVTEXEnabled, b.NAVTEXEnabled)
			set(&c.Bulletins.NAVTEXFreqKHz, b.NAVTEXFreqKHz)
			set(&c.Bulletins.RTTYEnabled, b.RTTYEnabled)
			set(&c.Bulletins.CWEnabled, b.CWEnabled)
			set(&c.Bulletins.HFPacketEnabled, b.HFPacketEnabled)
			set(&c.Bulletins.MaxCount, b.MaxCount)
		}
		if g := patch.Grib; g != nil {
			set(&c.Grib.AutoFetchGFS, g.AutoFetchGFS)
			set(&c.Grib.FetchHours, g.FetchHours)
			set(&c.Grib.MaxStorageMB, g.MaxStorageMB)
		}
		if p := patch.Prop; p != nil {
			set(&c.Prop.Enabled, p.Enabled)
			set(&c.Prop.PollMin, p.PollMin)
			set(&c.Prop.UploadEnabled, p.UploadEnabled)
			if p.Callsign != nil {
				c.Prop.Callsign = strings.ToUpper(strings.TrimSpace(*p.Callsign))
			}
			if p.Sources != nil {
				c.Prop.Sources = append([]string{}, p.Sources...)
			}
		}
		if f := patch.FR24; f != nil {
			set(&c.FR24.Enabled, f.Enabled)
			set(&c.FR24.MLAT, f.MLAT)
			set(&c.FR24.BeastPort, f.BeastPort)
			set(&c.FR24.BeastLAN, f.BeastLAN)
			set(&c.FR24.AVRPort, f.AVRPort)
			set(&c.FR24.AllowWebUI, f.AllowWebUI)
			if f.Key != nil && *f.Key != "configured" {
				c.FR24.Key = *f.Key
			}
		}
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if is := s.cfg.Get().Station; math.Hypot(is.Lat-was.Lat, is.Lon-was.Lon) > 0.02 {
		s.st.ForgetRange() // the distances were measured from another place
	}
	fr24Now := s.cfg.Get().FR24
	if fr24Changed && s.x.FR24 != nil {
		s.x.FR24.Wake()
		netChanged := fr24Now.Enabled != fr24Prev.Enabled ||
			fr24Now.BeastLAN != fr24Prev.BeastLAN ||
			fr24Now.BeastPort != fr24Prev.BeastPort ||
			fr24Now.AVRPort != fr24Prev.AVRPort
		if netChanged && !sdrChanged && s.orch.Status().Mode == "adsb" {
			s.orch.Restart()
		}
	}
	if sdrChanged {
		s.orch.Restart()
	}
	if tunnelChanged {
		s.tun.Restart()
	}
	if patch.Station != nil || patch.Feeds != nil || sdrChanged {
		s.sats.Recompute()
	}
	writeJSON(w, http.StatusOK, s.cfg.PublicCopy())
}

func (s *Server) handleSetMode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode string `json:"mode"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if err := s.orch.SetMode(strings.TrimSpace(req.Mode)); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, s.orch.Status())
}

func (s *Server) handlePassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Current string `json:"current"`
		New     string `json:"new"`
		SSH     bool   `json:"ssh"` // use it for SSH and the console as well
	}
	if err := decodeJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if !s.auth.VerifyPassword(req.Current) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "current password is incorrect"})
		return
	}
	if len(req.New) < 8 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "new password must be at least 8 characters"})
		return
	}
	if err := s.cfg.SetPassword(req.New); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	tok := s.auth.IssueToken(7 * 24 * time.Hour)
	s.auth.SetSessionCookie(w, r, tok)
	if req.SSH && !s.demo {
		if err := setRootPassword(s.cfg.DataDir(), req.New); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "The web password is changed, but the SSH password is not: " + err.Error()})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// setRootPassword changes the system password and keeps its hash on the data partition,
// from where init.d/linsder-access restores it at the next start.
func setRootPassword(dataDir, pass string) error {
	if strings.ContainsAny(pass, "\r\n\x00") {
		return errors.New("it must be a single line")
	}
	cmd := exec.Command("chpasswd")
	cmd.Stdin = strings.NewReader("root:" + pass + "\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%v %s", err, strings.TrimSpace(string(out)))
	}
	raw, err := os.ReadFile("/etc/shadow")
	if err != nil {
		return err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if p := strings.SplitN(line, ":", 3); len(p) == 3 && p[0] == "root" {
			return os.WriteFile(filepath.Join(dataDir, "config", "root.shadow"), []byte("root:"+p[1]+"\n"), 0o600)
		}
	}
	return errors.New("no root account")
}

func (s *Server) handleTunnelRestart(w http.ResponseWriter, r *http.Request) {
	s.tun.Restart()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	lines := s.orch.Log.Lines()
	if lines == nil {
		lines = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"lines": lines})
}

func (s *Server) handleReboot(w http.ResponseWriter, r *http.Request)   { s.powerNow(w, "reboot") }
func (s *Server) handleShutdown(w http.ResponseWriter, r *http.Request) { s.powerNow(w, "shutdown") }

func (s *Server) powerNow(w http.ResponseWriter, action string) {
	if s.x.Power == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "power control is not running"})
		return
	}
	if _, err := s.x.Power.Schedule(action, time.Now(), time.Time{}, "user"); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "demo": s.demo})
}

func (s *Server) staticHandler() http.Handler {
	var staticFS fs.FS
	if s.webDir != "" {
		staticFS = os.DirFS(s.webDir)
	} else {
		staticFS = web.SubFS()
	}
	fileServer := http.FileServer(http.FS(staticFS))
	// Embedded files carry no date, so a fingerprint lets browsers keep their copy
	// until a new version is installed. That matters over the remote connection.
	var tagMu sync.Mutex
	tags := map[string]string{}
	etag := func(name string) string {
		tagMu.Lock()
		defer tagMu.Unlock()
		if t, ok := tags[name]; ok && s.webDir == "" {
			return t
		}
		data, err := fs.ReadFile(staticFS, name)
		if err != nil {
			return ""
		}
		sum := sha256.Sum256(data)
		tags[name] = `W/"` + hex.EncodeToString(sum[:8]) + `"`
		return tags[name]
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clean := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if strings.HasPrefix(clean, "api/") || strings.HasPrefix(clean, "media/") {
			http.NotFound(w, r)
			return
		}
		if clean != "" {
			if f, err := staticFS.Open(clean); err == nil {
				fi, statErr := f.Stat()
				_ = f.Close()
				if statErr == nil && !fi.IsDir() {
					w.Header().Set("Cache-Control", "no-cache")
					if t := etag(clean); t != "" {
						w.Header().Set("ETag", t)
					}
					fileServer.ServeHTTP(w, r)
					return
				}
			}
		}
		// Fallback to index.html for SPA routes
		data, err := fs.ReadFile(staticFS, "index.html")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	})
}

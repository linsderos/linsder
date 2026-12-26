package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

// linsder-cli (aliased as `linsder`) is a zero-dependency interactive terminal
// menu & scriptable CLI for Linsder. Talks directly to http://127.0.0.1:80.

type client struct {
	base    string
	token   string
	hc      *http.Client
	in      *bufio.Reader
	noTTY   bool
	welcome bool
	authed  bool
	sigCh   chan os.Signal
	inChild atomic.Bool
}

const (
	cReset  = "\033[0m"
	cBold   = "\033[1m"
	cDim    = "\033[2m"
	cAmber  = "\033[33m"
	cGreen  = "\033[32m"
	cCyan   = "\033[36m"
	cRed    = "\033[31m"
	cBlue   = "\033[34m"
	cInvert = "\033[7m"
	clrScr  = "\033[2J\033[H"
	hideCur = "\033[?25l"
	showCur = "\033[?25h"
)

func (c *client) col(code, s string) string {
	if c.noTTY {
		return s
	}
	return code + s + cReset
}

func (c *client) printExitHint() {
	if !c.noTTY {
		fmt.Print(showCur)
	}
	fmt.Println()
	fmt.Println(c.col(cBold+cAmber, "Returned to shell."))
	fmt.Printf("Reopen menu anytime:  %s   (shortcut: %s)\n", c.col(cBold+cCyan, "linsder"), c.col(cBold+cCyan, "l"))
	fmt.Println(c.col(cDim, "Quick commands: linsder status · linsder fr24 · linsder mode adsb · linsder logs"))
}

func (c *client) req(method, path string, body any, out any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, strings.TrimRight(c.base, "/")+path, r)
	if err != nil {
		return err
	}
	req.Header.Set("X-Linsder", "1")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		var er struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(data, &er)
		if er.Error != "" {
			return fmt.Errorf("%s (HTTP %d)", er.Error, resp.StatusCode)
		}
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

func bar(pct float64, width int) string {
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	filled := int(pct/100*float64(width) + 0.5)
	return "[" + strings.Repeat("█", filled) + strings.Repeat("░", width-filled) + "]"
}

func fmtMB(mb uint64) string {
	if mb >= 1024 {
		return fmt.Sprintf("%.2f GB", float64(mb)/1024)
	}
	return fmt.Sprintf("%d MB", mb)
}

func fmtBytes(b int64) string {
	if b >= 1e9 {
		return fmt.Sprintf("%.2f GB", float64(b)/1e9)
	}
	if b >= 1e6 {
		return fmt.Sprintf("%.1f MB", float64(b)/1e6)
	}
	return fmt.Sprintf("%d KB", b/1024)
}

func (c *client) prompt(label string) (string, error) {
	fmt.Print(label)
	line, err := c.in.ReadString('\n')
	if err != nil {
		if len(line) == 0 {
			return "", errInterrupt
		}
	}
	return strings.TrimSpace(line), nil
}

func (c *client) waitKey(raw bool) keyEvent {
	fmt.Print(c.col(cDim, "\n[r] Refresh · [Enter / b / q] Back · [Ctrl+C] Shell"))
	if raw {
		return readRawKey()
	}
	fmt.Print(": ")
	line, err := c.in.ReadString('\n')
	if err != nil {
		return keyEvent{kind: keyCtrlC}
	}
	s := strings.ToLower(strings.TrimSpace(line))
	switch s {
	case "r":
		return keyEvent{kind: keyRune, ch: 'r'}
	case "q", "b":
		return keyEvent{kind: keyRune, ch: 'q'}
	default:
		return keyEvent{kind: keyEnter}
	}
}

func (c *client) signInInteractive() error {
	pw, err := readSecret("Admin password (hidden): ")
	if err != nil {
		return err
	}
	if pw == "" {
		return errors.New("cancelled")
	}
	var out map[string]any
	if err := c.req("POST", "/api/login", map[string]string{"password": pw}, &out); err != nil {
		return err
	}
	c.authed = true
	return nil
}

func (c *client) ensureAuth() error {
	if c.authed {
		return nil
	}
	var sess struct {
		Authenticated bool `json:"authenticated"`
	}
	if err := c.req("GET", "/api/session", nil, &sess); err == nil && sess.Authenticated {
		c.authed = true
		return nil
	}
	fmt.Println(c.col(cAmber, "Admin sign-in required for this action."))
	return c.signInInteractive()
}

type statusPayload struct {
	Version       string `json:"version"`
	Authenticated bool   `json:"authenticated"`
	Station       struct {
		Name     string  `json:"name"`
		Callsign string  `json:"callsign"`
		Grid     string  `json:"grid"`
		Lat      float64 `json:"lat"`
		Lon      float64 `json:"lon"`
	} `json:"station"`
	Radio struct {
		Mode    string  `json:"mode"`
		Label   string  `json:"label"`
		FreqMHz float64 `json:"freq_mhz"`
		Running bool    `json:"running"`
		Error   string  `json:"error"`
	} `json:"radio"`
	Sys struct {
		CPUPercent  float64 `json:"cpu_percent"`
		TempC       float64 `json:"temp_c"`
		MemUsedMB   uint64  `json:"mem_used_mb"`
		MemTotalMB  uint64  `json:"mem_total_mb"`
		DiskFreeMB  uint64  `json:"disk_free_mb"`
		DiskTotalMB uint64  `json:"disk_total_mb"`
		DiskUsedPct float64 `json:"disk_used_pct"`
		RTLSDRFound bool    `json:"rtlsdr_found"`
		RTLSDRModel string  `json:"rtlsdr_model"`
		LocalIP     string  `json:"local_ip"`
	} `json:"sys"`
	Stats struct {
		TotalSignals int `json:"total_signals"`
		ActiveFlight int `json:"active_flights"`
		SatPasses    int `json:"sat_passes"`
	} `json:"stats"`
}

func (c *client) fetchStatus() (statusPayload, error) {
	var st statusPayload
	err := c.req("GET", "/api/status", nil, &st)
	if err == nil {
		c.authed = st.Authenticated
	}
	return st, err
}

func (c *client) showStatus() error {
	st, err := c.fetchStatus()
	if err != nil {
		return err
	}
	c.renderStatusHeader(st, nil)
	return nil
}

func (c *client) renderStatusHeader(st statusPayload, fr *fr24Status) {
	rxState := c.col(cGreen, "● LIVE")
	if !st.Radio.Running {
		rxState = c.col(cDim, "○ IDLE")
	}
	authTag := c.col(cDim, "○ locked")
	if st.Authenticated {
		authTag = c.col(cGreen, "● admin")
	}
	memPct := 0.0
	if st.Sys.MemTotalMB > 0 {
		memPct = float64(st.Sys.MemUsedMB) / float64(st.Sys.MemTotalMB) * 100
	}
	w := termWidth()
	rule := strings.Repeat("─", w)
	fmt.Printf("%s  %s (%s)  %s\n", c.col(cBold+cAmber, "LINSDER"), st.Station.Name, st.Version, authTag)
	fmt.Println(c.col(cBlue, rule))
	fmt.Printf("  RX      : %s  %s  %.4f MHz  [%s]\n", rxState, st.Radio.Label, st.Radio.FreqMHz, st.Sys.RTLSDRModel)
	if st.Radio.Error != "" {
		fmt.Printf("  Error   : %s\n", c.col(cRed, st.Radio.Error))
	}
	fmt.Printf("  CPU     : %s %5.1f%%   Temp %.1f°C\n", bar(st.Sys.CPUPercent, 16), st.Sys.CPUPercent, st.Sys.TempC)
	fmt.Printf("  RAM     : %s %s / %s\n", bar(memPct, 16), fmtMB(st.Sys.MemUsedMB), fmtMB(st.Sys.MemTotalMB))
	fmt.Printf("  Storage : %s %s free (%.1f%% used)\n", bar(st.Sys.DiskUsedPct, 16), fmtMB(st.Sys.DiskFreeMB), st.Sys.DiskUsedPct)
	fmt.Printf("  Counts  : %d signals · %d aircraft · %d sat passes · IP %s\n", st.Stats.TotalSignals, st.Stats.ActiveFlight, st.Stats.SatPasses, st.Sys.LocalIP)
	if fr != nil {
		var ftxt string
		switch {
		case fr.Connected:
			ftxt = c.col(cGreen, fmt.Sprintf("● Sharing (%s · %d AC)", fr.RadarCode, fr.TrackedAC))
		case fr.Installing:
			ftxt = c.col(cCyan, "≈ Installing official fr24feed…")
		case fr.Enabled:
			if fr.Error != "" {
				ftxt = c.col(cRed, "✕ "+fr.Error)
			} else {
				ftxt = c.col(cAmber, "≈ "+fr.FeedStatus)
			}
		case fr.BeastLAN:
			ftxt = c.col(cCyan, fmt.Sprintf("LAN Beast %s:%d", fr.LocalIP, fr.BeastPort))
		default:
			ftxt = c.col(cDim, "○ Off")
		}
		fmt.Printf("  FR24    : %s\n", ftxt)
	}
}

func (c *client) showActiveSat() error {
	var rx struct {
		Active        bool     `json:"active"`
		Satellite     string   `json:"satellite"`
		Mode          string   `json:"mode"`
		Method        string   `json:"method"`
		FreqMHz       float64  `json:"freq_mhz"`
		Receiving     bool     `json:"receiving"`
		Quality       string   `json:"quality"`
		Message       string   `json:"message"`
		SignalDB      float64  `json:"signal_db"`
		Level         float64  `json:"level"`
		ClippedPct    float64  `json:"clipped_pct"`
		BytesRecorded int64    `json:"bytes_recorded"`
		FramesDecoded int      `json:"frames_decoded"`
		AzDeg         float64  `json:"az_deg"`
		ElDeg         float64  `json:"el_deg"`
		RangeKm       float64  `json:"range_km"`
		DopplerHz     float64  `json:"doppler_hz"`
		Gain          string   `json:"gain"`
		PPM           int      `json:"ppm"`
		Recent        []string `json:"recent"`
	}
	if err := c.req("GET", "/api/passes/active", nil, &rx); err != nil {
		return err
	}
	if !rx.Active {
		fmt.Println(c.col(cDim, "No active satellite capture right now."))
		return nil
	}
	state := c.col(cGreen, "RECEIVING")
	if !rx.Receiving {
		state = c.col(cAmber, strings.ToUpper(rx.Quality))
	}
	fmt.Printf("%s  %s (%s · %.3f MHz)\n", c.col(cBold+cCyan, "ACTIVE SATELLITE"), rx.Satellite, rx.Mode, rx.FreqMHz)
	fmt.Printf("  Status   : %s — %s\n", state, rx.Message)
	fmt.Printf("  Signal   : SNR %+.1f dB | Level %.3f | Clipped %.1f%% | Gain %s | PPM %d\n", rx.SignalDB, rx.Level, rx.ClippedPct, rx.Gain, rx.PPM)
	fmt.Printf("  Look     : El %.1f° · Az %.1f° · Range %.0f km · Doppler %+.2f kHz\n", rx.ElDeg, rx.AzDeg, rx.RangeKm, rx.DopplerHz/1000)
	fmt.Printf("  Progress : %s · %d frames/packets\n", fmtBytes(rx.BytesRecorded), rx.FramesDecoded)
	if len(rx.Recent) > 0 {
		fmt.Println(c.col(cBold, "  Recent:"))
		for i, line := range rx.Recent {
			if i >= 6 {
				break
			}
			fmt.Println("    " + line)
		}
	}
	return nil
}

func (c *client) showActivity() error {
	var rep struct {
		Status struct {
			CPUPercent    float64 `json:"cpu_percent"`
			CPUCores      int     `json:"cpu_cores"`
			CPUFreqMHz    float64 `json:"cpu_freq_mhz"`
			Load1         float64 `json:"load_1"`
			Load5         float64 `json:"load_5"`
			Load15        float64 `json:"load_15"`
			TempC         float64 `json:"temp_c"`
			MemUsedMB     uint64  `json:"mem_used_mb"`
			MemAvailMB    uint64  `json:"mem_avail_mb"`
			MemCachedMB   uint64  `json:"mem_cached_mb"`
			MemTotalMB    uint64  `json:"mem_total_mb"`
			SwapUsedMB    uint64  `json:"swap_used_mb"`
			SwapTotalMB   uint64  `json:"swap_total_mb"`
			DiskFreeMB    uint64  `json:"disk_free_mb"`
			DiskTotalMB   uint64  `json:"disk_total_mb"`
			DiskUsedPct   float64 `json:"disk_used_pct"`
			NetRxKBps     float64 `json:"net_rx_kbps"`
			NetTxKBps     float64 `json:"net_tx_kbps"`
			DiskReadKBps  float64 `json:"disk_read_kbps"`
			DiskWriteKBps float64 `json:"disk_write_kbps"`
			GoHeapMB      float64 `json:"go_heap_mb"`
			GoGoroutines  int     `json:"go_goroutines"`
		} `json:"status"`
		Folders []struct {
			Name  string  `json:"name"`
			Label string  `json:"label"`
			MB    float64 `json:"mb"`
		} `json:"folders"`
		Procs []struct {
			PID   int     `json:"pid"`
			Name  string  `json:"name"`
			RSSMB float64 `json:"rss_mb"`
			CPU   float64 `json:"cpu_pct"`
		} `json:"procs"`
	}
	if err := c.req("GET", "/api/activity", nil, &rep); err != nil {
		return err
	}
	s := rep.Status
	fmt.Println(c.col(cBold+cAmber, "ACTIVITY & USAGE MONITOR"))
	fmt.Printf("  CPU     : %s %.1f%% (%d cores, %.0f MHz, load %.2f/%.2f/%.2f, %.1f°C)\n", bar(s.CPUPercent, 20), s.CPUPercent, s.CPUCores, s.CPUFreqMHz, s.Load1, s.Load5, s.Load15, s.TempC)
	mp := 0.0
	if s.MemTotalMB > 0 {
		mp = float64(s.MemUsedMB) / float64(s.MemTotalMB) * 100
	}
	fmt.Printf("  RAM     : %s %s / %s (avail %s, cache %s)\n", bar(mp, 20), fmtMB(s.MemUsedMB), fmtMB(s.MemTotalMB), fmtMB(s.MemAvailMB), fmtMB(s.MemCachedMB))
	fmt.Printf("  Swap    : %s / %s   Go heap: %.1f MB (%d goroutines)\n", fmtMB(s.SwapUsedMB), fmtMB(s.SwapTotalMB), s.GoHeapMB, s.GoGoroutines)
	fmt.Printf("  Storage : %s %s free of %s (%.1f%% used)\n", bar(s.DiskUsedPct, 20), fmtMB(s.DiskFreeMB), fmtMB(s.DiskTotalMB), s.DiskUsedPct)
	fmt.Printf("  I/O     : Net Rx %.1f / Tx %.1f KB/s · Disk R %.1f / W %.1f KB/s\n", s.NetRxKBps, s.NetTxKBps, s.DiskReadKBps, s.DiskWriteKBps)
	fmt.Println(c.col(cBold, "\n  /data Breakdown:"))
	for _, f := range rep.Folders {
		fmt.Printf("    %-24s %7.1f MB\n", f.Label, f.MB)
	}
	if len(rep.Procs) > 0 {
		fmt.Println(c.col(cBold, "\n  Processes:"))
		for _, p := range rep.Procs {
			fmt.Printf("    PID %-6d %-14s CPU %5.1f%%  RSS %6.1f MB\n", p.PID, p.Name, p.CPU, p.RSSMB)
		}
	}
	return nil
}

func (c *client) showRadiofax() error {
	var rf struct {
		Charts []struct {
			ID      string  `json:"id"`
			Station string  `json:"station"`
			FreqMHz float64 `json:"freq_mhz"`
			Status  string  `json:"status"`
			Width   int     `json:"width"`
			Height  int     `json:"height"`
		} `json:"charts"`
		Progress struct {
			Active  bool    `json:"active"`
			Station string  `json:"station"`
			FreqMHz float64 `json:"freq_mhz"`
			Lines   int     `json:"lines"`
			State   string  `json:"state"`
		} `json:"progress"`
		StorageBytes int64 `json:"storage_bytes"`
		MaxMB        int   `json:"max_mb"`
		Schedule     struct {
			ClockSource string `json:"clock_source"`
			Items       []struct {
				Start   time.Time `json:"start"`
				Kind    string    `json:"kind"`
				Station string    `json:"station"`
				FreqMHz float64   `json:"freq_mhz"`
				Enabled bool      `json:"enabled"`
			} `json:"items"`
		} `json:"schedule"`
	}
	if err := c.req("GET", "/api/radiofax", nil, &rf); err != nil {
		return err
	}
	fmt.Printf("%s  (Archive: %s / %d MB · Clock: %s)\n", c.col(cBold+cAmber, "RADIOFAX & HF SCHEDULE"), fmtBytes(rf.StorageBytes), rf.MaxMB, rf.Schedule.ClockSource)
	if rf.Progress.Active {
		fmt.Printf("  ACTIVE: %s %.4f MHz [%s] %d lines\n", rf.Progress.Station, rf.Progress.FreqMHz, rf.Progress.State, rf.Progress.Lines)
	}
	fmt.Println(c.col(cBold, "  Recent Charts:"))
	for i, ch := range rf.Charts {
		if i >= 6 {
			break
		}
		fmt.Printf("    %-20s %-18s %.4f MHz  %dx%d  [%s]\n", ch.ID, ch.Station, ch.FreqMHz, ch.Width, ch.Height, ch.Status)
	}
	fmt.Println(c.col(cBold, "  Next Scheduled:"))
	for i, it := range rf.Schedule.Items {
		if i >= 8 {
			break
		}
		flag := c.col(cGreen, "ON ")
		if !it.Enabled {
			flag = c.col(cDim, "OFF")
		}
		fmt.Printf("    %s  %s  %-8s %-18s %.4f MHz\n", it.Start.UTC().Format("15:04Z"), flag, it.Kind, it.Station, it.FreqMHz)
	}
	return nil
}

func (c *client) showBulletins() error {
	var b struct {
		Bulletins []struct {
			Mode      string    `json:"mode"`
			FreqMHz   float64   `json:"freq_mhz"`
			Header    string    `json:"header"`
			Category  string    `json:"category"`
			Alert     bool      `json:"alert"`
			Text      string    `json:"text"`
			Timestamp time.Time `json:"timestamp"`
		} `json:"bulletins"`
	}
	if err := c.req("GET", "/api/bulletins?limit=15", nil, &b); err != nil {
		return err
	}
	fmt.Println(c.col(cBold+cAmber, "RECENT BULLETINS (NAVTEX / RTTY / CW)"))
	for _, it := range b.Bulletins {
		tag := strings.ToUpper(it.Mode)
		if it.Alert {
			tag = c.col(cRed, "!"+tag)
		}
		sn := strings.ReplaceAll(it.Text, "\n", " ")
		if len(sn) > 78 {
			sn = sn[:78] + "…"
		}
		fmt.Printf("  %s  %-8s %.4f MHz  %s\n", it.Timestamp.UTC().Format("01-02 15:04Z"), tag, it.FreqMHz, sn)
	}
	return nil
}

func (c *client) showLogs() error {
	var l struct {
		Lines []string `json:"lines"`
	}
	if err := c.req("GET", "/api/logs", nil, &l); err != nil {
		return err
	}
	fmt.Println(c.col(cBold+cAmber, "RECEIVER LOG (LATEST 30 LINES)"))
	start := 0
	if len(l.Lines) > 30 {
		start = len(l.Lines) - 30
	}
	for _, line := range l.Lines[start:] {
		fmt.Println("  " + line)
	}
	return nil
}

type fr24Status struct {
	Supported      bool   `json:"supported"`
	UnsupportedWhy string `json:"unsupported_why"`
	Arch           string `json:"arch"`
	Installed      bool   `json:"installed"`
	Installing     bool   `json:"installing"`
	InstallError   string `json:"install_error"`
	Version        string `json:"version"`
	BinaryPath     string `json:"binary_path"`
	ConfigPath     string `json:"config_path"`
	Enabled        bool   `json:"enabled"`
	Configured     bool   `json:"configured"`
	MLAT           bool   `json:"mlat"`
	BeastLAN       bool   `json:"beast_lan"`
	BeastPort      int    `json:"beast_port"`
	AVRPort        int    `json:"avr_port"`
	Running        bool   `json:"running"`
	Connected      bool   `json:"connected"`
	FeedStatus     string `json:"feed_status"`
	RadarCode      string `json:"radar_code"`
	RxConnected    bool   `json:"rx_connected"`
	TrackedAC      int    `json:"tracked_ac"`
	MLATOk         bool   `json:"mlat_ok"`
	MLATSeen       int    `json:"mlat_seen"`
	Error          string `json:"error"`
	RadioMode      string `json:"radio_mode"`
	ADSBActive     bool   `json:"adsb_active"`
	LocalIP        string `json:"local_ip"`
	ShareURL       string `json:"share_url"`
	DemoMode       bool   `json:"demo_mode"`
}

func (c *client) showFR24() error {
	var s fr24Status
	if err := c.req("GET", "/api/fr24", nil, &s); err != nil {
		return err
	}
	fmt.Println(c.col(cBold+cAmber, "FLIGHTRADAR24 DATA SHARING"))
	mark := func(ok bool) string {
		if ok {
			return c.col(cGreen, "yes")
		}
		return c.col(cDim, "no")
	}
	fmt.Printf("  Supported:  %s (%s)\n", mark(s.Supported), s.Arch)
	fmt.Printf("  Installed:  %s %s\n", mark(s.Installed), s.Version)
	fmt.Printf("  Key saved:  %s\n", mark(s.Configured))
	fmt.Printf("  Enabled:    %s   MLAT: %s\n", mark(s.Enabled), mark(s.MLAT))
	fmt.Printf("  Feed link:  %s", s.FeedStatus)
	if s.RadarCode != "" {
		fmt.Printf(" (%s)", s.RadarCode)
	}
	fmt.Println()
	if s.Running {
		fmt.Printf("  Receiver:   %s   Tracked aircraft: %d\n", mark(s.RxConnected), s.TrackedAC)
		if s.MLATOk {
			fmt.Printf("  MLAT:       %s (%d aircraft seen)\n", c.col(cGreen, "ok"), s.MLATSeen)
		}
	}
	if !s.ADSBActive && (s.Enabled || s.BeastLAN) {
		fmt.Println(c.col(cAmber, "  Note: receiver is on '"+s.RadioMode+"'. Pin mode to 'adsb' for 24/7 sharing."))
	}
	if s.BeastLAN {
		fmt.Printf("  LAN feed:   Beast %s:%d, AVR %s:%d\n", s.LocalIP, s.BeastPort, s.LocalIP, s.AVRPort)
	}
	if s.Error != "" {
		fmt.Println(c.col(cRed, "  Error:      "+s.Error))
	}
	if s.InstallError != "" {
		fmt.Println(c.col(cRed, "  Install:    "+s.InstallError))
	}
	fmt.Println()
	fmt.Println(c.col(cDim, "  Steps: 1) Account: "+s.ShareURL))
	fmt.Println(c.col(cDim, "         2) Install: linsder fr24 install"))
	fmt.Println(c.col(cDim, "         3) Signup:  linsder fr24 signup   (or paste key in Web Settings)"))
	fmt.Println(c.col(cDim, "         4) Enable:  linsder fr24 enable && linsder mode adsb"))
	return nil
}

func (c *client) fr24Install() error {
	var s fr24Status
	if err := c.req("POST", "/api/fr24/install", map[string]any{}, &s); err != nil {
		return err
	}
	fmt.Println("Downloading official fr24feed from repo-feed.flightradar24.com…")
	for i := 0; i < 90; i++ {
		time.Sleep(time.Second)
		if err := c.req("GET", "/api/fr24", nil, &s); err != nil {
			return err
		}
		if !s.Installing {
			if s.InstallError != "" {
				return fmt.Errorf("%s", s.InstallError)
			}
			if s.Installed {
				fmt.Println(c.col(cGreen, "Installed official fr24feed "+s.Version+"."))
				return nil
			}
		}
	}
	return fmt.Errorf("installation is still running; check 'linsder fr24 status'")
}

func (c *client) fr24Signup() error {
	var s fr24Status
	if err := c.req("GET", "/api/fr24", nil, &s); err != nil {
		return err
	}
	if s.DemoMode {
		return fmt.Errorf("demo mode does not run fr24feed signup")
	}
	if !s.Installed {
		if err := c.fr24Install(); err != nil {
			return err
		}
		if err := c.req("GET", "/api/fr24", nil, &s); err != nil {
			return err
		}
	}
	if s.BeastPort == 0 {
		s.BeastPort = 30005
	}
	if err := os.MkdirAll(filepath.Dir(s.ConfigPath), 0o700); err != nil {
		return err
	}
	if _, err := os.Stat(s.ConfigPath); os.IsNotExist(err) {
		_ = os.WriteFile(s.ConfigPath, nil, 0o600)
	}
	fmt.Println(c.col(cBold+cAmber, "\nFlightradar24 official signup wizard"))
	fmt.Println("Use these EXACT answers when fr24feed asks about your receiver:")
	fmt.Printf("  • Step 4.1 Receiver:        %s  (ModeS Beast — DO NOT pick 1, it hangs on dump1090!)\n", c.col(cBold, "4"))
	fmt.Printf("  • Step 4.2 Connection type: %s  (Network connection)\n", c.col(cBold, "1"))
	fmt.Printf("  • Step 4.3A IP / hostname:  %s\n", c.col(cBold, "127.0.0.1"))
	fmt.Printf("  • Step 4.3B Port number:    %s\n", c.col(cBold, strconv.Itoa(s.BeastPort)))
	fmt.Println("  • Step 5.1 / 5.2 RAW / BS:  no  (Linsder handles decoding)")
	fmt.Println("  • Step 1.3 MLAT:            yes (unless feeding MLAT elsewhere)")
	fmt.Println()
	c.inChild.Store(true)
	cmd := exec.Command(s.BinaryPath, "--signup", "--adsb", "--config-file="+s.ConfigPath)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	err := cmd.Run()
	c.inChild.Store(false)
	if err != nil {
		return fmt.Errorf("fr24feed signup ended: %w", err)
	}
	if err := c.req("POST", "/api/fr24/import-key", map[string]any{}, &s); err != nil {
		return fmt.Errorf("could not import sharing key into Linsder: %w", err)
	}
	fmt.Println(c.col(cGreen, "\nSharing key imported into Linsder."))
	fmt.Println("Next: run 'linsder fr24 enable && linsder mode adsb' (or enable in Web Settings).")
	return nil
}

func (c *client) fr24Command(args []string) error {
	sub := "status"
	if len(args) > 0 {
		sub = strings.ToLower(args[0])
	}
	switch sub {
	case "status":
		return c.showFR24()
	case "install":
		return c.fr24Install()
	case "signup":
		return c.fr24Signup()
	case "enable":
		if err := c.req("PUT", "/api/config", map[string]any{"fr24": map[string]any{"enabled": true}}, nil); err != nil {
			return err
		}
		fmt.Println(c.col(cGreen, "Flightradar24 sharing enabled."))
		return nil
	case "disable":
		if err := c.req("PUT", "/api/config", map[string]any{"fr24": map[string]any{"enabled": false}}, nil); err != nil {
			return err
		}
		fmt.Println(c.col(cGreen, "Flightradar24 sharing disabled."))
		return nil
	case "uninstall":
		if err := c.req("POST", "/api/fr24/uninstall", map[string]any{}, nil); err != nil {
			return err
		}
		fmt.Println(c.col(cGreen, "Official fr24feed uninstalled."))
		return nil
	default:
		return fmt.Errorf("usage: linsder fr24 [status|install|signup|enable|disable|uninstall]")
	}
}

type menuItem struct {
	section string
	key     string
	label   string
	hint    string
}

func (c *client) pickMenu(title string, renderHeader func(), items []menuItem, startIdx int) (key string, nextIdx int, interrupted bool) {
	restore, raw := enterRaw()
	defer restore()
	if !c.noTTY {
		fmt.Print(hideCur)
		defer fmt.Print(showCur)
	}
	idx := startIdx
	if idx < 0 || idx >= len(items) {
		idx = 0
	}
	for {
		if !c.noTTY {
			fmt.Print(clrScr)
		}
		if renderHeader != nil {
			renderHeader()
		}
		w := termWidth()
		rule := strings.Repeat("─", w)
		fmt.Println(c.col(cBlue, rule))
		if title != "" {
			fmt.Println(c.col(cBold+cAmber, title))
		}
		lastSec := ""
		for i, it := range items {
			if it.section != "" && it.section != lastSec {
				if lastSec != "" {
					fmt.Println()
				}
				fmt.Println(c.col(cDim+cBold, "  "+it.section))
				lastSec = it.section
			}
			line := fmt.Sprintf(" [%s] %-32s", strings.ToUpper(it.key), it.label)
			if it.hint != "" {
				line += "  " + it.hint
			}
			if raw && i == idx {
				fmt.Println(c.col(cInvert+cAmber, " ▸"+line))
			} else {
				fmt.Printf("   %s %-32s", c.col(cBold+cCyan, "["+it.key+"]"), it.label)
				if it.hint != "" {
					fmt.Printf("  %s", c.col(cDim, it.hint))
				}
				fmt.Println()
			}
		}
		fmt.Println(c.col(cBlue, rule))
		if raw {
			fmt.Println(c.col(cDim, " ↑/↓ or j/k Move · Enter Select · Hotkey · q/Esc Back · Ctrl+C Shell"))
			ev := readRawKey()
			switch ev.kind {
			case keyCtrlC, keyEOF:
				return "ctrlc", idx, true
			case keyUp:
				idx = wrapIndex(idx, -1, len(items))
			case keyDown:
				idx = wrapIndex(idx, 1, len(items))
			case keyEsc:
				return "esc", idx, false
			case keyEnter:
				return items[idx].key, idx, false
			case keyRune:
				ch := strings.ToLower(string(ev.ch))
				switch ch {
				case "k":
					idx = wrapIndex(idx, -1, len(items))
				case "j":
					idx = wrapIndex(idx, 1, len(items))
				default:
					for i, it := range items {
						if strings.ToLower(it.key) == ch {
							return it.key, i, false
						}
					}
				}
			}
			continue
		}
		ans, err := c.prompt("Select: ")
		if err != nil {
			return "ctrlc", idx, true
		}
		ans = strings.ToLower(ans)
		if ans == "" {
			continue
		}
		for i, it := range items {
			if strings.ToLower(it.key) == ans {
				return it.key, i, false
			}
		}
		if ans == "quit" || ans == "exit" {
			return "q", idx, false
		}
	}
}

func (c *client) runScreen(fn func() error) (interrupted bool) {
	for {
		if !c.noTTY {
			fmt.Print(clrScr)
		}
		// Run fn in normal cooked terminal mode so prompts, readSecret, and
		// external interactive wizards (fr24feed --signup) work properly.
		err := fn()
		if err != nil {
			if errors.Is(err, errInterrupt) {
				return true
			}
			fmt.Println(c.col(cRed, "Error: "+err.Error()))
		}
		restore, raw := enterRaw()
		ev := c.waitKey(raw)
		restore()
		switch ev.kind {
		case keyCtrlC, keyEOF:
			return true
		case keyRune:
			if ev.ch == 'r' || ev.ch == 'R' {
				continue
			}
			return false
		default:
			return false
		}
	}
}

func (c *client) withAdmin(fn func() error) error {
	if err := c.ensureAuth(); err != nil {
		return err
	}
	err := fn()
	if err != nil && strings.Contains(err.Error(), "HTTP 401") {
		c.authed = false
		if err := c.signInInteractive(); err != nil {
			return err
		}
		return fn()
	}
	return err
}

func (c *client) setModeMenu() (bool, error) {
	st, _ := c.fetchStatus()
	modes := []struct{ id, desc string }{
		{"auto", "Patrol enabled modes & satellite passes"},
		{"adsb", "1090 MHz aircraft (best for FR24 24/7)"},
		{"acars", "VHF airline text messages"},
		{"aprs", "VHF ham packet radio"},
		{"sat_aprs", "ISS / LEO satellite packet"},
		{"ft8", "HF weak-signal digital"},
		{"js8", "HF keyboard chat (experimental)"},
		{"idle", "Pause receiver"},
	}
	items := make([]menuItem, 0, len(modes)+1)
	start := 0
	for i, m := range modes {
		hint := m.desc
		if st.Radio.Mode == m.id {
			hint = c.col(cGreen, "● active") + "  " + m.desc
			start = i
		}
		items = append(items, menuItem{key: strconv.Itoa(i + 1), label: m.id, hint: hint})
	}
	items = append(items, menuItem{key: "b", label: "Back"})
	k, _, intr := c.pickMenu("SWITCH RECEIVER MODE", nil, items, start)
	if intr {
		return true, nil
	}
	if k == "b" || k == "esc" {
		return false, nil
	}
	n, err := strconv.Atoi(k)
	if err != nil || n < 1 || n > len(modes) {
		return false, nil
	}
	chosen := modes[n-1].id
	return false, c.withAdmin(func() error {
		return c.req("POST", "/api/mode", map[string]string{"mode": chosen}, nil)
	})
}

func (c *client) fr24Menu() (bool, error) {
	idx := 0
	for {
		var statusErr error
		header := func() {
			if err := c.showFR24(); err != nil {
				statusErr = err
				fmt.Println(c.col(cRed, "Status unavailable: "+err.Error()))
			}
			fmt.Println()
		}
		items := []menuItem{
			{key: "i", label: "Install / update official fr24feed", hint: "Downloads from repo-feed.flightradar24.com"},
			{key: "s", label: "Run official signup wizard", hint: "Interactive fr24feed --signup + auto-import"},
			{key: "e", label: "Enable Flightradar24 sharing"},
			{key: "d", label: "Disable Flightradar24 sharing"},
			{key: "a", label: "Switch receiver to ADS-B only", hint: "Recommended for 24/7 feed & MLAT"},
			{key: "u", label: "Uninstall official fr24feed"},
			{key: "r", label: "Refresh status"},
			{key: "b", label: "Back to main menu"},
		}
		k, nextIdx, intr := c.pickMenu("FLIGHTRADAR24 ACTIONS", header, items, idx)
		idx = nextIdx
		if intr {
			return true, nil
		}
		if k == "b" || k == "esc" || k == "q" {
			return false, nil
		}
		if k == "r" {
			continue
		}
		if statusErr != nil && strings.Contains(statusErr.Error(), "HTTP 401") {
			if err := c.signInInteractive(); err != nil {
				if errors.Is(err, errInterrupt) {
					return true, nil
				}
			}
			continue
		}
		intr = c.runScreen(func() error {
			switch k {
			case "i":
				return c.withAdmin(c.fr24Install)
			case "s":
				return c.withAdmin(c.fr24Signup)
			case "e":
				return c.withAdmin(func() error { return c.fr24Command([]string{"enable"}) })
			case "d":
				return c.withAdmin(func() error { return c.fr24Command([]string{"disable"}) })
			case "a":
				return c.withAdmin(func() error {
					if err := c.req("POST", "/api/mode", map[string]string{"mode": "adsb"}, nil); err != nil {
						return err
					}
					fmt.Println(c.col(cGreen, "Switched receiver to ADS-B (1090 MHz)."))
					return nil
				})
			case "u":
				return c.withAdmin(func() error { return c.fr24Command([]string{"uninstall"}) })
			}
			return nil
		})
		if intr {
			return true, nil
		}
	}
}

func (c *client) showWelcome() {
	banner := []string{
		"  _     ___ _   _ ____  ____  _____ ____",
		" | |   |_ _| \\ | / ___||  _ \\| ____|  _ \\",
		" | |    | ||  \\| \\___ \\| | | |  _| | |_) |",
		" | |___ | || |\\  |___) | |_| | |___|  _ <",
		" |_____|___|_| \\_|____/|____/|_____|_| \\_\\",
	}
	for _, l := range banner {
		fmt.Println(c.col(cBold+cAmber, l))
	}
	fmt.Println(c.col(cDim, "  Welcome to Linsder Ground Station · Web + CLI Console"))
	if raw, err := os.ReadFile("/run/linsder-urls"); err == nil {
		if urls := strings.TrimSpace(strings.ReplaceAll(string(raw), "\n", "  ")); urls != "" {
			fmt.Printf("  %s %s\n", c.col(cBold, "Web:"), c.col(cCyan, urls))
		}
	}
	fmt.Println()
}

func (c *client) menu() {
	// Catch SIGINT cleanly when in cooked mode so Ctrl+C always prints the reopen hint.
	signal.Notify(c.sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		for sig := range c.sigCh {
			if sig == os.Interrupt && c.inChild.Load() {
				continue // let child (fr24feed --signup) handle Ctrl+C and return to menu
			}
			_, _ = sttyRun("sane")
			c.printExitHint()
			os.Exit(0)
		}
	}()
	defer signal.Stop(c.sigCh)

	items := []menuItem{
		{section: "MONITOR", key: "1", label: "Active satellite live RX", hint: "SNR, look angles, packets"},
		{section: "MONITOR", key: "2", label: "System Activity & Usage", hint: "CPU, RAM, disk, procs"},
		{section: "MONITOR", key: "3", label: "Receiver logs", hint: "Latest 30 log lines"},
		{section: "HF RADIO & WEATHER", key: "4", label: "Radiofax charts & schedule", hint: "WEFAX archive & 24h plan"},
		{section: "HF RADIO & WEATHER", key: "5", label: "Text bulletins", hint: "NAVTEX / RTTY / CW"},
		{section: "HF RADIO & WEATHER", key: "6", label: "Start Radiofax WEFAX capture"},
		{section: "HF RADIO & WEATHER", key: "7", label: "Start NAVTEX / RTTY / CW listen"},
		{section: "CONTROL & SHARING", key: "8", label: "Switch receiver mode", hint: "Auto patrol, ADS-B, ACARS, …"},
		{section: "CONTROL & SHARING", key: "9", label: "Stop active capture / pass"},
		{section: "CONTROL & SHARING", key: "f", label: "Flightradar24 data sharing", hint: "Official fr24feed setup"},
		{section: "SESSION", key: "l", label: "Sign in (admin)"},
		{section: "SESSION", key: "r", label: "Refresh dashboard"},
		{section: "SESSION", key: "q", label: "Quit to root shell", hint: "Type 'linsder' or 'l' to return"},
	}

	idx := 0
	for {
		header := func() {
			if c.welcome {
				c.showWelcome()
			}
			st, err := c.fetchStatus()
			if err != nil {
				if strings.Contains(err.Error(), "HTTP 401") {
					fmt.Println(c.col(cAmber, "This station is password-locked. Press [l] to sign in."))
				} else {
					fmt.Println(c.col(cRed, "Status unavailable: "+err.Error()))
				}
				return
			}
			var fr fr24Status
			var frPtr *fr24Status
			if c.req("GET", "/api/fr24", nil, &fr) == nil {
				frPtr = &fr
			}
			c.renderStatusHeader(st, frPtr)
		}

		k, nextIdx, intr := c.pickMenu("", header, items, idx)
		idx = nextIdx
		if intr || k == "q" || k == "esc" {
			c.printExitHint()
			return
		}
		if k == "r" {
			continue
		}
		switch k {
		case "1":
			if c.runScreen(c.showActiveSat) {
				c.printExitHint()
				return
			}
		case "2":
			if c.runScreen(c.showActivity) {
				c.printExitHint()
				return
			}
		case "3":
			if c.runScreen(func() error { return c.withAdmin(c.showLogs) }) {
				c.printExitHint()
				return
			}
		case "4":
			if c.runScreen(c.showRadiofax) {
				c.printExitHint()
				return
			}
		case "5":
			if c.runScreen(c.showBulletins) {
				c.printExitHint()
				return
			}
		case "6":
			if c.runScreen(func() error {
				return c.withAdmin(func() error {
					st, err := c.prompt("Station ID [dwd-pinneberg]: ")
					if err != nil {
						return err
					}
					if st == "" {
						st = "dwd-pinneberg"
					}
					fStr, err := c.prompt("Frequency MHz (blank=auto): ")
					if err != nil {
						return err
					}
					f, _ := strconv.ParseFloat(fStr, 64)
					if err := c.req("POST", "/api/radiofax/capture", map[string]any{
						"station_id": st, "freq_mhz": f, "ioc": 576, "lpm": 120, "minutes": 15, "save_wav": true,
					}, nil); err != nil {
						return err
					}
					fmt.Println(c.col(cGreen, "Radiofax capture started."))
					return nil
				})
			}) {
				c.printExitHint()
				return
			}
		case "7":
			if c.runScreen(func() error {
				return c.withAdmin(func() error {
					m, err := c.prompt("Mode (navtex/rtty/cw) [navtex]: ")
					if err != nil {
						return err
					}
					if m == "" {
						m = "navtex"
					}
					fStr, err := c.prompt("Frequency MHz [0.518]: ")
					if err != nil {
						return err
					}
					f, _ := strconv.ParseFloat(fStr, 64)
					if f <= 0 {
						f = 0.518
					}
					if err := c.req("POST", "/api/bulletins/listen", map[string]any{"mode": m, "freq_mhz": f, "minutes": 10}, nil); err != nil {
						return err
					}
					fmt.Println(c.col(cGreen, "Bulletin listener started."))
					return nil
				})
			}) {
				c.printExitHint()
				return
			}
		case "8":
			intrMode, err := c.setModeMenu()
			if intrMode {
				c.printExitHint()
				return
			}
			if err != nil {
				if c.runScreen(func() error { return err }) {
					c.printExitHint()
					return
				}
			}
		case "9":
			if c.runScreen(func() error {
				return c.withAdmin(func() error {
					_ = c.req("POST", "/api/passes/active/stop", map[string]any{}, nil)
					_ = c.req("POST", "/api/radiofax/stop", map[string]any{}, nil)
					_ = c.req("POST", "/api/bulletins/stop", map[string]any{}, nil)
					fmt.Println(c.col(cGreen, "Stop signal sent."))
					return nil
				})
			}) {
				c.printExitHint()
				return
			}
		case "f":
			intrFR, _ := c.fr24Menu()
			if intrFR {
				c.printExitHint()
				return
			}
		case "l":
			if c.runScreen(c.signInInteractive) {
				c.printExitHint()
				return
			}
		}
	}
}

func main() {
	url := flag.String("url", envOr("LINSDER_URL", "http://127.0.0.1:80"), "Linsder station URL")
	pass := flag.String("pass", os.Getenv("LINSDER_PASS"), "Admin password for mutating commands")
	noColor := flag.Bool("no-color", false, "Disable ANSI colors")
	welcome := flag.Bool("welcome", false, "Show the Linsder welcome banner in menu mode")
	flag.Parse()

	jar, _ := cookiejar.New(nil)
	c := &client{
		base:    *url,
		hc:      &http.Client{Timeout: 10 * time.Second, Jar: jar},
		in:      bufio.NewReader(os.Stdin),
		noTTY:   *noColor,
		welcome: *welcome,
		sigCh:   make(chan os.Signal, 1),
	}
	if *pass != "" {
		var r struct {
			OK bool `json:"ok"`
		}
		if err := c.req("POST", "/api/login", map[string]string{"password": *pass}, &r); err != nil {
			fmt.Fprintln(os.Stderr, "login failed:", err)
			os.Exit(1)
		}
		c.authed = true
	}
	args := flag.Args()
	if len(args) == 0 {
		c.menu()
		return
	}
	var err error
	switch args[0] {
	case "status":
		err = c.showStatus()
	case "sat", "active":
		err = c.showActiveSat()
	case "activity":
		err = c.showActivity()
	case "radiofax":
		err = c.showRadiofax()
	case "bulletins":
		err = c.showBulletins()
	case "logs":
		err = c.showLogs()
	case "fr24":
		err = c.fr24Command(args[1:])
	case "mode":
		if len(args) < 2 {
			err = fmt.Errorf("usage: linsder mode <auto|adsb|acars|aprs|sat_aprs|ft8|js8|idle>")
		} else {
			err = c.req("POST", "/api/mode", map[string]string{"mode": args[1]}, nil)
		}
	default:
		fmt.Println("Commands: status | sat | activity | radiofax | bulletins | logs | fr24 [status|install|signup|enable|disable|uninstall] | mode <id>  (no args = interactive menu)")
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

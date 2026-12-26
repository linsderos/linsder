package radio

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/linsderos/linsder/server/internal/config"
	"github.com/linsderos/linsder/server/internal/decoders"
	"github.com/linsderos/linsder/server/internal/dsp"
	"github.com/linsderos/linsder/server/internal/store"
	"github.com/linsderos/linsder/server/internal/sysinfo"
)

// dongleState says whether a receiver is plugged in. Where that is unknown, the tool decides.
func dongleState() (bool, string) {
	if _, found, known := sysinfo.FindReceiver(); found || !known {
		return true, ""
	}
	return false, "No receiver found. Plug an RTL-SDR stick into a USB port"
}

func biasTee(ctx context.Context, on bool) {
	if _, err := exec.LookPath("rtl_biast"); err != nil {
		return
	}
	v := "0"
	if on {
		v = "1"
	}
	c, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_ = exec.CommandContext(c, "rtl_biast", "-b", v).Run()
}

func gainArgs(cfg config.Config, flag string) []string {
	g := strings.TrimSpace(cfg.SDR.Gain)
	if g == "" || g == "auto" {
		return nil
	}
	return []string{flag, g}
}

func ppmArgs(cfg config.Config) []string {
	if cfg.SDR.PPM == 0 {
		return nil
	}
	return []string{"-p", strconv.Itoa(cfg.SDR.PPM)}
}

func hz(mhz float64) string { return strconv.FormatInt(int64(mhz*1e6+0.5), 10) }

// RegisterBuiltin registers every mode that needs no extra packages.
func RegisterBuiltin(o *Orchestrator) {
	o.Register(ModeDef{
		ID: "ft8", Label: "FT8 (HF)", Bins: []string{"rtl_fm", "decode_ft8"}, InPatrol: true, Dongle: true,
		Freq: func(c config.Config, _ map[string]string) float64 { return config.HFBandFreqMHz(c.SDR.HFBand, "ft8") },
		Run:  func(ctx context.Context, e *Env) error { return runHFSlots(ctx, e, "ft8") },
	})
	o.Register(ModeDef{
		ID: "js8", Label: "JS8Call (HF)", Bins: []string{"rtl_fm", "js8decode"}, InPatrol: true, Dongle: true,
		Freq: func(c config.Config, _ map[string]string) float64 { return config.HFBandFreqMHz(c.SDR.HFBand, "js8") },
		Run:  func(ctx context.Context, e *Env) error { return runHFSlots(ctx, e, "js8") },
	})
	o.Register(ModeDef{
		ID: "sat_aprs", Label: "Satellite packet (ISS and others)", Bins: []string{"rtl_fm", "direwolf"}, InPatrol: true, Dongle: true,
		Freq: func(c config.Config, p map[string]string) float64 {
			if f, err := strconv.ParseFloat(p["freq"], 64); err == nil && f > 0 {
				return f // the pass scheduler knows the satellite's own frequency
			}
			return c.SDR.SatAPRSFreqMHz
		},
		Run: func(ctx context.Context, e *Env) error { return runAPRS(ctx, e, "sat_aprs", e.FreqMHz) },
	})
	o.Register(ModeDef{
		ID: "aprs", Label: "APRS (VHF)", Bins: []string{"rtl_fm", "direwolf"}, InPatrol: true, Dongle: true,
		Freq: func(c config.Config, _ map[string]string) float64 { return c.SDR.APRSFreqMHz },
		Run:  func(ctx context.Context, e *Env) error { return runAPRS(ctx, e, "aprs", e.Cfg.SDR.APRSFreqMHz) },
	})
	o.Register(ModeDef{
		ID: "acars", Label: "ACARS (aircraft)", Bins: []string{"acarsdec"}, InPatrol: true, Dongle: true,
		Freq: func(c config.Config, _ map[string]string) float64 {
			if len(c.SDR.ACARSFreqsMHz) > 0 {
				v, _ := strconv.ParseFloat(c.SDR.ACARSFreqsMHz[0], 64)
				return v
			}
			return 131.725
		},
		Run: runACARS,
	})
	o.Register(ModeDef{
		ID: "adsb", Label: "ADS-B (1090 MHz)", Bins: []string{"readsb"}, InPatrol: true, Dongle: true,
		Freq: func(config.Config, map[string]string) float64 { return 1090 },
		Run:  runADSB,
	})
}

func runHFSlots(ctx context.Context, e *Env, mode string) error {
	dial := e.FreqMHz
	args := []string{"-M", "usb", "-f", hz(dial), "-s", "12000", "-E", "dc"}
	args = append(args, gainArgs(e.Cfg, "-g")...)
	args = append(args, ppmArgs(e.Cfg)...)
	args = append(args, "-")
	rtl := Command(ctx, "rtl_fm", args...)
	out, err := rtl.StdoutPipe()
	if err != nil {
		return err
	}
	if err := StderrTo(rtl, e.Log, "rtl_fm"); err != nil {
		return err
	}
	if err := rtl.Start(); err != nil {
		return err
	}
	e.Log.Add(fmt.Sprintf("%s on %.3f MHz", mode, dial))

	tmp := filepath.Join(e.TmpDir, mode)
	decoder := "decode_ft8"
	if mode == "js8" {
		decoder = "js8decode"
	}
	spec := func(b []float64) { e.Spectrum(b, dial, 3) }
	slot := func(path string, start time.Time) {
		defer os.Remove(path)
		dctx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		var buf bytes.Buffer
		cmd := exec.CommandContext(dctx, decoder, path)
		cmd.Stdout = &buf
		if err := cmd.Run(); err != nil && buf.Len() == 0 {
			var ee *exec.ExitError
			if !errors.As(err, &ee) { // exit 1 just means "nothing decoded"
				e.Log.Add(decoder + ": " + err.Error())
			}
			return
		}
		for _, line := range strings.Split(buf.String(), "\n") {
			var ev store.SignalEvent
			var ok bool
			if mode == "ft8" {
				ev, ok = decoders.ParseFT8(line, dial, start.Add(15*time.Second))
			} else {
				ev, ok = decoders.ParseJS8(line, dial, start.Add(15*time.Second))
			}
			if ok {
				e.Store.AddSignal(ev)
			}
		}
	}
	rerr := dsp.ReadSlots(ctx, out, tmp, spec, slot)
	_ = rtl.Wait()
	killGroup(rtl)
	if ctx.Err() != nil {
		return nil
	}
	return fmt.Errorf("rtl_fm stopped: %v", rerr)
}

func runAPRS(ctx context.Context, e *Env, mode string, freq float64) error {
	rate, baud := 24000, "1200"
	if e.Params["baud"] == "9600" { // G3RUH needs the wide, unfiltered discriminator signal
		rate, baud = 48000, "9600"
	}
	args := []string{"-M", "fm", "-f", hz(freq), "-s", strconv.Itoa(rate), "-E", "dc", "-A", "fast"}
	args = append(args, gainArgs(e.Cfg, "-g")...)
	args = append(args, ppmArgs(e.Cfg)...)
	args = append(args, "-")
	rtl := Command(ctx, "rtl_fm", args...)
	rout, err := rtl.StdoutPipe()
	if err != nil {
		return err
	}
	if err := StderrTo(rtl, e.Log, "rtl_fm"); err != nil {
		return err
	}
	dw := Command(ctx, "direwolf", "-c", "/etc/linsder/direwolf.conf", "-B", baud, "-r", strconv.Itoa(rate), "-t", "0", "-q", "hd", "-")
	din, err := dw.StdinPipe()
	if err != nil {
		return err
	}
	dout, err := dw.StdoutPipe()
	if err != nil {
		return err
	}
	if err := StderrTo(dw, e.Log, "direwolf"); err != nil {
		return err
	}
	if err := dw.Start(); err != nil {
		return err
	}
	if err := rtl.Start(); err != nil {
		return err
	}
	e.Log.Add(fmt.Sprintf("%s on %.3f MHz, %s baud", mode, freq, baud))
	go PumpLines(dout, func(line string) {
		if ev, ok := decoders.ParseAPRS(line, mode, freq, time.Now().UTC()); ok {
			if sat := e.Params["sat"]; sat != "" {
				ev.Meta = map[string]string{"satellite": sat}
				ev.Reason = "Heard through " + sat
			}
			e.Store.AddSignal(ev)
		}
	})
	spec := func(b []float64) { e.Spectrum(b, freq, float64(rate)/2000) }
	terr := dsp.Tap(ctx, rout, din, spec)
	_ = din.Close()
	_ = rtl.Wait()
	_ = dw.Wait()
	killGroup(rtl)
	killGroup(dw)
	if ctx.Err() != nil {
		return nil
	}
	return fmt.Errorf("audio chain stopped: %v", terr)
}

// acarsdec-3.7 parses `-g` as dB (multiplies by 10 internally) and `-o 4` as OUTTYPE_JSON.
func runACARS(ctx context.Context, e *Env) error {
	args := []string{"-o", "4"}
	if g := strings.TrimSpace(e.Cfg.SDR.Gain); g != "" && g != "auto" {
		if _, err := strconv.ParseFloat(g, 64); err == nil {
			args = append(args, "-g", g)
		}
	}
	if e.Cfg.SDR.PPM != 0 {
		args = append(args, "-p", strconv.Itoa(e.Cfg.SDR.PPM))
	}
	args = append(args, "-r", "0")
	args = append(args, e.Cfg.SDR.ACARSFreqsMHz...)
	cmd := Command(ctx, "acarsdec", args...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := StderrTo(cmd, e.Log, "acarsdec"); err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	e.Log.Add("acarsdec on " + strings.Join(e.Cfg.SDR.ACARSFreqsMHz, " "))
	PumpLines(out, func(line string) {
		if ev, ok := decoders.ParseACARS(line, time.Now().UTC()); ok {
			e.Store.AddSignal(ev)
		}
	})
	_ = cmd.Wait()
	killGroup(cmd)
	if ctx.Err() != nil {
		return nil
	}
	return errors.New("acarsdec exited")
}

func runADSB(ctx context.Context, e *Env) error {
	dir := "/run/linsder/readsb"
	if err := os.MkdirAll(dir, 0o755); err != nil {
		dir = filepath.Join(e.TmpDir, "readsb")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	gain := "-10"
	if g := strings.TrimSpace(e.Cfg.SDR.Gain); g != "" && g != "auto" {
		gain = g
	}
	args := []string{"--device-type", "rtlsdr", "--gain", gain, "--write-json", dir, "--write-json-every", "1", "--quiet"}
	if e.Cfg.FR24.Enabled || e.Cfg.FR24.BeastLAN {
		bind := "127.0.0.1"
		beastPort := e.Cfg.FR24.BeastPort
		if beastPort < 1024 || beastPort > 65535 {
			beastPort = 30005
		}
		avrPort := 0
		if e.Cfg.FR24.BeastLAN {
			bind = "0.0.0.0"
			avrPort = e.Cfg.FR24.AVRPort
			if avrPort < 1024 || avrPort > 65535 {
				avrPort = 30002
			}
		}
		args = append(args,
			"--net",
			"--net-bind-address", bind,
			"--net-bo-port", strconv.Itoa(beastPort),
			"--net-ro-port", strconv.Itoa(avrPort),
			"--net-sbs-port", "0",
			"--net-ri-port", "0",
			"--net-bi-port", "0",
			"--net-sbs-in-port", "0",
		)
		e.Log.Add(fmt.Sprintf("readsb Beast TCP on %s:%d (AVR port %d)", bind, beastPort, avrPort))
	}
	if st := e.Cfg.Station; st.Located() {
		args = append(args, "--lat", fmt.Sprintf("%.4f", st.Lat), "--lon", fmt.Sprintf("%.4f", st.Lon))
	}
	if e.Cfg.SDR.PPM != 0 {
		args = append(args, "--ppm", strconv.Itoa(e.Cfg.SDR.PPM))
	}
	cmd := Command(ctx, "readsb", args...)
	if err := StderrTo(cmd, e.Log, "readsb"); err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	e.Log.Add("readsb started")
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			<-done
			killGroup(cmd)
			e.Store.SetAircraft(nil)
			return nil
		case err := <-done:
			killGroup(cmd)
			return fmt.Errorf("readsb exited: %v", err)
		case <-tick.C:
			raw, err := os.ReadFile(filepath.Join(dir, "aircraft.json"))
			if err != nil {
				continue
			}
			list, err := decoders.ParseADSB(raw, e.Cfg.Station.Lat, e.Cfg.Station.Lon, time.Now().UTC())
			if err == nil {
				e.Store.SetAircraft(list)
			}
		}
	}
}

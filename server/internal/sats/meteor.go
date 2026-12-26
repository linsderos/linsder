package sats

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/linsderos/linsder/server/internal/astro"
	"github.com/linsderos/linsder/server/internal/config"
	"github.com/linsderos/linsder/server/internal/radio"
	"github.com/linsderos/linsder/server/internal/store"
	"golang.org/x/image/draw"
)

// RegisterMeteor adds the "meteor" mode. It is not part of auto patrol; the scheduler starts it.
func RegisterMeteor(o *radio.Orchestrator, s *Service) {
	o.Register(radio.ModeDef{
		ID: "meteor", Label: "Meteor-M LRPT (weather imagery)", Bins: []string{"rtl_sdr", "satdump"}, Dongle: true,
		Freq: func(c config.Config, _ map[string]string) float64 { return c.SDR.SatDumpFreqMHz },
		Run:  s.runMeteor,
	})
}

func freeMB(path string) uint64 {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0
	}
	return st.Bavail * uint64(st.Bsize) / (1024 * 1024)
}

func (s *Service) runMeteor(ctx context.Context, e *radio.Env) error {
	id := e.Params["pass_id"]
	if id == "" {
		id = fmt.Sprintf("manual-%d", time.Now().Unix())
	}
	sat := e.Params["sat"]
	if sat == "" {
		sat = "METEOR-M2"
	}
	maxEl, _ := strconv.ParseFloat(e.Params["max_el"], 64)
	middle := time.Now().UTC().Add(7 * time.Minute) // time of the pass, to check the picture's own clock
	if v, err := strconv.ParseInt(e.Params["tca"], 10, 64); err == nil && v > 0 {
		middle = time.Unix(v, 0).UTC()
	}
	outDir := filepath.Join(s.dataDir, "satdump", id)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	freq := e.Cfg.SDR.SatDumpFreqMHz
	pass := store.SatPass{ID: id, Satellite: sat, Pipeline: e.Cfg.SDR.SatDumpPipeline, FreqMHz: freq,
		Timestamp: time.Now().UTC(), MaxElevation: maxEl, Status: "live"}
	s.st.UpsertSatPass(pass)

	method := e.Cfg.SDR.SatDumpMethod
	if method != "live" && freeMB(s.dataDir) < 2500 {
		e.Log.Add("less than 2.5 GB free on /data: using live decoding")
		method = "live"
	}
	hz := strconv.FormatInt(int64(freq*1e6), 10)
	secs := 900
	if !e.Until.IsZero() {
		secs = int(time.Until(e.Until).Seconds())
	}

	norad, _ := strconv.Atoi(e.Params["norad"])
	startAt := time.Now().UTC()
	var endsAt *time.Time
	if !e.Until.IsZero() {
		t := e.Until.UTC()
		endsAt = &t
	}
	rx := LiveRX{
		Active: true, PassID: id, Satellite: sat, NORAD: norad, Mode: "meteor",
		Method: method, FreqMHz: freq, StartedAt: &startAt, EndsAt: endsAt,
		Quality: "waiting", Message: "Starting Meteor-M LRPT capture",
	}
	s.fillLook(&rx)
	s.SetActiveRX(rx)
	defer s.ClearActiveRX()

	if method == "live" {
		args := []string{"live", e.Cfg.SDR.SatDumpPipeline, outDir, "--source", "rtlsdr",
			"--samplerate", "1.024e6", "--frequency", freq2(freq), "--timeout", strconv.Itoa(secs)}
		if g := e.Cfg.SDR.Gain; g != "" && g != "auto" {
			args = append(args, "--gain", g)
		}
		extra, env, perr := s.prepareSatdump(outDir, 0)
		if perr != nil {
			e.Log.Add("satdump settings: " + perr.Error())
		}
		cmd := radio.Command(ctx, "satdump", append(args, extra...)...)
		cmd.Env = append(os.Environ(), env...)
		if err := radio.StderrTo(cmd, e.Log, "satdump"); err != nil {
			return err
		}
		out, _ := cmd.StdoutPipe()
		go radio.PumpLines(out, func(l string) {
			e.Log.Add("satdump: " + l)
			parseSatdumpTelemetry(l, &rx)
			s.fillLook(&rx)
			s.appendHist(&rx, rx.SignalDB)
			s.SetActiveRX(rx)
		})
		if err := cmd.Start(); err != nil {
			return err
		}
		_ = cmd.Wait()
		pass.MapQuality, pass.MapNote = s.judgeMap(outDir, middle, 0)
		s.finish(pass, outDir)
		return nil
	}

	rawDir := filepath.Join(s.dataDir, "satdump", "raw")
	_ = os.MkdirAll(rawDir, 0o755)
	raw := filepath.Join(rawDir, id+".cu8")
	args := []string{"-f", hz, "-s", "1024000"}
	if g := e.Cfg.SDR.Gain; g != "" && g != "auto" {
		args = append(args, "-g", g)
	}
	if e.Cfg.SDR.PPM != 0 {
		args = append(args, "-p", strconv.Itoa(e.Cfg.SDR.PPM))
	}
	args = append(args, raw)
	cmd := radio.Command(ctx, "rtl_sdr", args...)
	if err := radio.StderrTo(cmd, e.Log, "rtl_sdr"); err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(1 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				sigDB, lvl, clip, sz, ok := SampleTailSignal(raw, 1024000)
				rx.BytesRecorded = sz
				if ok {
					rx.SignalDB, rx.Level, rx.ClippedPct = sigDB, lvl, clip
					rx.Receiving, rx.Quality, rx.Message = classifyMeteor(sigDB, lvl, clip)
					s.appendHist(&rx, sigDB)
				}
				s.fillLook(&rx)
				s.SetActiveRX(rx)
			}
		}
	}()
	_ = cmd.Wait() // ends at LOS when ctx hits its deadline
	<-done

	// Decode in the background so the dongle is free for the next mode right away.
	go func() {
		s.decodeMu.Lock()
		defer s.decodeMu.Unlock()
		defer os.Remove(raw)
		fi, err := os.Stat(raw)
		if err != nil || fi.Size() < 50*1024*1024 {
			pass.Status, pass.Notes = "failed", "capture was too short"
			s.st.UpsertSatPass(pass)
			return
		}
		pass.Status, pass.Notes = "live", "decoding recorded signal"
		s.st.UpsertSatPass(pass)
		dctx, cancel := context.WithTimeout(s.bg, 90*time.Minute)
		defer cancel()
		// The date is added at decode time, so a queue or a pass around Moscow midnight
		// can move it. Expect the shift that applies now, then check the result.
		shift := moscowDay(time.Now()) - moscowDay(middle)
		s.satdump(dctx, e, []string{e.Cfg.SDR.SatDumpPipeline, "baseband", raw, outDir,
			"--samplerate", "1024000", "--baseband_format", "cu8"}, outDir, shift)
		if d, ok := readDataset(outDir); ok {
			if days, _ := dayError(d.Timestamp, middle); days != shift && days >= -7 && days <= 7 {
				if cadu := findCADU(outDir); cadu != "" {
					e.Log.Add(fmt.Sprintf("picture is dated %+d days: placing the map lines again", days))
					removeProducts(outDir)
					shift = moscowDay(time.Now()) - moscowDay(middle)
					s.satdump(dctx, e, []string{e.Cfg.SDR.SatDumpPipeline, "cadu", cadu, outDir}, outDir, shift)
				}
			}
		}
		pass.MapQuality, pass.MapNote = s.judgeMap(outDir, middle, shift)
		tidy(outDir)
		pass.Notes = ""
		if p, err := Products(outDir); err != nil || len(p) == 0 {
			pass.MapQuality, pass.MapNote = "", ""
			if sig, err := MeasureSignal(raw, 1024000); err == nil {
				pass.Notes = sig.Advice()
				e.Log.Add(fmt.Sprintf("no picture: satellite %.1f dB above the noise, level %.3f, overloaded %.1f%%", sig.BestDB, sig.Level, 100*sig.Clipped))
			}
		}
		s.finish(pass, outDir)
	}()
	return nil
}

// moscowDay counts days in Moscow time (UTC+3), the clock Meteor satellites use.
func moscowDay(t time.Time) int { return int((t.Unix() + 3*3600) / 86400) }

func (s *Service) satdump(ctx context.Context, e *radio.Env, args []string, outDir string, shift int) {
	extra, env, err := s.prepareSatdump(outDir, shift)
	if err != nil {
		e.Log.Add("satdump settings: " + err.Error())
	}
	full := append([]string{"-n", "10", "satdump"}, append(args, extra...)...)
	c := radio.Command(ctx, "nice", full...)
	c.Env = append(os.Environ(), env...)
	note := func(l string) {
		if l = satdumpLine(l); l != "" {
			e.Log.Add("satdump: " + l)
		}
	}
	if out, err := c.StderrPipe(); err == nil {
		go radio.PumpLines(out, note)
	}
	if out, err := c.StdoutPipe(); err == nil {
		go radio.PumpLines(out, note)
	}
	_ = c.Run()
}

func findCADU(dir string) string {
	m, _ := filepath.Glob(filepath.Join(dir, "*.cadu"))
	if len(m) == 0 {
		return ""
	}
	return m[0]
}

// removeProducts clears the pictures of a first try so old map lines cannot stay behind.
func removeProducts(dir string) {
	_ = os.RemoveAll(filepath.Join(dir, "MSU-MR"))
	_ = os.Remove(filepath.Join(dir, "dataset.json"))
}

// tidy drops the big intermediate files of a finished decode.
func tidy(dir string) {
	for _, pat := range []string{"*.soft", "*.cadu"} {
		m, _ := filepath.Glob(filepath.Join(dir, pat))
		for _, f := range m {
			_ = os.Remove(f)
		}
	}
}

func freq2(mhz float64) string { return strconv.FormatFloat(mhz*1e6, 'f', 0, 64) }

// finish scans the output folder and publishes the pass with its images.
func (s *Service) finish(pass store.SatPass, dir string) {
	prods, err := Products(dir)
	if err != nil || len(prods) == 0 {
		pass.Status = "failed"
		if pass.Notes == "" {
			pass.Notes = "no images were produced (weak signal or low pass)"
		}
		s.st.UpsertSatPass(pass)
		return
	}
	c := s.cfg.Get()
	main := PickMain(dir, prods, astro.SunAltAz(pass.Timestamp, c.Station.Lat, c.Station.Lon).Alt < 3)
	thumb := filepath.Join(dir, "thumb.jpg")
	_ = MakeThumb(filepath.Join(dir, main), thumb, 480)
	id := filepath.Base(dir)
	pass.Status = "decoded"
	pass.Products = prods
	pass.ImageURL = "/media/sat/" + id + "/" + main
	if m := mapOf(main, prods); m != "" && pass.MapQuality != "wrong" {
		pass.MapURL = "/media/sat/" + id + "/" + m
	}
	pass.ThumbURL = "/media/sat/" + id + "/thumb.jpg"
	s.st.UpsertSatPass(pass)
}

// Products lists .png/.jpg files below dir (relative paths), without thumb.jpg.
func Products(dir string) ([]string, error) {
	var out []string
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(p))
		if (ext == ".png" || ext == ".jpg" || ext == ".jpeg") && info.Name() != "thumb.jpg" {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}

// mapOf finds the version of a picture with map lines: x.png -> x_map.png.
func mapOf(name string, prods []string) string {
	ext := filepath.Ext(name)
	want := strings.TrimSuffix(name, ext) + "_map" + ext
	for _, p := range prods {
		if p == want {
			return p
		}
	}
	return ""
}

// PickMain prefers the 221 false-colour composite by day and the heat picture at
// night (sunlight channels are black then), then any "rgb" product, then the biggest file.
func PickMain(dir string, prods []string, night bool) string {
	// Corrected pictures have the bend at the edges straightened out.
	keys := []string{"221_false_color_corrected.", "corrected.", "221", "rgb"}
	if night {
		keys = append([]string{"thermal_ir_(uncalibrated)_corrected.", "thermal"}, keys...)
	}
	for _, key := range keys {
		for _, p := range prods {
			if l := strings.ToLower(p); strings.Contains(l, key) && !strings.Contains(l, "_map.") {
				return p
			}
		}
	}
	best, size := prods[0], int64(-1)
	for _, p := range prods {
		if fi, err := os.Stat(filepath.Join(dir, p)); err == nil && fi.Size() > size {
			best, size = p, fi.Size()
		}
	}
	return best
}

// MakeThumb writes a JPEG `width` pixels wide.
func MakeThumb(src, dst string, width int) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return err
	}
	b := img.Bounds()
	if b.Dx() == 0 || b.Dy() == 0 {
		return errors.New("empty image")
	}
	h := b.Dy() * width / b.Dx()
	if h < 1 {
		h = 1
	}
	out := image.NewRGBA(image.Rect(0, 0, width, h))
	draw.ApproxBiLinear.Scale(out, out.Bounds(), img, b, draw.Over, nil)
	o, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer o.Close()
	return jpeg.Encode(o, out, &jpeg.Options{Quality: 82})
}

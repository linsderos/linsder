package demo

import (
	"context"
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/linsderos/linsder/server/internal/clock"
	"github.com/linsderos/linsder/server/internal/config"
	"github.com/linsderos/linsder/server/internal/decoders"
	"github.com/linsderos/linsder/server/internal/radio"
	"github.com/linsderos/linsder/server/internal/sats"
	"github.com/linsderos/linsder/server/internal/spacewx"
	"github.com/linsderos/linsder/server/internal/store"
)

// Run feeds the store with believable synthetic traffic so the UI can be
// developed and checked without a radio. It never runs on the real device.
func Run(ctx context.Context, cfg *config.Manager, st *store.Store, orch *radio.Orchestrator, sc *sats.Service, clk *clock.Service, wx *spacewx.Service, dataDir string) {
	rng := rand.New(rand.NewSource(time.Now().UnixNano()))
	go makeDemoPasses(st, dataDir) // drawing the pictures takes half a minute on a slow computer
	sc.SetDemo(elements, map[string]sats.Heard{
		"RS-44_[V/u]": {Heard: 236, LastHours: 1}, "SO-50_[FM]": {Heard: 110, LastHours: 1}, "ISS_[UHF_Digi]": {Heard: 19, LastHours: 3},
		"SO-131_[V/u_FM]": {Heard: 73, LastHours: 1}, "SONATE-2_[VHF_Digi]": {Heard: 21, LastHours: 5}, "AO-91_[FM]": {Heard: 2, Missed: 14, LastHours: 41},
		"KNACKSAT-2_[VHF_Digi]": {Missed: 2, LastHours: -1},
	})
	wx.Set(demoWeather())
	go clockLoop(ctx, orch, clk)

	go spectrumLoop(ctx, orch, st, rng)
	go aircraftLoop(ctx, cfg, st, rng)
	go signalLoop(ctx, cfg, orch, st, rng)
}

var hfCalls = []string{"G4ABC", "9A2XYZ", "DL1QRP", "EA8ZZ", "JA1NUT", "W1AW", "VK3TZ", "ZS6ABC", "OH2BU", "LU1FAM", "F5NC", "SP9XYZ", "YL2KL", "I2ABC", "PY2XB"}
var grids = []string{"IO91", "JN85", "JO31", "IL18", "PM95", "FN31", "QF22", "KG44", "KP20", "GF05", "KM16", "JO90"}

func pick[T any](r *rand.Rand, s []T) T { return s[r.Intn(len(s))] }

func signalLoop(ctx context.Context, cfg *config.Manager, orch *radio.Orchestrator, st *store.Store, r *rand.Rand) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Duration(1500+r.Intn(3500)) * time.Millisecond):
		}
		c := cfg.Get()
		mode := orch.Status().Mode
		switch mode {
		case "ft8":
			dial := config.HFBandFreqMHz(c.SDR.HFBand, "ft8")
			snr := float64(r.Intn(34) - 24)
			a, b := pick(r, hfCalls), pick(r, hfCalls)
			var text string
			switch r.Intn(5) {
			case 0:
				text = fmt.Sprintf("CQ %s %s", a, pick(r, grids))
			case 1:
				text = fmt.Sprintf("CQ DX %s %s", a, pick(r, grids))
			case 2:
				text = fmt.Sprintf("CQ POTA %s %s", a, pick(r, grids))
			case 3:
				text = fmt.Sprintf("%s %s %+d", b, a, int(snr))
			default:
				text = fmt.Sprintf("%s %s RR73", b, a)
			}
			ev, _ := decoders.ParseFT8(fmt.Sprintf("000000 %+.1f +0.%02d %d ~  %s", snr, r.Intn(90), 300+r.Intn(2400), text), dial, time.Now().UTC())
			st.AddSignal(ev)
		case "js8":
			dial := config.HFBandFreqMHz(c.SDR.HFBand, "js8")
			msgs := []string{"@ALLCALL CQ CQ CQ", "@ALLCALL WX HERE SUNNY 24C", "%s MSG SEE YOU ON 40M TONIGHT", "@HB HEARTBEAT JO22", "@ALLCALL SIGNAL REPORT -12 NEXT SKED 1800Z"}
			m := pick(r, msgs)
			if m[0] == '%' {
				m = fmt.Sprintf(m, pick(r, hfCalls))
			}
			line := fmt.Sprintf("%d 0.%02d %d %s: %s", r.Intn(30)-26, r.Intn(90), 400+r.Intn(2000), pick(r, hfCalls), m)
			if ev, ok := decoders.ParseJS8(line, dial, time.Now().UTC()); ok {
				st.AddSignal(ev)
			}
		case "aprs", "sat_aprs":
			freq := c.SDR.APRSFreqMHz
			if mode == "sat_aprs" {
				freq = c.SDR.SatAPRSFreqMHz
			}
			lat := c.Station.Lat + (r.Float64()-0.5)*1.6
			lon := c.Station.Lon + (r.Float64()-0.5)*2.2
			call := fmt.Sprintf("%s-%d", pick(r, []string{"G4XYZ", "M0ABC", "F4QRP", "PA3ZZ", "WX4TR", "RS0ISS"}), r.Intn(10))
			info := pick(r, []string{">Mobile on 2m", "-Home station, 25W", "_Weather station", "#Digipeater WIDE1-1", "-ARISS crew contact via ISS"})
			p := fmt.Sprintf("%s>APRS,WIDE1-1:!%02d%05.2fN/%03d%05.2fE%s", call,
				int(math.Abs(lat)), (math.Abs(lat)-math.Floor(math.Abs(lat)))*60, int(math.Abs(lon)), (math.Abs(lon)-math.Floor(math.Abs(lon)))*60, info)
			if ev, ok := decoders.ParseAPRS(p, mode, freq, time.Now().UTC()); ok {
				st.AddSignal(ev)
			}
		case "acars":
			now := time.Now().UTC()
			hm := now.Format("1504")
			date := strings.ToUpper(now.Format("02Jan06"))
			msgs := [][2]string{
				{"5Z", "METAR EGLL " + now.Format("02") + "1150Z 18008KT 9999 SCT040 12/04 Q1021"},
				{"5Z", "DEPARTURE DELAY 15 MIN GATE B14"}, {"5Z", "REQUEST CLIMB FL390 TURB AHEAD"},
				{"16", hm + "30,37000," + now.Add(50*time.Minute).Format("1504") + ",  82,N 52.310 W  1.450"},
				{"H1", "ABS001DA_        EGLLEDDF117\r\n 50900   3100" + hm + " 35000-54-265071X20NXW0130170000--"},
				{"H1", "PLF 1 " + date + " " + hm + " G-ABCD BAW1234 EGLL/EDDF BCG59-U000-08E7 L 0900 " + date + "\r\nMSG 3420113 A " + hm + " " + date + " ER I 3 PL\r\nDB LEFT AHRU SENSOR\r\nOC " + hm + " " + date + " : " + hm + " " + date + "\r\nEOR"},
				{"B9", "/EDDF.TI2/024EDDFAABC1"}, {"5U", "EGLL EDDF EHAM-FS"}, {"SA", "0EV" + hm + "05VS/"}, {"Q0", ""}, {"_d", ""},
			}
			m := msgs[r.Intn(len(msgs))]
			plane := [][2]string{{"G-ABCD", "BA1234"}, {"EI-ABC", "FR0551"}, {"D-ABCD", "LH1380"}, {"F-ABCD", "AF2012"}}[r.Intn(4)]
			line := fmt.Sprintf(`{"timestamp":%.3f,"freq":131.725,"level":-%d,"label":%q,"msgno":"M%02dA","tail":"%s","flight":"%s","text":%q}`,
				float64(now.UnixNano())/1e9, 10+r.Intn(20), m[0], r.Intn(100),
				plane[0], plane[1], m[1])
			if ev, ok := decoders.ParseACARS(line, time.Now().UTC()); ok {
				st.AddSignal(ev)
			}
		}
	}
}

func spectrumLoop(ctx context.Context, orch *radio.Orchestrator, st *store.Store, r *rand.Rand) {
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s := orch.Status()
		switch s.Mode {
		case "ft8", "js8", "aprs", "sat_aprs":
		default:
			continue
		}
		bins := make([]float64, 128)
		tones := []int{18, 41, 77, 100}
		for i := range bins {
			bins[i] = -92 + r.Float64()*6
		}
		phase := float64(time.Now().UnixMilli()) / 1000
		for k, c := range tones {
			if math.Sin(phase/3+float64(k)*1.7) > -0.2 {
				for j := -2; j <= 2; j++ {
					if c+j >= 0 && c+j < len(bins) {
						bins[c+j] += 38 - float64(abs(j))*9 + r.Float64()*4
					}
				}
			}
		}
		st.Broadcast(store.SSEMessage{Type: "spectrum", Data: store.SpectrumFrame{
			CenterMHz: s.FreqMHz, SpanKHz: 3, NoiseDB: -89, PeakDB: -50, Bins: bins, Mode: s.Mode, Timestamp: time.Now().UTC(),
		}})
	}
}

func abs(i int) int {
	if i < 0 {
		return -i
	}
	return i
}

type track struct {
	hex, flight string
	lat, lon    float64
	alt         int
	gs, hdg     float64
	squawk      string
	climb       int
	cat         string
}

func aircraftLoop(ctx context.Context, cfg *config.Manager, st *store.Store, r *rand.Rand) {
	c := cfg.Get()
	flights := []string{"BAW5AB", "EZY1432", "AFR2PX", "DLH7YC", "UAE118", "QTR8UZ", "RYR4412", "KLM1AZ", "WZZ3301"}
	var ts []*track
	for i, f := range flights {
		ts = append(ts, &track{
			hex: fmt.Sprintf("400%03x", 0x100+i*37), flight: f,
			lat: c.Station.Lat + (r.Float64()-0.5)*2.4, lon: c.Station.Lon + (r.Float64()-0.5)*3.2,
			alt: 8000 + r.Intn(32000), gs: 280 + r.Float64()*220, hdg: r.Float64() * 360, squawk: "1200", climb: []int{0, 0, 1600, -1400, 0}[i%5], cat: []string{"A3", "A3", "A2", "A5", "A1", "A7"}[i%6],
		})
	}
	ts[2].squawk = "7700"
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		c = cfg.Get()
		var list []store.Aircraft
		for _, a := range ts {
			step := a.gs * 1.852 / 3600 * 2 // km per 2 s
			a.lat += step * math.Cos(a.hdg*math.Pi/180) / 111
			a.lon += step * math.Sin(a.hdg*math.Pi/180) / (111 * math.Cos(a.lat*math.Pi/180))
			d, b := decoders.DistBearing(c.Station.Lat, c.Station.Lon, a.lat, a.lon)
			if d > 220 {
				a.hdg = math.Mod(b+180+r.Float64()*40-20, 360)
			}
			lat, lon := a.lat, a.lon
			list = append(list, store.Aircraft{
				Hex: a.hex, Flight: a.flight, AltFt: a.alt, SpeedKt: a.gs, TrackDeg: a.hdg,
				Lat: &lat, Lon: &lon, Squawk: a.squawk, RSSI: -30 + r.Float64()*10, Messages: 200 + r.Intn(900),
				ClimbFpm: a.climb, NavAltFt: a.alt, Category: a.cat, Via: "adsb_icao",
				DistKm: d, Bearing: b, Emergency: a.squawk == "7700", SeenAt: time.Now().UTC(),
			})
		}
		st.SetAircraft(list)
	}
}

func makeDemoPasses(st *store.Store, dataDir string) {
	if len(st.GetSatPasses()) > 0 {
		return
	}
	specs := []struct {
		id, sat string
		ago     time.Duration
		el      float64
	}{
		{"demo-meteor-a", "METEOR-M2 3", 3 * time.Hour, 61},
		{"demo-meteor-b", "METEOR-M2 4", 9 * time.Hour, 38},
	}
	for i, s := range specs {
		dir := filepath.Join(dataDir, "satdump", s.id)
		_ = os.MkdirAll(dir, 0o755)
		full := filepath.Join(dir, "msu_mr_rgb_221.png")
		thumb := filepath.Join(dir, "thumb.jpg")
		writeCloudPNG(full, 1568, 900, int64(i+7))
		writeMapPNG(full, filepath.Join(dir, "msu_mr_rgb_221_map.png"))
		_ = sats.MakeThumb(full, thumb, 480)
		st.UpsertSatPass(store.SatPass{
			ID: s.id, Satellite: s.sat, Pipeline: "meteor_m2-x_lrpt", FreqMHz: 137.9,
			Timestamp: time.Now().UTC().Add(-s.ago), MaxElevation: s.el, Status: "decoded",
			ImageURL: "/media/sat/" + s.id + "/msu_mr_rgb_221.png", ThumbURL: "/media/sat/" + s.id + "/thumb.jpg",
			Products: []string{"msu_mr_rgb_221.png"}, Notes: "Demo image: generated, not a real pass.",
			MapURL: "/media/sat/" + s.id + "/msu_mr_rgb_221_map.png", MapQuality: []string{"good", "fair"}[i%2], MapNote: "Demo: the lines are invented too",
		})
	}
}

//go:embed elements.txt
var elements string

func demoWeather() spacewx.Data {
	now := time.Now().UTC()
	d := spacewx.Data{Updated: &now, Attempt: &now, KpNow: 2.33, AIndex: 9, SFI: 142, Wind: 412, Bz: -2.1, Bt: 5.4,
		Flare: spacewx.Flare{Now: "B8.1", MaxClass: "M1.2", MaxTime: &now}, Bulletin: "Demo bulletin: solar activity is expected to be low."}
	start := now.Truncate(3 * time.Hour).Add(-48 * time.Hour)
	for i := 0; i < 36; i++ {
		k := 2 + 1.6*math.Sin(float64(i)/4) + 0.7*math.Cos(float64(i))
		if i > 26 && i < 31 {
			k += 2.6
		}
		d.Kp = append(d.Kp, spacewx.KpPoint{T: start.Add(time.Duration(i) * 3 * time.Hour), Kp: math.Round(math.Max(0.3, k)*3) / 3, Forecast: i > 16})
	}
	lv := func(n int, t string) *spacewx.Scale { return &spacewx.Scale{Level: n, Text: t} }
	d.Today = spacewx.ScaleDay{Date: now.Format("2006-01-02"), R: lv(0, "none"), S: lv(0, "none"), G: lv(0, "none")}
	for i := 1; i <= 3; i++ {
		d.Outlook = append(d.Outlook, spacewx.ScaleDay{Date: now.AddDate(0, 0, i).Format("2006-01-02"), G: lv([]int{0, 1, 0}[i-1], []string{"none", "minor", "none"}[i-1]), MinorProb: "35", MajorProb: "5", SProb: "1"})
	}
	d.Alerts = []spacewx.Alert{{T: now.Add(-5 * time.Hour), Kind: "warning", Title: "Geomagnetic K-index of 4 expected (demo)", Text: "Demo text"}}
	d.Bands, d.Summary = spacewx.Estimate(d.SFI, d.KpNow, d.Today.R)
	return d
}

// clockLoop invents what the radio clock would hear.
func clockLoop(ctx context.Context, orch *radio.Orchestrator, clk *clock.Service) {
	var began time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
		if orch.Status().Mode != "timesig" {
			if !began.IsZero() {
				if r := clk.Status().Radio; r != nil {
					clk.SetRadio(*r, false)
				}
				began = time.Time{}
			}
			continue
		}
		if began.IsZero() {
			began = time.Now().UTC()
		}
		sec := int(time.Since(began).Seconds())
		tick, off := 38.0, -7.0
		r := clock.RadioResult{Station: "rwm-9996", Name: "RWM", FreqMHz: 9.996, Started: began, Updated: time.Now().UTC(), Seconds: sec, Carrier: sec > 5,
			CarrierDB: 41, OffsetHz: -3.1, PPM: 0.31, Error: 40, PathMs: 6.2, Expect: "one pulse per second", Message: "Demo: listening"}
		for i := 0; i < 100; i++ {
			v := 0.12 + 0.08*math.Sin(float64(i*7))
			if i >= 4 && i < 14 {
				v = 0.9 + 0.06*math.Sin(float64(i*3))
			}
			r.Profile = append(r.Profile, v)
		}
		if sec > 8 {
			r.Ticks, r.TickSNR, r.TickMs, r.OffsetMs, r.Message = true, 24, &tick, &off, "Demo: the radio seconds agree with this computer"
		}
		clk.SetRadio(r, true)
	}
}

// writeMapPNG adds invented border lines to a demo picture.
func writeMapPNG(from, to string) {
	f, err := os.Open(from)
	if err != nil {
		return
	}
	src, err := png.Decode(f)
	_ = f.Close()
	if err != nil {
		return
	}
	b := src.Bounds()
	img := image.NewRGBA(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			img.Set(x, y, src.At(x, y))
		}
	}
	for x := 0.0; x < float64(b.Dx()); x += 0.25 {
		y := float64(b.Dy())/2 + 160*math.Sin(x/170) + 60*math.Sin(x/47)
		for k := 0; k < 3; k++ {
			img.Set(int(x), int(y)+k, color.RGBA{64, 255, 115, 255})
			img.Set(int(x), int(y*0.6)+k, color.RGBA{255, 217, 64, 255})
		}
	}
	if o, err := os.Create(to); err == nil {
		_ = png.Encode(o, img)
		_ = o.Close()
	}
}

// writeCloudPNG draws a tinted swath with soft cloud-like noise.
func writeCloudPNG(path string, w, h int, seed int64) {
	r := rand.New(rand.NewSource(seed))
	type pt struct{ x, y, rad, a float64 }
	var blobs []pt
	for i := 0; i < 260; i++ {
		blobs = append(blobs, pt{r.Float64() * float64(w), r.Float64() * float64(h), 20 + r.Float64()*120, 0.15 + r.Float64()*0.5})
	}
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			land := 0.5 + 0.5*math.Sin(float64(x)/190+float64(seed))*math.Cos(float64(y)/140)
			cr, cg, cb := 0.09+0.10*land, 0.20+0.18*land, 0.36-0.12*land
			var cloud float64
			for _, b := range blobs {
				dx, dy := float64(x)-b.x, float64(y)-b.y
				if dx > b.rad || dx < -b.rad || dy > b.rad || dy < -b.rad {
					continue
				}
				d := (dx*dx + dy*dy) / (b.rad * b.rad)
				if d < 1 {
					cloud += b.a * (1 - d)
				}
			}
			if cloud > 1 {
				cloud = 1
			}
			cr, cg, cb = cr+(0.93-cr)*cloud, cg+(0.95-cg)*cloud, cb+(0.97-cb)*cloud
			img.Set(x, y, color.RGBA{uint8(cr * 255), uint8(cg * 255), uint8(cb * 255), 255})
		}
	}
	if f, err := os.Create(path); err == nil {
		_ = png.Encode(f, img)
		_ = f.Close()
	}
}

package main

import (
	"context"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
	_ "time/tzdata" // the USB system has no time zone files

	"github.com/linsderos/linsder/server/internal/api"
	"github.com/linsderos/linsder/server/internal/auth"
	"github.com/linsderos/linsder/server/internal/bulletins"
	"github.com/linsderos/linsder/server/internal/clock"
	"github.com/linsderos/linsder/server/internal/config"
	"github.com/linsderos/linsder/server/internal/demo"
	"github.com/linsderos/linsder/server/internal/fr24"
	"github.com/linsderos/linsder/server/internal/grib"
	"github.com/linsderos/linsder/server/internal/power"
	"github.com/linsderos/linsder/server/internal/prop"
	"github.com/linsderos/linsder/server/internal/radio"
	"github.com/linsderos/linsder/server/internal/radiofax"
	"github.com/linsderos/linsder/server/internal/sats"
	"github.com/linsderos/linsder/server/internal/spacewx"
	"github.com/linsderos/linsder/server/internal/store"
	"github.com/linsderos/linsder/server/internal/tunnel"
)

func main() {
	dataDir := flag.String("data", "/data", "persistent data directory")
	listen := flag.String("listen", ":80", "HTTP listen address")
	webDir := flag.String("web", "", "optional override directory for static web assets")
	demoMode := flag.Bool("demo", false, "run with simulated SDR data (for development)")
	flag.Parse()

	log.SetOutput(os.Stdout)
	log.SetFlags(log.LstdFlags | log.LUTC)

	if err := os.MkdirAll(*dataDir, 0o755); err != nil {
		log.Fatalf("cannot create data dir %s: %v", *dataDir, err)
	}

	tmpDir := "/tmp/linsder"
	if runtime.GOOS != "linux" {
		tmpDir = filepath.Join(os.TempDir(), "linsder")
	}
	_ = os.MkdirAll(tmpDir, 0o755)

	_, port, err := net.SplitHostPort(*listen)
	if err != nil || port == "" {
		port = "80"
	}

	if *demoMode && os.Getenv("LINSDER_INITIAL_PASSWORD") == "" {
		_ = os.Setenv("LINSDER_INITIAL_PASSWORD", "demo")
	}
	cfg, err := config.NewManager(*dataDir)
	if err != nil {
		log.Fatalf("config init failed: %v", err)
	}
	if *demoMode && !cfg.Get().Station.Located() { // the Royal Observatory in Greenwich
		_ = cfg.Update(func(c *config.Config) {
			c.Station.Lat, c.Station.Lon, c.Station.Grid, c.Security.PublicShowcase = 51.4779, -0.0015, "IO91xl", true
		})
	}
	st, err := store.New(*dataDir)
	if err != nil {
		log.Fatalf("store init failed: %v", err)
	}
	authSvc := auth.NewService(cfg)
	orch := radio.New(cfg, st, *demoMode, tmpDir)
	radio.RegisterBuiltin(orch)
	satSvc := sats.New(cfg, st, orch, *dataDir, *demoMode)
	sats.RegisterMeteor(orch, satSvc)
	tun := tunnel.New(cfg, orch.Log, port)
	clk := clock.New(cfg, *demoMode)
	clock.Register(orch, clk)
	wx := spacewx.New(*dataDir, orch.Log.Add)
	bulSvc := bulletins.New(cfg, st, orch, *dataDir)
	bulletins.Register(orch, bulSvc)
	gribSvc := grib.New(cfg, st, *dataDir, *demoMode, orch.Log.Add)
	grib.RegisterPacket(orch)
	propSvc := prop.New(cfg, st)
	faxSvc := radiofax.New(cfg, st, orch, *dataDir, *demoMode, radiofax.SchedulerDeps{
		Bands:     func() []spacewx.Band { return wx.Get().Bands },
		ClockSane: sats.ClockSane,
		NTPSynced: func() bool { return clk.Status().Chrony.Synced },
		RadioClock: func(stID string, mins int) error {
			if stID == "" {
				stID = "rwm-9996"
			}
			orch.Preempt("timesig", time.Now().Add(time.Duration(mins)*time.Minute), map[string]string{"station": stID})
			return nil
		},
		Bulletin: func(mode string, freqMHz float64, mins int, label string) error {
			return bulSvc.Listen(bulletins.ListenReq{Mode: mode, FreqMHz: freqMHz, Minutes: mins, Label: label})
		},
		SatSoon: func(within time.Duration) bool {
			now := time.Now()
			for _, p := range satSvc.Upcoming() {
				if p.Capture && p.AOS.Before(now.Add(within)) && p.LOS.After(now) {
					return true
				}
			}
			return false
		},
	})
	radiofax.Register(orch, faxSvc)
	var apiSrv *api.Server
	fr24Mgr := fr24.New(cfg, orch.Log, *dataDir, tmpDir, *demoMode,
		func() string { return orch.Status().Mode },
		func() (string, bool) {
			if apiSrv == nil {
				return "", true
			}
			return apiSrv.HostInfo()
		},
		func(s fr24.Status) { st.Broadcast(store.SSEMessage{Type: "fr24", Data: s}) },
	)
	pow := power.New(*dataDir, *demoMode, power.Deps{
		Config:  func() config.PowerConfig { return cfg.Get().Power },
		Zone:    func() *time.Location { return stationZone(cfg.Get().Time.Zone) },
		Busy:    func() string { return recording(orch, st) },
		Passes:  func() []power.Pass { return plannedPasses(cfg, satSvc) },
		Hold:    orch.Hold,
		Mode:    func() string { return orch.Status().Mode },
		Running: func() bool { return orch.Status().Running },
		Sane:    sats.ClockSane,
		Changed: func() { st.Broadcast(store.SSEMessage{Type: "status", Data: apiSrv.BuildStatus(false)}) },
		Log:     orch.Log.Add,
	})
	apiSrv = api.NewServer(cfg, st, authSvc, orch, satSvc, tun, api.Extras{
		Clock: clk, Weather: wx, Power: pow, Radiofax: faxSvc, Bulletins: bulSvc, Grib: gribSvc, Prop: propSvc, FR24: fr24Mgr,
	}, *dataDir, *webDir, *demoMode)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go orch.Run(ctx)
	go satSvc.Run(ctx)
	go satSvc.TrackSatAPRS(ctx)
	go clk.Run(ctx)
	go faxSvc.Run(ctx)
	go fr24Mgr.Run(ctx)
	powerDone := make(chan struct{})
	go func() { pow.Run(ctx); close(powerDone) }()
	if !*demoMode {
		go tun.Run(ctx)
		go wx.Run(ctx, func() time.Duration { return time.Duration(cfg.Get().Feeds.SpaceWeatherMin) * time.Minute },
			func() bool { return sats.ClockSane(time.Now()) },
			func() { st.Broadcast(store.SSEMessage{Type: "spacewx", Data: map[string]bool{"ok": true}}) })
	} else {
		demo.Run(ctx, cfg, st, orch, satSvc, clk, wx, faxSvc, bulSvc, gribSvc, propSvc, *dataDir)
		log.Println("linsderd running in DEMO mode (simulated SDR traffic)")
	}

	go func() {
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				apiSrv.RefreshSysInfo()
				st.Broadcast(store.SSEMessage{Type: "status", Data: apiSrv.BuildStatus(false)})
			}
		}
	}()

	httpSrv := &http.Server{
		Addr:              *listen,
		Handler:           apiSrv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("linsderd listening on %s (data=%s, demo=%v)", *listen, *dataDir, *demoMode)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http server error: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("shutting down linsderd...")
	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutCtx)
	st.Flush()
	select { // it saves the battery history
	case <-powerDone:
	case <-shutCtx.Done():
	}
}

func stationZone(name string) *time.Location {
	if l, err := time.LoadLocation(name); err == nil {
		return l
	}
	return time.UTC
}

// recording names the satellite or HF broadcast work that sleep or shutdown would destroy.
func recording(orch *radio.Orchestrator, st *store.Store) string {
	if orch.Busy() {
		m := orch.Status().Mode
		if m == "radiofax" {
			return "A radiofax chart is being captured"
		}
		if m == "navtex" || m == "rtty" || m == "cw" || m == "hf_packet" {
			return "An HF data broadcast is being captured"
		}
		return "A satellite pass is being received"
	}
	for _, p := range st.GetSatPasses() {
		if p.Status == "live" && time.Since(p.Timestamp).Abs() < 2*time.Hour {
			return "The picture from " + p.Satellite + " is being decoded"
		}
	}
	return ""
}

// plannedPasses lists the passes the station is going to record. Outside the patrol
// it records none.
func plannedPasses(cfg *config.Manager, sv *sats.Service) (out []power.Pass) {
	if c := cfg.Get(); !c.SDR.SatSchedulerEnabled || c.SDR.Mode != "auto" {
		return nil
	}
	for _, p := range sv.Upcoming() {
		if p.Capture && p.LOS.After(time.Now()) {
			out = append(out, power.Pass{Name: p.Sat, Start: p.AOS, End: p.LOS})
		}
	}
	return out
}

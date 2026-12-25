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

	"github.com/nanobiolog/linsder-os/server/internal/api"
	"github.com/nanobiolog/linsder-os/server/internal/auth"
	"github.com/nanobiolog/linsder-os/server/internal/clock"
	"github.com/nanobiolog/linsder-os/server/internal/config"
	"github.com/nanobiolog/linsder-os/server/internal/demo"
	"github.com/nanobiolog/linsder-os/server/internal/power"
	"github.com/nanobiolog/linsder-os/server/internal/radio"
	"github.com/nanobiolog/linsder-os/server/internal/sats"
	"github.com/nanobiolog/linsder-os/server/internal/spacewx"
	"github.com/nanobiolog/linsder-os/server/internal/store"
	"github.com/nanobiolog/linsder-os/server/internal/tunnel"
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
	var apiSrv *api.Server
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
	apiSrv = api.NewServer(cfg, st, authSvc, orch, satSvc, tun, api.Extras{Clock: clk, Weather: wx, Power: pow}, *dataDir, *webDir, *demoMode)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go orch.Run(ctx)
	go satSvc.Run(ctx)
	go clk.Run(ctx)
	powerDone := make(chan struct{})
	go func() { pow.Run(ctx); close(powerDone) }()
	if !*demoMode {
		go tun.Run(ctx)
		go wx.Run(ctx, func() time.Duration { return time.Duration(cfg.Get().Feeds.SpaceWeatherMin) * time.Minute },
			func() bool { return sats.ClockSane(time.Now()) },
			func() { st.Broadcast(store.SSEMessage{Type: "spacewx", Data: map[string]bool{"ok": true}}) })
	} else {
		demo.Run(ctx, cfg, st, orch, satSvc, clk, wx, *dataDir)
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

// recording names the satellite work that sleep or shutdown would destroy.
func recording(orch *radio.Orchestrator, st *store.Store) string {
	if orch.Busy() {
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

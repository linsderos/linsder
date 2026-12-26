package radiofax

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/linsderos/linsder/server/internal/config"
	"github.com/linsderos/linsder/server/internal/radio"
	"github.com/linsderos/linsder/server/internal/spacewx"
	"github.com/linsderos/linsder/server/internal/store"
)

func TestPickBestFreqAndNearest(t *testing.T) {
	bands := []spacewx.Band{
		{Name: "80m", Day: "poor", Night: "good"},
		{Name: "40m", Day: "good", Night: "good"},
		{Name: "20m", Day: "good", Night: "poor"},
	}
	noon := time.Date(2026, 6, 21, 12, 0, 0, 0, time.UTC)
	mid := time.Date(2026, 6, 21, 0, 0, 0, 0, time.UTC)
	dwd := Stations[0]

	dayF, _ := PickBestFreq(dwd.FreqsMHz, noon, 51.5, 0.0, dwd.Lat, dwd.Lon, bands)
	nightF, _ := PickBestFreq(dwd.FreqsMHz, mid, 51.5, 0.0, dwd.Lat, dwd.Lon, bands)
	if dayF < 7.0 {
		t.Errorf("expected higher daytime freq, got %v", dayF)
	}
	if nightF > 8.0 {
		t.Errorf("expected lower nighttime freq, got %v", nightF)
	}
	near := NearestStations(51.5, -0.2, 2)
	if len(near) != 2 || near[0].ID != "gya-northwood" {
		t.Errorf("expected Northwood nearest to London, got %+v", near)
	}
}

func TestRenderReprocessAndPrune(t *testing.T) {
	if _, err := exec.LookPath("wefaxdecode"); err != nil {
		t.Skip("wefaxdecode not on PATH")
	}
	dir := t.TempDir()
	cfg, _ := config.NewManager(dir)
	st, _ := store.New(dir)
	orch := radio.New(cfg, st, true, dir)
	svc := New(cfg, st, orch, dir, true, SchedulerDeps{})

	// Synthetic raw.u8: 30 lines at 6000 Hz, 120 LPM (3000 samples/line = 90000 bytes).
	id := "test-chart-1"
	cdir := filepath.Join(dir, "radiofax", id)
	_ = os.MkdirAll(cdir, 0o755)
	raw := make([]byte, 3000*30)
	for y := 0; y < 30; y++ {
		for x := 0; x < 3000; x++ {
			v := byte(240)
			if x > 450 && x < 510 {
				v = 10
			}
			raw[y*3000+x] = v
		}
	}
	_ = os.WriteFile(filepath.Join(cdir, "raw.u8"), raw, 0o644)
	svc.AddDemo(Chart{
		ID: id, Station: "Test", FreqMHz: 7.880, StartedAt: time.Now().UTC(),
		Status: "decoded", RawRate: 6000, HasRaw: true,
		Params: RenderParams{IOC: 576, LPM: 120, Contrast: 1.0},
	})
	ch, err := svc.Reprocess(context.Background(), id, RenderParams{IOC: 576, LPM: 120, SlantPPM: 0, ShiftPct: 10, Invert: true, Contrast: 1.2})
	if err != nil {
		t.Fatalf("reprocess failed: %v", err)
	}
	if ch.Width != 1809 || ch.Height < 25 {
		t.Fatalf("unexpected rendered dimensions: %dx%d", ch.Width, ch.Height)
	}
	if _, err := os.Stat(filepath.Join(cdir, "chart.png")); err != nil {
		t.Fatal("chart.png missing")
	}
	if _, err := os.Stat(filepath.Join(cdir, "thumb.jpg")); err != nil {
		t.Fatal("thumb.jpg missing")
	}
	if err := svc.Delete("../escape"); err == nil {
		t.Fatal("expected traversal delete rejection")
	}
	if err := svc.Delete(id); err != nil {
		t.Fatalf("delete failed: %v", err)
	}
	if len(svc.List()) != 0 {
		t.Fatal("chart still present after delete")
	}
}

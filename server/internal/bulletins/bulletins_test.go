package bulletins

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/linsderos/linsder/server/internal/config"
	"github.com/linsderos/linsder/server/internal/radio"
	"github.com/linsderos/linsder/server/internal/store"
)

func TestBulletinsArchiveAndCategory(t *testing.T) {
	cat, alert := NAVTEXCategory("IA42")
	if !alert || cat != "Navigational warning" {
		t.Fatalf("unexpected category: %q alert=%v", cat, alert)
	}
	dir := t.TempDir()
	cfg, _ := config.NewManager(dir)
	st, _ := store.New(dir)
	orch := radio.New(cfg, st, true, dir)
	svc := New(cfg, st, orch, dir)

	b := svc.Add(Bulletin{Mode: "navtex", FreqMHz: 0.518, Header: "IB19", Text: "GALE FORCE 8 DEVELOPING"})
	svc.Add(Bulletin{Mode: "rtty", FreqMHz: 7.646, Label: "DWD", Text: "WIND 20KT SW"})

	if len(svc.List("navtex", "gale", 10)) != 1 {
		t.Fatal("filter failed")
	}
	if !b.Alert {
		t.Fatal("expected meteorological warning alert flag")
	}
	if _, err := os.Stat(filepath.Join(dir, "db", "bulletins.jsonl")); err != nil {
		t.Fatal("bulletins.jsonl missing")
	}
	if err := svc.Delete(b.ID); err != nil {
		t.Fatalf("delete failed: %v", err)
	}
	if len(svc.List("all", "", 10)) != 1 {
		t.Fatal("expected 1 bulletin remaining")
	}
}

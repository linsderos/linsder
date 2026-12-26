package grib

import (
	"encoding/binary"
	"os"
	"testing"

	"github.com/linsderos/linsder/server/internal/config"
	"github.com/linsderos/linsder/server/internal/store"
)

func TestInspectGRIB1AndGRIB2(t *testing.T) {
	// Synthetic minimal GRIB2 message (Sec 0 + Sec 1 + 7777).
	msg := make([]byte, 40)
	copy(msg[0:4], "GRIB")
	msg[6] = 0 // meteorological products
	msg[7] = 2 // edition 2
	binary.BigEndian.PutUint64(msg[8:16], uint64(len(msg)))
	binary.BigEndian.PutUint32(msg[16:20], 20)
	msg[20] = 1
	binary.BigEndian.PutUint16(msg[21:23], 7) // NOAA/NCEP
	binary.BigEndian.PutUint16(msg[28:30], 2026)
	msg[30], msg[31], msg[32], msg[33] = 12, 26, 12, 0
	copy(msg[36:40], "7777")

	m := Inspect("gfs.grb2", msg)
	if m.Kind != "grib2" || m.CenterID != 7 || m.Messages != 1 || m.RefTime == nil || m.RefTime.Year() != 2026 {
		t.Fatalf("unexpected GRIB2 meta: %+v", m)
	}
	tm := Inspect("forecast.txt", []byte("GALE WARNING AREA BISCAY\nSW 40KT"))
	if tm.Kind != "text" || tm.Summary != "GALE WARNING AREA BISCAY" {
		t.Fatalf("unexpected text meta: %+v", tm)
	}
}

func TestVaultValidationAndDelete(t *testing.T) {
	dir := t.TempDir()
	cfg, _ := config.NewManager(dir)
	st, _ := store.New(dir)
	svc := New(cfg, st, dir, true, nil)

	if _, err := svc.Save("bad.exe", "upload", []byte("nope")); err == nil {
		t.Fatal("expected extension rejection")
	}
	e, err := svc.Save("../evil.txt", "upload", []byte("HELLO WINLINK"))
	if err != nil {
		t.Fatalf("save failed: %v", err)
	}
	if e.Filename != "evil.txt" {
		t.Fatalf("filename not sanitized: %q", e.Filename)
	}
	_, p, err := svc.FilePath(e.ID)
	if err != nil {
		t.Fatalf("filepath failed: %v", err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatal("stored file missing")
	}
	if err := svc.Delete(e.ID); err != nil {
		t.Fatalf("delete failed: %v", err)
	}
}

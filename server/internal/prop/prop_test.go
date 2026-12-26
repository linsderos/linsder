package prop

import (
	"strings"
	"testing"
	"time"

	"github.com/linsderos/linsder/server/internal/config"
)

func TestParsers(t *testing.T) {
	wspr := `{"data":[{"time":"2026-12-26 12:00:00","frequency":14097100,"snr":-12,"tx_sign":"G4ABC","rx_sign":"DL1XYZ","tx_loc":"IO91"}]}`
	sp, err := parseWSPRLive(strings.NewReader(wspr))
	if err != nil || len(sp) != 1 || sp[0].Band != "20m" || sp[0].Sender != "G4ABC" {
		t.Fatalf("wspr parse failed: %v %+v", err, sp)
	}
	psk := `<receptionReports><receptionReport senderCallsign="F4ABC" receiverCallsign="M0XYZ" frequency="7074500" mode="FT8" sNR="-8" senderLocator="JN18" flowStartSeconds="1766750400"/></receptionReports>`
	pp, err := parsePSKReporterXML(strings.NewReader(psk))
	if err != nil || len(pp) != 1 || pp[0].Band != "40m" || pp[0].Mode != "FT8" {
		t.Fatalf("psk parse failed: %v %+v", err, pp)
	}
	rbn, ok := parseRBNLine("DX de W3LPL-#:   14025.1  EA8ZZ        CW    18 dB  22 WPM  CQ      1201Z", time.Now())
	if !ok || rbn.Band != "20m" || rbn.Sender != "EA8ZZ" || rbn.Mode != "CW" {
		t.Fatalf("rbn parse failed: ok=%v %+v", ok, rbn)
	}
}

func TestDisabledDoesNoRefresh(t *testing.T) {
	dir := t.TempDir()
	cfg, _ := config.NewManager(dir)
	_ = cfg.Update(func(c *config.Config) { c.Prop.Enabled = false })
	svc := New(cfg, dir, false, nil, nil)
	if err := svc.Refresh(); err == nil {
		t.Fatal("expected error when disabled")
	}
}

func TestTargetLabelSWLFallback(t *testing.T) {
	c := config.DefaultConfig()
	c.Station.Callsign = "SWL-X140"
	c.Station.Grid = "KN30is"
	if got := targetLabel(c); got != "KN30" {
		t.Fatalf("expected KN30 fallback for SWL callsign, got %q", got)
	}
	c.Prop.Callsign = "G4ABC"
	if got := targetLabel(c); got != "G4ABC" {
		t.Fatalf("expected explicit Prop.Callsign override, got %q", got)
	}
}
